package domaintest

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/store"
)

var fakeAuth = shared.AuthContext{User: &store.User{ID: "u1", Login: "u", Role: "user", Status: "active"}}

func TestEnvHelpers(t *testing.T) {
	env := NewEnv(t)
	user := env.SeedUser(t, "helper_user", "Password1", "user", "active", "")
	auth, _, _, _ := env.ActiveSession(t, user)
	if auth != "" && auth[0] == ' ' {
		t.Fatal("unexpected token")
	}
	rt := env.NewRouter(nil)
	rt.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := Request(rt.Handler(), "GET", "/ok", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	rec = Request(rt.Handler(), "GET", "/missing", nil, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d", rec.Code)
	}
	if m := Decode(t, rec); m["error"] == nil {
		t.Fatalf("missing error envelope: %v", m)
	}
	guard := &FakeGuard{Deny: true}
	req := httptest.NewRequest("GET", "/x", nil)
	if _, ok := guard.RequireAuth(rec, req); ok {
		t.Fatal("deny guard must reject")
	}
	guard.Deny = false
	guard.Auth = &fakeAuth
	if ac, ok := guard.RequireAuth(rec, req); !ok || ac == nil {
		t.Fatal("guard should accept configured auth")
	}
	if !guard.RequireActive(rec, req, guard.Auth) {
		t.Fatal("active guard should pass")
	}
	guard.Auth.User.Role = "admin"
	if !guard.RequireAdmin(rec, req, guard.Auth) {
		t.Fatal("admin guard should pass")
	}
	if !guard.RequireFreshStepUp(rec, req, guard.Auth) {
		t.Fatal("fresh guard should pass")
	}
	if guard.RequireStepUp(rec, req, guard.Auth, false) {
		t.Fatal("step-up without confirm must fail")
	}
	if !guard.RequireStepUp(rec, req, guard.Auth, true) {
		t.Fatal("step-up with confirm should pass")
	}
	_, srv := StartFakeGate(t)
	if srv == nil {
		t.Fatal("fake gate not started")
	}
	env.Clock.Advance(1)
	if !env.Clock.Now().After(env.Clock.Now().Add(-1)) {
		t.Fatal("clock advance broken")
	}
	if err := env.Notifier.SendRecoveryCode(t.Context(), 1, "123", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Notifier.SendStepUpCode(t.Context(), 1, "123", 0, "sum", "ch"); err != nil {
		t.Fatal(err)
	}
	if err := env.Notifier.DeleteMessage(t.Context(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := env.Notifier.EditMessageFailure(t.Context(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := env.Notifier.EditMessageConfirmed(t.Context(), 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := env.Notifier.SendBillingMessage(t.Context(), 1, "billing"); err != nil {
		t.Fatal(err)
	}
}
