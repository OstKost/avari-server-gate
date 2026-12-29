package store

import (
	"context"
	"time"
)

// AccessGroup is a named set of nodes granted to its members. Groups never
// grant administrative permissions; system role admin is checked separately.
type AccessGroup struct {
	ID          string
	Name        string
	Description string
	Revision    int64
	NodeIDs     []string
	UserIDs     []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// AccessGroupStore owns server access groups and memberships.
type AccessGroupStore interface {
	ListAccessGroups(ctx context.Context) ([]AccessGroup, error)
	GetAccessGroup(ctx context.Context, id string) (*AccessGroup, error)
	CreateAccessGroup(ctx context.Context, g *AccessGroup) error
	UpdateAccessGroup(ctx context.Context, g *AccessGroup, expectedRevision int64) error
	DeleteAccessGroup(ctx context.Context, id string, expectedRevision int64) error
	ReplaceAccessGroupNodes(ctx context.Context, groupID string, nodeIDs []string, now time.Time) error
	ReplaceAccessGroupUsers(ctx context.Context, groupID string, userIDs []string, now time.Time) error
	AddUserAccessGroups(ctx context.Context, userID string, groupIDs []string, now time.Time) error
	SetUserAccessGroups(ctx context.Context, userID string, groupIDs []string, now time.Time) error
	ListUserAccessNodeIDs(ctx context.Context, userID string) ([]string, error)
}
