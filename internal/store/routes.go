package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	gatewayv1 "github.com/ThomasHeinThura/gridhelm/plugins/gateway/v1"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/jackc/pgx/v5"
)

type Route struct {
	Alias        string `json:"alias"`
	ProviderID   string `json:"provider_id"`
	DeploymentID string `json:"deployment_id"`
	VerifiedID   string `json:"verified_deployment_id,omitempty"`
	State        string `json:"state"`
	Detail       string `json:"detail,omitempty"`
}

const routeFields = "alias,provider_id::text,deployment_id::text,state,detail,coalesce(verified_id::text,'')"

func readRoute(row pgx.Row) (Route, error) {
	var r Route
	err := row.Scan(&r.Alias, &r.ProviderID, &r.DeploymentID, &r.State, &r.Detail, &r.VerifiedID)
	return r, err
}

func (s Store) Route(ctx context.Context, alias string) (Route, error) {
	return readRoute(s.Pool.QueryRow(ctx, "SELECT "+routeFields+" FROM local_routes WHERE alias=$1", alias))
}

// NodeRoute shows both sides of a cutover while a candidate is being verified.
type NodeRoute struct {
	Alias    string `json:"alias"`
	State    string `json:"state"`
	Detail   string `json:"detail,omitempty"`
	Desired  string `json:"desired_deployment"`
	Verified string `json:"verified_deployment,omitempty"`
}

func (s Store) NodeRoutes(ctx context.Context, node string) ([]NodeRoute, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.alias,r.state,r.detail,d.name,coalesce(v.name,'')
 FROM local_routes r JOIN deployments d ON d.id=r.deployment_id
 LEFT JOIN deployments v ON v.id=r.verified_id
 WHERE (d.node=$1 OR v.node=$1) AND r.state<>'removed' ORDER BY r.alias`, node)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	routes := []NodeRoute{}
	for rows.Next() {
		var r NodeRoute
		if err := rows.Scan(&r.Alias, &r.State, &r.Detail, &r.Desired, &r.Verified); err != nil {
			return nil, err
		}
		routes = append(routes, r)
	}
	return routes, rows.Err()
}

func (s Store) Stage(ctx context.Context, alias, deployment string) (Route, error) {
	if !DeploymentName.MatchString(alias) || strings.HasPrefix(alias, "gh-probe-") || !DeploymentName.MatchString(deployment) {
		return Route{}, ErrConflict
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Route{}, err
	}
	defer tx.Rollback(ctx)
	id, err := readyTarget(ctx, tx, deployment, "")
	if err != nil {
		return Route{}, err
	}
	// Preserve the original provider ID across retries. Replacement needs a verified cutover.
	_, err = tx.Exec(ctx, `INSERT INTO local_routes(alias,deployment_id) VALUES($1,$2) ON CONFLICT(alias) DO UPDATE SET deployment_id=excluded.deployment_id,
 provider_id=excluded.provider_id, removing=false, publication=false,verified_id=NULL,candidate_id=NULL,reverting=false,state='pending',detail='',next_check=now(),owner_project=NULL
 WHERE local_routes.state='removed' `, alias, id)
	if err != nil {
		return Route{}, err
	}
	r, err := readRoute(tx.QueryRow(ctx, "SELECT "+routeFields+" FROM local_routes WHERE alias=$1 AND deployment_id=$2 AND NOT removing AND owner_project IS NULL", alias, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Route{}, ErrConflict
	}
	if err != nil {
		return Route{}, err
	}
	return r, tx.Commit(ctx)
}

func (s Store) Retire(ctx context.Context, alias string) (Route, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Route{}, err
	}
	defer tx.Rollback(ctx)
	var id string
	if err := tx.QueryRow(ctx, "SELECT provider_id FROM local_routes WHERE alias=$1 FOR UPDATE", alias).Scan(&id); err != nil {
		return Route{}, err
	}
	var inUse bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM project_keys WHERE $1=ANY(aliases) AND state<>'revoked')", alias).Scan(&inUse); err != nil {
		return Route{}, err
	}
	if inUse {
		return Route{}, fmt.Errorf("%w: revoke project keys before retiring this alias", ErrConflict)
	}
	if _, err = tx.Exec(ctx, "DELETE FROM project_routes WHERE provider_id=$1", id); err != nil {
		return Route{}, err
	}
	r, err := readRoute(tx.QueryRow(ctx, `UPDATE local_routes SET removing=true,state=CASE WHEN state='removed' THEN state ELSE 'removing' END,next_check=now() WHERE alias=$1 RETURNING `+routeFields, alias))
	if err != nil {
		return Route{}, err
	}
	return r, tx.Commit(ctx)
}

// Repair one due route. A row lock serializes management calls across server restarts and concurrent edits.
func (s Store) ReconcileRoute(ctx context.Context, g gatewayv1.Publisher) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var alias, id, dep string
	var removing, publish, reverting bool
	var verified, candidate, previousState, desiredModel, verifiedModel string
	err = tx.QueryRow(ctx, `SELECT r.alias,r.provider_id::text,r.deployment_id::text,r.removing,r.publication,
	 coalesce(r.verified_id::text,''),coalesce(r.candidate_id::text,''),r.reverting,r.state,
	 CASE WHEN d.candidate_attempt_id IS NULL THEN $1::text ELSE $2::text END,
	 CASE WHEN v.candidate_attempt_id IS NULL THEN $1::text ELSE $2::text END
	 FROM local_routes r JOIN deployments d ON d.id=r.deployment_id LEFT JOIN deployments v ON v.id=r.verified_id
	 WHERE r.state <> 'removed' AND (r.state <> 'rejected' OR r.verified_id IS NOT NULL) AND r.next_check<=clock_timestamp()
	 ORDER BY r.next_check LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, docker.Profile, vllm.AdapterModel).
		Scan(&alias, &id, &dep, &removing, &publish, &verified, &candidate, &reverting, &previousState, &desiredModel, &verifiedModel)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if publish {
		action, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		p := publication{alias: alias, id: id, desired: dep, verified: verified, candidate: candidate, removing: removing, reverting: reverting,
			previousState: previousState, desiredModel: desiredModel, verifiedModel: verifiedModel}
		if err := p.reconcile(action, tx, g); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	state, detail := "configured", ""
	if removing {
		state = "removed"
		err = g.Remove(call, id, alias)
	} else {
		err = g.Apply(call, id, alias, dep, docker.Profile)
	}
	delay := 30
	if err != nil {
		state, detail, delay = "degraded", err.Error(), 5
	}
	_, err = tx.Exec(ctx, `UPDATE local_routes SET state=$2,detail=$3,next_check=clock_timestamp()+make_interval(secs=>$4) WHERE alias=$1`, alias, state, detail, delay)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
