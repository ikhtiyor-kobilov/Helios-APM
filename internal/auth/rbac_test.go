package auth_test

import (
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

func TestParseRole(t *testing.T) {
	for _, in := range []string{"viewer", "editor", "admin", "owner"} {
		if _, err := auth.ParseRole(in); err != nil {
			t.Errorf("ParseRole(%q): %v", in, err)
		}
	}
	if _, err := auth.ParseRole("superuser"); err == nil {
		t.Error("an unknown role must not parse: a typo in the database is not a new role")
	}
	if _, err := auth.ParseRole("Admin"); err == nil {
		t.Error("roles are lower case in the schema CHECK constraint and must not be case-folded here")
	}
}

// TestRoleMatrix is the specification of who may do what. Reading this table is
// how anyone answers "can an editor revoke an API key".
func TestRoleMatrix(t *testing.T) {
	cases := []struct {
		role auth.Role
		perm auth.Permission
		want bool
	}{
		{auth.RoleViewer, auth.PermTelemetryRead, true},
		{auth.RoleViewer, auth.PermRCARun, true},
		{auth.RoleViewer, auth.PermChangesRead, true},
		{auth.RoleViewer, auth.PermChangesWrite, false},
		{auth.RoleViewer, auth.PermUsersRead, false},
		{auth.RoleViewer, auth.PermAuditRead, false},
		{auth.RoleViewer, auth.PermSettingsRead, false},
		{auth.RoleViewer, auth.PermIngestWrite, false},

		{auth.RoleEditor, auth.PermTelemetryRead, true},
		{auth.RoleEditor, auth.PermChangesWrite, true},
		{auth.RoleEditor, auth.PermServicesWrite, true},
		{auth.RoleEditor, auth.PermAlertsAck, true},
		{auth.RoleEditor, auth.PermIncidentsWrite, true},
		{auth.RoleEditor, auth.PermIngestWrite, true},
		{auth.RoleEditor, auth.PermUsersWrite, false},
		{auth.RoleEditor, auth.PermAPIKeysWrite, false},
		{auth.RoleEditor, auth.PermSettingsWrite, false},

		{auth.RoleAdmin, auth.PermUsersWrite, true},
		{auth.RoleAdmin, auth.PermAPIKeysWrite, true},
		{auth.RoleAdmin, auth.PermTeamsWrite, true},
		{auth.RoleAdmin, auth.PermSettingsWrite, true},
		{auth.RoleAdmin, auth.PermAuditRead, true},
		{auth.RoleAdmin, auth.PermChannelsWrite, true},
		{auth.RoleAdmin, auth.PermOwnerTransfer, false},

		{auth.RoleOwner, auth.PermOwnerTransfer, true},
		{auth.RoleOwner, auth.PermUsersWrite, true},
		{auth.RoleOwner, auth.PermTelemetryRead, true},
	}
	for _, c := range cases {
		if got := c.role.Can(c.perm); got != c.want {
			t.Errorf("%s.Can(%s) = %v, want %v", c.role, c.perm, got, c.want)
		}
	}
}

// TestRolesAreCumulative catches a matrix edited in one place and not the
// other: everything a weaker role holds must be held by the stronger one.
func TestRolesAreCumulative(t *testing.T) {
	ladder := []auth.Role{auth.RoleViewer, auth.RoleEditor, auth.RoleAdmin, auth.RoleOwner}
	for i := 0; i+1 < len(ladder); i++ {
		lower, higher := ladder[i], ladder[i+1]
		for _, p := range lower.Permissions() {
			if !higher.Can(p) {
				t.Errorf("%s holds %s but %s does not", lower, p, higher)
			}
		}
	}
}

func TestEveryPermissionIsHeldBySomeone(t *testing.T) {
	for _, p := range auth.AllPermissions() {
		if !auth.RoleOwner.Can(p) {
			t.Errorf("%s is held by no role, so it can never be granted", p)
		}
	}
}

func TestPermissionsAreSortedAndUnique(t *testing.T) {
	perms := auth.RoleAdmin.Permissions()
	if len(perms) == 0 {
		t.Fatal("an admin holds no permissions")
	}
	for i := 1; i < len(perms); i++ {
		if perms[i-1] >= perms[i] {
			t.Fatalf("Permissions() must be sorted and free of duplicates: %v", perms)
		}
	}
}

func TestRoleAtLeast(t *testing.T) {
	if !auth.RoleAdmin.AtLeast(auth.RoleEditor) {
		t.Error("admin outranks editor")
	}
	if auth.RoleEditor.AtLeast(auth.RoleAdmin) {
		t.Error("editor does not outrank admin")
	}
	if !auth.RoleOwner.AtLeast(auth.RoleOwner) {
		t.Error("AtLeast is inclusive")
	}
}

func TestAllRolesCoversTheLadder(t *testing.T) {
	if got := len(auth.AllRoles()); got != 4 {
		t.Fatalf("AllRoles() returned %d roles, want the four in the schema CHECK constraint", got)
	}
}
