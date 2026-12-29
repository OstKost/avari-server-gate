package telegrambot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type cpTestRequest struct {
	Method         string
	Path           string
	TelegramUserID string
	Body           map[string]any
}

type fakeControlPlane struct {
	t              *testing.T
	mu             sync.Mutex
	expectedKey    string
	allowed        map[int64]bool
	pending        []cpRegistration
	requests       []cpTestRequest
	forceForbidden bool
	server         *httptest.Server
}

func startFakeControlPlane(t *testing.T, key string, allowed ...int64) *fakeControlPlane {
	t.Helper()
	f := &fakeControlPlane{t: t, expectedKey: key, allowed: map[int64]bool{}}
	for _, id := range allowed {
		f.allowed[id] = true
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeControlPlane) handler(w http.ResponseWriter, r *http.Request) {
	writeJSON := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	writeErr := func(status int, code string) {
		writeJSON(status, map[string]any{"error": map[string]any{"code": code, "message": code, "request_id": "req-test"}})
	}
	if r.Header.Get(botAPIKeyHeader) != f.expectedKey {
		f.t.Errorf("unexpected bot key header")
		writeErr(http.StatusUnauthorized, "UNAUTHENTICATED")
		return
	}
	rawTG := r.Header.Get(telegramUserIDHeader)
	tgID, err := strconv.ParseInt(rawTG, 10, 64)
	if err != nil || tgID <= 0 {
		writeErr(http.StatusBadRequest, "VALIDATION_ERROR")
		return
	}
	f.mu.Lock()
	allowed := f.allowed[tgID] && !f.forceForbidden
	f.mu.Unlock()
	if !allowed {
		writeErr(http.StatusForbidden, "BOT_ADMIN_FORBIDDEN")
		return
	}
	record := cpTestRequest{Method: r.Method, Path: r.URL.Path, TelegramUserID: rawTG}
	if r.Body != nil && r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&record.Body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, record)
	f.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/bot/admin/status":
		f.mu.Lock()
		pending := len(f.pending)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{
			"status":                "ok",
			"checked_at":            "2026-12-24T19:00:00Z",
			"pending_registrations": pending,
			"nodes":                 map[string]any{"healthy": 3, "unhealthy": 1, "unknown": 0, "total": 4},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/bot/admin/groups":
		writeJSON(http.StatusOK, map[string]any{"items": []map[string]any{
			{"group_id": "grp-test-1", "name": "Базовый доступ", "node_count": 2, "member_count": 0},
		}})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/bot/admin/registrations":
		f.mu.Lock()
		items := append([]cpRegistration(nil), f.pending...)
		f.mu.Unlock()
		writeJSON(http.StatusOK, map[string]any{"items": items, "pending_total": len(items)})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/approve"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/bot/admin/registrations/"), "/approve")
		note, _ := record.Body["note"].(string)
		reg, ok := f.removePending(id, "approved", note, tgID)
		if !ok {
			writeErr(http.StatusNotFound, "REGISTRATION_NOT_FOUND")
			return
		}
		writeJSON(http.StatusAccepted, map[string]any{
			"registration": reg,
			"bootstrap":    map[string]any{"status": "provisioning", "reason": nil},
			"operation_id": "op-test-1",
		})
	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reject"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/bot/admin/registrations/"), "/reject")
		reason, _ := record.Body["reason"].(string)
		reg, ok := f.removePending(id, "rejected", reason, tgID)
		if !ok {
			writeErr(http.StatusNotFound, "REGISTRATION_NOT_FOUND")
			return
		}
		writeJSON(http.StatusOK, map[string]any{"registration": reg})
	default:
		writeErr(http.StatusNotFound, "NOT_FOUND")
	}
}

func (f *fakeControlPlane) removePending(id, status, reason string, tgID int64) (cpRegistration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, reg := range f.pending {
		if reg.RegistrationID != id {
			continue
		}
		reg.Status = status
		if reason != "" {
			r := reason
			reg.Reason = &r
		}
		decidedBy := "telegram:" + strconv.FormatInt(tgID, 10)
		reg.DecidedBy = &decidedBy
		f.pending = append(f.pending[:i], f.pending[i+1:]...)
		return reg, true
	}
	return cpRegistration{}, false
}

func (f *fakeControlPlane) snapshot() []cpTestRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]cpTestRequest(nil), f.requests...)
}

func adminTestConfig(t *testing.T) (Config, *fakeTelegram, *fakeControlPlane) {
	t.Helper()
	fakeTG, apiBase := startFakeTelegram(t)
	key := deriveBotAPIKey(testToken)
	fakeCP := startFakeControlPlane(t, key, 132058094)
	note1 := "ноутбук"
	note2 := "телефон"
	fakeCP.pending = []cpRegistration{
		{RegistrationID: "abcd1111-0000-7000-8000-000000000001", UserID: "u1", Login: "alice", Status: "pending", Note: &note1, SubmittedAt: "2026-12-24T18:00:00Z"},
		{RegistrationID: "abcd2222-0000-7000-8000-000000000002", UserID: "u2", Login: "bob", Status: "pending", Note: &note2, SubmittedAt: "2026-12-24T18:05:00Z"},
	}
	cfg := testConfig(apiBase)
	cfg.ControlPlaneURL = fakeCP.server.URL
	cfg.Admin = &AdminConfig{AllowedUserIDs: []int64{132058094}}
	return cfg, fakeTG, fakeCP
}

func lastSentText(t *testing.T, fake *fakeTelegram) string {
	t.Helper()
	sent := callsByMethod(fake.snapshot(), "sendMessage")
	if len(sent) == 0 {
		t.Fatal("no sendMessage calls")
	}
	text, _ := sent[len(sent)-1].Fields["text"].(string)
	return text
}

func lastCallbackData(t *testing.T, fake *fakeTelegram) string {
	t.Helper()
	sent := callsByMethod(fake.snapshot(), "sendMessage")
	if len(sent) == 0 {
		t.Fatal("no sendMessage calls")
	}
	markup, ok := sent[len(sent)-1].Fields["reply_markup"].(map[string]any)
	if !ok {
		t.Fatalf("no reply_markup in last message: %#v", sent[len(sent)-1].Fields)
	}
	rows, ok := markup["inline_keyboard"].([]any)
	if !ok || len(rows) == 0 {
		t.Fatalf("no inline keyboard: %#v", markup)
	}
	first := ""
	for _, rawRow := range rows {
		for _, rawBtn := range rawRow.([]any) {
			data, _ := rawBtn.(map[string]any)["callback_data"].(string)
			if data == "" {
				continue
			}
			if strings.HasPrefix(data, "reg:go:") {
				return data
			}
			if first == "" {
				first = data
			}
		}
	}
	if first == "" {
		t.Fatal("no callback_data button")
	}
	return first
}

func sendAdminCallback(bot *Bot, adminID int64, data string) {
	msg := &message{MessageID: 900}
	msg.Chat.ID = adminID
	msg.Chat.Type = "private"
	bot.handleCallbackQuery(context.Background(), &callbackQuery{ID: "cb-test", From: &telegramUser{ID: adminID}, Message: msg, Data: data})
}

func TestAdminCommandsEndToEndWithFakeControlPlane(t *testing.T) {
	cfg, fakeTG, fakeCP := adminTestConfig(t)
	bot := newTestBot(t, cfg, nil)
	now := bot.now().Unix()
	const adminID = int64(132058094)

	if err := bot.applyRuntimeConfig(context.Background()); err != nil {
		t.Fatal(err)
	}
	commandsCalls := callsByMethod(fakeTG.snapshot(), "setMyCommands")
	if len(commandsCalls) != 2 {
		t.Fatalf("setMyCommands calls = %d: %#v", len(commandsCalls), commandsCalls)
	}
	scoped := commandsCalls[1].Fields
	scope := scoped["scope"].(map[string]any)
	if scope["type"] != "chat" || scope["chat_id"].(float64) != float64(adminID) {
		t.Fatalf("admin scope = %#v", scope)
	}
	rawAdminCommands := scoped["commands"].([]any)
	gotCommands := map[string]bool{}
	for _, raw := range rawAdminCommands {
		gotCommands[raw.(map[string]any)["command"].(string)] = true
	}
	for _, want := range []string{"start", "help", "url", "status", "requests", "approve", "reject"} {
		if !gotCommands[want] {
			t.Fatalf("admin commands missing %s: %#v", want, gotCommands)
		}
	}

	// Admin /help includes the admin section; a regular user does not see it.
	bot.handleUpdate(context.Background(), messageUpdate(1, adminID, "private", "/help", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "Администрирование:") || !strings.Contains(text, "/approve") {
		t.Fatalf("admin help = %q", text)
	}
	bot.handleUpdate(context.Background(), messageUpdate(2, 4242, "private", "/help", now))
	if text := lastSentText(t, fakeTG); strings.Contains(text, "Администрирование:") {
		t.Fatalf("non-admin help includes admin section: %q", text)
	}

	// /status.
	bot.handleUpdate(context.Background(), messageUpdate(3, adminID, "private", "/status", now))
	text := lastSentText(t, fakeTG)
	for _, want := range []string{"Control Plane: доступен", "Ожидают одобрения: 2", "healthy 3", "unhealthy 1", "всего 4"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status reply missing %q: %q", want, text)
		}
	}

	// /requests lists both pending requests with full IDs.
	bot.handleUpdate(context.Background(), messageUpdate(4, adminID, "private", "/requests", now))
	text = lastSentText(t, fakeTG)
	for _, want := range []string{"alice", "bob", "abcd1111-0000-7000-8000-000000000001", "abcd2222-0000-7000-8000-000000000002", "ноутбук"} {
		if !strings.Contains(text, want) {
			t.Fatalf("requests reply missing %q: %q", want, text)
		}
	}

	// Non-admin is denied without calling CP.
	beforeCP := len(fakeCP.snapshot())
	bot.handleUpdate(context.Background(), messageUpdate(5, 4242, "private", "/requests", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "только администратору") {
		t.Fatalf("non-admin denial = %q", text)
	}
	if len(fakeCP.snapshot()) != beforeCP {
		t.Fatal("non-admin command reached CP")
	}

	// Ambiguous prefix must not decide anything.
	bot.handleUpdate(context.Background(), messageUpdate(6, adminID, "private", "/approve abcd", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "Найдено несколько заявок") {
		t.Fatalf("ambiguous prefix reply = %q", text)
	}
	for _, req := range fakeCP.snapshot() {
		if strings.HasSuffix(req.Path, "/approve") {
			t.Fatalf("ambiguous prefix triggered approve: %#v", req)
		}
	}

	// Approve by unique prefix with a note: first a group picker, then confirm.
	bot.handleUpdate(context.Background(), messageUpdate(7, adminID, "private", "/approve abcd1111 комментарий из бота", now))
	text = lastSentText(t, fakeTG)
	if !strings.Contains(text, "Выберите одну или несколько групп") {
		t.Fatalf("approval group picker missing: %q", text)
	}
	goData := lastCallbackData(t, fakeTG)
	if !strings.HasPrefix(goData, "reg:go:") {
		t.Fatalf("unexpected approval confirm callback: %q", goData)
	}
	token := strings.TrimPrefix(goData, "reg:go:")
	sendAdminCallback(bot, adminID, "reg:opt:"+token+":0")
	sendAdminCallback(bot, adminID, goData)
	edited := callsByMethod(fakeTG.snapshot(), "editMessageText")
	if len(edited) == 0 || !strings.Contains(edited[len(edited)-1].Fields["text"].(string), "одобрена") {
		t.Fatalf("approve result edit = %#v", edited)
	}
	cpCalls := fakeCP.snapshot()
	var approveCall *cpTestRequest
	for i := range cpCalls {
		if strings.HasSuffix(cpCalls[i].Path, "/approve") {
			approveCall = &cpCalls[i]
		}
	}
	if approveCall == nil || approveCall.Path != "/v1/bot/admin/registrations/abcd1111-0000-7000-8000-000000000001/approve" ||
		approveCall.TelegramUserID != "132058094" || approveCall.Body["note"] != "комментарий из бота" {
		t.Fatalf("approve CP call = %#v", approveCall)
	}
	if ids, ok := approveCall.Body["group_ids"].([]any); !ok || len(ids) != 1 || ids[0] != "grp-test-1" {
		t.Fatalf("approve group_ids = %#v", approveCall.Body["group_ids"])
	}

	// Reject by unique prefix with a reason.
	bot.handleUpdate(context.Background(), messageUpdate(8, adminID, "private", "/reject abcd2222 нет мест", now))
	text = lastSentText(t, fakeTG)
	for _, want := range []string{"Заявка отклонена", "bob", "нет мест"} {
		if !strings.Contains(text, want) {
			t.Fatalf("reject reply missing %q: %q", want, text)
		}
	}

	// Missing arguments produce usage help, not CP calls.
	beforeCP = len(fakeCP.snapshot())
	bot.handleUpdate(context.Background(), messageUpdate(9, adminID, "private", "/approve", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, adminUsageApprove) {
		t.Fatalf("approve usage = %q", text)
	}
	bot.handleUpdate(context.Background(), messageUpdate(10, adminID, "private", "/reject abc", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, adminUsageReject) {
		t.Fatalf("reject usage = %q", text)
	}
	if len(fakeCP.snapshot()) != beforeCP {
		t.Fatal("invalid admin commands reached CP")
	}

	// Non-private admin command is ignored by handleUpdate (group filter).
	beforeSends := len(callsByMethod(fakeTG.snapshot(), "sendMessage"))
	bot.handleUpdate(context.Background(), messageUpdate(11, adminID, "group", "/status", now))
	if got := len(callsByMethod(fakeTG.snapshot(), "sendMessage")); got != beforeSends {
		t.Fatalf("group admin command sent a message: %d -> %d", beforeSends, got)
	}
}

func TestAdminCommandControlPlaneErrors(t *testing.T) {
	cfg, fakeTG, fakeCP := adminTestConfig(t)
	bot := newTestBot(t, cfg, nil)
	now := bot.now().Unix()
	const adminID = int64(132058094)

	fakeCP.mu.Lock()
	fakeCP.forceForbidden = true
	fakeCP.mu.Unlock()
	bot.handleUpdate(context.Background(), messageUpdate(1, adminID, "private", "/status", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "не разрешён") {
		t.Fatalf("forbidden CP reply = %q", text)
	}
	fakeCP.mu.Lock()
	fakeCP.forceForbidden = false
	fakeCP.mu.Unlock()

	// Unknown full UUID opens the picker; CP rejects only on confirmation.
	bot.handleUpdate(context.Background(), messageUpdate(2, adminID, "private", "/approve 00000000-0000-7000-8000-000000000000", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "Выберите одну или несколько групп") {
		t.Fatalf("not found reply = %q", text)
	}

	// Unreachable CP: close the fake server and expect a safe error.
	fakeCP.server.Close()
	bot.handleUpdate(context.Background(), messageUpdate(3, adminID, "private", "/requests", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "Не удалось получить заявки") {
		t.Fatalf("unreachable CP reply = %q", text)
	}
	if strings.Contains(lastSentText(t, fakeTG), testToken) {
		t.Fatal("token leaked in admin error")
	}
}

func TestAdminCommandsUnavailableWhenControlPlaneNotConfigured(t *testing.T) {
	cfg, fakeTG, _ := adminTestConfig(t)
	cfg.Admin = nil
	cfg.ControlPlaneURL = ""
	bot := newTestBot(t, cfg, nil)
	now := bot.now().Unix()
	bot.handleUpdate(context.Background(), messageUpdate(1, 132058094, "private", "/status", now))
	if text := lastSentText(t, fakeTG); !strings.Contains(text, "только администратору") {
		t.Fatalf("denial when admin is not configured = %q", text)
	}
}
