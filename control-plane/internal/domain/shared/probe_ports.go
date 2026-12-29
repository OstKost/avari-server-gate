package shared

import "fmt"

// NormalizeProbeTCPPorts валидирует per-node список TCP-портов, сохраняя
// tri-state: nil = глобальный fallback, непустой указатель на [] = явный пустой.
func NormalizeProbeTCPPorts(in *[]int) (*[]int, error) {
	if in == nil {
		return nil, nil
	}
	seen := map[int]bool{}
	out := make([]int, 0, len(*in))
	for _, port := range *in {
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("probe_tcp_ports must contain ports 1..65535")
		}
		if seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, port)
	}
	return &out, nil
}
