package httpapi

import (
	"crypto/subtle"
	"net/http"
	"time"

	"avari-control-plane/internal/cpsec"
)

const (
	// CSRFCookieName is the non-HttpOnly double-submit cookie used by CP
	// session endpoints.
	CSRFCookieName = "avari_csrf"
	// CSRFHeader carries the double-submit CSRF token on cookie endpoints.
	CSRFHeader = "X-CSRF-Token"
)

// HashCSRFToken returns the stored hash form of a CSRF token.
func HashCSRFToken(token string) string {
	return cpsec.HashToken("csrf", token)
}

// VerifyCSRFToken compares a provided X-CSRF-Token value with the session's
// stored hash.
func VerifyCSRFToken(provided, expectedHash string) bool {
	if provided == "" || expectedHash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(HashCSRFToken(provided)), []byte(expectedHash)) == 1
}

// RequireCSRFHeader enforces the double-submit header for cookie endpoints and
// returns the canonical 403 envelope on missing or mismatched tokens.
func RequireCSRFHeader(r *http.Request, expectedHash string) *Error {
	if !VerifyCSRFToken(r.Header.Get(CSRFHeader), expectedHash) {
		return ErrF(http.StatusForbidden, "FORBIDDEN", "Invalid CSRF token")
	}
	return nil
}

// SetCSRFCookie sets the non-HttpOnly double-submit cookie.
func SetCSRFCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
}

// ClearCSRFCookie expires the double-submit cookie.
func ClearCSRFCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: false,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})
}

// SessionCSRFToken extracts the CSRF token from the SessionResponse body so
// the transport cookie matches the JSON token chain.
func SessionCSRFToken(body map[string]any) string {
	if v, ok := body["csrf_token"].(string); ok {
		return v
	}
	return ""
}
