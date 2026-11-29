package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/jackc/pgx/v5"
)

func datasetEndpoints(mux *http.ServeMux, db store.Store, guard func(projectEndpoint) http.HandlerFunc, artifacts *dataset.Artifacts) {
	uploads := make(chan struct{}, 2)
	handle := guard(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		if artifacts == nil {
			http.Error(w, "dataset storage unavailable", http.StatusServiceUnavailable)
			return
		}
		ctx := r.Context()
		project, id := r.PathValue("project"), r.PathValue("id")
		if r.Method == http.MethodPost {
			if datasetError(w, db.CheckDatasetWrite(ctx, project, actor)) {
				return
			}
			mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			boundary := params["boundary"]
			if err != nil || mediaType != "multipart/form-data" || boundary == "" || len(boundary) > 70 {
				http.Error(w, "expected multipart/form-data with a manifest and three splits", http.StatusUnsupportedMediaType)
				return
			}
			if r.ContentLength > dataset.MaxUploadBytes {
				datasetError(w, dataset.ErrTooLarge)
				return
			}
			select {
			case uploads <- struct{}{}:
				defer func() { <-uploads }()
			default:
				http.Error(w, "dataset upload capacity reached", http.StatusServiceUnavailable)
				return
			}
			controller := http.NewResponseController(w)
			controller.SetReadDeadline(time.Now().Add(16 * time.Second))
			controller.SetWriteDeadline(time.Now().Add(23 * time.Second))
			r.Body = http.MaxBytesReader(w, r.Body, dataset.MaxUploadBytes)
			stage, err := artifacts.Stage(ctx, multipart.NewReader(r.Body, boundary))
			if datasetError(w, err) {
				return
			}
			defer stage.Close()
			if _, err := io.Copy(io.Discard, r.Body); datasetError(w, err) {
				return
			}
			d, created, err := db.RegisterDataset(ctx, project, actor, stage)
			if datasetError(w, err) {
				return
			}
			w.Header().Set("Location", "/v1/projects/"+project+"/datasets/"+d.ID)
			w.Header().Set("Content-Type", "application/json")
			if created {
				w.WriteHeader(http.StatusCreated)
			}
			toolJSON(w, d)
			return
		}

		if id == "" {
			list, err := db.ListDatasets(ctx, project, actor)
			if !datasetError(w, err) {
				toolJSON(w, list)
			}
			return
		}
		if !store.DownloadID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		d, err := db.Dataset(ctx, project, actor, id)
		if datasetError(w, err) {
			return
		}
		split := r.PathValue("split")
		if split == "" {
			toolJSON(w, d)
			return
		}
		entry, ok := d.Splits[split]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f, err := artifacts.Split(d.ID, split)
		if datasetError(w, err) {
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != entry.Bytes {
			http.Error(w, "dataset artifact unavailable", http.StatusServiceUnavailable)
			return
		}
		sum := sha256.New()
		n, err := io.Copy(sum, io.LimitReader(f, entry.Bytes+1))
		if err != nil || n != entry.Bytes || hex.EncodeToString(sum.Sum(nil)) != entry.SHA256 {
			http.Error(w, "dataset artifact failed verification", http.StatusServiceUnavailable)
			return
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			http.Error(w, "dataset artifact unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", split+".jsonl"))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("ETag", fmt.Sprintf("%q", entry.SHA256))
		w.Header().Set("Content-Length", fmt.Sprint(entry.Bytes))
		io.CopyN(w, f, entry.Bytes)
	})
	for _, path := range []string{"POST /v1/projects/{project}/datasets", "GET /v1/projects/{project}/datasets",
		"GET /v1/projects/{project}/datasets/{id}", "GET /v1/projects/{project}/datasets/{id}/splits/{split}"} {
		mux.HandleFunc(path, handle)
	}
}

func datasetError(w http.ResponseWriter, err error) bool {
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrForbidden):
		http.Error(w, "project access denied", http.StatusForbidden)
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "dataset version not found", http.StatusNotFound)
	case errors.Is(err, dataset.ErrTooLarge):
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
	case errors.As(err, &tooLarge):
		http.Error(w, "dataset upload exceeds its size or row limit", http.StatusRequestEntityTooLarge)
	case errors.Is(err, dataset.ErrInvalid):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	case errors.Is(err, io.ErrUnexpectedEOF):
		http.Error(w, "incomplete dataset upload", http.StatusBadRequest)
	case errors.Is(err, store.ErrConflict):
		http.Error(w, "idempotency key already used for a different dataset", http.StatusConflict)
	default:
		http.Error(w, "dataset operation unavailable", http.StatusServiceUnavailable)
	}
	return true
}
