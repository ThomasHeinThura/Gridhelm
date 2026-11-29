package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type operatorContextKey struct{}

func WithOperator(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, operatorContextKey{}, actor)
}
func recordOperator(ctx context.Context, tx pgx.Tx) error {
	actor, _ := ctx.Value(operatorContextKey{}).(string)
	if actor == "" {
		actor = "local operator"
	}
	_, err := tx.Exec(ctx, "SELECT set_config('gridhelm.actor',$1,true)", actor)
	return err
}

type DeploymentEvent struct {
	State  string    `json:"state"`
	Detail string    `json:"detail,omitempty"`
	Actor  string    `json:"actor"`
	At     time.Time `json:"at"`
}

func (s Store) DeploymentEvents(ctx context.Context, name string) ([]DeploymentEvent, error) {
	rows, err := s.Pool.Query(ctx, `SELECT e.state,e.detail,e.actor,e.observed_at
 FROM deployment_events e JOIN deployments d ON e.deployment_id=d.id
 WHERE d.name=$1 ORDER BY e.id DESC LIMIT 50`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []DeploymentEvent{}
	for rows.Next() {
		var e DeploymentEvent
		if err := rows.Scan(&e.State, &e.Detail, &e.Actor, &e.At); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
