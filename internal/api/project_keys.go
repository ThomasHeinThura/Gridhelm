package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
	gatewayv1 "github.com/ThomasHeinThura/gridhelm/plugins/gateway/v1"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
)

type projectEndpoint func(http.ResponseWriter, *http.Request, store.Actor)

func ProjectHandler(ctx context.Context, db store.Store, gateway gatewayv1.Keys, issuer, audience string, artifacts *dataset.Artifacts) (http.Handler, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) || audience == "" {
		return nil, errors.New("configure an OIDC issuer and audience for project key management")
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: audience})
	mux := http.NewServeMux()
	guard := func(next projectEndpoint) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
			defer cancel()
			bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || bearer == "" {
				http.Error(w, "operator token required", 401)
				return
			}
			token, err := verifier.Verify(ctx, bearer)
			if err != nil || token.Subject == "" || len(token.Audience) != 1 {
				http.Error(w, "invalid operator token", 401)
				return
			}
			actor := store.Actor{Issuer: token.Issuer, Subject: token.Subject}
			project := r.PathValue("project")
			if !store.DeploymentName.MatchString(project) {
				http.NotFound(w, r)
				return
			}
			next(w, r.WithContext(ctx), actor)
		}
	}
	handle := guard(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		ctx := r.Context()
		project := r.PathValue("project")
		var result any
		var err error
		switch r.Method {
		case "POST":
			if r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "expected application/json", 415)
				return
			}
			var req store.KeyRequest
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
			dec.DisallowUnknownFields()
			if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
				http.Error(w, "invalid key request", 400)
				return
			}
			result, err = db.IssueKey(ctx, gateway, project, actor, req)
		case "GET":
			result, err = db.Keys(ctx, project, actor)
		case "DELETE":
			result, err = db.RevokeKey(ctx, gateway, project, actor, r.PathValue("name"))
		}
		if err != nil {
			switch {
			case errors.Is(err, store.ErrForbidden):
				http.Error(w, "project access denied", 403)
			case errors.Is(err, pgx.ErrNoRows):
				http.NotFound(w, r)
			case errors.Is(err, store.ErrInvalidKey):
				http.Error(w, "invalid name, aliases or expiry", 400)
			case errors.Is(err, store.ErrConflict):
				http.Error(w, "key name already used", 409)
			default:
				http.Error(w, "key operation incomplete; inspect key status and retry revocation", 503)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
	for _, p := range []string{"POST /v1/projects/{project}/keys", "GET /v1/projects/{project}/keys", "DELETE /v1/projects/{project}/keys/{name}"} {
		mux.HandleFunc(p, handle)
	}
	mux.HandleFunc("PUT /v1/projects/{project}/routes/{alias}/deployments/{deployment}", guard(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		result, err := db.PublishProject(r.Context(), r.PathValue("project"), actor, r.PathValue("alias"), r.PathValue("deployment"))
		switch {
		case errors.Is(err, store.ErrForbidden):
			http.Error(w, "project operator and published alias required", http.StatusForbidden)
		case errors.Is(err, store.ErrConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		case err != nil:
			http.Error(w, "project publication unavailable", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(result)
		}
	}))
	datasetEndpoints(mux, db, guard, artifacts)
	if artifacts != nil {
		trainingEndpoints(mux, db, guard)
	}
	return mux, nil
}
