package auth

import (
	"testing"
	"time"

	"avari-control-plane/internal/testutil"
)

func TestJWT(t *testing.T) {
	key := []byte("EXAMPLE_ONLY_JWT_TEST_KEY_0123456789")
	j := NewJWT(key)
	now := time.Unix(1_800_000_000, 0)
	claims := Claims{Sub: "user-1", Role: "admin", Sid: "sess-1", AuthTime: now.Unix(), Type: "access", JTI: "jti-1", Iat: now.Unix(), Exp: now.Add(15 * time.Minute).Unix()}
	tok, err := j.Sign(claims)
	if err != nil {
		t.Fatal(err)
	}
	got, err := j.ParseAt(tok, now.Add(14*time.Minute))
	if err != nil || got.Sub != "user-1" || got.Role != "admin" || got.Sid != "sess-1" {
		t.Fatalf("parse failed: %v %+v", err, got)
	}
	if _, err := j.ParseAt(tok, now.Add(15*time.Minute+time.Second)); err != ErrExpiredToken {
		t.Fatalf("expected expired token, got %v", err)
	}
	other := NewJWT([]byte("OTHER_EXAMPLE_ONLY_JWT_KEY_0123456789"))
	if _, err := other.ParseAt(tok, now); err != ErrInvalidToken {
		t.Fatalf("token accepted with wrong key: %v", err)
	}
	if _, err := j.ParseAt(tok+"x", now); err != ErrInvalidToken {
		t.Fatalf("tampered token accepted: %v", err)
	}
}

func TestWebAuthnRegistrationAndAssertion(t *testing.T) {
	cred, err := testutil.NewCredential()
	if err != nil {
		t.Fatal(err)
	}
	rpID := "cp.avari.dev"
	origin := "https://cp.avari.dev"
	challenge := "EXAMPLE_CHALLENGE_VALUE_1234567890"
	regCred := testutil.RegistrationCredential(cred, rpID, origin, challenge)
	reg, err := VerifyRegistration(rpID, origin, challenge, regCred)
	if err != nil {
		t.Fatalf("registration verify failed: %v", err)
	}
	if reg.CredentialID != cred.CredentialID || len(reg.PublicKey) == 0 || reg.SignCount != 1 {
		t.Fatalf("unexpected registration: %+v", reg)
	}
	// assertion с правильной подписью
	assertion := testutil.AssertionCredential(cred, rpID, origin, challenge, 2)
	count, err := VerifyAssertion(rpID, origin, challenge, reg.PublicKey, reg.SignCount, assertion)
	if err != nil || count != 2 {
		t.Fatalf("assertion verify failed: %v count=%d", err, count)
	}
	// неверный challenge/origin
	bad := testutil.AssertionCredential(cred, rpID, origin, "OTHER_CHALLENGE", 3)
	if _, err := VerifyAssertion(rpID, origin, challenge, reg.PublicKey, reg.SignCount, bad); err == nil {
		t.Fatal("assertion with wrong challenge accepted")
	}
	badOrigin := testutil.AssertionCredential(cred, rpID, "https://evil.example", challenge, 3)
	if _, err := VerifyAssertion(rpID, origin, challenge, reg.PublicKey, reg.SignCount, badOrigin); err == nil {
		t.Fatal("assertion with wrong origin accepted")
	}
	// counter regression
	regress := testutil.AssertionCredential(cred, rpID, origin, challenge, 1)
	if _, err := VerifyAssertion(rpID, origin, challenge, reg.PublicKey, 5, regress); err == nil {
		t.Fatal("counter regression accepted")
	}
	// подмена подписи
	tampered := testutil.AssertionCredential(cred, rpID, origin, challenge, 3)
	resp := tampered["response"].(map[string]any)
	resp["signature"] = resp["signature"].(string)[:10] + "AAAA"
	if _, err := VerifyAssertion(rpID, origin, challenge, reg.PublicKey, reg.SignCount, tampered); err == nil {
		t.Fatal("tampered signature accepted")
	}
}
