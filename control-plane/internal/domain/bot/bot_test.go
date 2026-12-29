package bot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"avari-control-plane/internal/cpsec"
	"avari-control-plane/internal/domain/admin"
	authdomain "avari-control-plane/internal/domain/auth"
	"avari-control-plane/internal/domain/cascade"
	"avari-control-plane/internal/domain/mcp"
	"avari-control-plane/internal/domain/profiles"
	"avari-control-plane/internal/domain/shared"
	"avari-control-plane/internal/store"
	"avari-control-plane/internal/testutil/domaintest"
)

type botTestEnv struct {
	t        *testing.T
	env      *domaintest.Env
	guard    *domaintest.FakeGuard
	auth     *authdomain.Service
	admin    *admin.Service
	mcp      *mcp.Service
	cascade  *cascade.Service
	profiles *profiles.Service
	bot      *Service
	http     http.Handler
	user     *store.User
	adminU   *store.User
	headers  map[string]string
	adminH   map[string]string
	userH    map[string]string
}

func newBotTestEnv(t *testing.T) *botTestEnv {
	t.Helper()
	env := domaintest.NewEnv(t)
	env.Cfg.TelegramBotToken = "EXAMPLE_BOT_TOKEN"
	env.Cfg.TelegramBot.Username = "@avari_test_bot"
	env.Cfg.TelegramBot.AllowedUserIDs = []int64{1001}
	env.Cfg.TelegramBot.Delivery = "poll"
	env.Cfg.MCP.Enabled = true
	env.Cfg.MCP.TokenTTLDays = 30
	env.Cfg.MCP.ActionTTLMinutes = 10
	env.Cfg.MCP.MaxPending = 10
	env.Cfg.MCP.RatePerMinute = 1000
	user := env.SeedUser(t, "bot_user", "Password1", "user", "active", "2002")
	adminU := env.SeedUser(t, "bot_admin", "Password1", "admin", "active", "1001")
	guard := &domaintest.FakeGuard{Auth: &shared.AuthContext{User: adminU}}
	env.Runtime.Serializer.EffectiveCascadeMode = cascade.EffectiveCascadeMode
	env.Runtime.Serializer.DiagnosticsSummary = func(context.Context, store.Node) any { return map[string]any{"verdict": "unknown"} }
	authSvc := authdomain.New(env.Runtime)
	cascadeSvc := cascade.New(env.Runtime, guard)
	profilesSvc := profiles.New(env.Runtime, guard, cascadeSvc)
	adminSvc := admin.New(env.Runtime, guard, profilesSvc)
	mcpSvc := mcp.New(env.Runtime, guard, profilesSvc, cascadeSvc, mcp.NewDefaultMCPExportStore())
	botSvc := New(env.Runtime, authSvc, adminSvc, mcpSvc)
	authSvc.Admin = adminSvc
	authSvc.Recovery = botSvc
	router := env.NewRouter(nil)
	botSvc.Register(router)
	key := DeriveBotAPIKey(env.Cfg.TelegramBotToken)
	return &botTestEnv{
		t: t, env: env, guard: guard, auth: authSvc, admin: adminSvc, mcp: mcpSvc, cascade: cascadeSvc,
		profiles: profilesSvc, bot: botSvc, http: router.Handler(), user: user, adminU: adminU,
		headers: map[string]string{BotAPIKeyHeader: key, TelegramUserIDHeader: "2002"},
		adminH:  map[string]string{BotAPIKeyHeader: key, TelegramUserIDHeader: "1001"},
		userH:   map[string]string{BotAPIKeyHeader: key, TelegramUserIDHeader: "2002"},
	}
}

func TestBotAPIKeyAndAdminRoutes(t *testing.T) {
	e := newBotTestEnv(t)
	// Missing/invalid key and disabled bot API.
	rec := domaintest.Request(e.http, "GET", "/v1/bot/admin/status", nil, nil)
	if rec.Code != 401 {
		t.Fatalf("missing bot key status = %d", rec.Code)
	}
	bad := map[string]string{BotAPIKeyHeader: "bad", TelegramUserIDHeader: "1001"}
	rec = domaintest.Request(e.http, "GET", "/v1/bot/admin/status", nil, bad)
	if rec.Code != 401 {
		t.Fatalf("bad bot key status = %d", rec.Code)
	}
	// Numeric telegram ID validation.
	rec = domaintest.Request(e.http, "GET", "/v1/bot/admin/status", nil, map[string]string{BotAPIKeyHeader: e.headers[BotAPIKeyHeader], TelegramUserIDHeader: "abc"})
	if rec.Code != 400 {
		t.Fatalf("bad telegram id status = %d", rec.Code)
	}
	// Allowlist enforcement.
	rec = domaintest.Request(e.http, "GET", "/v1/bot/admin/status", nil, e.userH)
	if rec.Code != 403 {
		t.Fatalf("non-allowlisted bot admin status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "GET", "/v1/bot/admin/status", nil, e.adminH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["status"] != "ok" {
		t.Fatalf("bot admin status failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "GET", "/v1/bot/admin/registrations", nil, e.adminH)
	if rec.Code != 200 {
		t.Fatalf("bot admin registrations failed: %d %s", rec.Code, rec.Body.String())
	}
	// Approve/reject through bot delegated to admin service.
	now := e.env.Clock.Now()
	u := &store.User{ID: shared.NewID(), Login: "bot_pending", PasswordHash: "x", Role: "user", Status: "pending_approval", Revision: 1, CreatedAt: now, UpdatedAt: now}
	reg := &store.Registration{ID: shared.NewID(), UserID: u.ID, Login: u.Login, Status: "pending", SubmittedAt: now, BootstrapStatus: "not_started"}
	if err := e.env.Store.RegisterUser(context.Background(), u, reg); err != nil {
		t.Fatal(err)
	}
	botNow := e.env.Clock.Now()
	if err := e.env.Store.CreateAccessGroup(context.Background(), &store.AccessGroup{ID: "grp-bot-approve", Name: "Bot approval", Revision: 1, CreatedAt: botNow, UpdatedAt: botNow}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/registrations/"+reg.ID+"/approve", map[string]any{"note": "ok", "group_ids": []string{"grp-bot-approve"}}, e.adminH)
	if rec.Code != 202 {
		t.Fatalf("bot approve failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/registrations/missing/approve", map[string]any{}, e.adminH)
	if rec.Code != 404 {
		t.Fatalf("bot approve missing status = %d", rec.Code)
	}
	u2 := &store.User{ID: shared.NewID(), Login: "bot_reject", PasswordHash: "x", Role: "user", Status: "pending_approval", Revision: 1, CreatedAt: now, UpdatedAt: now}
	reg2 := &store.Registration{ID: shared.NewID(), UserID: u2.ID, Login: u2.Login, Status: "pending", SubmittedAt: now, BootstrapStatus: "not_started"}
	if err := e.env.Store.RegisterUser(context.Background(), u2, reg2); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/registrations/"+reg2.ID+"/reject", map[string]any{"reason": ""}, e.adminH)
	if rec.Code != 400 {
		t.Fatalf("bot reject empty reason status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/registrations/"+reg2.ID+"/reject", map[string]any{"reason": "no"}, e.adminH)
	if rec.Code != 200 || domaintest.Decode(t, rec)["registration"] == nil {
		t.Fatalf("bot reject failed: %d %s", rec.Code, rec.Body.String())
	}
	// Reset code through bot admin.
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/users/"+e.user.ID+"/reset-code", nil, e.adminH)
	if rec.Code != 201 || domaintest.Decode(t, rec)["code"] == nil {
		t.Fatalf("bot reset code failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/users/missing/reset-code", nil, e.adminH)
	if rec.Code != 404 {
		t.Fatalf("bot reset missing user status = %d", rec.Code)
	}
	// Disabled bot API.
	e.env.Cfg.TelegramBotToken = ""
	rec = domaintest.Request(e.http, "GET", "/v1/bot/admin/status", nil, e.adminH)
	if rec.Code != 503 {
		t.Fatalf("disabled bot API status = %d", rec.Code)
	}
}

func TestBotRecoveryAdminNotificationsAndAvailability(t *testing.T) {
	e := newBotTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	// Recovery enqueue and claim/ack/fail endpoints.
	if !e.bot.EnqueueTelegramRecovery(ctx, e.user, 2002, now) {
		t.Fatal("enqueue recovery failed")
	}
	rec := domaintest.Request(e.http, "POST", "/v1/bot/recovery/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("recovery claim failed: %d %s", rec.Code, rec.Body.String())
	}
	item := domaintest.Decode(t, rec)["item"].(map[string]any)
	if item["code"] == nil || item["telegram_user_id"] != "2002" {
		t.Fatalf("recovery item = %v", item)
	}
	id := item["id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/"+id+"/sent", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("recovery sent failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/missing/sent", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("recovery missing sent status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/claim", nil, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["item"] != nil {
		t.Fatalf("empty recovery claim = %s", rec.Body.String())
	}
	// Failed path with a new outbox item.
	if !e.bot.EnqueueTelegramRecovery(ctx, e.user, 2002, now) {
		t.Fatal("second enqueue failed")
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/claim", nil, e.headers)
	id = domaintest.Decode(t, rec)["item"].(map[string]any)["id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/"+id+"/failed", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("recovery failed status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/missing/failed", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("recovery missing failed status = %d", rec.Code)
	}
	// Missing cipher branch.
	cipher := e.env.Runtime.Deps.Cipher
	e.env.Runtime.Deps.Cipher = nil
	rec = domaintest.Request(e.http, "POST", "/v1/bot/recovery/claim", nil, e.headers)
	if rec.Code != 503 {
		t.Fatalf("recovery no cipher status = %d", rec.Code)
	}
	e.env.Runtime.Deps.Cipher = cipher

	// Admin notifications claim including encrypted code.
	e.admin.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: shared.AdminNotifPasswordResetOTP, UserID: e.user.ID, Login: e.user.Login, Code: "1234567890"})
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("admin notification claim failed: %d %s", rec.Code, rec.Body.String())
	}
	notif := domaintest.Decode(t, rec)["item"].(map[string]any)
	if notif["code"] != "1234567890" {
		t.Fatalf("admin notification code = %v", notif)
	}
	nid := notif["id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/"+nid+"/sent", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("admin notification sent status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/missing/sent", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("admin notification missing sent status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/claim", nil, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["item"] != nil {
		t.Fatalf("empty admin notification claim = %s", rec.Body.String())
	}
	e.admin.EnqueueAdminNotification(ctx, shared.AdminNotificationInput{Kind: shared.AdminNotifRegistrationNew, Login: "x"})
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/claim", nil, e.headers)
	nid = domaintest.Decode(t, rec)["item"].(map[string]any)["id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/"+nid+"/failed", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("admin notification failed status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/admin/notifications/missing/failed", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("admin notification missing failed status = %d", rec.Code)
	}

	// Availability outage notification queue + bot claim/feedback.
	if err := e.env.Store.SetAvailabilityNotificationsEnabled(ctx, e.user.ID, true, now); err != nil {
		t.Fatal(err)
	}
	node := &store.Node{ID: shared.NewID(), Slug: "avail-node", DisplayName: "Avail", Country: "NL", Enabled: true, Health: "healthy", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.InsertNode(ctx, node, nil); err != nil {
		t.Fatal(err)
	}
	domaintest.GrantAllNodes(t, e.env.Store, e.user.ID)
	// Feedback validation and success: notification must have affected_profiles >0. Create one.
	profile := &store.Profile{ID: shared.NewID(), UserID: e.user.ID, Protocol: "awg", Route: "direct", NodeID: node.ID, CredentialID: "c-av", Status: "active", Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.CreateProfileBundle(ctx, profile, &store.Credential{CredentialID: "c-av", NodeID: node.ID, ProfileID: &profile.ID, Protocol: "awg", Route: "direct", SpecJSON: "{}", State: "active", CreatedAt: now, UpdatedAt: now}, &store.Operation{ID: "op-av", Type: "create_profile", State: "applied", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	event, enq := e.cascade.EnqueueUserAvailabilityOutage(ctx, *node, &store.NodeDiagnostic{NodeID: node.ID, Verdict: "blocked", BlockType: "ip"}, now)
	if event == nil || enq < 1 {
		t.Fatalf("availability outage enq=%d", enq)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/notifications/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("availability claim failed: %d %s", rec.Code, rec.Body.String())
	}
	avItem := domaintest.Decode(t, rec)["item"].(map[string]any)
	avID := avItem["id"].(string)
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/notifications/"+avID+"/sent", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("availability sent status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/notifications/missing/sent", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("availability missing sent status = %d", rec.Code)
	}
	// Create second notification for failed path.
	event2, _ := e.cascade.EnqueueUserAvailabilityOutage(ctx, *node, &store.NodeDiagnostic{NodeID: node.ID, Verdict: "blocked", BlockType: "ip"}, now.Add(time.Minute))
	if event2 == nil {
		t.Fatal("second availability event failed")
	}
	// recover open event then outage again to get notification maybe existing open; just claim none/failed manually.
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/notifications/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("second availability claim failed: %d", rec.Code)
	}
	if item := domaintest.Decode(t, rec)["item"]; item != nil {
		avID = item.(map[string]any)["id"].(string)
		rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/notifications/"+avID+"/failed", nil, e.headers)
		if rec.Code != 204 {
			t.Fatalf("availability failed status = %d", rec.Code)
		}
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/notifications/missing/failed", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("availability missing failed status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/feedback", map[string]any{"event_id": "bad", "kind": "node_unavailable", "vote": "works"}, e.headers)
	if rec.Code != 400 {
		t.Fatalf("bad feedback status = %d", rec.Code)
	}
	// Feedback with unknown user/notification fails 403.
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/feedback", map[string]any{"event_id": "ev-missing", "kind": "node_unavailable", "vote": "works"}, e.headers)
	if rec.Code != 403 {
		t.Fatalf("unknown feedback status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/availability/feedback", map[string]any{"event_id": event.ID, "kind": "node_unavailable", "vote": "works"}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["recorded"] != true {
		t.Fatalf("feedback failed: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBotTelegramLinkLoginAndStepUp(t *testing.T) {
	e := newBotTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	// Deep link token claim.
	token := "link-token-12345678901234567890"
	oc := &store.OneTimeCode{ID: shared.NewID(), UserID: e.user.ID, Purpose: "telegram_link_deeplink", CodeHash: cpsec.HashToken("telegram_link_deeplink", token), ExpiresAt: now.Add(time.Hour), CreatedAt: now}
	if err := e.env.Store.CreateOneTimeCode(ctx, oc); err != nil {
		t.Fatal(err)
	}
	e.user.TelegramUserID = nil
	if err := e.env.Store.UpdateUser(ctx, e.user, e.user.Revision); err != nil {
		t.Fatal(err)
	}
	rec := domaintest.Request(e.http, "POST", "/v1/bot/telegram/link/claim", map[string]any{"token": token}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["linked"] != true {
		t.Fatalf("bot link claim failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/link/claim", map[string]any{"token": "bad"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("bad link token status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/link/claim", map[string]any{"token": "missing-token-12345678901234567890"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("missing link token status = %d", rec.Code)
	}

	// Telegram bot login claim/cancel.
	loginToken := "login-token-12345678901234567890"
	pollToken := "poll-token-12345678901234567890"
	login := &store.TelegramBotLogin{ID: shared.NewID(), TokenHash: cpsec.HashToken("telegram_bot_login_token", loginToken), PollTokenHash: cpsec.HashToken("telegram_bot_login_poll", pollToken), Status: "pending", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := e.env.Store.CreateTelegramBotLogin(ctx, login); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/claim", map[string]any{"token": loginToken}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["approved"] != true {
		t.Fatalf("bot login claim failed: %d %s", rec.Code, rec.Body.String())
	}
	// Second claim with same approved state by same user returns approved.
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/claim", map[string]any{"token": loginToken}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["approved"] != true {
		t.Fatalf("bot login already approved failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/claim", map[string]any{"token": "bad"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("bad login token status = %d", rec.Code)
	}
	login2 := &store.TelegramBotLogin{ID: shared.NewID(), TokenHash: cpsec.HashToken("telegram_bot_login_token", "login-cancel-12345678901234567890"), PollTokenHash: cpsec.HashToken("telegram_bot_login_poll", "poll2"), Status: "pending", CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := e.env.Store.CreateTelegramBotLogin(ctx, login2); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/cancel", map[string]any{"token": "login-cancel-12345678901234567890"}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["cancelled"] != true {
		t.Fatalf("bot login cancel failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/cancel", map[string]any{"token": "login-cancel-12345678901234567890"}, e.headers)
	if rec.Code != 200 {
		t.Fatalf("bot login cancel idempotent failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/cancel", map[string]any{"token": loginToken}, e.headers)
	if rec.Code != 409 {
		t.Fatalf("cancel approved login status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/telegram/login/cancel", map[string]any{"token": "bad"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("cancel bad login status = %d", rec.Code)
	}

	// Step-up outbox via direct rows.
	_, _, _, sid := e.env.ActiveSession(t, e.user)
	challengeID := "stepup-challenge-1234567890"
	code := "123456"
	ct, err := e.env.Cipher.EncryptData(authdomain.TelegramStepUpAADPrefix+challengeID, []byte(code))
	if err != nil {
		t.Fatal(err)
	}
	ch := &store.StepUpChallenge{ID: challengeID, UserID: e.user.ID, SessionID: sid, TelegramUserID: "2002", Summary: "do it", CodeHash: e.auth.StepUpCodeHash(challengeID, code), Status: "pending", CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if err := e.env.Store.CreateStepUpChallenge(ctx, ch); err != nil {
		t.Fatal(err)
	}
	outbox := &store.StepUpOutbox{ID: challengeID, ChallengeID: challengeID, UserID: e.user.ID, TelegramUserID: "2002", Summary: "do it", CodeCiphertext: ct, Status: "pending", CreatedAt: now, ExpiresAt: ch.ExpiresAt}
	if err := e.env.Store.CreateStepUpOutbox(ctx, outbox); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("step-up claim failed: %d %s", rec.Code, rec.Body.String())
	}
	stepItem := domaintest.Decode(t, rec)["item"].(map[string]any)
	if stepItem["code"] != code || stepItem["id"] != challengeID {
		t.Fatalf("step-up item = %v", stepItem)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/"+challengeID+"/sent", map[string]any{"message_id": 77}, e.headers)
	if rec.Code != 204 {
		t.Fatalf("step-up sent failed: %d %s", rec.Code, rec.Body.String())
	}
	// Confirm by matching user.
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/confirm", map[string]any{"challenge_id": challengeID}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["confirmed"] != true {
		t.Fatalf("step-up confirm failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/confirm", map[string]any{"challenge_id": challengeID}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["already"] != false {
		// confirmed status returns already false; consumed would true
		t.Fatalf("step-up second confirm = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/confirm", map[string]any{"challenge_id": "bad"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("step-up invalid id status = %d", rec.Code)
	}
	// Failed outbox path.
	ch2ID := "stepup-challenge-abcdefghij"
	ch2 := &store.StepUpChallenge{ID: ch2ID, UserID: e.user.ID, SessionID: sid, TelegramUserID: "2002", Summary: "x", CodeHash: "hash", Status: "pending", CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	if err := e.env.Store.CreateStepUpChallenge(ctx, ch2); err != nil {
		t.Fatal(err)
	}
	ct2, _ := e.env.Cipher.EncryptData(authdomain.TelegramStepUpAADPrefix+ch2ID, []byte(code))
	if err := e.env.Store.CreateStepUpOutbox(ctx, &store.StepUpOutbox{ID: ch2ID, ChallengeID: ch2ID, UserID: e.user.ID, TelegramUserID: "2002", Summary: "x", CodeCiphertext: ct2, Status: "pending", CreatedAt: now, ExpiresAt: ch2.ExpiresAt}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("step-up second claim failed: %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/"+ch2ID+"/failed", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("step-up failed status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/missing/failed", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("step-up missing failed status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/step-up/missing/sent", map[string]any{"message_id": 1}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("step-up missing sent status = %d", rec.Code)
	}
	// Message actions claim/done/failed.
	now = e.env.Clock.Now()
	if err := e.env.Store.CreateTelegramMessageAction(ctx, &store.TelegramMessageAction{ID: "act1", ChatID: "2002", MessageID: "77", Action: "delete", Status: "pending", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/claim", nil, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["item"] == nil {
		t.Fatalf("message action claim failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/act1/done", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("message action done failed: %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/missing/done", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("message action missing done status = %d", rec.Code)
	}
	if err := e.env.Store.CreateTelegramMessageAction(ctx, &store.TelegramMessageAction{ID: "act2", ChatID: "2002", MessageID: "77", Action: "fail", Status: "pending", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/claim", nil, e.headers)
	if rec.Code != 200 {
		t.Fatalf("message action second claim failed: %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/act2/failed", nil, e.headers)
	if rec.Code != 204 {
		t.Fatalf("message action failed failed: %d", rec.Code)
	}
	// Exhaust retry attempts (max 5) so the action becomes terminal failed.
	for i := 0; i < 4; i++ {
		rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/claim", nil, e.headers)
		if rec.Code != 200 {
			t.Fatalf("message action retry claim %d failed: %d", i, rec.Code)
		}
		rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/act2/failed", nil, e.headers)
		if rec.Code != 204 {
			t.Fatalf("message action retry failed %d status = %d", i, rec.Code)
		}
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/missing/failed", nil, e.headers)
	if rec.Code != 404 {
		t.Fatalf("message action missing failed status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/message-actions/claim", nil, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["item"] != nil {
		t.Fatalf("empty message action claim = %s", rec.Body.String())
	}
}

func TestBotMCPConfirmations(t *testing.T) {
	e := newBotTestEnv(t)
	ctx := context.Background()
	now := e.env.Clock.Now()
	// Create a profile for an export action approval flow.
	node := &store.Node{ID: shared.NewID(), Slug: "mcp-bot-node", DisplayName: "Node", Country: "NL", Enabled: true, Health: "healthy", Revision: 1, TokenVersion: 1, CreatedAt: now, UpdatedAt: now}
	if err := e.env.Store.InsertNode(ctx, node, []store.NodeCapability{{NodeID: node.ID, Protocol: "awg", Direct: true, MaxCredentials: 10}}); err != nil {
		t.Fatal(err)
	}
	// Create a pending MCP action via store for user with linked Telegram.
	tok := &store.MCPToken{ID: shared.NewID(), UserID: e.user.ID, Name: "bot", TokenHash: cpsec.HashToken("mcp_token", "avm_token_bot_1234567890"), ExpiresAt: now.Add(time.Hour), CreatedAt: now}
	if err := e.env.Store.CreateMCPToken(ctx, tok); err != nil {
		t.Fatal(err)
	}
	action := &store.MCPAction{ID: shared.NewID(), UserID: e.user.ID, TokenID: tok.ID, Tool: "prepare_create_profile", ParamsJSON: `{"protocol":"awg","route":"direct"}`, ParamsDigest: "d", Summary: "create", Status: "pending", CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if err := e.env.Store.CreateMCPAction(ctx, action); err != nil {
		t.Fatal(err)
	}
	// Claim confirmation for Telegram user 2002.
	rec := domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/claim", nil, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["item"] == nil {
		t.Fatalf("mcp confirm claim failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": action.ID, "decision": "bad"}, e.headers)
	if rec.Code != 400 {
		t.Fatalf("bad mcp decision status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": "bad id!", "decision": "approve"}, e.headers)
	if rec.Code != 400 {
		t.Fatalf("bad action id status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": "missing", "decision": "approve"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("missing mcp action status = %d", rec.Code)
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": action.ID, "decision": "reject"}, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["action"].(map[string]any)["status"] != "rejected" {
		t.Fatalf("mcp reject failed: %d %s", rec.Code, rec.Body.String())
	}
	// Wrong Telegram account forbidden.
	action2 := &store.MCPAction{ID: shared.NewID(), UserID: e.user.ID, TokenID: tok.ID, Tool: "prepare_create_profile", ParamsJSON: `{"protocol":"awg","route":"direct"}`, ParamsDigest: "d2", Summary: "create2", Status: "pending", CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute)}
	if err := e.env.Store.CreateMCPAction(ctx, action2); err != nil {
		t.Fatal(err)
	}
	wrong := map[string]string{BotAPIKeyHeader: e.headers[BotAPIKeyHeader], TelegramUserIDHeader: "9999"}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": action2.ID, "decision": "approve"}, wrong)
	if rec.Code != 403 {
		t.Fatalf("wrong user mcp decision status = %d %s", rec.Code, rec.Body.String())
	}
	// Disabled MCP claim returns nil item.
	e.env.Cfg.MCP.Enabled = false
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/claim", nil, e.headers)
	if rec.Code != 200 || domaintest.Decode(t, rec)["item"] != nil {
		t.Fatalf("disabled mcp claim = %d %s", rec.Code, rec.Body.String())
	}
	rec = domaintest.Request(e.http, "POST", "/v1/bot/mcp/confirmations/decision", map[string]any{"action_id": action2.ID, "decision": "approve"}, e.headers)
	if rec.Code != 404 {
		t.Fatalf("disabled mcp decision status = %d", rec.Code)
	}
}

func TestTelegramBotNotifierHTTP(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.URL.Path)
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if strings.Contains(r.URL.Path, "bad") {
			http.Error(w, "bad", 500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"message_id": 42}})
	}))
	defer srv.Close()
	n := NewTelegramBotNotifier("TOKEN")
	n.APIBase = srv.URL
	n.Client = srv.Client()
	ctx := context.Background()
	if err := n.SendRecoveryCode(ctx, 1, "123", time.Minute); err != nil {
		t.Fatal(err)
	}
	if id, err := n.SendStepUpCode(ctx, 1, "654321", time.Minute, " summary\twith\nspace ", "ch"); err != nil || id != 42 {
		t.Fatalf("SendStepUpCode = %d %v", id, err)
	}
	if err := n.DeleteMessage(ctx, 1, 42); err != nil {
		t.Fatal(err)
	}
	if err := n.EditMessageFailure(ctx, 1, 42); err != nil {
		t.Fatal(err)
	}
	if err := n.EditMessageConfirmed(ctx, 1, 42); err != nil {
		t.Fatal(err)
	}
	if err := n.SendBillingMessage(ctx, 1, "balance\nlow"); err != nil {
		t.Fatal(err)
	}
	if len(methods) != 6 {
		t.Fatalf("telegram methods = %v", methods)
	}
	if n2 := NewTelegramBotNotifier(""); n2.SendRecoveryCode(ctx, 1, "x", 0) == nil {
		t.Fatal("empty token should fail")
	}
	bad := &TelegramBotNotifier{Token: "TOKEN", APIBase: srv.URL + "/bad", Client: srv.Client()}
	if bad.SendRecoveryCode(ctx, 1, "x", 0) == nil {
		t.Fatal("HTTP error should fail")
	}
	if _, err := bad.SendStepUpCode(ctx, 1, "x", 0, "s", "c"); err == nil {
		t.Fatal("bad send stepup should fail")
	}
	if err := bad.DeleteMessage(ctx, 1, 2); err == nil {
		t.Fatal("bad delete should fail")
	}
	if err := bad.EditMessageFailure(ctx, 1, 2); err == nil {
		t.Fatal("bad edit failure should fail")
	}
	if err := bad.EditMessageConfirmed(ctx, 1, 2); err == nil {
		t.Fatal("bad edit confirmed should fail")
	}
	if err := bad.SendBillingMessage(ctx, 1, "x"); err == nil {
		t.Fatal("bad billing message should fail")
	}
	badBase := &TelegramBotNotifier{Token: "x", APIBase: "://bad", Client: srv.Client()}
	if badBase.SendRecoveryCode(ctx, 1, "x", 0) == nil {
		t.Fatal("invalid base URL should fail")
	}
	if p, err := parseTelegramID(" 123 "); err != nil || p != 123 {
		t.Fatalf("parseTelegramID = %d %v", p, err)
	}
	if _, err := parseTelegramID("bad"); err == nil {
		t.Fatal("bad telegram id should fail")
	}
	if got := sanitizeTelegramText(" a\nb\tc ", 5); got == "" || strings.ContainsAny(got, "\n\t") {
		t.Fatalf("sanitizeTelegramText = %q", got)
	}
	// Deterministic key derivation.
	mac := hmac.New(sha256.New, []byte("TOKEN"))
	mac.Write([]byte(botAPIKeyDeriveLabel))
	if DeriveBotAPIKey("TOKEN") != hex.EncodeToString(mac.Sum(nil)) {
		t.Fatal("DeriveBotAPIKey mismatch")
	}
	if _, err := strconv.Atoi("1"); err != nil {
		t.Fatal(err)
	}
}
