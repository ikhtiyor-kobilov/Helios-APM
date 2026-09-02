package auth_test

import (
	"context"
	"slices"
	"testing"

	"github.com/helios-io/helios/internal/auth"
)

func TestPrincipalCan_UserIsDecidedByRoleAlone(t *testing.T) {
	p := &auth.Principal{Kind: auth.KindUser, Role: auth.RoleEditor}
	if !p.Can(auth.PermChangesWrite) {
		t.Error("an editor may write changes")
	}
	if p.Can(auth.PermUsersWrite) {
		t.Error("an editor may not manage users")
	}
}

func TestPrincipalCan_APIKeyNeedsRoleAndScope(t *testing.T) {
	// The key was created by an admin but scoped to ingest only. Scope is the
	// narrower of the two and must win, or a leaked ingest key is an admin key.
	key := &auth.Principal{
		Kind:   auth.KindAPIKey,
		Role:   auth.RoleAdmin,
		Scopes: []auth.Scope{auth.ScopeIngest},
	}
	if !key.Can(auth.PermIngestWrite) {
		t.Error("an ingest-scoped key may write telemetry")
	}
	if key.Can(auth.PermTelemetryRead) {
		t.Error("an ingest-scoped key must not read telemetry however senior its creator")
	}
	if key.Can(auth.PermUsersWrite) {
		t.Error("an ingest-scoped key must not manage users")
	}
}

func TestPrincipalCan_ScopeNeverExceedsRole(t *testing.T) {
	key := &auth.Principal{
		Kind:   auth.KindAPIKey,
		Role:   auth.RoleViewer,
		Scopes: []auth.Scope{auth.ScopeAdmin},
	}
	if key.Can(auth.PermUsersWrite) {
		t.Error("an admin-scoped key held by a viewer must not manage users")
	}
	if !key.Can(auth.PermTelemetryRead) {
		t.Error("the viewer's own permissions survive an admin scope")
	}
}

func TestPrincipalAllowedServices(t *testing.T) {
	unrestricted := &auth.Principal{Kind: auth.KindUser, Role: auth.RoleViewer, ScopeMode: auth.ScopeModeAll}
	if unrestricted.AllowedServices() != nil {
		t.Error("scope mode all means no filter at all, which is nil rather than an empty slice")
	}

	scoped := &auth.Principal{
		Kind: auth.KindUser, Role: auth.RoleViewer,
		ScopeMode: auth.ScopeModeTeams, Services: []string{"checkout", "payment"},
	}
	if got := scoped.AllowedServices(); !slices.Equal(got, []string{"checkout", "payment"}) {
		t.Errorf("AllowedServices() = %v", got)
	}

	// An operator who cannot see a service cannot debug it, so scoping never
	// applies to the two roles that run the instance.
	for _, role := range []auth.Role{auth.RoleAdmin, auth.RoleOwner} {
		operator := &auth.Principal{
			Kind: auth.KindUser, Role: role,
			ScopeMode: auth.ScopeModeTeams, Services: []string{"checkout"},
		}
		if operator.AllowedServices() != nil {
			t.Errorf("%s must never be service-scoped", role)
		}
	}
}

func TestPrincipalAllowedServices_EmptyScopeIsNotUnrestricted(t *testing.T) {
	// A user scoped to teams that grant nothing sees nothing. Returning nil
	// here would silently promote them to seeing everything.
	scoped := &auth.Principal{
		Kind: auth.KindUser, Role: auth.RoleViewer,
		ScopeMode: auth.ScopeModeTeams, Services: []string{},
	}
	got := scoped.AllowedServices()
	if got == nil {
		t.Fatal("a user scoped to no services must not become unrestricted")
	}
	if len(got) != 0 {
		t.Fatalf("AllowedServices() = %v, want empty", got)
	}
}

func TestPrincipalContext(t *testing.T) {
	if _, ok := auth.PrincipalFrom(context.Background()); ok {
		t.Fatal("a bare context carries no principal")
	}
	want := &auth.Principal{Kind: auth.KindUser, UserID: 7, Email: "sre@example.com"}
	got, ok := auth.PrincipalFrom(auth.WithPrincipal(context.Background(), want))
	if !ok || got.UserID != 7 {
		t.Fatalf("PrincipalFrom = %+v, %v", got, ok)
	}
}

func TestPrincipalLabel(t *testing.T) {
	user := &auth.Principal{Kind: auth.KindUser, Email: "sre@example.com"}
	if user.Label() != "sre@example.com" {
		t.Errorf("Label() = %q, want the email so a deleted user's audit rows still name them", user.Label())
	}
	key := &auth.Principal{Kind: auth.KindAPIKey, APIKeyID: 3, DisplayName: "deploy-pipeline"}
	if got := key.Label(); got != "api key deploy-pipeline" {
		t.Errorf("Label() = %q", got)
	}
}
