package sys

import "encoding/base64"

// ValidBase64Key32 reports whether key is the canonical padded base64 form of
// exactly 32 bytes. WireGuard/AmneziaWG keys and shared protocol key material
// use this representation.
func ValidBase64Key32(key string) bool {
	raw, err := base64.StdEncoding.Strict().DecodeString(key)
	return err == nil && len(raw) == 32 && base64.StdEncoding.EncodeToString(raw) == key
}
