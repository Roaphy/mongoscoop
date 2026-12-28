// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package web

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
)

// The rules below are the whole of the account model, and every handler asks
// them instead of testing roles itself.

// canUseConnection: an administrator sees every connection and can add one; a
// standard user sees the connections given to their group, so a whole team gets
// one in a single step.
func canUseConnection(me viewer, conn config.Connection) bool {
	if me.isAdmin() {
		return true
	}
	// A source can be given to more than one group, so one match is enough.
	for _, group := range conn.Groups {
		if me.inGroup(group) {
			return true
		}
	}
	return false
}

// canEditScript: a script is changed by the person who saved it, or an
// administrator.
func canEditScript(me viewer, script config.Script) bool {
	return me.isAdmin() || (script.Owner != "" && strings.EqualFold(script.Owner, me.Username))
}

// canUseScript: its owner and the administrators always; a script shared with a
// group to the members of that group; a public script to anyone signed in.
func canUseScript(me viewer, script config.Script) bool {
	if canEditScript(me, script) {
		return true
	}
	switch script.Visibility {
	case config.SharePublic:
		return true
	case config.ShareGroup:
		return me.inGroup(script.Group)
	default:
		return false
	}
}

// canSeeRun: its owner and the administrators always; a run shared with a group
// to the members of that group; a public run to anyone signed in. A run from a
// release before accounts existed has no owner, so it stays with the admins.
func canSeeRun(me viewer, run runRecord) bool {
	if me.isAdmin() || (run.Owner != "" && strings.EqualFold(run.Owner, me.Username)) {
		return true
	}
	switch run.Visibility {
	case config.SharePublic:
		return true
	case config.ShareGroup:
		return me.inGroup(run.Group)
	default:
		return false
	}
}

// canDeleteRun: what you ran, or an administrator.
func canDeleteRun(me viewer, run runRecord) bool {
	return me.isAdmin() || (run.Owner != "" && strings.EqualFold(run.Owner, me.Username))
}

type shareBody struct {
	ID         string `json:"id"`
	Visibility string `json:"visibility"`

	// Group is the group a "group" share goes to. An account can be in more
	// than one group, so the page says which.
	Group string `json:"group"`
}

// shareGroup picks the group a "group" share goes to: the one asked for, which
// must be a group of the owner, or the owner's first group when none is named.
// It returns a message when the share cannot be made.
func shareGroup(ownerGroups []string, wanted string) (string, string) {
	wanted = strings.TrimSpace(wanted)
	if wanted == "" {
		if len(ownerGroups) == 0 {
			return "", "there is no group to share with yet; ask an administrator for one, or share it publicly"
		}
		return ownerGroups[0], ""
	}
	for _, group := range ownerGroups {
		if strings.EqualFold(group, wanted) {
			return group, ""
		}
	}
	return "", "the account that saved this is not in the group " + wanted
}

// handleRunShare changes who can see one finished run: only its owner, the
// owner's group, or everyone signed in.
func (s *Server) handleRunShare(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	var body shareBody
	if !decodeJSON(w, r, &body) {
		return
	}
	id := strings.TrimSpace(body.ID)
	if !validRunID(id) {
		writeError(w, http.StatusBadRequest, "say which run to share")
		return
	}
	visibility := strings.ToLower(strings.TrimSpace(body.Visibility))
	if visibility == "" {
		visibility = config.SharePrivate
	}
	switch visibility {
	case config.SharePrivate, config.ShareGroup, config.SharePublic:
	default:
		writeError(w, http.StatusBadRequest, `share a run with "private", "group" or "public"`)
		return
	}

	record, ok := s.runs.get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	if !canDeleteRun(me, record) {
		writeError(w, http.StatusForbidden, "only the person who ran it can change who sees it")
		return
	}

	// A group share follows the owner's groups, which are not necessarily the
	// administrator's own when an admin changes someone else's run.
	group := ""
	if visibility == config.ShareGroup {
		ownerGroups := me.Groups
		if record.Owner != "" && !strings.EqualFold(record.Owner, me.Username) {
			if owner, found := s.findUser(record.Owner); found {
				ownerGroups = owner.Groups
			}
		}
		chosen, problem := shareGroup(ownerGroups, body.Group)
		if problem != "" {
			writeError(w, http.StatusBadRequest, problem)
			return
		}
		group = chosen
	}

	updated, ok, err := s.runs.setVisibility(id, visibility, group)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the sharing: "+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "run share changed", Target: id,
		Detail:   "shared with " + visibility,
		Metadata: map[string]any{"run_id": id, "visibility": visibility, "group": group},
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": updated})
}

type scriptShareBody struct {
	ID         string `json:"id"`
	Visibility string `json:"visibility"`

	// Group is the group a "group" share goes to.
	Group string `json:"group"`
}

// handleScriptShare changes who may use one saved script: only the person who
// saved it, the group they are in, or everyone signed in.
func (s *Server) handleScriptShare(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	var body scriptShareBody
	if !decodeJSON(w, r, &body) {
		return
	}
	visibility := strings.ToLower(strings.TrimSpace(body.Visibility))
	if visibility == "" {
		visibility = config.SharePrivate
	}
	switch visibility {
	case config.SharePrivate, config.ShareGroup, config.SharePublic:
	default:
		writeError(w, http.StatusBadRequest, `share a script with "private", "group" or "public"`)
		return
	}

	s.mu.Lock()
	script, found := s.cfg.FindScript(strings.TrimSpace(body.ID))
	if !found {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "no such script")
		return
	}
	if !canEditScript(me, script) {
		s.mu.Unlock()
		writeError(w, http.StatusForbidden, "only the person who saved it can change who sees it")
		return
	}

	// The group is one of the owner's, which are not necessarily the
	// administrator's own when an admin re-shares someone else's script.
	group := ""
	if visibility == config.ShareGroup {
		ownerGroups := me.Groups
		if script.Owner != "" && !strings.EqualFold(script.Owner, me.Username) {
			if owner, ok := s.cfg.FindUser(script.Owner); ok {
				ownerGroups = owner.Groups
			}
		}
		chosen, problem := shareGroup(ownerGroups, body.Group)
		if problem != "" {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, problem)
			return
		}
		group = chosen
	}
	script.Visibility = visibility
	script.Group = group
	s.cfg.PutScript(script)
	err := s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: me.Username, Action: "script shared", Target: script.ID,
		Detail:   "shared with " + visibility,
		Metadata: map[string]any{"script_id": script.ID, "script_name": script.Name, "visibility": visibility, "group": group},
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "visibility": visibility, "group": group})
}

type userBody struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	Role     string   `json:"role"`
	Groups   []string `json:"groups"`

	// Active says whether the account may sign in. It is a pointer so a
	// request that says nothing about it (an older page, a script) keeps
	// what the account already has; a new account that says nothing starts
	// active. The form always sends it, from its tick box.
	Active *bool `json:"active"`

	// Original is the name the form opened. It is the same as Username when that
	// account is being changed, which is how an edit is told from a new account
	// that asks for a name already in use. A request may also omit it: then
	// a save with no new password is an edit of the named account, and a save
	// with a new password for an existing name stays refused, as before.
	Original string `json:"original"`
}

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{2,32}$`)

// handleUserSave adds an account or changes one: its role, its group, and on
// request its password, which then has to be replaced at the next sign-in.
func (s *Server) handleUserSave(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can manage accounts")
		return
	}
	var body userBody
	if !decodeJSON(w, r, &body) {
		return
	}
	username := strings.TrimSpace(body.Username)
	if !usernamePattern.MatchString(username) {
		writeError(w, http.StatusBadRequest, "a username is 2 to 32 letters, digits, dots, dashes or underscores")
		return
	}
	if problem := groupListProblem(body.Groups); problem != "" {
		writeError(w, http.StatusBadRequest, problem)
		return
	}
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role == "" {
		role = config.RoleUser
	}
	if role != config.RoleAdmin && role != config.RoleUser {
		writeError(w, http.StatusBadRequest, "a role is admin or user")
		return
	}

	// Hash outside the lock: the KDF is deliberately slow.
	encoded := ""
	if password := body.Password; password != "" {
		if err := auth.Check(password); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		hash, err := hashPassword(password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "cannot hash the password: "+err.Error())
			return
		}
		encoded = hash
	}

	s.mu.Lock()
	existing, isExisting := s.cfg.FindUser(username)
	// A name is used by one account only. Press Edit to change an existing one.
	// A page that sends no original at all is an older cached script: its row
	// button sends the account back with no password, and that save is an
	// edit, not a second account. A save with a new password still needs the
	// name the form opened, so an accidental repeat cannot reset a password.
	original := strings.TrimSpace(body.Original)
	if isExisting && !strings.EqualFold(original, existing.Username) &&
		(original != "" || body.Password != "") {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "the username "+existing.Username+" is already taken")
		return
	}
	if isExisting && existing.Role == config.RoleAdmin && role != config.RoleAdmin && s.adminCountLocked() <= 1 {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "this is the last administrator; make another account an administrator first")
		return
	}
	// Active, from the tick box. Nothing sent means active for a new account
	// and unchanged for an existing one, so no save turns an account off
	// — or back on — by accident.
	active := true
	if body.Active != nil {
		active = *body.Active
	} else if isExisting {
		active = !existing.Disabled
	}
	if isExisting && !active {
		if strings.EqualFold(existing.Username, me.Username) {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, "you cannot turn off the account you are signed in with")
			return
		}
		// Turning off the last switched-on administrator would leave nobody
		// able to turn accounts on again, so it is refused the same way as
		// removing the last administrator.
		if existing.Role == config.RoleAdmin && !existing.Disabled && s.activeAdminCountLocked() <= 1 {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, "this is the last administrator who can sign in; turn another account into an administrator first")
			return
		}
	}
	// An account can be in more than one group; an empty list becomes "public"
	// in config.PutUser.
	user := config.User{Username: username, Role: role, Groups: body.Groups, Disabled: !active}
	if isExisting {
		user.ID = existing.ID
		user.CreatedAt = existing.CreatedAt
		user.PasswordHash = existing.PasswordHash
		user.MustChange = existing.MustChange
	}
	if encoded != "" {
		user.PasswordHash = encoded
		// A password handed out by someone else is temporary by definition.
		user.MustChange = true
	}
	if !isExisting && user.PasswordHash == "" {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "give the new account a password to start with")
		return
	}
	s.cfg.PutUser(user)
	err := s.cfg.Save()
	s.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	// A password from an administrator opens a locked account, so the person can
	// sign in with the new one at once. This clears the account tries and
	// the tries for that name on each computer, so the computer wait does not
	// block the new password either. Turning an account off is the same kind
	// of act noted in the log: the line says which way it went.
	if encoded != "" {
		// A password reset is a revocation point: an old browser must not keep
		// its session or use the temporary-password path to set a new one.
		s.revokeSessions(username)
		s.attempts.userTriesCleared(username)
	}
	detail := username + " (" + role + ")"
	if !active {
		detail += ", not active"
	}
	action := "account added"
	if isExisting {
		action = "account changed"
		switch {
		case !active && !existing.Disabled:
			action = "account disabled"
		case active && existing.Disabled:
			action = "account enabled"
		}
	}
	logAuditFailure(s.audit.add(auditEntry{
		At: time.Now(), Username: viewerOf(r).Username, Action: action, Target: username,
		Detail: detail, Metadata: map[string]any{"role": role, "active": active},
	}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": username})
}

// handleUserUnlock opens an account that was locked by failed sign-ins. It
// clears the wrong tries only; the password stays as it is. It also clears
// the tries made for that account on each computer, because the per-computer
// wait runs first at sign-in and would otherwise still refuse the person
// after the account lock was opened. Tries for other names on the same
// computer stay in place.
func (s *Server) handleUserUnlock(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can unlock an account")
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	username := strings.TrimSpace(body.Username)
	user, ok := s.findUser(username)
	if !ok {
		writeError(w, http.StatusNotFound, "no such account")
		return
	}
	s.attempts.userTriesCleared(user.Username)
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "account unlocked", Target: user.Username, Detail: user.Username}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": user.Username})
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can manage accounts")
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	username := strings.TrimSpace(body.Username)
	if strings.EqualFold(username, me.Username) {
		writeError(w, http.StatusBadRequest, "you cannot delete the account you are signed in with")
		return
	}

	s.mu.Lock()
	user, ok := s.cfg.FindUser(username)
	if !ok {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "no such account")
		return
	}
	if user.Role == config.RoleAdmin && s.adminCountLocked() <= 1 {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "this is the last administrator account")
		return
	}
	s.cfg.RemoveUser(user.ID)
	err := s.cfg.Save()
	s.mu.Unlock()

	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "account deleted", Target: user.Username, Detail: user.Username}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// adminCountLocked counts the administrator accounts; the caller holds s.mu.
func (s *Server) adminCountLocked() int {
	count := 0
	for _, user := range s.cfg.Users {
		if user.Role == config.RoleAdmin {
			count++
		}
	}
	return count
}

// activeAdminCountLocked counts the administrator accounts that may sign in;
// the caller holds s.mu.
func (s *Server) activeAdminCountLocked() int {
	count := 0
	for _, user := range s.cfg.Users {
		if user.Role == config.RoleAdmin && !user.Disabled {
			count++
		}
	}
	return count
}
