// Package cpsec содержит криптографические примитивы Control Plane:
// шифрование токенов Gate (AES-256-GCM), хэширование паролей (Argon2id),
// генерацию и хэширование одноразовых кодов/токенов.
package cpsec

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	MinPasswordLength = 6
	MaxPasswordLength = 256
)

var (
	ErrInvalidKey       = errors.New("invalid master key")
	ErrDecryptFailed    = errors.New("decrypt failed")
	ErrUnknownKeyID     = errors.New("unknown key id")
	ErrInvalidHash      = errors.New("invalid password hash")
	ErrPasswordMismatch = errors.New("password mismatch")
	ErrWeakPassword     = errors.New("password must be 6..256 characters with at least one letter and one digit")
)

// ValidatePasswordPolicy enforces the account password policy: 6..256
// characters, at least one letter and at least one digit.
func ValidatePasswordPolicy(password string) error {
	length := utf8.RuneCountInString(password)
	if length < MinPasswordLength || length > MaxPasswordLength {
		return ErrWeakPassword
	}
	hasLetter, hasDigit := false, false
	for _, r := range password {
		if unicode.IsLetter(r) {
			hasLetter = true
		}
		if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return ErrWeakPassword
	}
	return nil
}

// Argon2Params — параметры Argon2id. Значения по умолчанию соответствуют OWASP
// (m=64MiB, t=1, p=4); в тестах могут быть уменьшены.
type Argon2Params struct {
	Memory      uint32
	Iterations  uint32
	Parallelism uint8
	SaltLength  uint32
	KeyLength   uint32
}

func DefaultArgon2Params() Argon2Params {
	return Argon2Params{Memory: 64 * 1024, Iterations: 1, Parallelism: 4, SaltLength: 16, KeyLength: 32}
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return nil, err
	}
	return b, nil
}

// HashPassword возвращает закодированный Argon2id-хэш формата
// $argon2id$v=19$m=...,t=...,p=...$salt$hash.
func HashPassword(password string, p Argon2Params) (string, error) {
	if p.Memory == 0 || p.Iterations == 0 || p.Parallelism == 0 {
		p = DefaultArgon2Params()
	}
	salt, err := randomBytes(int(p.SaltLength))
	if err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, p.KeyLength)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", p.Memory, p.Iterations, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword проверяет пароль по закодированному хэшу constant-time.
func VerifyPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrInvalidHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != 19 {
		return false, ErrInvalidHash
	}
	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false, ErrInvalidHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, ErrInvalidHash
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, ErrInvalidHash
	}
	got := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// RandomToken возвращает URL-safe случайный токен из n байт энтропии.
func RandomToken(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// RandomCode возвращает одноразовый код из алфавита без неоднозначных символов.
func RandomCode(length int) (string, error) {
	if length <= 0 {
		length = 8
	}
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b, err := randomBytes(length)
	if err != nil {
		return "", err
	}
	out := make([]byte, length)
	for i := range out {
		out[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(out), nil
}

// RandomDigits возвращает криптографически стойкий числовой код из digits цифр.
func RandomDigits(digits int) (string, error) {
	if digits <= 0 {
		digits = 6
	}
	out := make([]byte, 0, digits)
	buf := make([]byte, digits*2)
	for len(out) < digits {
		if _, err := io.ReadFull(rand.Reader, buf); err != nil {
			return "", err
		}
		for _, b := range buf {
			if b >= 250 {
				continue
			}
			out = append(out, '0'+b%10)
			if len(out) == digits {
				break
			}
		}
	}
	return string(out), nil
}

// HashToken возвращает SHA-256 (hex) от значения с доменным разделителем.
// Используется для хранения только хэшей одноразовых кодов, refresh jti и initData.
func HashToken(domain, value string) string {
	h := sha256.Sum256([]byte(domain + "\x00" + value))
	return hex.EncodeToString(h[:])
}

// TokenCipher шифрует токены Gate алгоритмом AES-256-GCM.
// AAD = node_id + ":" + token_version (канонически), ключ выбирается по key_id.
type TokenCipher struct {
	keys    map[string][]byte
	primary string
}

// KeyID вычисляет стабильный идентификатор ключа: первые 8 байт SHA-256 (hex).
func KeyID(key []byte) string {
	h := sha256.Sum256(key)
	return hex.EncodeToString(h[:8])
}

// ParseMasterKey принимает 32 сырых байта либо hex/base64 представление 32 байт.
func ParseMasterKey(data []byte) ([]byte, error) {
	trimmed := strings.TrimSpace(string(data))
	if len(data) == 32 {
		return append([]byte(nil), data...), nil
	}
	if len(trimmed) == 64 {
		if b, err := hex.DecodeString(trimmed); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(trimmed); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, ErrInvalidKey
}

// LoadTokenCipher загружает мастер-ключ из файла и (если есть) старые ключи
// из соседних файлов master.key.* для ротации по key_id.
func LoadTokenCipher(masterKeyFile string) (*TokenCipher, error) {
	data, err := os.ReadFile(masterKeyFile)
	if err != nil {
		return nil, err
	}
	primary, err := ParseMasterKey(data)
	if err != nil {
		return nil, err
	}
	c := &TokenCipher{keys: map[string][]byte{}, primary: KeyID(primary)}
	c.keys[KeyID(primary)] = primary
	entries, err := os.ReadDir(filepath.Dir(masterKeyFile))
	if err == nil {
		base := filepath.Base(masterKeyFile)
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || name == base || !strings.HasPrefix(name, base+".") {
				continue
			}
			old, err := os.ReadFile(filepath.Join(filepath.Dir(masterKeyFile), name))
			if err != nil {
				continue
			}
			if k, err := ParseMasterKey(old); err == nil {
				c.keys[KeyID(k)] = k
			}
		}
	}
	return c, nil
}

func NewTokenCipher(keys ...[]byte) (*TokenCipher, error) {
	c := &TokenCipher{keys: map[string][]byte{}}
	for _, k := range keys {
		if len(k) != 32 {
			return nil, ErrInvalidKey
		}
		id := KeyID(k)
		c.keys[id] = append([]byte(nil), k...)
		if c.primary == "" {
			c.primary = id
		}
	}
	if len(c.keys) == 0 {
		return nil, ErrInvalidKey
	}
	return c, nil
}

// PrimaryKeyID возвращает key_id основного ключа (для перешифровки).
func (c *TokenCipher) PrimaryKeyID() string {
	return c.primary
}

// Ciphertext — сериализованный конверт AES-256-GCM.
type Ciphertext struct {
	KeyID      string `json:"key_id"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

func TokenAAD(nodeID string, tokenVersion int) []byte {
	return []byte(fmt.Sprintf("%s:%d", nodeID, tokenVersion))
}

// EncryptToken шифрует токен Gate с AAD node_id + token_version.
func (c *TokenCipher) EncryptToken(nodeID string, tokenVersion int, token string, keyID string) ([]byte, error) {
	var key []byte
	if keyID != "" {
		key = c.keys[keyID]
	} else {
		key = c.keys[c.PrimaryKeyID()]
	}
	if len(key) != 32 {
		return nil, ErrUnknownKeyID
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, []byte(token), TokenAAD(nodeID, tokenVersion))
	env := Ciphertext{KeyID: KeyID(key), Nonce: nonce, Ciphertext: ct}
	return json.Marshal(env)
}

// EncryptData шифрует произвольные данные AES-256-GCM основным ключом с
// заданным AAD. Формат конверта совпадает с токенами Gate (key_id, nonce,
// ciphertext), что позволяет перешифровывать данные при ротации ключей.
func (c *TokenCipher) EncryptData(aad string, plaintext []byte) ([]byte, error) {
	key := c.keys[c.primary]
	if len(key) != 32 {
		return nil, ErrUnknownKeyID
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce, err := randomBytes(gcm.NonceSize())
	if err != nil {
		return nil, err
	}
	ct := gcm.Seal(nil, nonce, plaintext, []byte(aad))
	env := Ciphertext{KeyID: KeyID(key), Nonce: nonce, Ciphertext: ct}
	return json.Marshal(env)
}

// DecryptData расшифровывает данные, созданные EncryptData, проверяя key_id и AAD.
func (c *TokenCipher) DecryptData(aad string, blob []byte) ([]byte, error) {
	var env Ciphertext
	if err := json.Unmarshal(blob, &env); err != nil {
		return nil, ErrDecryptFailed
	}
	key, ok := c.keys[env.KeyID]
	if !ok {
		return nil, ErrUnknownKeyID
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	pt, err := gcm.Open(nil, env.Nonce, env.Ciphertext, []byte(aad))
	if err != nil {
		return nil, ErrDecryptFailed
	}
	return pt, nil
}

// DecryptToken расшифровывает токен, проверяя key_id и AAD.
func (c *TokenCipher) DecryptToken(nodeID string, tokenVersion int, blob []byte) (string, error) {
	var env Ciphertext
	if err := json.Unmarshal(blob, &env); err != nil {
		return "", ErrDecryptFailed
	}
	key, ok := c.keys[env.KeyID]
	if !ok {
		return "", ErrUnknownKeyID
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", ErrDecryptFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrDecryptFailed
	}
	pt, err := gcm.Open(nil, env.Nonce, env.Ciphertext, TokenAAD(nodeID, tokenVersion))
	if err != nil {
		return "", ErrDecryptFailed
	}
	return string(pt), nil
}
