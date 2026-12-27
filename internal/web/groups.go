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
	"strings"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// groupBody is one group form: the name it should have, the name it opened with
// (empty for a new group), and the accounts that are in it.
type groupBody struct {
	Name     string   `json:"name"`
	Original string   `json:"original"`
	Users    []string `json:"users"`
}

// groupNameIsValid: a name is short, is not blank, and has no comma, because the
// page lists the groups of an account with commas.
func groupNameIsValid(name string) bool {
	if name == "" || len(name) > 40 {
		return false
	}
	return !strings.ContainsAny(name, ",\r\n")
}

// groupListProblem returns a message for the first group name in the list that
// breaks the group name rule, or "" when every name is valid. Empty names are
// ignored, because a form can send one by mistake.
func groupListProblem(groups []string) string {
	for _, raw := range groups {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if !groupNameIsValid(name) {
			return "a group name is 1 to 40 characters, with no comma"
		}
	}
	return ""
}

// groupIn reports whether a list of groups holds this one, in any case.
func groupIn(groups []string, name string) bool {
	for _, group := range groups {
		if strings.EqualFold(strings.TrimSpace(group), name) {
			return true
		}
	}
	return false
}

// withoutGroup is the list without one group, in any case.
func withoutGroup(groups []string, name string) []string {
	kept := make([]string, 0, len(groups))
	for _, group := range groups {
		if !strings.EqualFold(strings.TrimSpace(group), name) {
			kept = append(kept, group)
		}
	}
	return kept
}

// configGroupExists says whether a group is used by an account, a data source or
// a shared script. The caller holds s.mu.
func (s *Server) configGroupExists(name string) bool {
	for _, user := range s.cfg.Users {
		if groupIn(user.Groups, name) {
			return true
		}
	}
	for _, conn := range s.cfg.Connections {
		if groupIn(conn.Groups, name) {
			return true
		}
	}
	for _, script := range s.cfg.Scripts {
		if script.Visibility == config.ShareGroup && strings.EqualFold(strings.TrimSpace(script.Group), name) {
			return true
		}
	}
	return false
}

// groupExistsOtherThan says whether a group with this name is there, apart from
// the one being renamed. A change of case only is still a rename, not a second
// group that looks the same.
func (s *Server) groupExistsOtherThan(name, except string) bool {
	if strings.EqualFold(name, except) {
		return false
	}
	return s.configGroupExists(name)
}

// renameGroupLocked changes the name of a group on every account, data source
// and shared script. The caller holds s.mu.
func (s *Server) renameGroupLocked(from, to string) {
	for i := range s.cfg.Users {
		groups := s.cfg.Users[i].Groups
		if !groupIn(groups, from) {
			continue
		}
		changed := make([]string, 0, len(groups))
		for _, group := range groups {
			if strings.EqualFold(strings.TrimSpace(group), from) {
				changed = append(changed, to)
				continue
			}
			changed = append(changed, group)
		}
		user := s.cfg.Users[i]
		user.Groups = changed
		s.cfg.PutUser(user)
	}
	for i := range s.cfg.Connections {
		groups := s.cfg.Connections[i].Groups
		if !groupIn(groups, from) {
			continue
		}
		changed := make([]string, 0, len(groups))
		for _, group := range groups {
			if strings.EqualFold(strings.TrimSpace(group), from) {
				changed = append(changed, to)
				continue
			}
			changed = append(changed, group)
		}
		s.cfg.Connections[i].Groups = changed
	}
	for i := range s.cfg.Scripts {
		if s.cfg.Scripts[i].Visibility == config.ShareGroup &&
			strings.EqualFold(strings.TrimSpace(s.cfg.Scripts[i].Group), from) {
			s.cfg.Scripts[i].Group = to
		}
	}
}

// setGroupMembersLocked puts the named accounts in the group and the others out
// of it. An account that leaves its last group joins the default group, so every
// account stays reachable. The caller holds s.mu.
func (s *Server) setGroupMembersLocked(group string, wanted map[string]bool) {
	for _, user := range s.cfg.Users {
		in := wanted[strings.ToLower(user.Username)]
		has := groupIn(user.Groups, group)
		if in == has {
			continue
		}
		if in {
			user.Groups = append(user.Groups, group)
		} else {
			user.Groups = withoutGroup(user.Groups, group)
		}
		s.cfg.PutUser(user)
	}
}

// handleGroupSave adds a group, or changes one: its name everywhere, and the
// accounts that are in it.
func (s *Server) handleGroupSave(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can manage groups")
		return
	}
	var body groupBody
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	original := strings.TrimSpace(body.Original)
	if !groupNameIsValid(name) {
		writeError(w, http.StatusBadRequest, "a group name is 1 to 40 characters, with no comma")
		return
	}
	wanted := map[string]bool{}
	named := map[string]string{}
	for _, account := range body.Users {
		if clean := strings.TrimSpace(account); clean != "" {
			key := strings.ToLower(clean)
			if !wanted[key] {
				named[key] = clean
			}
			wanted[key] = true
		}
	}
	if len(wanted) == 0 {
		writeError(w, http.StatusBadRequest, "tick at least one account for the group; a group with no account is gone")
		return
	}

	s.mu.Lock()
	for key := range wanted {
		known := false
		for _, user := range s.cfg.Users {
			if strings.EqualFold(user.Username, key) {
				known = true
				break
			}
		}
		if !known {
			s.mu.Unlock()
			writeError(w, http.StatusBadRequest, "there is no account called "+named[key])
			return
		}
	}
	renaming := original != "" && original != name
	switch {
	case original != "" && !s.configGroupExists(original):
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "no such group")
		return
	case renaming && s.groupExistsOtherThan(name, original):
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "a group called "+name+" already exists")
		return
	case original == "" && s.configGroupExists(name):
		s.mu.Unlock()
		writeError(w, http.StatusBadRequest, "the group "+name+" already exists; press Edit to change who is in it")
		return
	}
	if renaming {
		s.renameGroupLocked(original, name)
	}
	s.setGroupMembersLocked(name, wanted)
	err := s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}
	if renaming {
		// A run records the group it was shared with, so it follows the name.
		if err := s.runs.renameGroup(original, name); err != nil {
			logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "group rename incomplete", Target: name, Detail: name + ": " + err.Error()}))
		}
	}

	action := "group added"
	switch {
	case renaming:
		action = "group renamed"
	case original != "":
		action = "group members changed"
	}
	detail := name
	if renaming {
		detail = original + " → " + name
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: action, Target: name, Detail: detail, Metadata: map[string]any{"group": name}}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": name})
}

// handleGroupDelete deletes a group: its accounts join the default group, the
// data sources given to it stop using it, and what was shared with it becomes
// private.
func (s *Server) handleGroupDelete(w http.ResponseWriter, r *http.Request) {
	me := viewerOf(r)
	if !me.isAdmin() {
		writeError(w, http.StatusForbidden, "only an administrator can manage groups")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "say which group to delete")
		return
	}
	if strings.EqualFold(name, config.DefaultGroup) {
		writeError(w, http.StatusBadRequest, "public is the default group: every account has to be in one, so it cannot be deleted")
		return
	}

	s.mu.Lock()
	if !s.configGroupExists(name) {
		s.mu.Unlock()
		writeError(w, http.StatusNotFound, "no such group")
		return
	}
	moved := 0
	for _, user := range s.cfg.Users {
		if !groupIn(user.Groups, name) {
			continue
		}
		user.Groups = withoutGroup(user.Groups, name)
		s.cfg.PutUser(user)
		moved++
	}
	for i := range s.cfg.Connections {
		s.cfg.Connections[i].Groups = withoutGroup(s.cfg.Connections[i].Groups, name)
	}
	for i := range s.cfg.Scripts {
		if s.cfg.Scripts[i].Visibility == config.ShareGroup &&
			strings.EqualFold(strings.TrimSpace(s.cfg.Scripts[i].Group), name) {
			s.cfg.Scripts[i].Visibility = config.SharePrivate
			s.cfg.Scripts[i].Group = ""
		}
	}
	err := s.cfg.Save()
	s.mu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "cannot save the config: "+err.Error())
		return
	}

	// Runs shared with the group go back to private, so none is left shared with
	// a name that no longer exists.
	if _, err := s.runs.dropGroup(name); err != nil {
		logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "group delete incomplete", Target: name, Detail: name + ": " + err.Error()}))
	}
	logAuditFailure(s.audit.add(auditEntry{At: time.Now(), Username: me.Username, Action: "group deleted", Target: name, Detail: name, Metadata: map[string]any{"group": name}}))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "accounts": moved})
}
