package telegrambot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "123456789:" + "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghij"

type recordedCall struct {
	Method          string
	Fields          map[string]any
	FileField       string
	FileName        string
	FileContentType string
	FileSize        int
}

type fakeTelegram struct {
	t     *testing.T
	token string

	mu             sync.Mutex
	calls          []recordedCall
	updates        [][]map[string]any
	updateIndex    int
	sent           chan struct{}
	sentOnce       sync.Once
	failSticker    bool
	nextStickerID  int64
	stickerOnce    sync.Once
	stickerStarted chan struct{}
	stickerRelease chan struct{}
}

func (f *fakeTelegram) handler(w http.ResponseWriter, r *http.Request) {
	prefix := "/bot" + f.token + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		f.t.Errorf("unexpected API path")
		http.NotFound(w, r)
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	call := recordedCall{Method: method, Fields: map[string]any{}}
	contentType := r.Header.Get("Content-Type")
	if strings.HasPrefix(contentType, "multipart/form-data") {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			f.t.Errorf("parse multipart %s: %v", method, err)
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		for key, values := range r.MultipartForm.Value {
			if len(values) > 0 {
				call.Fields[key] = values[0]
			}
		}
		for field, headers := range r.MultipartForm.File {
			if len(headers) == 0 {
				continue
			}
			header := headers[0]
			call.FileField = field
			call.FileName = header.Filename
			call.FileContentType = header.Header.Get("Content-Type")
			call.FileSize = int(header.Size)
		}
	} else {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
			f.t.Errorf("decode %s body: %v", method, err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if body != nil {
			call.Fields = body
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()

	writeOK := func(result any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}
	writeErr := func(code int, description string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": description})
	}
	switch method {
	case "getMe":
		writeOK(map[string]any{"id": 123456789, "is_bot": true, "username": "avari_test_bot"})
	case "getUpdates":
		f.mu.Lock()
		var batch []map[string]any
		if f.updateIndex < len(f.updates) {
			batch = f.updates[f.updateIndex]
			f.updateIndex++
		}
		f.mu.Unlock()
		if batch == nil {
			<-r.Context().Done()
			return
		}
		writeOK(batch)
	case "sendMessage":
		writeOK(map[string]any{"message_id": 1})
		f.sentOnce.Do(func() { close(f.sent) })
	case "setMyCommands", "setChatMenuButton", "sendChatAction", "deleteMessage", "answerCallbackQuery", "editMessageText",
		"setMyName", "setMyShortDescription", "setMyDescription", "setMySettings", "setMyProfilePhoto":
		writeOK(true)
	case "sendDocument", "sendPhoto":
		writeOK(map[string]any{"message_id": 2})
	case "sendSticker":
		f.mu.Lock()
		fail := f.failSticker
		id := f.nextStickerID
		if id == 0 {
			id = 700
		}
		f.nextStickerID = id + 1
		started, release := f.stickerStarted, f.stickerRelease
		f.mu.Unlock()
		if started != nil {
			f.stickerOnce.Do(func() { close(started) })
			<-release
		}
		if fail {
			writeErr(http.StatusInternalServerError, "sticker upload failed")
			return
		}
		writeOK(map[string]any{"message_id": id, "sticker": map[string]any{"file_id": "sticker-file-1"}})
	default:
		writeErr(http.StatusNotFound, "not found")
	}
}

func startFakeTelegram(t *testing.T, updates ...[]map[string]any) (*fakeTelegram, string) {
	t.Helper()
	fake := &fakeTelegram{t: t, token: testToken, updates: updates, sent: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(fake.handler))
	t.Cleanup(server.Close)
	return fake, server.URL
}

func (f *fakeTelegram) snapshot() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func callsByMethod(calls []recordedCall, method string) []recordedCall {
	var out []recordedCall
	for _, call := range calls {
		if call.Method == method {
			out = append(out, call)
		}
	}
	return out
}

func waitFor(t *testing.T, timeout time.Duration, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func testConfig(apiBase string) Config {
	return Config{
		TokenFile:           "/etc/avari-bot/bot-token",
		StartURL:            "https://cp.avari.dev/tma",
		FallbackStartURL:    "https://fallback.example/tma",
		WebLKURL:            "https://cp.avari.dev/app",
		MenuButtonText:      "Открыть Avari Keys",
		APIBase:             apiBase,
		PollTimeoutSeconds:  1,
		MaxUpdateAgeSeconds: 600,
		LoaderDelayMS:       1000,
	}
}

func newTestBot(t *testing.T, cfg Config, logger *log.Logger) *Bot {
	t.Helper()
	bot, err := New(cfg, testToken, logger)
	if err != nil {
		t.Fatal(err)
	}
	bot.username = "avari_test_bot"
	bot.selfID = 123456789
	bot.now = func() time.Time { return time.Unix(1_800_000_000, 0).UTC() }
	return bot
}

func messageUpdate(updateID int64, chatID int64, chatType, text string, date int64) update {
	return update{
		UpdateID: updateID,
		Message: &message{
			MessageID: updateID,
			Date:      date,
			Text:      text,
			Chat: struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			}{ID: chatID, Type: chatType},
			From: &telegramUser{ID: chatID},
		},
	}
}

func TestRunConfiguresCommandsMenuAndRepliesToStart(t *testing.T) {
	now := time.Now().Unix()
	updates := [][]map[string]any{{{
		"update_id": 1,
		"message": map[string]any{
			"message_id": 5, "date": now, "text": "/start",
			"chat": map[string]any{"id": 4242, "type": "private"},
			"from": map[string]any{"id": 4242},
		},
	}}}
	fake, apiBase := startFakeTelegram(t, updates...)
	var logs bytes.Buffer
	bot, err := New(testConfig(apiBase), testToken, log.New(&logs, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- bot.Run(ctx) }()
	select {
	case <-fake.sent:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("bot did not reply to /start")
	}
	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not stop after cancellation")
	}
	calls := fake.snapshot()
	methods := make([]string, 0, len(calls))
	for _, call := range calls {
		methods = append(methods, call.Method)
	}
	wantPrefix := []string{"getMe", "setMyCommands", "setChatMenuButton", "getUpdates", "sendChatAction", "sendMessage"}
	if len(methods) < len(wantPrefix) {
		t.Fatalf("methods = %v", methods)
	}
	for i, want := range wantPrefix {
		if methods[i] != want {
			t.Fatalf("methods[%d] = %s, want %s (all: %v)", i, methods[i], want, methods)
		}
	}

	commands := callsByMethod(calls, "setMyCommands")
	if len(commands) != 1 {
		t.Fatalf("setMyCommands calls = %d", len(commands))
	}
	rawCommands := commands[0].Fields["commands"].([]any)
	if len(rawCommands) != 3 {
		t.Fatalf("commands count = %d: %#v", len(rawCommands), rawCommands)
	}
	wantCommands := [][2]string{{"start", "Открыть Avari Keys"}, {"help", "Помощь и команды"}, {"url", "Ссылка на Mini App"}}
	for i, want := range wantCommands {
		item := rawCommands[i].(map[string]any)
		if item["command"] != want[0] || item["description"] != want[1] {
			t.Fatalf("command[%d] = %#v", i, item)
		}
	}
	menu := callsByMethod(calls, "setChatMenuButton")[0].Fields["menu_button"].(map[string]any)
	if menu["type"] != "web_app" || menu["text"] != "Открыть Avari Keys" {
		t.Fatalf("menu = %#v", menu)
	}
	if menu["web_app"].(map[string]any)["url"] != "https://cp.avari.dev/tma" {
		t.Fatalf("menu web_app = %#v", menu["web_app"])
	}
	action := callsByMethod(calls, "sendChatAction")[0].Fields
	if action["action"] != "typing" || action["chat_id"].(float64) != 4242 {
		t.Fatalf("chat action = %#v", action)
	}
	sent := callsByMethod(calls, "sendMessage")
	if len(sent) != 1 {
		t.Fatalf("sendMessage calls = %d", len(sent))
	}
	text, _ := sent[0].Fields["text"].(string)
	for _, want := range []string{"Привет! Это Avari Keys.", "разделе «Профиль»", "резервную ссылку"} {
		if !strings.Contains(text, want) {
			t.Fatalf("start text missing %q: %s", want, text)
		}
	}
	markup := sent[0].Fields["reply_markup"].(map[string]any)
	rows := markup["inline_keyboard"].([]any)
	if len(rows) != 2 {
		t.Fatalf("keyboard rows = %#v", rows)
	}
	primary := rows[0].([]any)[0].(map[string]any)
	if primary["text"] != "Открыть Avari Keys" || primary["web_app"].(map[string]any)["url"] != "https://cp.avari.dev/tma" {
		t.Fatalf("primary button = %#v", primary)
	}
	secondary := rows[1].([]any)
	if len(secondary) != 2 {
		t.Fatalf("secondary row = %#v", secondary)
	}
	if secondary[0].(map[string]any)["text"] != "Личный кабинет" || secondary[0].(map[string]any)["url"] != "https://cp.avari.dev/app" {
		t.Fatalf("web_lk button = %#v", secondary[0])
	}
	if secondary[1].(map[string]any)["text"] != "Резервная ссылка" || secondary[1].(map[string]any)["url"] != "https://fallback.example/tma" {
		t.Fatalf("fallback button = %#v", secondary[1])
	}
	if strings.Contains(logs.String(), testToken) || strings.Contains(logs.String(), "abcdefghij") {
		t.Fatal("bot token leaked to logs")
	}
}

func TestCommandsHelpURLAppUnknownAndFiltering(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	bot := newTestBot(t, testConfig(apiBase), nil)
	now := bot.now().Unix()
	bot.handleUpdate(context.Background(), messageUpdate(1, 4242, "private", "/help", now))
	bot.handleUpdate(context.Background(), messageUpdate(2, 4242, "private", "/url", now))
	bot.handleUpdate(context.Background(), messageUpdate(3, 4242, "private", "/app", now))
	bot.handleUpdate(context.Background(), messageUpdate(4, 4242, "private", "просто текст", now))
	bot.handleUpdate(context.Background(), messageUpdate(5, 4242, "private", "/unknown", now))
	bot.handleUpdate(context.Background(), messageUpdate(6, 4242, "private", "/start@other_bot", now))
	bot.handleUpdate(context.Background(), messageUpdate(7, 4242, "private", "/start@avari_test_bot", now))
	bot.handleUpdate(context.Background(), messageUpdate(8, 4242, "group", "/start", now))
	bot.handleUpdate(context.Background(), messageUpdate(9, 4242, "private", "/start", now-601))
	bot.handleUpdate(context.Background(), messageUpdate(10, 4242, "private", "   ", now))

	calls := fake.snapshot()
	sent := callsByMethod(calls, "sendMessage")
	if len(sent) != 6 {
		t.Fatalf("sendMessage calls = %d: %#v", len(sent), sent)
	}
	texts := make([]string, len(sent))
	for i, call := range sent {
		texts[i], _ = call.Fields["text"].(string)
	}
	if !strings.Contains(texts[0], "Что умеет бот") || !strings.Contains(texts[0], "• /start") || !strings.Contains(texts[0], "• /url") {
		t.Fatalf("help text = %q", texts[0])
	}
	if !strings.Contains(texts[1], "https://cp.avari.dev/tma") || !strings.Contains(texts[1], "https://fallback.example/tma") {
		t.Fatalf("url text = %q", texts[1])
	}
	if !strings.HasPrefix(texts[2], "Привет! Это Avari Keys.") {
		t.Fatalf("/app text = %q", texts[2])
	}
	if !strings.Contains(texts[3], "Не понял команду") {
		t.Fatalf("plain text reply = %q", texts[3])
	}
	if !strings.Contains(texts[4], "Не понял команду") {
		t.Fatalf("unknown command reply = %q", texts[4])
	}
	if !strings.HasPrefix(texts[5], "Привет! Это Avari Keys.") {
		t.Fatalf("addressed /start reply = %q", texts[5])
	}
	if actions := callsByMethod(calls, "sendChatAction"); len(actions) != 6 {
		t.Fatalf("chat actions = %d", len(actions))
	}
}

func TestStartWithoutOptionalButtons(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	cfg := testConfig(apiBase)
	cfg.FallbackStartURL = ""
	cfg.WebLKURL = ""
	bot := newTestBot(t, cfg, nil)
	now := bot.now().Unix()
	bot.handleUpdate(context.Background(), messageUpdate(1, 4242, "private", "/start", now))
	sent := callsByMethod(fake.snapshot(), "sendMessage")
	if len(sent) != 1 {
		t.Fatalf("sendMessage calls = %d", len(sent))
	}
	text := sent[0].Fields["text"].(string)
	if strings.Contains(text, "резервную ссылку") {
		t.Fatalf("start text mentions missing fallback: %q", text)
	}
	rows := sent[0].Fields["reply_markup"].(map[string]any)["inline_keyboard"].([]any)
	if len(rows) != 1 {
		t.Fatalf("keyboard rows = %#v", rows)
	}
}

func TestLoaderStickerShownRemovedAndCached(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	cfg := testConfig(apiBase)
	cfg.LoaderDelayMS = 5
	bot := newTestBot(t, cfg, nil)

	p := bot.startProgress(context.Background(), 4242, "typing")
	waitFor(t, time.Second, "first loading sticker", func() bool {
		return len(callsByMethod(fake.snapshot(), "sendSticker")) == 1
	})
	p.Stop()
	p.Stop()

	calls := fake.snapshot()
	if actions := callsByMethod(calls, "sendChatAction"); len(actions) != 1 || actions[0].Fields["action"] != "typing" {
		t.Fatalf("chat actions = %#v", actions)
	}
	sticker := callsByMethod(calls, "sendSticker")[0]
	if sticker.FileField != "sticker" || sticker.FileName != "avari-loader.webm" ||
		sticker.FileContentType != "video/webm" || sticker.FileSize != len(loaderSticker) {
		t.Fatalf("sticker upload = %+v (embedded size %d)", sticker, len(loaderSticker))
	}
	if sticker.Fields["chat_id"] != "4242" || sticker.Fields["disable_notification"] != "true" {
		t.Fatalf("sticker fields = %#v", sticker.Fields)
	}
	deleted := callsByMethod(calls, "deleteMessage")
	if len(deleted) != 1 || deleted[0].Fields["message_id"].(float64) != 700 || deleted[0].Fields["chat_id"].(float64) != 4242 {
		t.Fatalf("deleteMessage calls = %#v", deleted)
	}

	p2 := bot.startProgress(context.Background(), 5555, "typing")
	waitFor(t, time.Second, "second loading sticker", func() bool {
		return len(callsByMethod(fake.snapshot(), "sendSticker")) == 2
	})
	p2.Stop()
	sticker2 := callsByMethod(fake.snapshot(), "sendSticker")[1]
	if sticker2.FileField != "" {
		t.Fatalf("second sticker should use cached file_id, got upload %+v", sticker2)
	}
	if sticker2.Fields["sticker"] != "sticker-file-1" || sticker2.Fields["chat_id"].(float64) != 5555 {
		t.Fatalf("second sticker fields = %#v", sticker2.Fields)
	}
	deleted = callsByMethod(fake.snapshot(), "deleteMessage")
	if len(deleted) != 2 || deleted[1].Fields["message_id"].(float64) != 701 {
		t.Fatalf("deleteMessage after second progress = %#v", deleted)
	}
}

func TestLoaderSkippedWhenReplyIsFast(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	cfg := testConfig(apiBase)
	cfg.LoaderDelayMS = 500
	bot := newTestBot(t, cfg, nil)
	p := bot.startProgress(context.Background(), 4242, "typing")
	p.Stop()
	time.Sleep(30 * time.Millisecond)
	calls := fake.snapshot()
	if len(callsByMethod(calls, "sendSticker")) != 0 || len(callsByMethod(calls, "deleteMessage")) != 0 {
		t.Fatalf("sticker shown for fast operation: %#v", calls)
	}
	if len(callsByMethod(calls, "sendChatAction")) != 1 {
		t.Fatalf("chat action not sent: %#v", calls)
	}
}

func TestLoaderStickerFailureDoesNotBreakStop(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	fake.mu.Lock()
	fake.failSticker = true
	fake.mu.Unlock()
	cfg := testConfig(apiBase)
	cfg.LoaderDelayMS = 5
	bot := newTestBot(t, cfg, nil)
	p := bot.startProgress(context.Background(), 4242, "typing")
	waitFor(t, time.Second, "failed sticker attempt", func() bool {
		return len(callsByMethod(fake.snapshot(), "sendSticker")) == 1
	})
	p.Stop()
	if deleted := callsByMethod(fake.snapshot(), "deleteMessage"); len(deleted) != 0 {
		t.Fatalf("deleteMessage after failed sticker = %#v", deleted)
	}
}

func TestStopWaitsForInFlightStickerAndDeletesIt(t *testing.T) {
	fake, apiBase := startFakeTelegram(t)
	started := make(chan struct{})
	release := make(chan struct{})
	fake.mu.Lock()
	fake.stickerStarted = started
	fake.stickerRelease = release
	fake.mu.Unlock()
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	cfg := testConfig(apiBase)
	cfg.LoaderDelayMS = 1
	bot := newTestBot(t, cfg, nil)
	p := bot.startProgress(context.Background(), 4242, "typing")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("sticker request did not start")
	}
	stopDone := make(chan struct{})
	go func() {
		p.Stop()
		close(stopDone)
	}()
	select {
	case <-stopDone:
		t.Fatal("Stop returned while the sticker request was in flight")
	case <-time.After(30 * time.Millisecond):
	}
	unblock()
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not finish after the sticker request completed")
	}
	deleted := callsByMethod(fake.snapshot(), "deleteMessage")
	if len(deleted) != 1 || deleted[0].Fields["message_id"].(float64) != 700 {
		t.Fatalf("in-flight sticker was not deleted: %#v", deleted)
	}
}

func TestAPIErrorIsSanitized(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
	}))
	defer server.Close()
	bot := newTestBot(t, testConfig(server.URL), nil)
	err := bot.callJSON(context.Background(), "getMe", map[string]any{}, nil, time.Second)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 401 {
		t.Fatalf("error = %v", err)
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatal("token leaked in error")
	}
}
