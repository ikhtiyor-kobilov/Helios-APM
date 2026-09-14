package auth

import (
	"fmt"
	"slices"
)

// Role is what a person is. The four values match the CHECK constraint on
// users.role, and ParseRole is the only way a string becomes one.
type Role string

const (
	RoleViewer Role = "viewer"
	RoleEditor Role = "editor"
	RoleAdmin  Role = "admin"
	RoleOwner  Role = "owner"
)

// Permission is one thing that can be done. Handlers name the permission they
// need; nothing in the API asks about roles directly, so adding a role is a
// change to this file and nowhere else.
type Permission string

const (
	PermTelemetryRead Permission = "telemetry:read"
	PermRCARun        Permission = "rca:run"

	PermChangesRead  Permission = "changes:read"
	PermChangesWrite Permission = "changes:write"

	PermServicesRead  Permission = "services:read"
	PermServicesWrite Permission = "services:write"
	// PermServicesPurge is separate from services:write because the two are
	// different kinds of act. Retiring a service hides a row and can be undone
	// by the person who did it; purging deletes every span, log, metric and
	// profile it ever sent, and no role below admin gets to make that call.
	PermServicesPurge Permission = "services:purge"

	PermSLORead  Permission = "slo:read"
	PermSLOWrite Permission = "slo:write"

	PermAlertsRead  Permission = "alerts:read"
	PermAlertsWrite Permission = "alerts:write"
	PermAlertsAck   Permission = "alerts:ack"

	PermIncidentsRead  Permission = "incidents:read"
	PermIncidentsWrite Permission = "incidents:write"

	PermChannelsRead  Permission = "channels:read"
	PermChannelsWrite Permission = "channels:write"

	PermUsersRead  Permission = "users:read"
	PermUsersWrite Permission = "users:write"

	PermAPIKeysRead  Permission = "apikeys:read"
	PermAPIKeysWrite Permission = "apikeys:write"

	PermTeamsRead  Permission = "teams:read"
	PermTeamsWrite Permission = "teams:write"

	PermSettingsRead  Permission = "settings:read"
	PermSettingsWrite Permission = "settings:write"

	PermAuditRead Permission = "audit:read"

	// PermIngestWrite covers writing telemetry and change events. It sits with
	// editor rather than admin because a deploy pipeline that posts its own
	// change events is doing an editor's job, not an operator's.
	PermIngestWrite Permission = "ingest:write"

	// PermOwnerTransfer is what separates owner from admin: an admin runs the
	// instance, an owner decides who else may.
	PermOwnerTransfer Permission = "owner:transfer"
)

// The matrix is built by composition rather than written out four times, so a
// permission added to a lower role cannot be forgotten in a higher one.
//
// Roles are fixed rather than editable on purpose. A permission editor is a
// feature that mostly produces misconfigured installations, and these four
// cover the people who actually operate this tool. When a fifth is genuinely
// needed it is one entry in one map.
var (
	viewerPerms = permissionSet(
		PermTelemetryRead, PermRCARun,
		PermChangesRead, PermServicesRead, PermSLORead,
		PermAlertsRead, PermIncidentsRead, PermChannelsRead, PermTeamsRead,
	)
	editorPerms = extend(viewerPerms,
		PermChangesWrite, PermServicesWrite, PermSLOWrite,
		PermAlertsWrite, PermAlertsAck, PermIncidentsWrite,
		PermIngestWrite,
	)
	adminPerms = extend(editorPerms,
		PermServicesPurge,
		PermUsersRead, PermUsersWrite,
		PermAPIKeysRead, PermAPIKeysWrite,
		PermTeamsWrite, PermChannelsWrite,
		PermSettingsRead, PermSettingsWrite,
		PermAuditRead,
	)
	ownerPerms = extend(adminPerms, PermOwnerTransfer)

	rolePermissions = map[Role]map[Permission]struct{}{
		RoleViewer: viewerPerms,
		RoleEditor: editorPerms,
		RoleAdmin:  adminPerms,
		RoleOwner:  ownerPerms,
	}

	// roleRank orders the ladder for AtLeast. It is separate from the matrix
	// because "outranks" is a question about people, not about permissions:
	// an admin may not create an owner even though every permission an owner
	// holds could be checked one at a time.
	roleRank = map[Role]int{RoleViewer: 0, RoleEditor: 1, RoleAdmin: 2, RoleOwner: 3}
)

func permissionSet(perms ...Permission) map[Permission]struct{} {
	set := make(map[Permission]struct{}, len(perms))
	for _, p := range perms {
		set[p] = struct{}{}
	}
	return set
}

func extend(base map[Permission]struct{}, perms ...Permission) map[Permission]struct{} {
	set := make(map[Permission]struct{}, len(base)+len(perms))
	for p := range base {
		set[p] = struct{}{}
	}
	for _, p := range perms {
		set[p] = struct{}{}
	}
	return set
}

// ParseRole turns a stored string into a Role, refusing anything else.
//
// It does not case-fold: the schema stores lower case, so an upper-case value
// is a bug somewhere upstream and hiding it here would keep it hidden.
func ParseRole(s string) (Role, error) {
	r := Role(s)
	if _, ok := rolePermissions[r]; !ok {
		return "", fmt.Errorf("auth: unknown role %q", s)
	}
	return r, nil
}

// Can reports whether the role holds the permission.
func (r Role) Can(p Permission) bool {
	_, ok := rolePermissions[r][p]
	return ok
}

// Permissions returns everything the role holds, sorted. The console renders
// its navigation from this list, so a stable order keeps the response cacheable
// and its tests readable.
func (r Role) Permissions() []Permission {
	perms := make([]Permission, 0, len(rolePermissions[r]))
	for p := range rolePermissions[r] {
		perms = append(perms, p)
	}
	slices.Sort(perms)
	return perms
}

// Rank orders the roles. Zero for an unknown role, which then outranks nothing.
func (r Role) Rank() int { return roleRank[r] }

// AtLeast reports whether r is other or stronger. It is inclusive, so an admin
// may edit an admin.
func (r Role) AtLeast(other Role) bool {
	_, known := rolePermissions[r]
	return known && r.Rank() >= other.Rank()
}

func (r Role) String() string { return string(r) }

// AllRoles returns the ladder from weakest to strongest.
func AllRoles() []Role { return []Role{RoleViewer, RoleEditor, RoleAdmin, RoleOwner} }

// AllPermissions returns every permission this build knows, sorted. It is what
// the matrix test iterates, so a permission added without a role holding it
// fails a test rather than silently becoming ungrantable.
func AllPermissions() []Permission { return RoleOwner.Permissions() }
