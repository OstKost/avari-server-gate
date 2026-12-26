// Package auth реализует проверку JWT, Telegram initData и WebAuthn.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalidToken = errors.New("invalid token")
	ErrExpiredToken = errors.New("token expired")
)

type Claims struct {
	Sub      string `json:"sub"`
	Role     string `json:"role,omitempty"`
	Sid      string `json:"sid,omitempty"`
	FamilyID string `json:"family_id,omitempty"`
	AuthTime int64  `json:"auth_time,omitempty"`
	Type     string `json:"typ"`
	JTI      string `json:"jti"`
	Iat      int64  `json:"iat"`
	Exp      int64  `json:"exp"`
}

type JWT struct {
	key []byte
}

func NewJWT(key []byte) *JWT {
	return &JWT{key: append([]byte(nil), key...)}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (j *JWT) Sign(c Claims) (string, error) {
	header := b64([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	signing := header + "." + b64(payload)
	mac := hmac.New(sha256.New, j.key)
	mac.Write([]byte(signing))
	return signing + "." + b64(mac.Sum(nil)), nil
}

func (j *JWT) Parse(token string) (*Claims, error) {
	return j.ParseAt(token, time.Now())
}

func (j *JWT) ParseAt(token string, now time.Time) (*Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, ErrInvalidToken
	}
	headerRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var hdr struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerRaw, &hdr); err != nil || hdr.Alg != "HS256" {
		return nil, ErrInvalidToken
	}
	mac := hmac.New(sha256.New, j.key)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	want := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || subtle.ConstantTimeCompare(want, got) != 1 {
		return nil, ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, ErrInvalidToken
	}
	var c Claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return nil, ErrInvalidToken
	}
	if c.Sub == "" || c.JTI == "" || c.Type == "" || c.Exp == 0 {
		return nil, ErrInvalidToken
	}
	if now.Unix() >= c.Exp {
		return nil, ErrExpiredToken
	}
	return &c, nil
}
