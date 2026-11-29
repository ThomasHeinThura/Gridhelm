package store

import (
	"context"
	"fmt"
	"net/url"
	"regexp"

	"github.com/jackc/pgx/v5"
)

func normalizePolicy(r *DeployRequest) error {
	if r.Mode == "" {
		r.Mode = "always"
	}
	if r.IdleSeconds == 0 {
		r.IdleSeconds = 300
	}
	if r.QueueLimit == 0 {
		r.QueueLimit = 8
	}
	if r.StartupSeconds == 0 {
		r.StartupSeconds = 300
	}
	if (r.Mode != "always" && r.Mode != "on-demand") || r.IdleSeconds < 15 || r.IdleSeconds > 86400 || r.QueueLimit < 1 || r.QueueLimit > 64 || r.StartupSeconds < 5 || r.StartupSeconds > 600 {
		return fmt.Errorf("%w: mode, idle timeout, queue or startup deadline is outside the supported range", ErrConflict)
	}
	return nil
}

// Repeated activation joins the same generation until the worker confirms idle again.
func (s Store) Activate(ctx context.Context, name, node, id string, generation int64) (Deployment, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Deployment{}, err
	}
	defer tx.Rollback(ctx)
	var current string
	err = tx.QueryRow(ctx, `SELECT d.name FROM deployments d JOIN docker_workers w ON d.node=w.node
 WHERE (d.name=$1 OR (d.node=$2 AND d.id::text=$3 AND d.generation=$4))
 AND d.mode='on-demand' AND NOT d.stopping AND d.state<>'stopped'
 AND w.sampled_at>clock_timestamp()-interval '30 seconds' FOR UPDATE OF d`, name, node, id, generation).Scan(&current)
	if err != nil {
		return Deployment{}, err
	}
	if err = recordOperator(ctx, tx); err != nil {
		return Deployment{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE deployments SET active=true,generation=generation+1,state='pending',detail='' WHERE name=$1 AND (NOT active OR state IN ('failed','idle','draining') OR $2)`, current, node != "")
	if err != nil {
		return Deployment{}, err
	}
	d, err := readDeployment(tx.QueryRow(ctx, deploymentByName, current))
	if err != nil {
		return d, err
	}
	return d, tx.Commit(ctx)
}

var proxyHost = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// The gateway adapter falls back to the existing direct engine address for always-on rows.
func (s Store) ActivationTarget(ctx context.Context, id string) (string, string, error) {
	var mode, base, key string
	err := s.Pool.QueryRow(ctx, "SELECT d.mode,w.activation_endpoint,d.activation_key FROM deployments d JOIN docker_workers w ON d.node=w.node WHERE d.id=$1", id).Scan(&mode, &base, &key)
	if err == pgx.ErrNoRows {
		return "", "", err
	}
	if err != nil || mode != "on-demand" {
		return "", "", err
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || u.Port() != "11435" || !proxyHost.MatchString(u.Hostname()) || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || key == "" {
		return "", "", fmt.Errorf("worker proxy is unavailable")
	}
	return base + "/deployments/" + id + "/v1", key, nil
}
