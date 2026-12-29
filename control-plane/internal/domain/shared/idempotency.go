package shared

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"avari-control-plane/internal/httpapi"
	"avari-control-plane/internal/store"
)

type Idempotency struct {
	Deps *Deps
}

// RunIdempotent executes a mutation with Idempotency-Key: replaying the same
// body returns the stored result, a different body returns 409
// IDEMPOTENCY_CONFLICT. Errors are never cached.
func (s *Idempotency) RunIdempotent(w http.ResponseWriter, r *http.Request, ac *AuthContext, body []byte, required bool, fn func() (int, any, string, *httpapi.Error)) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		if required {
			httpapi.WriteError(w, r, httpapi.BadRequest("Idempotency-Key header is required"))
			return
		}
		status, resp, _, e := fn()
		if e != nil {
			httpapi.WriteError(w, r, e)
			return
		}
		httpapi.WriteJSON(w, status, resp)
		return
	}
	if len(key) < 8 || len(key) > 128 {
		httpapi.WriteError(w, r, httpapi.BadRequest("Idempotency-Key must be 8..128 characters"))
		return
	}
	ctx := r.Context()
	reqHash := httpapi.HashRequest(r, body)
	scope := ac.User.ID + "|" + r.Method + "|" + r.URL.Path + "|" + key
	if rec, err := s.Deps.DB().GetIdempotency(ctx, scope); err == nil {
		if rec.RequestHash != reqHash {
			httpapi.WriteError(w, r, httpapi.ErrF(http.StatusConflict, "IDEMPOTENCY_CONFLICT", "Idempotency-Key was already used with a different request body"))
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
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	status, resp, opID, e := fn()
	if e != nil {
		httpapi.WriteError(w, r, e)
		return
	}
	var raw []byte
	if resp != nil {
		raw, _ = json.Marshal(resp)
	}
	if err := s.Deps.DB().SaveIdempotency(ctx, &store.IdempotencyRecord{
		ScopeKey: scope, RequestHash: reqHash, StatusCode: status, ResponseJSON: raw,
		OperationID: opID, CreatedAt: s.Deps.Now(),
	}); err != nil {
		httpapi.WriteError(w, r, httpapi.ErrF(http.StatusInternalServerError, "INTERNAL_ERROR", "Internal error"))
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if len(raw) > 0 {
		_, _ = w.Write(raw)
	}
}
