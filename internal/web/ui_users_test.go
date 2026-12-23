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
		`toggle.setAttribute("aria-label", "Actions for " + user.username)`,
		`toggle.setAttribute("aria-haspopup", "menu")`,
		`toggle.setAttribute("aria-expanded", "false")`,
		`menu.setAttribute("role", "menu")`,
		`item.setAttribute("role", "menuitem")`,
		`document.body.append(menu)`,
		`toggle.setAttribute("aria-controls", menu.id)`,
		`toggle.setAttribute("aria-expanded", "true")`,
		`event.key === "Escape"`,
		`closeUserMenu(true)`,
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
		`.users-search input:focus`,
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
