package web

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
)

// The rules below are the whole of the account model, and every handler asks
// them instead of testing roles itself.

// canUseConnection: an administrator sees every connection and can add one; a
// standard user sees only the connections an administrator assigned to them.
func canUseConnection(me viewer, conn config.Connection) bool {
	if me.isAdmin() {
		return true
	}
	return conn.Owner != "" && strings.EqualFold(conn.Owner, me.Username)
}

// canUseScript: a script belongs to the person who saved it.
func canUseScript(me viewer, script config.Script) bool {
	if me.isAdmin() {
		return true
	}
	return script.Owner != "" && strings.EqualFold(script.Owner, me.Username)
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
		return me.Group != "" && strings.EqualFold(me.Group, run.Group)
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
}

// handleRunShare changes who can see one finished run: only its owner, the
// owner's group, or everyone signed in.
func (s *Server) handleRunShare(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	var body shareBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if !validRunID(strings.TrimSpace(body.ID)) {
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

	record, ok := s.runs.get(body.ID)
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	if !canDeleteRun(me, record) {
		writeError(w, http.StatusForbidden, "only the person who ran it can change who sees it")
		return
	}

	// A group share follows the owner's group, which is not necessarily the
	// administrator's own group when an admin changes someone else's run.
	group := me.Group
	if record.Owner != "" && !strings.EqualFold(record.Owner, me.Username) {
		if owner, found := s.findUser(record.Owner); found {
			group = owner.Group
		}
	}
	if visibility == config.ShareGroup {
		if strings.TrimSpace(group) == "" {
			writeError(w, http.StatusBadRequest, "there is no group to share with yet; ask an administrator for one, or share the run publicly")
			return
		}
	} else {
		group = ""
	}

	updated, ok, err := s.runs.setVisibility(body.ID, visibility, group)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the sharing: "+err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no such run")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": updated})
}

type userBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	Group    string `json:"group"`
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
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role != config.RoleAdmin {
		role = config.RoleUser
	}
	group := strings.TrimSpace(body.Group)

	// Hash outside the lock: the KDF is deliberately slow.
	encoded := ""
	if password := body.Password; password != "" {
		if err := auth.Check(password); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		hash, err := auth.Hash(password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "cannot hash the password: "+err.Error())
			return
		}
		encoded = hash
	}

	s.mu.Lock()
	existing, isExisting := s.cfg.FindUser(username)
	if isExisting && existing.Role == config.RoleAdmin && role != config.RoleAdmin && s.adminCountLocked() <= 1 {
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "this is the last administrator; make another account an administrator first")
		return
	}
	user := config.User{Username: username, Role: role, Group: group}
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
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": username})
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
