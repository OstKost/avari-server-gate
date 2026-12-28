// Package testutil содержит тестовые векторы WebAuthn (только для тестов;
// использует фиктивные идентификаторы и эфемерные ключи).
package testutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"sort"
)

var b64 = base64.RawURLEncoding

func cborHead(major byte, n uint64) []byte {
	m := major << 5
	switch {
	case n < 24:
		return []byte{m | byte(n)}
	case n <= 0xff:
		return []byte{m | 24, byte(n)}
	case n <= 0xffff:
		b := []byte{m | 25, 0, 0}
		binary.BigEndian.PutUint16(b[1:], uint16(n))
		return b
	case n <= 0xffffffff:
		b := []byte{m | 26, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(b[1:], uint32(n))
		return b
	default:
		b := []byte{m | 27, 0, 0, 0, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint64(b[1:], n)
		return b
	}
}

func cborMarshal(v any) []byte {
	switch x := v.(type) {
	case int:
		if x >= 0 {
			return cborHead(0, uint64(x))
		}
		return cborHead(1, uint64(-1-x))
	case uint64:
		return cborHead(0, x)
	case []byte:
		return append(cborHead(2, uint64(len(x))), x...)
	case string:
		return append(cborHead(3, uint64(len(x))), []byte(x)...)
	case []any:
		out := cborHead(4, uint64(len(x)))
		for _, e := range x {
			out = append(out, cborMarshal(e)...)
		}
		return out
	case map[string]any:
		out := cborHead(5, uint64(len(x)))
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, cborMarshal(k)...)
			out = append(out, cborMarshal(x[k])...)
		}
		return out
	case map[int]any:
		out := cborHead(5, uint64(len(x)))
		keys := make([]int, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		for _, k := range keys {
			out = append(out, cborMarshal(k)...)
			out = append(out, cborMarshal(x[k])...)
		}
		return out
	case bool:
		if x {
			return []byte{0xf5}
		}
		return []byte{0xf4}
	case nil:
		return []byte{0xf6}
	default:
		panic("unsupported cbor type")
	}
}

type Credential struct {
	CredentialID string
	PrivateKey   *ecdsa.PrivateKey
	COSEKey      []byte
}

func NewCredential() (*Credential, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	x := make([]byte, 32)
	y := make([]byte, 32)
	priv.X.FillBytes(x)
	priv.Y.FillBytes(y)
	cose := cborMarshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	return &Credential{CredentialID: b64.EncodeToString(id), PrivateKey: priv, COSEKey: cose}, nil
}

type AuthDataOpts struct {
	RPID      string
	Flags     byte
	SignCount uint32
	CredID    []byte
	COSEKey   []byte
	IncludeAT bool
	AAGUID    [16]byte
}

func BuildAuthData(o AuthDataOpts) []byte {
	h := sha256.Sum256([]byte(o.RPID))
	out := append([]byte(nil), h[:]...)
	out = append(out, o.Flags)
	var sc [4]byte
	binary.BigEndian.PutUint32(sc[:], o.SignCount)
	out = append(out, sc[:]...)
	if o.IncludeAT || o.Flags&0x40 != 0 {
		out = append(out, o.AAGUID[:]...)
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(len(o.CredID)))
		out = append(out, l[:]...)
		out = append(out, o.CredID...)
		out = append(out, o.COSEKey...)
	}
	return out
}

func clientData(typ, challenge, origin string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return b
}

// RegistrationCredential возвращает WebAuthn attestation JSON (map) для
// POST .../passkey/register/verify.
func RegistrationCredential(c *Credential, rpid, origin, challenge string) map[string]any {
	idRaw, _ := b64.DecodeString(c.CredentialID)
	authData := BuildAuthData(AuthDataOpts{RPID: rpid, Flags: 0x41, SignCount: 1, CredID: idRaw, COSEKey: c.COSEKey, IncludeAT: true})
	att := cborMarshal(map[string]any{
		"fmt":      "none",
		"attStmt":  map[string]any{},
		"authData": authData,
	})
	return map[string]any{
		"id":    c.CredentialID,
		"rawId": c.CredentialID,
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(clientData("webauthn.create", challenge, origin)),
			"attestationObject": b64.EncodeToString(att),
		},
	}
}

// AssertionCredential возвращает WebAuthn assertion JSON для входа/step-up.
func AssertionCredential(c *Credential, rpid, origin, challenge string, signCount uint32) map[string]any {
	authData := BuildAuthData(AuthDataOpts{RPID: rpid, Flags: 0x01, SignCount: signCount})
	cd := clientData("webauthn.get", challenge, origin)
	h := sha256.Sum256(cd)
	msg := append(append([]byte(nil), authData...), h[:]...)
	// WebAuthn ES256 подписывает SHA-256(authData || SHA-256(clientDataJSON)).
	signedHash := sha256.Sum256(msg)
	sig, _ := ecdsa.SignASN1(rand.Reader, c.PrivateKey, signedHash[:])
	return map[string]any{
		"id":    c.CredentialID,
		"rawId": c.CredentialID,
		"type":  "public-key",
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(authData),
			"signature":         b64.EncodeToString(sig),
		},
	}
}
