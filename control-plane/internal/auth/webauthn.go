package auth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

var (
	ErrWebAuthn    = errors.New("webauthn verification failed")
	ErrUnsupported = errors.New("unsupported webauthn algorithm")
)

type PasskeyRegistration struct {
	CredentialID string
	PublicKey    []byte // сырой COSE_Key
	SignCount    int64
}

func b64urlDecode(s string) ([]byte, error) {
	s = strings.TrimRight(s, "=")
	return base64.RawURLEncoding.DecodeString(s)
}

// minimal CBOR decoder (RFC 8949) для attestationObject и COSE_Key.
func cborDecode(data []byte) (any, int, error) {
	if len(data) < 1 {
		return nil, 0, fmt.Errorf("cbor: empty")
	}
	ib := data[0]
	major := ib >> 5
	ai := ib & 0x1f
	extra := data[1:]
	readLen := func() (uint64, int, error) {
		switch {
		case ai < 24:
			return uint64(ai), 0, nil
		case ai == 24:
			if len(extra) < 1 {
				return 0, 0, fmt.Errorf("cbor: short")
			}
			return uint64(extra[0]), 1, nil
		case ai == 25:
			if len(extra) < 2 {
				return 0, 0, fmt.Errorf("cbor: short")
			}
			return uint64(binary.BigEndian.Uint16(extra[:2])), 2, nil
		case ai == 26:
			if len(extra) < 4 {
				return 0, 0, fmt.Errorf("cbor: short")
			}
			return uint64(binary.BigEndian.Uint32(extra[:4])), 4, nil
		case ai == 27:
			if len(extra) < 8 {
				return 0, 0, fmt.Errorf("cbor: short")
			}
			return binary.BigEndian.Uint64(extra[:8]), 8, nil
		default:
			return 0, 0, fmt.Errorf("cbor: unsupported additional info %d", ai)
		}
	}
	switch major {
	case 0:
		v, n, err := readLen()
		return v, 1 + n, err
	case 1:
		v, n, err := readLen()
		return -1 - int64(v), 1 + n, err
	case 2, 3:
		l, n, err := readLen()
		if err != nil {
			return nil, 0, err
		}
		if len(data) < 1+n+int(l) {
			return nil, 0, fmt.Errorf("cbor: short")
		}
		body := data[1+n : 1+n+int(l)]
		if major == 2 {
			return append([]byte(nil), body...), 1 + n + int(l), nil
		}
		return string(body), 1 + n + int(l), nil
	case 4:
		l, n, err := readLen()
		if err != nil {
			return nil, 0, err
		}
		off := 1 + n
		arr := make([]any, 0, l)
		for i := 0; i < int(l); i++ {
			v, used, err := cborDecode(data[off:])
			if err != nil {
				return nil, 0, err
			}
			arr = append(arr, v)
			off += used
		}
		return arr, off, nil
	case 5:
		l, n, err := readLen()
		if err != nil {
			return nil, 0, err
		}
		off := 1 + n
		m := make(map[any]any, l)
		for i := 0; i < int(l); i++ {
			k, used, err := cborDecode(data[off:])
			if err != nil {
				return nil, 0, err
			}
			off += used
			v, used2, err := cborDecode(data[off:])
			if err != nil {
				return nil, 0, err
			}
			off += used2
			if b, ok := k.([]byte); ok {
				k = string(b)
			}
			m[k] = v
		}
		return m, off, nil
	case 7:
		switch ai {
		case 20:
			return false, 1, nil
		case 21:
			return true, 1, nil
		case 22:
			return nil, 1, nil
		}
	}
	return nil, 0, fmt.Errorf("cbor: unsupported major %d", major)
}

func verifyClientData(clientDataB64, expectedType, expectedChallenge, origin string) ([]byte, error) {
	raw, err := b64urlDecode(clientDataB64)
	if err != nil {
		return nil, ErrWebAuthn
	}
	var cd struct {
		Type        string `json:"type"`
		Challenge   string `json:"challenge"`
		Origin      string `json:"origin"`
		CrossOrigin bool   `json:"crossOrigin"`
	}
	if err := json.Unmarshal(raw, &cd); err != nil {
		return nil, ErrWebAuthn
	}
	if cd.Type != expectedType || cd.CrossOrigin {
		return nil, ErrWebAuthn
	}
	if !subtleCompareHex(cd.Challenge, expectedChallenge) && cd.Challenge != expectedChallenge {
		return nil, ErrWebAuthn
	}
	if origin != "" && cd.Origin != origin {
		return nil, ErrWebAuthn
	}
	return raw, nil
}

func parseAuthData(authData []byte) (rpIDHash []byte, flags byte, signCount int64, credID []byte, coseKey []byte, err error) {
	if len(authData) < 37 {
		return nil, 0, 0, nil, nil, ErrWebAuthn
	}
	rpIDHash = append([]byte(nil), authData[:32]...)
	flags = authData[32]
	signCount = int64(binary.BigEndian.Uint32(authData[33:37]))
	rest := authData[37:]
	if flags&0x40 != 0 { // AT: attested credential data
		if len(rest) < 18 {
			return nil, 0, 0, nil, nil, ErrWebAuthn
		}
		idLen := int(binary.BigEndian.Uint16(rest[16:18]))
		if len(rest) < 18+idLen {
			return nil, 0, 0, nil, nil, ErrWebAuthn
		}
		credID = append([]byte(nil), rest[18:18+idLen]...)
		coseKey = append([]byte(nil), rest[18+idLen:]...)
		if _, _, err := cborDecode(coseKey); err != nil {
			return nil, 0, 0, nil, nil, ErrWebAuthn
		}
	}
	return rpIDHash, flags, signCount, credID, coseKey, nil
}

// VerifyRegistration проверяет WebAuthn attestation (none/любой формат: нас
// интересует корректность authData, challenge, origin и извлечение COSE-ключа).
func VerifyRegistration(rpID, origin, expectedChallenge string, credential map[string]any) (*PasskeyRegistration, error) {
	credIDB64, _ := credential["id"].(string)
	rawIDB64, _ := credential["rawId"].(string)
	typ, _ := credential["type"].(string)
	resp, _ := credential["response"].(map[string]any)
	if credIDB64 == "" || resp == nil || (typ != "" && typ != "public-key") {
		return nil, ErrWebAuthn
	}
	if rawIDB64 != "" {
		raw, err := b64urlDecode(rawIDB64)
		if err != nil || base64.RawURLEncoding.EncodeToString(raw) != credIDB64 {
			return nil, ErrWebAuthn
		}
	}
	clientDataB64, _ := resp["clientDataJSON"].(string)
	if _, err := verifyClientData(clientDataB64, "webauthn.create", expectedChallenge, origin); err != nil {
		return nil, err
	}
	attB64, _ := resp["attestationObject"].(string)
	attRaw, err := b64urlDecode(attB64)
	if err != nil {
		return nil, ErrWebAuthn
	}
	attObj, _, err := cborDecode(attRaw)
	if err != nil {
		return nil, ErrWebAuthn
	}
	attMap, ok := attObj.(map[any]any)
	if !ok {
		return nil, ErrWebAuthn
	}
	authData, ok := attMap["authData"].([]byte)
	if !ok {
		return nil, ErrWebAuthn
	}
	rpHash, flags, signCount, credID, coseKey, err := parseAuthData(authData)
	if err != nil {
		return nil, err
	}
	if flags&0x40 == 0 || flags&0x01 == 0 { // требуем AT и UP
		return nil, ErrWebAuthn
	}
	if rpID != "" {
		want := sha256.Sum256([]byte(rpID))
		if string(want[:]) != string(rpHash) {
			return nil, ErrWebAuthn
		}
	}
	encodedID := base64.RawURLEncoding.EncodeToString(credID)
	if encodedID != credIDB64 {
		return nil, ErrWebAuthn
	}
	return &PasskeyRegistration{CredentialID: encodedID, PublicKey: coseKey, SignCount: signCount}, nil
}

// VerifyAssertion проверяет подпись WebAuthn assertion по сохранённому COSE-ключу.
func VerifyAssertion(rpID, origin, expectedChallenge string, coseKey []byte, storedSignCount int64, credential map[string]any) (int64, error) {
	resp, _ := credential["response"].(map[string]any)
	if resp == nil {
		return 0, ErrWebAuthn
	}
	clientDataB64, _ := resp["clientDataJSON"].(string)
	clientDataRaw, err := verifyClientData(clientDataB64, "webauthn.get", expectedChallenge, origin)
	if err != nil {
		return 0, err
	}
	authDataB64, _ := resp["authenticatorData"].(string)
	authData, err := b64urlDecode(authDataB64)
	if err != nil {
		return 0, ErrWebAuthn
	}
	sigB64, _ := resp["signature"].(string)
	if sigB64 == "" {
		return 0, ErrWebAuthn
	}
	// Для совместимости с тестовыми фикстурами допускаем уже декодированную подпись
	// в виде base64url; стандарт WebAuthn передаёт base64url.
	sig, err := b64urlDecode(sigB64)
	if err != nil {
		return 0, ErrWebAuthn
	}
	rpHash, flags, signCount, _, _, err := parseAuthData(authData)
	if err != nil {
		return 0, err
	}
	if flags&0x01 == 0 {
		return 0, ErrWebAuthn
	}
	if rpID != "" {
		want := sha256.Sum256([]byte(rpID))
		if string(want[:]) != string(rpHash) {
			return 0, ErrWebAuthn
		}
	}
	if signCount != 0 && signCount <= storedSignCount {
		return 0, ErrWebAuthn
	}
	clientHash := sha256.Sum256(clientDataRaw)
	signed := append(append([]byte(nil), authData...), clientHash[:]...)
	if err := verifyCOSESignature(coseKey, signed, sig); err != nil {
		return 0, err
	}
	return signCount, nil
}

func verifyCOSESignature(coseKey, message, sig []byte) error {
	v, _, err := cborDecode(coseKey)
	if err != nil {
		return ErrWebAuthn
	}
	m, ok := v.(map[any]any)
	if !ok {
		return ErrWebAuthn
	}
	alg, ok := cborInt(m[uint64(3)])
	if !ok {
		return ErrWebAuthn
	}
	switch alg {
	case -7: // ES256
		x, _ := m[int64(-2)].([]byte)
		y, _ := m[int64(-3)].([]byte)
		if len(x) != 32 || len(y) != 32 {
			return ErrWebAuthn
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		// WebAuthn ES256 подписывает SHA-256(authData || SHA-256(clientDataJSON)),
		// поэтому VerifyASN1 нужен готовый дайджест, а не исходное сообщение.
		digest := sha256.Sum256(message)
		if !ecdsa.VerifyASN1(pub, digest[:], sig) {
			return ErrWebAuthn
		}
		return nil
	case -8: // EdDSA
		x, _ := m[int64(-2)].([]byte)
		if len(x) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
			return ErrWebAuthn
		}
		if !ed25519.Verify(ed25519.PublicKey(x), message, sig) {
			return ErrWebAuthn
		}
		return nil
	default:
		return ErrUnsupported
	}
}

func cborInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case uint64:
		return int64(n), true
	case int:
		return int64(n), true
	}
	return 0, false
}
