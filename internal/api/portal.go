package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type PortalConfig struct {
	Origin, Issuer, ClientID, ClientSecret string
}
type portalSession struct {
	Subject, Token, Verifier, Nonce string
	Expires                         time.Time
}
type portal struct {
	origin   string
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	db       store.Store
	mu       sync.Mutex
	sessions map[string]portalSession
}

func NewPortal(ctx context.Context, cfg PortalConfig, db store.Store, resources, projects http.Handler) (http.Handler, error) {
	p := &portal{origin: cfg.Origin, db: db, sessions: make(map[string]portalSession)}
	if cfg.Issuer != "" || cfg.ClientID != "" || cfg.ClientSecret != "" {
		u, err := url.Parse(cfg.Issuer)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !(u.Scheme == "https" || u.Scheme == "http" && loopbackHost(u.Host)) || cfg.ClientID == "" || cfg.ClientSecret == "" {
			return nil, errors.New("configure a trusted portal OIDC issuer, client ID and secret")
		}
		provider, err := oidc.NewProvider(ctx, cfg.Issuer)
		if err != nil {
			return nil, err
		}
		p.oauth = oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: provider.Endpoint(), RedirectURL: cfg.Origin + "/portal/callback", Scopes: []string{oidc.ScopeOpenID}}
		p.verifier = provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /portal/login", p.login)
	mux.HandleFunc("GET /portal/callback", p.callback)
	mux.HandleFunc("POST /portal/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("gridhelm_session"); err == nil {
			p.lookup(c.Value, true)
		}
		p.cookie(w, "gridhelm_session", "", -1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		role, actor := "operator", "local operator"
		var s portalSession
		if p.verifier != nil {
			cookie, err := r.Cookie("gridhelm_session")
			if err == nil {
				s = p.lookup(cookie.Value, false)
			}
			if s.Subject == "" {
				http.Error(w, "sign in required", 401)
				return
			}
			if err = p.db.Pool.QueryRow(r.Context(), "SELECT role FROM portal_roles WHERE issuer=$1 AND subject=$2", cfg.Issuer, s.Subject).Scan(&role); err != nil {
				http.Error(w, "portal role required", 403)
				return
			}
			actor = s.Subject
		}
		if r.URL.Path == "/portal/session" && r.Method == "GET" {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"role": role, "oidc": p.verifier != nil})
			return
		}
		if r.Method == "GET" && r.URL.Path == "/portal/api/v1/projects" {
			type membership struct {
				Name    string   `json:"name"`
				Role    string   `json:"role"`
				Aliases []string `json:"aliases"`
			}
			items := []membership{}
			if s.Subject != "" {
				rows, err := p.db.Pool.Query(r.Context(), `SELECT m.project,m.role,ARRAY(SELECT r.alias FROM project_routes g JOIN local_routes r USING(provider_id) WHERE g.project=m.project AND r.state='published' AND NOT r.removing AND (r.owner_project IS NULL OR r.owner_project=m.project) ORDER BY r.alias) FROM project_memberships m WHERE m.issuer=$1 AND m.subject=$2 ORDER BY m.project`, cfg.Issuer, s.Subject)
				if err != nil {
					http.Error(w, "project lookup unavailable", 503)
					return
				}
				defer rows.Close()
				for rows.Next() {
					var v membership
					if rows.Scan(&v.Name, &v.Role, &v.Aliases) != nil {
						http.Error(w, "project lookup unavailable", 503)
						return
					}
					items = append(items, v)
				}
				if rows.Err() != nil {
					http.Error(w, "project lookup unavailable", 503)
					return
				}
			}
			toolJSON(w, items)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/portal/api/v1/") {
			http.NotFound(w, r)
			return
		}
		if role != "operator" && !strings.HasPrefix(r.URL.Path, "/portal/api/v1/projects/") && r.Method != "GET" && !(r.Method == "POST" && (r.URL.Path == "/portal/api/v1/placement" || r.URL.Path == "/portal/api/v1/playground")) {
			http.Error(w, "operator role required", 403)
			return
		}
		r = r.Clone(store.WithOperator(r.Context(), actor))
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/portal/api")
		r.URL.RawPath = ""
		if strings.HasPrefix(r.URL.Path, "/v1/projects/") {
			if projects == nil || s.Token == "" {
				http.Error(w, "signed-in project management is unavailable", 403)
				return
			}
			r.Header.Set("Authorization", "Bearer "+s.Token)
			projects.ServeHTTP(w, r)
			return
		}
		resources.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !loopbackHost(r.Host) || r.Header.Get("Authorization") != "" {
			http.Error(w, "local portal required", 403)
			return
		}
		if p.verifier != nil && "http://"+r.Host != p.origin {
			http.Error(w, "use the configured portal origin", 403)
			return
		}
		if r.Method != "GET" && (r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("X-Gridhelm-Portal") != "1") {
			http.Error(w, "same-origin portal request required", 403)
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func (p *portal) cookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/portal", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
func (p *portal) save(s portalSession) string {
	var raw [32]byte
	rand.Read(raw[:])
	key := hex.EncodeToString(raw[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.sessions {
		if !v.Expires.After(time.Now()) {
			delete(p.sessions, k)
		}
	}
	p.sessions[key] = s
	return key
}
func (p *portal) lookup(id string, consume bool) portalSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.sessions[id]
	if consume || !s.Expires.After(time.Now()) {
		delete(p.sessions, id)
	}
	if !s.Expires.After(time.Now()) {
		return portalSession{}
	}
	return s
}
func (p *portal) login(w http.ResponseWriter, r *http.Request) {
	if p.verifier == nil {
		http.Redirect(w, r, "/portal/", 303)
		return
	}
	s := portalSession{Verifier: oauth2.GenerateVerifier(), Nonce: oauth2.GenerateVerifier(), Expires: time.Now().Add(5 * time.Minute)}
	state := p.save(s)
	p.cookie(w, "gridhelm_login", state, 300)
	http.Redirect(w, r, p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(s.Verifier), oidc.Nonce(s.Nonce)), 302)
}
func (p *portal) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie("gridhelm_login")
	if p.verifier == nil || err != nil || c.Value != r.URL.Query().Get("state") {
		http.Error(w, "invalid login state", 403)
		return
	}
	s := p.lookup(c.Value, true)
	p.cookie(w, "gridhelm_login", "", -1)
	if s.Verifier == "" {
		http.Error(w, "login expired", 403)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	token, err := p.oauth.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(s.Verifier))
	if err != nil {
		http.Error(w, "code exchange failed", 401)
		return
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := p.verifier.Verify(ctx, raw)
	if err != nil || id.Subject == "" || id.Nonce != s.Nonce || len(id.Audience) != 1 {
		http.Error(w, "invalid login", 401)
		return
	}
	sid := p.save(portalSession{Subject: id.Subject, Token: raw, Expires: id.Expiry})
	p.cookie(w, "gridhelm_session", sid, 0)
	http.Redirect(w, r, "/portal/", 303)
}
