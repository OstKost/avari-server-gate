package sys

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestValidBase64Key32(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i + 1)
	}
	canonical := base64.StdEncoding.EncodeToString(raw)
	if !ValidBase64Key32(canonical) {
		t.Fatalf("canonical 32-byte key rejected: %q", canonical)
	}
	cases := []string{
		"",
		base64.StdEncoding.EncodeToString(raw[:31]),
		base64.StdEncoding.EncodeToString(append(append([]byte{}, raw...), 1)),
		strings.TrimRight(canonical, "="),
		canonical[:len(canonical)-1] + "!",
	}
	for _, candidate := range cases {
		if ValidBase64Key32(candidate) {
			t.Fatalf("invalid key accepted: %q", candidate)
		}
	}
}
