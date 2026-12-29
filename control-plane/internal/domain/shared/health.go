package shared

import (
	"context"
	"time"

	"avari-control-plane/internal/store"
)

// NodeHealthUsable reports whether a node may participate in routing: fully
// healthy or partially available (degraded).
func NodeHealthUsable(health string) bool {
	return health == "healthy" || health == "degraded"
}

func EffectiveHealthFor(node store.Node, diag *store.NodeDiagnostic) string {
	health := node.Health
	if health == "" {
		health = "unknown"
	}
	if diag == nil {
		return health
	}
	switch diag.Verdict {
	case "blocked":
		return "unhealthy"
	case "degraded":
		return "degraded"
	case "available":
		if health == "unknown" || health == "degraded" {
			return "healthy"
		}
	}
	return health
}

func EffectiveCheckedAt(node store.Node, diag *store.NodeDiagnostic) *time.Time {
	at := node.LastCheckedAt
	if diag != nil && (at == nil || diag.CheckedAt.After(*at)) {
		t := diag.CheckedAt
		at = &t
	}
	return at
}

// ApplyEffectiveNodeList applies the final diagnostic status to a copy of the
// node list: user paths see only the result, without block_type.
func ApplyEffectiveNodeList(ctx context.Context, st store.Store, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	diags, err := st.ListNodeDiagnostics(ctx)
	if err != nil || len(diags) == 0 {
		return nodes
	}
	byNode := make(map[string]*store.NodeDiagnostic, len(diags))
	for i := range diags {
		byNode[diags[i].NodeID] = &diags[i]
	}
	out := make([]store.NodeWithCapabilities, len(nodes))
	copy(out, nodes)
	for i := range out {
		d := byNode[out[i].Node.ID]
		if d == nil {
			continue
		}
		out[i].Node.Health = EffectiveHealthFor(out[i].Node, d)
		if at := EffectiveCheckedAt(out[i].Node, d); at != nil {
			out[i].Node.LastCheckedAt = at
		}
	}
	return out
}

func (r *Runtime) EffectiveNodeList(ctx context.Context, nodes []store.NodeWithCapabilities) []store.NodeWithCapabilities {
	return ApplyEffectiveNodeList(ctx, r.DB(), nodes)
}
