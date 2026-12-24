package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"avari-control-plane/internal/store"
)

// runIdempotent выполняет мутацию с Idempotency-Key:
// повтор с тем же телом возвращает сохранённый результат, другое тело —
// 409 IDEMPOTENCY_CONFLICT. Ошибки не кэшируются.
func (a *App) runIdempotent(w http.ResponseWriter, r *http.Request, ac *authContext, body []byte, required bool, fn func() (int, any, string, *apiError)) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		if required {
			a.writeError(w, r, badRequest("Idempotency-Key header is required"))
			return
		}
		status, resp, _, e := fn()
		if e != nil {
			a.writeError(w, r, e)
			return
		}
		writeJSON(w, status, resp)
		return
	}
	if len(key) < 8 || len(key) > 128 {
		a.writeError(w, r, badRequest("Idempotency-Key must be 8..128 characters"))
		return
	}
	ctx := r.Context()
	reqHash := hashRequest(r, body)
	scope := ac.User.ID + "|" + r.Method + "|" + r.URL.Path + "|" + key
	if rec, err := a.Store.GetIdempotency(ctx, scope); err == nil {
		if rec.RequestHash != reqHash {
			a.writeError(w, r, errf(http.StatusConflict, "IDEMPOTENCY_CONFLICT", "Idempotency-Key was already used with a different request body"))
			return
		}
		if len(rec.ResponseJSON) > 0 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(rec.StatusCode)
		if len(rec.ResponseJSON) > 0 {
			_, _ = w.Write(rec.ResponseJSON)
		}
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	status, resp, opID, e := fn()
	if e != nil {
		a.writeError(w, r, e)
		return
	}
	var raw []byte
	if resp != nil {
		raw, _ = json.Marshal(resp)
	}
	if err := a.Store.SaveIdempotency(ctx, &store.IdempotencyRecord{
		ScopeKey: scope, RequestHash: reqHash, StatusCode: status, ResponseJSON: raw,
		OperationID: opID, CreatedAt: a.now(),
	}); err != nil {
		a.writeError(w, r, errf(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if len(raw) > 0 {
		_, _ = w.Write(raw)
	}
}
