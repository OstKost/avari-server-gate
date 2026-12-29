package app

import (
	"context"
	"database/sql"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"avari-control-plane/internal/store"
)

type cleanupSignalStore struct {
	store.Store
	cleaned chan error
}

func (s *cleanupSignalStore) ExpireOverdueMCPActionsAll(ctx context.Context, now time.Time) error {
	err := s.Store.ExpireOverdueMCPActionsAll(ctx, now)
	select {
	case s.cleaned <- err:
	default:
	}
	return err
}

// rawDBSnapshot captures data_version and the full mcp_actions rows through an
// independent connection. data_version changes on any commit by another
// connection, so equal snapshots prove that the GET did not write to SQLite.
type rawDBSnapshot struct {
	dataVersion int64
	actions     []string
}

func openRawTestDB(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw db: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return raw
}

func takeRawSnapshot(t *testing.T, raw *sql.DB) rawDBSnapshot {
	t.Helper()
	var snap rawDBSnapshot
	if err := raw.QueryRow(`PRAGMA data_version`).Scan(&snap.dataVersion); err != nil {
		t.Fatalf("PRAGMA data_version: %v", err)
	}
	rows, err := raw.Query(`
SELECT id, user_id, token_id, tool, client_request_id, params_json, params_digest,
       summary, status, created_at, expires_at, decided_at, decided_by,
       result_profile_id, result_operation_id, error_code, error_message, notified_at
FROM mcp_actions ORDER BY id`)
	if err != nil {
		t.Fatalf("snapshot mcp_actions: %v", err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("snapshot columns: %v", err)
	}
	for rows.Next() {
		values := make([]sql.NullString, len(cols))
		pointers := make([]any, len(cols))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			t.Fatalf("scan snapshot: %v", err)
		}
		parts := make([]string, len(values))
		for i, v := range values {
			if v.Valid {
				parts[i] = v.String
			} else {
				parts[i] = "<NULL>"
			}
		}
		snap.actions = append(snap.actions, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate snapshot: %v", err)
	}
	return snap
}

func (e *testEnv) prepareCreateProfileAction(raw, label string) string {
	e.t.Helper()
	rec := e.request("POST", "/agent/v1/actions/create-profile", map[string]any{
		"protocol": "awg", "route": "direct", "label": label,
	}, raw, nil)
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("prepare %s: %d %s", label, rec.Code, rec.Body.String())
	}
	return decodeBody(e.t, rec)["action_id"].(string)
}

func requireActionIDs(t *testing.T, items []any, want ...string) {
	t.Helper()
	got := make([]string, 0, len(items))
	for _, raw := range items {
		item := raw.(map[string]any)
		got = append(got, item["action_id"].(string))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("action ids = %v, want %v", got, want)
	}
}

func TestGetMyNotificationsOverdueMCPActionReadOnly(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("notify_alice", "Password1", "user", "active", "")
	sa := env.login("notify_alice", "Password1")
	_, rawToken := env.createMCPToken(sa.Access, "agent")

	overdueID := env.prepareCreateProfileAction(rawToken, "Overdue")
	env.advance(11 * time.Minute)
	activeID := env.prepareCreateProfileAction(rawToken, "Active")

	rawDB := openRawTestDB(t, env.dbPath)
	before := takeRawSnapshot(t, rawDB)

	rec := env.request("GET", "/v1/me/notifications", nil, sa.Access, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("notifications: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected no-store, got %q", rec.Header().Get("Cache-Control"))
	}
	body := decodeBody(t, rec)
	items := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("notifications = %+v, want one pending MCP notification", items)
	}
	item := items[0].(map[string]any)
	if item["id"] != "mcp_actions_pending" || item["body"] != "1 заявка ждёт вашего подтверждения." {
		t.Fatalf("pending MCP notification = %+v", item)
	}
	if body["total"].(float64) != 1 {
		t.Fatalf("total = %v, want 1", body["total"])
	}

	after := takeRawSnapshot(t, rawDB)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("GET /v1/me/notifications modified DB: before=%+v after=%+v", before, after)
	}
	for _, id := range []string{overdueID, activeID} {
		act, err := env.st.GetMCPAction(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if act.Status != "pending" || act.DecidedAt != nil || act.DecidedBy != "" {
			t.Fatalf("action %s mutated by GET: %+v", id, act)
		}
	}
	count, err := env.st.CountPendingMCPActions(t.Context(), sa.UserID, env.now)
	if err != nil || count != 1 {
		t.Fatalf("CountPendingMCPActions = %d, %v; want 1 active pending", count, err)
	}
}

func TestGetMyMCPActionsOverduePendingReadOnlyAndFiltering(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("actions_alice", "Password1", "user", "active", "")
	sa := env.login("actions_alice", "Password1")
	_, rawToken := env.createMCPToken(sa.Access, "agent")

	oldestID := env.prepareCreateProfileAction(rawToken, "Oldest overdue")
	env.advance(time.Minute)
	overdueID := env.prepareCreateProfileAction(rawToken, "Overdue")
	env.advance(10 * time.Minute) // both existing actions are now overdue (<= now)
	newestID := env.prepareCreateProfileAction(rawToken, "Active")

	rawDB := openRawTestDB(t, env.dbPath)
	before := takeRawSnapshot(t, rawDB)

	getActions := func(query string) []any {
		t.Helper()
		rec := env.request("GET", "/v1/me/mcp/actions"+query, nil, sa.Access, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET actions%s: %d %s", query, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("GET actions%s Cache-Control = %q", query, rec.Header().Get("Cache-Control"))
		}
		return decodeBody(t, rec)["items"].([]any)
	}

	expiredPage := getActions("?status=expired&limit=1")
	requireActionIDs(t, expiredPage, overdueID)
	expiredItem := expiredPage[0].(map[string]any)
	if expiredItem["status"] != "expired" || expiredItem["decided_at"] == nil {
		t.Fatalf("overdue pending projection = %+v, want expired with decided_at", expiredItem)
	}

	pendingItems := getActions("?status=pending")
	requireActionIDs(t, pendingItems, newestID)
	if pendingItems[0].(map[string]any)["status"] != "pending" {
		t.Fatalf("pending item = %+v", pendingItems[0])
	}

	expiredAll := getActions("?status=expired")
	requireActionIDs(t, expiredAll, overdueID, oldestID)
	for _, raw := range expiredAll {
		if raw.(map[string]any)["status"] != "expired" {
			t.Fatalf("expired list item = %+v", raw)
		}
	}

	allPage := getActions("?limit=2")
	requireActionIDs(t, allPage, newestID, overdueID)
	if allPage[0].(map[string]any)["status"] != "pending" || allPage[1].(map[string]any)["status"] != "expired" {
		t.Fatalf("all page statuses = %+v", allPage)
	}

	after := takeRawSnapshot(t, rawDB)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("GET /v1/me/mcp/actions modified DB: before=%+v after=%+v", before, after)
	}
	for _, id := range []string{oldestID, overdueID, newestID} {
		act, err := env.st.GetMCPAction(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if act.Status != "pending" || act.DecidedAt != nil || act.DecidedBy != "" {
			t.Fatalf("action %s mutated by GET: %+v", id, act)
		}
	}
	count, err := env.st.CountPendingMCPActions(t.Context(), sa.UserID, env.now)
	if err != nil || count != 1 {
		t.Fatalf("CountPendingMCPActions = %d, %v; want 1", count, err)
	}
}

func TestMCPActionsCleanupOnceUsesFakeClock(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("cleanup_alice", "Password1", "user", "active", "")
	sa := env.login("cleanup_alice", "Password1")
	_, rawToken := env.createMCPToken(sa.Access, "agent")

	overdueID := env.prepareCreateProfileAction(rawToken, "Overdue")
	env.advance(10 * time.Minute) // exact expiry boundary is overdue (<= now)
	activeID := env.prepareCreateProfileAction(rawToken, "Active")

	if err := env.app.ExpireMCPActionsOnce(t.Context()); err != nil {
		t.Fatalf("ExpireMCPActionsOnce: %v", err)
	}
	overdue, err := env.st.GetMCPAction(t.Context(), overdueID)
	if err != nil {
		t.Fatal(err)
	}
	if overdue.Status != "expired" || overdue.DecidedBy != "system" || overdue.DecidedAt == nil || !overdue.DecidedAt.Equal(env.now) {
		t.Fatalf("overdue action after cleanup = %+v", overdue)
	}
	active, err := env.st.GetMCPAction(t.Context(), activeID)
	if err != nil {
		t.Fatal(err)
	}
	if active.Status != "pending" || active.DecidedAt != nil {
		t.Fatalf("active action changed by cleanup = %+v", active)
	}
	count, err := env.st.CountPendingMCPActions(t.Context(), sa.UserID, env.now)
	if err != nil || count != 1 {
		t.Fatalf("CountPendingMCPActions = %d, %v; want 1", count, err)
	}
	originalDecidedAt := *overdue.DecidedAt
	env.advance(5 * time.Minute)
	// Repeat pass after clock advance must keep the original decision timestamp.
	if err := env.app.ExpireMCPActionsOnce(t.Context()); err != nil {
		t.Fatalf("second ExpireMCPActionsOnce: %v", err)
	}
	overdueAgain, err := env.st.GetMCPAction(t.Context(), overdueID)
	if err != nil || overdueAgain.DecidedAt == nil || !overdueAgain.DecidedAt.Equal(originalDecidedAt) {
		t.Fatalf("repeat cleanup changed decided_at from %v: %+v err=%v", originalDecidedAt, overdueAgain, err)
	}
	if overdueAgain.DecidedAt.Equal(env.now) {
		t.Fatalf("repeat cleanup rewrote decided_at to advanced now %v: %+v", env.now, overdueAgain)
	}
}

func TestRunMCPActionsLoopCleansAndStopsOnCancel(t *testing.T) {
	env := newEnv(t)
	env.cfg.MCP.Enabled = true
	env.seedUser("loop_alice", "Password1", "user", "active", "")
	sa := env.login("loop_alice", "Password1")
	_, rawToken := env.createMCPToken(sa.Access, "agent")
	overdueID := env.prepareCreateProfileAction(rawToken, "Overdue")
	env.advance(11 * time.Minute)

	signals := &cleanupSignalStore{Store: env.st, cleaned: make(chan error, 1)}
	env.app.Store = signals
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		env.app.RunMCPActionsLoop(ctx)
	}()
	select {
	case err := <-signals.cleaned:
		if err != nil {
			cancel()
			t.Fatalf("background cleanup error: %v", err)
		}
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("RunMCPActionsLoop did not invoke cleanup")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunMCPActionsLoop did not stop after context cancellation")
	}
	act, err := env.st.GetMCPAction(t.Context(), overdueID)
	if err != nil {
		t.Fatal(err)
	}
	if act.Status != "expired" || act.DecidedAt == nil || !act.DecidedAt.Equal(env.now) {
		t.Fatalf("background cleanup result = %+v, want expired at %v", act, env.now)
	}
}
