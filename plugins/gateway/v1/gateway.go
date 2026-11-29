// Package v1 defines the operations used by the local route reconciler.
package v1

import (
	"context"
	"time"
)

type Gateway interface {
	// Apply creates or updates the owned route and checks the effective target.
	Apply(ctx context.Context, providerID, alias, deploymentID, modelName string) error
	// Remove succeeds once the provider ID is absent.
	Remove(ctx context.Context, providerID, alias string) error
}

type Keys interface {
	Issue(ctx context.Context, id, project string, aliases []string, ttlSeconds int) (secret string, expires time.Time, err error)
	Revoke(ctx context.Context, id, project string) error
}

type Publisher interface {
	Gateway
	Matches(ctx context.Context, providerID, alias, deploymentID, modelName string) (bool, error)
	Probe(ctx context.Context, alias string) error
}
