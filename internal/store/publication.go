package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	gatewayv1 "github.com/ThomasHeinThura/gridhelm/plugins/gateway/v1"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/jackc/pgx/v5"
)

// Publish reserves the candidate and keeps the last verified replica until cutover and drain.
func (s Store) Publish(ctx context.Context, alias, deployment string) (Route, error) {
	if !DeploymentName.MatchString(alias) || strings.HasPrefix(alias, "gh-probe-") || !DeploymentName.MatchString(deployment) {
		return Route{}, ErrConflict
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Route{}, err
	}
	defer tx.Rollback(ctx)
	id, err := readyTarget(ctx, tx, deployment)
	if err != nil {
		return Route{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO local_routes(alias,deployment_id,publication,candidate_id)
 VALUES($1,$2,true,gen_random_uuid()) ON CONFLICT(alias) DO UPDATE SET deployment_id=excluded.deployment_id,
 publication=true, candidate_id=excluded.candidate_id, reverting=false, state='pending',detail='',next_check=now(),removing=false,
 provider_id=CASE WHEN local_routes.state='removed' THEN excluded.provider_id ELSE local_routes.provider_id END
 WHERE local_routes.state='removed' OR (NOT local_routes.removing AND local_routes.candidate_id IS NULL
 AND (local_routes.verified_id IS DISTINCT FROM excluded.deployment_id OR local_routes.state='rejected')
 AND (local_routes.publication OR local_routes.deployment_id=excluded.deployment_id))`, alias, id)
	if err != nil {
		return Route{}, err
	}
	r, err := readRoute(tx.QueryRow(ctx, "SELECT "+routeFields+" FROM local_routes WHERE alias=$1 AND deployment_id=$2 AND publication AND NOT removing", alias, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Route{}, ErrConflict
	}
	if err != nil {
		return Route{}, err
	}
	return r, tx.Commit(ctx)
}
func readyTarget(ctx context.Context, tx pgx.Tx, deployment string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT d.id::text FROM deployments d JOIN docker_workers w ON w.node=d.node
 WHERE d.name=$1 AND d.candidate_attempt_id IS NULL AND NOT d.stopping AND d.state='ready'
 AND w.sampled_at>=clock_timestamp()-interval '30 seconds' FOR UPDATE OF d`, deployment).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: a ready local deployment is required", ErrConflict)
	}
	return id, err
}

type publication struct {
	alias, id, desired, verified, candidate, previousState string
	removing, reverting                                    bool
}

// The transaction owns the route row. An interrupted write is retried using its persisted IDs.
func (p publication) reconcile(ctx context.Context, tx pgx.Tx, g gatewayv1.Publisher) error {
	candidateAlias := "gh-probe-" + p.candidate
	var err error
	state, detail := "published", ""
	verified := p.verified
	desired := p.desired
	candidate := p.candidate
	record := false
	switch {
	case p.removing:
		if candidate != "" {
			err = g.Remove(ctx, candidate, candidateAlias)
		}
		if err == nil {
			err = g.Remove(ctx, p.id, p.alias)
		}
		if err == nil {
			record = verified != ""
			verified = ""
			candidate = ""
			state = "removed"
		}
	case p.reverting:
		if verified == "" {
			err = g.Remove(ctx, p.id, p.alias)
		} else {
			err = g.Apply(ctx, p.id, p.alias, verified, docker.Profile)
			if err == nil {
				err = g.Probe(ctx, p.alias)
			}
		}
		if err == nil {
			err = g.Remove(ctx, candidate, candidateAlias)
		}
		if err == nil {
			if verified == "" {
				state = "rejected"
				detail = "candidate failed activation; route withdrawn"
			} else {
				desired = verified
				detail = "candidate failed activation; previous routing restored"
			}
			candidate = ""
			p.reverting = false
		}
	case candidate != "":
		if err = g.Apply(ctx, candidate, candidateAlias, desired, docker.Profile); err == nil {
			err = g.Probe(ctx, candidateAlias)
		}
		if err == nil {
			err = g.Apply(ctx, p.id, p.alias, desired, docker.Profile)
		}
		if err == nil {
			err = g.Probe(ctx, p.alias)
		}
		if err == nil {
			err = g.Remove(ctx, candidate, candidateAlias)
		}
		if err == nil {
			record = true
			verified = desired
			candidate = ""
		} else {
			p.reverting = true
		}
	default:
		var matches bool
		matches, err = g.Matches(ctx, p.id, p.alias, verified, docker.Profile)
		if err == nil && !matches {
			err = g.Apply(ctx, p.id, p.alias, verified, docker.Profile)
		}
		if err == nil && (!matches || p.previousState != "published") {
			err = g.Probe(ctx, p.alias)
		}
	}
	delay := 30
	if err != nil {
		state = "degraded"
		detail = err.Error()
		delay = 2
	}
	if record {
		if _, err := tx.Exec(ctx, "INSERT INTO route_revisions(provider_id,alias,previous_id,deployment_id) VALUES($1,$2,nullif($3,'')::uuid,nullif($4,'')::uuid)", p.id, p.alias, p.verified, verified); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE local_routes SET state=$2, detail=CASE WHEN state='published' AND $2='published' AND $3='' THEN detail ELSE $3 END, next_check=clock_timestamp()+make_interval(secs=>$4), verified_id=nullif($5,'')::uuid,
 candidate_id=nullif($6,'')::uuid,reverting=$7,deployment_id=$8 WHERE alias=$1`, p.alias, state, detail, delay, verified, candidate, p.reverting, desired)
	return err
}
