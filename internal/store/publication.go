package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	gatewayv1 "github.com/ThomasHeinThura/gridhelm/plugins/gateway/v1"
	"github.com/jackc/pgx/v5"
)

// Publish reserves the candidate and keeps the last verified replica until cutover and drain.
func (s Store) Publish(ctx context.Context, alias, deployment string) (Route, error) {
	return s.publish(ctx, alias, deployment, "", Actor{})
}

func (s Store) PublishProject(ctx context.Context, project string, actor Actor, alias, deployment string) (Route, error) {
	if project == "" {
		return Route{}, ErrForbidden
	}
	return s.publish(ctx, alias, deployment, project, actor)
}

func (s Store) publish(ctx context.Context, alias, deployment, project string, actor Actor) (Route, error) {
	if !DeploymentName.MatchString(alias) || strings.HasPrefix(alias, "gh-probe-") || !DeploymentName.MatchString(deployment) {
		return Route{}, ErrConflict
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Route{}, err
	}
	defer tx.Rollback(ctx)
	if project != "" {
		if err := requireProjectOperator(ctx, tx, project, actor); err != nil {
			return Route{}, err
		}
	}
	id, err := readyTarget(ctx, tx, deployment, project)
	if err != nil {
		return Route{}, err
	}
	if project != "" {
		if err := requireExclusiveRoute(ctx, tx, alias, project); err != nil {
			return Route{}, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO local_routes(alias,deployment_id,publication,candidate_id,owner_project)
 VALUES($1,$2,true,gen_random_uuid(),nullif($3,'')) ON CONFLICT(alias) DO UPDATE SET deployment_id=excluded.deployment_id,
 publication=true, candidate_id=excluded.candidate_id, reverting=false, state='pending',detail='',next_check=now(),removing=false,
 owner_project=excluded.owner_project,
 provider_id=CASE WHEN local_routes.state='removed' THEN excluded.provider_id ELSE local_routes.provider_id END
 WHERE (local_routes.state='removed' AND $3='') OR (NOT local_routes.removing AND local_routes.candidate_id IS NULL
 AND (local_routes.owner_project IS NULL OR local_routes.owner_project=$3)
 AND (local_routes.verified_id IS DISTINCT FROM excluded.deployment_id OR local_routes.state='rejected'
 OR local_routes.owner_project IS DISTINCT FROM excluded.owner_project)
 AND (local_routes.publication OR local_routes.deployment_id=excluded.deployment_id))`, alias, id, project)
	if err != nil {
		return Route{}, err
	}
	r, err := readRoute(tx.QueryRow(ctx, "SELECT "+routeFields+" FROM local_routes WHERE alias=$1 AND deployment_id=$2 AND publication AND NOT removing AND coalesce(owner_project,'')=$3", alias, id, project))
	if errors.Is(err, pgx.ErrNoRows) {
		return Route{}, ErrConflict
	}
	if err != nil {
		return Route{}, err
	}
	return r, tx.Commit(ctx)
}
func requireExclusiveRoute(ctx context.Context, tx pgx.Tx, alias, project string) error {
	var provider string
	err := tx.QueryRow(ctx, `SELECT r.provider_id::text FROM local_routes r JOIN project_routes g USING(provider_id)
		WHERE r.alias=$1 AND g.project=$2 AND r.publication AND r.verified_id IS NOT NULL AND NOT r.removing
		AND coalesce(r.owner_project,$2)=$2 FOR UPDATE OF r`, alias, project).Scan(&provider)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	var shared bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM project_routes WHERE provider_id=$1 AND project<>$2)
		OR EXISTS(SELECT FROM project_keys WHERE $3=ANY(aliases) AND project<>$2 AND state<>'revoked'
		 AND expires_at>clock_timestamp())`, provider, project, alias).Scan(&shared)
	if err == nil && shared {
		return fmt.Errorf("%w: publication requires an exclusive project alias", ErrConflict)
	}
	return err
}

func readyTarget(ctx context.Context, tx pgx.Tx, deployment, project string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT d.id::text FROM deployments d JOIN docker_workers w ON w.node=d.node
 WHERE d.name=$1 AND NOT d.stopping AND d.state='ready' AND w.sampled_at>=clock_timestamp()-interval '30 seconds'
 AND (d.candidate_attempt_id IS NULL OR ($2<>'' AND w.supports_lora_serving AND d.profile_revision=$3 AND EXISTS(
	SELECT FROM training_attempts a JOIN training_jobs j ON j.id=a.job_id
	WHERE a.id=d.candidate_attempt_id AND a.node=d.node AND j.project=$2 AND j.state='succeeded'
	AND a.mlflow_model_version IS NOT NULL AND a.evaluation @> '{"promotable":true}')))
 FOR UPDATE OF d`, deployment, project, vllm.Revision).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: a ready local deployment is required", ErrConflict)
	}
	return id, err
}

type publication struct {
	alias, id, desired, verified, candidate, previousState string
	desiredModel, verifiedModel                            string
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
			err = g.Apply(ctx, p.id, p.alias, verified, p.verifiedModel)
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
		if err = g.Apply(ctx, candidate, candidateAlias, desired, p.desiredModel); err == nil {
			err = g.Probe(ctx, candidateAlias)
		}
		if err == nil {
			err = g.Apply(ctx, p.id, p.alias, desired, p.desiredModel)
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
		matches, err = g.Matches(ctx, p.id, p.alias, verified, p.verifiedModel)
		if err == nil && !matches {
			err = g.Apply(ctx, p.id, p.alias, verified, p.verifiedModel)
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
 candidate_id=nullif($6,'')::uuid,reverting=$7,deployment_id=$8,
 owner_project=CASE WHEN $2='removed' THEN NULL ELSE owner_project END WHERE alias=$1`, p.alias, state, detail, delay, verified, candidate, p.reverting, desired)
	return err
}
