package auth

import (
	"encoding/base64"
	"errors"
	"testing"
)

// Fixed WebAuthn assertion known-answer vectors independent of internal/testutil.
// Provenance and reproducible generator/verifier script:
// control-plane/internal/auth/testdata/webauthn_kat/ (Python webauthn 3.1.0
// reference library + cryptography 51.0.1, fixed fake keys).
const (
	katRPID              = "cp.avari.dev"
	katOrigin            = "https://cp.avari.dev"
	katChallenge         = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8"
	katCredentialID      = "ABEiM0RVZneImaq7zN3u_w"
	katClientDataJSON    = "eyJ0eXBlIjoid2ViYXV0aG4uZ2V0IiwiY2hhbGxlbmdlIjoiQUFFQ0F3UUZCZ2NJQ1FvTERBME9EeEFSRWhNVUZSWVhHQmthR3h3ZEhoOCIsIm9yaWdpbiI6Imh0dHBzOi8vY3AuYXZhcmkuZGV2IiwiY3Jvc3NPcmlnaW4iOmZhbHNlfQ"
	katAuthenticatorData = "OrLDV4jkRLglvQxAbLsJQFJMb0rRRf6NZBmrz1L7JNABAAAABw"
	katSignCount         = int64(7)

	katCOSEES256      = "pQECAyYgASFYIFFcPW6545a5BNP-yn9U_c0MwemXvzddylFa0KbDtANfIlggRTa-OlDzGPv5pUdZAqIhUCvvDVfgjFOyzApW8X2fk1Q"
	katSignatureES256 = "MEUCIQD9wZOb_l-fYK-YBB-ERjOMvml4Qa-_hcK5KpJSHi0tKwIgSTw6XYZiF47zNC-52mvi0HMxgPSZkQ7DNqd4BxJgvv4"

	katCOSEEdDSA      = "pAEBAycgBiFYIHm1Vi6P5lT5QHixEuipi6eQH4U65pW-1-DjkQutBJZk"
	katSignatureEdDSA = "JJ11Cy0Wfq2MA0H7rE3CIsV6bvRH-wAHVUC3nVzV4mTtH_AaHLneloPW4qVXCDZjmJaMLmB284f2gBmCuFxjCg"
)

func katDecode(t *testing.T, value string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		t.Fatalf("decode fixed base64url %q: %v", value, err)
	}
	return raw
}

func katAssertion(t *testing.T, signature string) map[string]any {
	t.Helper()
	return map[string]any{
		"id":    katCredentialID,
		"rawId": katCredentialID,
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    katClientDataJSON,
			"authenticatorData": katAuthenticatorData,
			"signature":         signature,
		},
	}
}

func katTamperSignature(t *testing.T, signature string) string {
	t.Helper()
	raw := katDecode(t, signature)
	raw[len(raw)/2] ^= 0x01
	return base64.RawURLEncoding.EncodeToString(raw)
}

func TestWebAuthnKnownAnswerES256Assertion(t *testing.T) {
	coseKey := katDecode(t, katCOSEES256)
	count, err := VerifyAssertion(katRPID, katOrigin, katChallenge, coseKey, 6, katAssertion(t, katSignatureES256))
	if err != nil {
		t.Fatalf("fixed ES256 assertion rejected: %v", err)
	}
	if count != katSignCount {
		t.Fatalf("sign count = %d, want %d", count, katSignCount)
	}

	// Negative: tampered DER signature must fail.
	tampered := katTamperSignature(t, katSignatureES256)
	if _, err := VerifyAssertion(katRPID, katOrigin, katChallenge, coseKey, 6, katAssertion(t, tampered)); !errors.Is(err, ErrWebAuthn) {
		t.Fatalf("tampered ES256 signature err = %v, want ErrWebAuthn", err)
	}
	// Negative: wrong challenge must fail before signature verification.
	if _, err := VerifyAssertion(katRPID, katOrigin, "OTHER_CHALLENGE", coseKey, 6, katAssertion(t, katSignatureES256)); !errors.Is(err, ErrWebAuthn) {
		t.Fatalf("wrong challenge ES256 err = %v, want ErrWebAuthn", err)
	}
}

func TestWebAuthnKnownAnswerEdDSAAssertion(t *testing.T) {
	coseKey := katDecode(t, katCOSEEdDSA)
	count, err := VerifyAssertion(katRPID, katOrigin, katChallenge, coseKey, 6, katAssertion(t, katSignatureEdDSA))
	if err != nil {
		t.Fatalf("fixed EdDSA assertion rejected: %v", err)
	}
	if count != katSignCount {
		t.Fatalf("sign count = %d, want %d", count, katSignCount)
	}

	// Negative: tampered Ed25519 signature must fail.
	tampered := katTamperSignature(t, katSignatureEdDSA)
	if _, err := VerifyAssertion(katRPID, katOrigin, katChallenge, coseKey, 6, katAssertion(t, tampered)); !errors.Is(err, ErrWebAuthn) {
		t.Fatalf("tampered EdDSA signature err = %v, want ErrWebAuthn", err)
	}
	if _, err := VerifyAssertion(katRPID, katOrigin, "OTHER_CHALLENGE", coseKey, 6, katAssertion(t, katSignatureEdDSA)); !errors.Is(err, ErrWebAuthn) {
		t.Fatalf("wrong challenge EdDSA err = %v, want ErrWebAuthn", err)
	}
}
