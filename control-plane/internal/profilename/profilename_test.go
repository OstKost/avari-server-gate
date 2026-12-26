package profilename

import "testing"

func TestBaseDeviceAndNodeCodes(t *testing.T) {
	cases := []struct {
		node, proto, route, label, want string
	}{
		{"Rivendell", "awg", "direct", "Телефон", "rv-awg-d-ph"},
		{"Bree", "hy2", "cascade", "Ноутбук", "br-hy2-c-lt"},
		{"Narsil", "mieru", "direct", "ПК", "ns-mi-d-pc"},
		{"Angmar", "awg", "direct", "Планшет", "ag-awg-d-tb"},
		{"Isengard", "hy2", "cascade", "Роутер", "is-hy2-c-rt"},
		{"Mithlond", "awg", "direct", "TV", "mt-awg-d-tv"},
		{"Custom-Node", "hy2", "direct", "", "cu-hy2-d-pc"},
	}
	for _, tc := range cases {
		if got := Base(tc.node, tc.proto, tc.route, tc.label); got != tc.want {
			t.Fatalf("Base(%q,%q,%q,%q) = %q, want %q", tc.node, tc.proto, tc.route, tc.label, got, tc.want)
		}
	}
}

func TestNextSequenceAndValidation(t *testing.T) {
	base := Base("Bree", "awg", "direct", "Ноутбук")
	if got := Next(nil, base); got != "br-awg-d-lt01" {
		t.Fatalf("empty next = %q", got)
	}
	existing := []string{"br-awg-d-lt01", "br-awg-d-lt02", "other-name"}
	if got := Next(existing, base); got != "br-awg-d-lt03" {
		t.Fatalf("next = %q", got)
	}
	for _, n := range []string{"br-awg-d-lt01", "br-awg-d-lt99", "rv-hy2-c-rt100"} {
		if !Valid(n) {
			t.Fatalf("%q must be valid", n)
		}
	}
	for _, n := range []string{"Bree-NL-AWG-Direct-Laptop", "br-awg-d-lt01-x", "br-awg-c-unknown01"} {
		if Valid(n) {
			t.Fatalf("%q must be invalid", n)
		}
	}
}
