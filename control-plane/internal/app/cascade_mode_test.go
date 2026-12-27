package app

import (
	"context"
	"encoding/json"
	"testing"

	"avari-control-plane/internal/store"
)

func setupCascadeModeEnv(t *testing.T) (*testEnv, session, session) {
	t.Helper()
	e := newEnv(t)
	e.addNode("rivendell", "Rivendell", "DE", false, "healthy", capEntry("awg", 100))
	e.addNode("bree", "Bree", "NL", false, "healthy", store.NodeCapability{
		Protocol: "awg", Direct: true, CascadeExit: true, SplitEnabled: true,
		MaxCredentials: 100, CapacityWarningPercent: 80,
	})
	e.fake.SetCascade("awg", "bree", []string{"bree"}, 1, map[string]string{"bree": "healthy"})
	user := e.userSession("cmuser", "EXAMPLE_ONLY_Password_123")
	admin := e.adminSession("cmadmin", "EXAMPLE_ONLY_AdminPassword_123")
	return e, user, admin
}

func cascadeForProtocol(t *testing.T, e *testEnv, path, token, protocol string) map[string]any {
	t.Helper()
	headers := map[string]string{}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	rec := e.request("GET", path, nil, "", headers)
	if rec.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	for _, raw := range m["protocols"].([]any) {
		pm := raw.(map[string]any)
		if pm["protocol"] == protocol {
			return pm["cascade"].(map[string]any)
		}
	}
	t.Fatalf("protocol %s not found in %s", protocol, path)
	return nil
}

func profileCascadeMode(t *testing.T, p map[string]any) any {
	t.Helper()
	return p["cascade_mode"]
}

func storedCascadeMode(t *testing.T, specJSON string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(specJSON), &m); err != nil {
		t.Fatalf("invalid spec_json %q: %v", specJSON, err)
	}
	mode, _ := m["cascade_mode"].(string)
	return mode
}

func TestAWGCascadeModesCapabilityAvailabilityAndValidation(t *testing.T) {
	e, user, _ := setupCascadeModeEnv(t)
	ctx := context.Background()
	e.fake.SetAWGCascadeModes(false)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	awg := cascadeForProtocol(t, e, "/v1/public/topology", "", "awg")
	if awg["awg_cascade_modes"] != false {
		t.Fatalf("legacy Gate must hide awg_cascade_modes: %+v", awg)
	}
	hy2 := cascadeForProtocol(t, e, "/v1/public/topology", "", "hy2")
	if _, ok := hy2["awg_cascade_modes"]; ok {
		t.Fatalf("awg_cascade_modes must be AWG-specific: %+v", hy2)
	}

	e.fake.SetAWGCascadeModes(true)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/v1/public/topology", "/v1/availability"} {
		awg = cascadeForProtocol(t, e, path, user.Access, "awg")
		if awg["awg_cascade_modes"] != true {
			t.Fatalf("ready Gate must expose awg_cascade_modes on %s: %+v", path, awg)
		}
	}

	// Capability must disappear when the Gate/entry is not ready.
	e.setNodeHealth("rivendell", "unhealthy")
	awg = cascadeForProtocol(t, e, "/v1/public/topology", "", "awg")
	if awg["awg_cascade_modes"] != false {
		t.Fatalf("unhealthy entry must not advertise modes: %+v", awg)
	}
	e.setNodeHealth("rivendell", "healthy")

	// Other protocols and direct reject cascade_mode.
	for _, body := range []map[string]any{
		{"protocol": "awg", "route": "direct", "cascade_mode": "split"},
		{"protocol": "mieru", "route": "cascade", "cascade_mode": "split"},
		{"protocol": "awg", "route": "cascade", "cascade_mode": "invalid"},
	} {
		rec := e.request("POST", "/v1/profiles", body, user.Access, map[string]string{"Idempotency-Key": newID()})
		if rec.Code != 400 || errCode(decodeBody(t, rec)) != "VALIDATION_ERROR" {
			t.Fatalf("body %+v: %d %s", body, rec.Code, rec.Body.String())
		}
	}

	// Full mode requires Gate capability awg_cascade_modes: 1.
	e.fake.SetAWGCascadeModes(false)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rec := e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade", "cascade_mode": "full"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "CASCADE_UNAVAILABLE" {
		t.Fatalf("full without capability: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAWGCascadeModeCreateRotateSpecAndGateWire(t *testing.T) {
	e, user, _ := setupCascadeModeEnv(t)
	ctx := context.Background()
	e.fake.SetAWGCascadeModes(true)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}

	rec := e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade", "cascade_mode": "full"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("create full: %d %s", rec.Code, rec.Body.String())
	}
	m := decodeBody(t, rec)
	profileID := m["profile"].(map[string]any)["profile_id"].(string)
	credID := m["profile"].(map[string]any)["credential_id"].(string)
	if profileCascadeMode(t, m["profile"].(map[string]any)) != "full" {
		t.Fatalf("create response must include cascade_mode full: %+v", m["profile"])
	}
	cred, err := e.st.GetCredential(ctx, credID)
	if err != nil || storedCascadeMode(t, cred.SpecJSON) != "full" {
		t.Fatalf("spec_json not stored with full: %+v %v", cred, err)
	}
	e.processOnce()
	p := e.getProfileAs(user.Access, profileID)
	if p["status"] != "active" || profileCascadeMode(t, p) != "full" {
		t.Fatalf("full profile after apply: %+v", p)
	}
	gc, ok := e.fake.GetCredential(credID)
	if !ok || storedCascadeMode(t, string(gc.Spec)) != "full" {
		t.Fatalf("Gate create did not receive spec.cascade_mode full: %+v", gc)
	}

	// Rotate without cascade_mode preserves full.
	rev := int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("preserve rotate: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(user.Access, profileID)
	if p["status"] != "active" || profileCascadeMode(t, p) != "full" {
		t.Fatalf("rotate without mode must preserve full: %+v", p)
	}
	gc, _ = e.fake.GetCredential(credID)
	if storedCascadeMode(t, string(gc.Spec)) != "full" {
		t.Fatalf("Gate rotate without mode changed mode: %+v", gc)
	}

	// Explicit rotate cascade_mode is sent top-level and updates spec_json.
	rev = int64(p["revision"].(float64))
	key := newID()
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev, "cascade_mode": "split"}, user.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 202 {
		t.Fatalf("rotate split: %d %s", rec.Code, rec.Body.String())
	}
	rotOp := decodeBody(t, rec)["operation_id"].(string)
	// Same idempotency key/body replays same operation.
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev, "cascade_mode": "split"}, user.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 202 || decodeBody(t, rec)["operation_id"] != rotOp {
		t.Fatalf("idempotent rotate: %d %s", rec.Code, rec.Body.String())
	}
	// Same key, different cascade_mode is a conflict.
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev, "cascade_mode": "full"}, user.Access, map[string]string{"Idempotency-Key": key})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("idempotency mode conflict: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(user.Access, profileID)
	if p["status"] != "active" || profileCascadeMode(t, p) != "split" {
		t.Fatalf("rotate split not applied: %+v", p)
	}
	cred, _ = e.st.GetCredential(ctx, credID)
	if storedCascadeMode(t, cred.SpecJSON) != "split" {
		t.Fatalf("spec_json not updated to split: %+v", cred)
	}
	gc, _ = e.fake.GetCredential(credID)
	if storedCascadeMode(t, string(gc.Spec)) != "split" {
		t.Fatalf("Gate rotate top-level cascade_mode split not applied: %+v", gc)
	}

	// Full rotate requires capability.
	e.fake.SetAWGCascadeModes(false)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	rev = int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev, "cascade_mode": "full"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 409 || errCode(decodeBody(t, rec)) != "CASCADE_UNAVAILABLE" {
		t.Fatalf("full rotate without capability: %d %s", rec.Code, rec.Body.String())
	}

	// Direct profile rejects cascade_mode on rotate/revoke.
	rec = e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "direct"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("create direct: %d %s", rec.Code, rec.Body.String())
	}
	dp := decodeBody(t, rec)["profile"].(map[string]any)
	directID := dp["profile_id"].(string)
	if _, has := dp["cascade_mode"]; has {
		t.Fatalf("direct profile must not include cascade_mode: %+v", dp)
	}
	e.processOnce()
	d := e.getProfileAs(user.Access, directID)
	drev := int64(d["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+directID+"/rotate", map[string]any{"expected_revision": drev, "cascade_mode": "split"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 || errCode(decodeBody(t, rec)) != "VALIDATION_ERROR" {
		t.Fatalf("direct rotate with mode: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.request("POST", "/v1/profiles/"+directID+"/revoke", map[string]any{"expected_revision": drev, "cascade_mode": "split"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 400 || errCode(decodeBody(t, rec)) != "VALIDATION_ERROR" {
		t.Fatalf("revoke with mode: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAWGCascadeModeLostReplyLegacyAndReconcile(t *testing.T) {
	e, user, _ := setupCascadeModeEnv(t)
	ctx := context.Background()
	e.fake.SetAWGCascadeModes(true)
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Lost reply on create full still recovers mode/spec.
	e.fake.SetDropReplyNext(true)
	rec := e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade", "cascade_mode": "full"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("create lost reply: %d %s", rec.Code, rec.Body.String())
	}
	pm := decodeBody(t, rec)["profile"].(map[string]any)
	profileID := pm["profile_id"].(string)
	credID := pm["credential_id"].(string)
	e.processOnce()
	p := e.getProfileAs(user.Access, profileID)
	if p["status"] != "active" || profileCascadeMode(t, p) != "full" {
		t.Fatalf("lost reply create not active full: %+v", p)
	}
	if len(e.fake.Credentials) != 1 {
		t.Fatalf("duplicate credentials on gate after lost reply: %d", len(e.fake.Credentials))
	}
	gc, _ := e.fake.GetCredential(credID)
	if storedCascadeMode(t, string(gc.Spec)) != "full" {
		t.Fatalf("lost reply create Gate spec mode: %+v", gc)
	}

	// Normal rotate to split, then lost reply rotate to full keeps mode/spec.
	rev := int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev, "cascade_mode": "split"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("rotate split: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(user.Access, profileID)
	if profileCascadeMode(t, p) != "split" {
		t.Fatalf("expected split after rotate: %+v", p)
	}
	e.fake.SetDropNext("rotate")
	rev = int64(p["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+profileID+"/rotate", map[string]any{"expected_revision": rev, "cascade_mode": "full"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("lost reply rotate: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	p = e.getProfileAs(user.Access, profileID)
	if p["status"] != "active" || profileCascadeMode(t, p) != "full" {
		t.Fatalf("lost reply rotate not full: %+v", p)
	}
	cred, _ := e.st.GetCredential(ctx, credID)
	if storedCascadeMode(t, cred.SpecJSON) != "full" {
		t.Fatalf("lost reply rotate CP spec_json: %+v", cred)
	}
	gcBefore, _ := e.fake.GetCredential(credID)
	if storedCascadeMode(t, string(gcBefore.Spec)) != "full" || gcBefore.SecretVersion != 3 {
		t.Fatalf("lost reply rotate double-applied or wrong spec: %+v", gcBefore)
	}

	// Reconcile mirrors cascade_mode from Gate spec without recreating anything.
	fc := *gcBefore
	fc.Revision++
	fc.Spec = json.RawMessage(`{"cascade_mode":"split","listener":"keep-me"}`)
	e.fake.SeedCredential(fc)
	if _, err := e.app.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	cred, _ = e.st.GetCredential(ctx, credID)
	if storedCascadeMode(t, cred.SpecJSON) != "split" {
		t.Fatalf("reconcile did not sync Gate cascade_mode: %+v", cred)
	}
	p = e.getProfileAs(user.Access, profileID)
	if profileCascadeMode(t, p) != "split" {
		t.Fatalf("profile after reconcile sync: %+v", p)
	}

	// A dropped reply marks the entry unhealthy until the next successful poll.
	if _, err := e.app.HealthCheckOnce(ctx); err != nil {
		t.Fatal(err)
	}
	// Legacy AWG cascade credential without spec mode defaults to split and
	// normalizes to split on reconcile; omitted rotate mode preserves it.
	rec = e.request("POST", "/v1/profiles", map[string]any{"protocol": "awg", "route": "cascade"}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("legacy default create: %d %s", rec.Code, rec.Body.String())
	}
	lp := decodeBody(t, rec)["profile"].(map[string]any)
	legacyID := lp["profile_id"].(string)
	legacyCredID := lp["credential_id"].(string)
	if profileCascadeMode(t, lp) != "split" {
		t.Fatalf("missing create mode must default split: %+v", lp)
	}
	e.processOnce()
	lcred, _ := e.st.GetCredential(ctx, legacyCredID)
	lcred.SpecJSON = "{}"
	lcred.UpdatedAt = e.now
	if err := e.st.UpdateCredential(ctx, lcred); err != nil {
		t.Fatal(err)
	}
	lgc, _ := e.fake.GetCredential(legacyCredID)
	lgc.Spec = json.RawMessage(`{}`)
	e.fake.SeedCredential(*lgc)
	if _, err := e.app.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	lcred, _ = e.st.GetCredential(ctx, legacyCredID)
	if storedCascadeMode(t, lcred.SpecJSON) != "split" {
		t.Fatalf("legacy spec not normalized to split: %+v", lcred)
	}
	lp = e.getProfileAs(user.Access, legacyID)
	rev = int64(lp["revision"].(float64))
	rec = e.request("POST", "/v1/profiles/"+legacyID+"/rotate", map[string]any{"expected_revision": rev}, user.Access, map[string]string{"Idempotency-Key": newID()})
	if rec.Code != 202 {
		t.Fatalf("legacy preserve rotate: %d %s", rec.Code, rec.Body.String())
	}
	e.processOnce()
	lp = e.getProfileAs(user.Access, legacyID)
	if lp["status"] != "active" || profileCascadeMode(t, lp) != "split" {
		t.Fatalf("legacy rotate lost split: %+v", lp)
	}
}
