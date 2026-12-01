package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	gatewayv1 "github.com/ThomasHeinThura/gridhelm/plugins/gateway/v1"
	"github.com/jackc/pgx/v5"
)

var ErrForbidden = errors.New("project access denied")
var ErrInvalidKey = errors.New("invalid project key request")

type Actor struct{ Issuer, Subject string }
type KeyRequest struct {
	Name    string   `json:"name"`
	Aliases []string `json:"aliases"`
	TTL     int      `json:"ttl_seconds"`
}
type ProjectKey struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Project string    `json:"project"`
	Aliases []string  `json:"aliases"`
	Creator string    `json:"creator"`
	Issuer  string    `json:"issuer"`
	State   string    `json:"state"`
	Expires time.Time `json:"expires_at"`
	Secret  string    `json:"secret,omitempty"`
}

const keyFields = "id::text,name,project,aliases,creator,issuer,CASE WHEN state='active' AND expires_at<=now() THEN 'expired' ELSE state END,expires_at"

func readKey(row pgx.Row) (ProjectKey, error) {
	var k ProjectKey
	err := row.Scan(&k.ID, &k.Name, &k.Project, &k.Aliases, &k.Creator, &k.Issuer, &k.State, &k.Expires)
	return k, err
}

func projectAccess(ctx context.Context, tx pgx.Tx, p string, a Actor, write bool) error {
	var role string
	err := tx.QueryRow(ctx, "SELECT role FROM project_memberships WHERE project=$1 AND issuer=$2 AND subject=$3 FOR SHARE", p, a.Issuer, a.Subject).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && write && role != "manager" {
		return ErrForbidden
	}
	return err
}
func (s Store) Keys(ctx context.Context, p string, a Actor) ([]ProjectKey, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, p, a, false); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT "+keyFields+" FROM project_keys WHERE project=$1 ORDER BY created_at,id", p)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []ProjectKey{}
	for rows.Next() {
		k, err := readKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}
func (s Store) reserveKey(ctx context.Context, p string, a Actor, r KeyRequest) (ProjectKey, error) {
	var empty ProjectKey
	if !DeploymentName.MatchString(r.Name) || len(r.Aliases) < 1 || len(r.Aliases) > 32 || r.TTL < 1 || r.TTL > 30*24*3600 {
		return empty, ErrInvalidKey
	}
	slices.Sort(r.Aliases)
	for i, alias := range r.Aliases {
		if !DeploymentName.MatchString(alias) || i > 0 && r.Aliases[i-1] == alias {
			return empty, ErrInvalidKey
		}
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, p, a, true); err != nil {
		return empty, err
	}
	for _, alias := range r.Aliases {
		var ok bool
		err := tx.QueryRow(ctx, `SELECT true FROM project_routes g JOIN local_routes r USING(provider_id)
 WHERE g.project=$1 AND r.alias=$2 AND r.state='published' AND NOT r.removing
 AND (r.owner_project IS NULL OR r.owner_project=$1) FOR SHARE OF r,g`, p, alias).Scan(&ok)
		if errors.Is(err, pgx.ErrNoRows) {
			return empty, ErrForbidden
		}
		if err != nil {
			return empty, err
		}
	}
	k, err := readKey(tx.QueryRow(ctx, `INSERT INTO project_keys(project,name,aliases,issuer,creator,expires_at)
 VALUES($1,$2,$3,$4,$5,clock_timestamp()+make_interval(secs=>$6)) ON CONFLICT(project,name) DO NOTHING RETURNING `+keyFields, p, r.Name, r.Aliases, a.Issuer, a.Subject, r.TTL))
	if errors.Is(err, pgx.ErrNoRows) {
		return empty, fmt.Errorf("%w: key name already used; list keys to recover its ID", ErrConflict)
	}
	if err != nil {
		return empty, err
	}
	return k, tx.Commit(ctx)
}
func (s Store) IssueKey(ctx context.Context, g gatewayv1.Keys, p string, a Actor, r KeyRequest) (ProjectKey, error) {
	// Commit the provider reference first so even a lost gateway response is revocable.
	k, err := s.reserveKey(ctx, p, a, r)
	if err != nil {
		return ProjectKey{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return ProjectKey{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, p, a, true); err != nil {
		return ProjectKey{}, err
	}
	var state string
	if err = tx.QueryRow(ctx, "SELECT state FROM project_keys WHERE id=$1 FOR UPDATE", k.ID).Scan(&state); err != nil {
		return ProjectKey{}, err
	}
	if state != "pending" {
		return ProjectKey{}, ErrConflict
	}
	secret, expires, err := g.Issue(ctx, k.ID, p, k.Aliases, r.TTL)
	if err != nil {
		return ProjectKey{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE project_keys SET state='active',expires_at=$2 WHERE id=$1", k.ID, expires); err != nil {
		return ProjectKey{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProjectKey{}, err
	}
	k.Secret, k.Expires, k.State = secret, expires, "active"
	return k, nil
}
func (s Store) RevokeKey(ctx context.Context, g gatewayv1.Keys, p string, a Actor, name string) (ProjectKey, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return ProjectKey{}, err
	}
	defer tx.Rollback(ctx)
	if err := projectAccess(ctx, tx, p, a, true); err != nil {
		return ProjectKey{}, err
	}
	k, err := readKey(tx.QueryRow(ctx, "SELECT "+keyFields+" FROM project_keys WHERE project=$1 AND name=$2 FOR UPDATE", p, name))
	if err != nil {
		return ProjectKey{}, err
	}
	if k.State == "revoked" {
		return k, nil
	}
	if err := g.Revoke(ctx, k.ID, p); err != nil {
		return ProjectKey{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE project_keys SET state='revoked',revoked_by=$2,revoked_issuer=$3,revoked_at=now() WHERE id=$1", k.ID, a.Subject, a.Issuer); err != nil {
		return ProjectKey{}, err
	}
	k.State = "revoked"
	return k, tx.Commit(ctx)
}
