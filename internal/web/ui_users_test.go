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
	"strings"
	"testing"
)

// The Users table has a compact search/filter bar, quiet Type and Password
// cells, and one accessible actions menu per row.
func TestUsersTableRedesign(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()

	for _, want := range []string{
		`id="users-search"`,
		`id="users-filter"`,
		`id="users-count"`,
		`role="search"`,
		`placeholder="Search users, groups, type, or status"`,
		`<option value="all">All users</option>`,
		`<option value="admins">Administrators</option>`,
		`<option value="standard">Standard users</option>`,
		`<option value="inactive">Not active</option>`,
		`<option value="locked">Locked or waiting</option>`,
		`<option value="must_change">Password must change</option>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html does not hold %s", want)
		}
	}

	for _, want := range []string{
		`function openUserActionsMenu(toggle, user)`,
		`function openRowActionsMenu(toggle, label, build)`,
		`function rowMenuToggle(label, open)`,
		`rowMenuToggle("Actions for " + user.username, (button) => openUserActionsMenu(button, user))`,
		`toggle.setAttribute("aria-haspopup", "menu")`,
		`toggle.setAttribute("aria-expanded", "false")`,
		`menu.setAttribute("role", "menu")`,
		`item.setAttribute("role", "menuitem")`,
		`document.body.append(menu)`,
		`toggle.setAttribute("aria-controls", menu.id)`,
		`toggle.setAttribute("aria-expanded", "true")`,
		`event.key === "Escape"`,
		`closeRowMenu(true)`,
		`event.key === "ArrowDown"`,
		`event.key === "ArrowUp"`,
		`event.key === "Home"`,
		`event.key === "End"`,
		`event.key === "Tab"`,
		`// The account you are signed in with has no Deactivate or Delete action.`,
		`if (!isMe) {`,
		`const lastAdmin = user.role === "admin" && admins.length <= 1;`,
		`const lastActiveAdmin = user.role === "admin" && !inactive && activeAdmins.length <= 1;`,
		`setUserActive(user, nextActive, null)`,
		`function userMatchesFilter(user, query, filter)`,
		`byId("users-search").addEventListener("input", renderUsers)`,
		`byId("users-filter").addEventListener("change", renderUsers)`,
		`roleLabel.className = "role-label" + (user.role === "admin" ? " admin" : "")`,
		`warning.className = "badge warn password-warning"`,
		`warning.textContent = "must be changed"`,
		`created.className = "cell-created nowrap"`,
		`count.textContent = users.length === total`,
		`"No users match this search or filter."`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}

	for _, want := range []string{
		`#users { table-layout: fixed; width: 100%; min-width: 0; }`,
		`#users td.cell-created {`,
		`font-variant-numeric: tabular-nums;`,
		`.badge.warn {`,
		`#users .password-warning {`,
		`#users .role-label`,
		`.users-toolbar {`,
		`.users-search input:focus-visible`,
		`.row-menu-toggle {`,
		`.row-menu-toggle:focus-visible`,
		`.row-menu {`,
		`position: fixed;`,
		`.row-menu-item:focus-visible`,
		`.row-menu-item:disabled`,
		`.row-menu-sep`,
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css does not hold %s", want)
		}
	}
	for _, gone := range []string{
		`min-width: 1120px`,
		`#users .row-actions {`,
		`#users button.mini.primary {`,
	} {
		if strings.Contains(style, gone) {
			t.Errorf("style.css still holds the old Users rule: %s", gone)
		}
	}
}

// The Groups table matches the Users tab: one search/filter bar with a live
// count, the same fixed layout, and the row actions in one menu per row.
func TestGroupsTableMatchesUsers(t *testing.T) {
	handler := newServer(t, "")
	boss := admin(t, handler)
	page := boss.get(t, "/").Body.String()
	script := boss.get(t, "/assets/app.js").Body.String()
	style := boss.get(t, "/assets/style.css").Body.String()

	for _, want := range []string{
		`id="groups-search"`,
		`id="groups-filter"`,
		`id="groups-count"`,
		`aria-label="Find groups"`,
		`placeholder="Search groups or accounts"`,
		`<option value="all">All groups</option>`,
		`<option value="used">With accounts</option>`,
		`<option value="empty">No accounts</option>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html does not hold %s", want)
		}
	}

	for _, want := range []string{
		`function openGroupActionsMenu(toggle, group)`,
		`openRowActionsMenu(toggle, "Actions for group " + group.name, (addItem, addSeparator) => {`,
		`rowMenuToggle("Actions for " + group.name, (button) => openGroupActionsMenu(button, group))`,
		`function groupsSearchText(group)`,
		`filter === "used" && !group.members.length`,
		`filter === "empty" && group.members.length`,
		`count.textContent = groups.length === total`,
		`"No groups match this search or filter."`,
		`byId("groups-search").addEventListener("input", renderGroups)`,
		`byId("groups-filter").addEventListener("change", renderGroups)`,
		`public is the default group; every account has to be in one, so it stays.`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("app.js does not hold %s", want)
		}
	}
	// The old inline Edit and Delete buttons in every row are gone.
	for _, gone := range []string{
		`edit.addEventListener("click", () => openGroupForm(group));`,
		`remove.addEventListener("click", () => deleteGroup(group));`,
	} {
		if strings.Contains(script, gone) {
			t.Errorf("app.js still holds the old group buttons: %s", gone)
		}
	}

	for _, want := range []string{
		`#groups { table-layout: fixed; width: 100%; min-width: 0; }`,
		`#groups th:nth-child(4) { width: 8%; }`,
		`#groups td.cell-ellipsis`,
		`#groups td.cell-count`,
	} {
		if !strings.Contains(style, want) {
			t.Errorf("style.css does not hold %s", want)
		}
	}
}
