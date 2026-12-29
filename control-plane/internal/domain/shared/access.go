package shared

import (
	"context"

	"avari-control-plane/internal/store"
)

// LoadAccessibleNodeIDs returns the union of nodes granted by the user's
// groups. Administrators bypass group checks and get a nil set.
func LoadAccessibleNodeIDs(ctx context.Context, st store.Store, user *store.User) (map[string]struct{}, error) {
	if user != nil && user.Role == "admin" {
		return nil, nil
	}
	ids, err := st.ListUserAccessNodeIDs(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out, nil
}

// NodeVisibleToUser enforces the single server-access rule: admins use all
// nodes, ordinary users use only nodes granted by their groups. admin_only
// stays an administrator-only system flag; billing exclusivity no longer
// participates in access checks.
func NodeVisibleToUser(user *store.User, node *store.Node, accessible map[string]struct{}) bool {
	if user != nil && user.Role == "admin" {
		return true
	}
	if node == nil || node.AdminOnly || user == nil {
		return false
	}
	_, ok := accessible[node.ID]
	return ok
}

// FilterNodesForUser applies NodeVisibleToUser to a node list.
func FilterNodesForUser(user *store.User, nodes []store.NodeWithCapabilities, accessible map[string]struct{}) []store.NodeWithCapabilities {
	out := make([]store.NodeWithCapabilities, 0, len(nodes))
	for i := range nodes {
		if NodeVisibleToUser(user, &nodes[i].Node, accessible) {
			out = append(out, nodes[i])
		}
	}
	return out
}
