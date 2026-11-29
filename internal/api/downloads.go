package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/jackc/pgx/v5"
)

func downloadEndpoints(mux *http.ServeMux, db store.Store) {
	mux.HandleFunc("GET /v1/downloads", func(w http.ResponseWriter, r *http.Request) {
		all, err := db.Downloads(r.Context())
		if downloadError(w, err) {
			return
		}
		toolJSON(w, all)
	})
	mux.HandleFunc("POST /v1/downloads", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		var input struct {
			store.DownloadRequest
			Key string `json:"idempotency_key"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "invalid download request", http.StatusBadRequest)
			return
		}
		d, err := db.RequestDownload(r.Context(), input.DownloadRequest, input.Key)
		if downloadError(w, err) {
			return
		}
		w.Header().Set("Location", "/v1/downloads/"+d.ID)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(d)
	})
	handle := func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !store.DownloadID.MatchString(id) {
			http.Error(w, "invalid download ID", http.StatusBadRequest)
			return
		}
		op := db.Download
		if r.Method == http.MethodDelete {
			op = db.CancelDownload
		}
		d, err := op(r.Context(), id)
		if downloadError(w, err) {
			return
		}
		toolJSON(w, d)
	}
	mux.HandleFunc("GET /v1/downloads/{id}", handle)
	mux.HandleFunc("DELETE /v1/downloads/{id}", handle)
}

func downloadError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrDownloadRequest):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "download not found", http.StatusNotFound)
	case errors.Is(err, docker.ErrCapacity), errors.Is(err, store.ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "download store unavailable", http.StatusServiceUnavailable)
	}
	return true
}
