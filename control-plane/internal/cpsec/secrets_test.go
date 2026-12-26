package cpsec

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func testKey(b byte) []byte {
	return bytes.Repeat([]byte{b}, 32)
}

func TestTokenCipherAADAndKeyID(t *testing.T) {
	k1 := testKey(1)
	k2 := testKey(2)
	c1, err := NewTokenCipher(k1)
	if err != nil {
		t.Fatal(err)
	}
	if c1.PrimaryKeyID() == "" || len(c1.PrimaryKeyID()) != 16 {
		t.Fatalf("unexpected key id %q", c1.PrimaryKeyID())
	}
	blob, err := c1.EncryptToken("node-1", 1, "EXAMPLE_FAKE_GATE_TOKEN", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "EXAMPLE_FAKE_GATE_TOKEN") {
		t.Fatal("ciphertext contains plaintext token")
	}
	var env Ciphertext
	if err := json.Unmarshal(blob, &env); err != nil {
		t.Fatal(err)
	}
	if env.KeyID != KeyID(k1) {
		t.Fatalf("key id mismatch: %s", env.KeyID)
	}
	plain, err := c1.DecryptToken("node-1", 1, blob)
	if err != nil || plain != "EXAMPLE_FAKE_GATE_TOKEN" {
		t.Fatalf("decrypt failed: %v %q", err, plain)
	}
	// AAD: другой узел или другая версия токена
	if _, err := c1.DecryptToken("node-2", 1, blob); err == nil {
		t.Fatal("expected AAD node mismatch failure")
	}
	if _, err := c1.DecryptToken("node-1", 2, blob); err == nil {
		t.Fatal("expected AAD token_version mismatch failure")
	}
	// подмена ciphertext/nonce
	tampered := append([]byte(nil), blob...)
	idx := bytes.Index(tampered, []byte(`"ciphertext"`))
	tampered[idx+len(`"ciphertext":"`)] ^= 0x01
	if _, err := c1.DecryptToken("node-1", 1, tampered); err == nil {
		t.Fatal("expected tamper failure")
	}
	// неизвестный key_id
	c2, _ := NewTokenCipher(k2)
	if _, err := c2.DecryptToken("node-1", 1, blob); err != ErrUnknownKeyID {
		t.Fatalf("expected unknown key id, got %v", err)
	}
	// ротация ключей: оба ключа в keyring, новый шифр primary
	ring, _ := NewTokenCipher(k2, k1)
	old, err := ring.DecryptToken("node-1", 1, blob)
	if err != nil || old != "EXAMPLE_FAKE_GATE_TOKEN" {
		t.Fatalf("old key decrypt failed: %v", err)
	}
	newBlob, err := ring.EncryptToken("node-1", 1, old, ring.PrimaryKeyID())
	if err != nil {
		t.Fatal(err)
	}
	var env2 Ciphertext
	_ = json.Unmarshal(newBlob, &env2)
	if env2.KeyID != KeyID(k2) {
		t.Fatalf("expected primary key id %s, got %s", KeyID(k2), env2.KeyID)
	}
	// nonce уникален
	blob2, _ := c1.EncryptToken("node-1", 1, "EXAMPLE_FAKE_GATE_TOKEN", "")
	var env3 Ciphertext
	_ = json.Unmarshal(blob2, &env3)
	if bytes.Equal(env.Nonce, env3.Nonce) {
		t.Fatal("nonce reused")
	}
}

func TestParseMasterKey(t *testing.T) {
	raw := testKey(9)
	if k, err := ParseMasterKey(raw); err != nil || !bytes.Equal(k, raw) {
		t.Fatalf("raw key parse failed: %v", err)
	}
	hexKey := []byte("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	if k, err := ParseMasterKey(hexKey); err != nil || len(k) != 32 {
		t.Fatalf("hex key parse failed: %v", err)
	}
	if _, err := ParseMasterKey([]byte("short")); err == nil {
		t.Fatal("expected invalid key error")
	}
}

func TestPasswordPolicy(t *testing.T) {
	for _, strong := range []string{"abc123", "A1b2c3", "пароль1", "EXAMPLE_ONLY_Password_123", strings.Repeat("a", 255) + "1"} {
		if err := ValidatePasswordPolicy(strong); err != nil {
			t.Fatalf("expected valid password length=%d: %v", len(strong), err)
		}
	}
	for _, weak := range []string{"", "short", "abcdef", "123456", "a1", strings.Repeat("a", 256) + "1"} {
		if err := ValidatePasswordPolicy(weak); err == nil {
			t.Fatalf("expected weak password rejection length=%d", len(weak))
		}
	}
}

func TestArgon2id(t *testing.T) {
	params := Argon2Params{Memory: 8 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}
	hash, err := HashPassword("EXAMPLE_ONLY_password_123", params)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=8192,t=1,p=1$") {
		t.Fatalf("unexpected hash format: %s", hash)
	}
	if strings.Contains(hash, "EXAMPLE_ONLY_password_123") {
		t.Fatal("hash contains plaintext password")
	}
	ok, err := VerifyPassword("EXAMPLE_ONLY_password_123", hash)
	if err != nil || !ok {
		t.Fatalf("verify failed: %v %v", ok, err)
	}
	ok, _ = VerifyPassword("wrong_password_123", hash)
	if ok {
		t.Fatal("wrong password verified")
	}
	// два хэша одного пароля различаются солью
	hash2, _ := HashPassword("EXAMPLE_ONLY_password_123", params)
	if hash == hash2 {
		t.Fatal("salt not random")
	}
}

func TestHashTokenAndRandomCode(t *testing.T) {
	a := HashToken("purpose", "123456")
	b := HashToken("purpose", "123456")
	c := HashToken("other", "123456")
	if a != b || a == c || len(a) != 64 {
		t.Fatalf("unexpected hashes: %s %s %s", a, b, c)
	}
	code, err := RandomCode(10)
	if err != nil || len(code) != 10 {
		t.Fatalf("random code failed: %v %q", err, code)
	}
	tok, err := RandomToken(24)
	if err != nil || len(tok) < 30 {
		t.Fatalf("random token failed: %v", err)
	}
}
