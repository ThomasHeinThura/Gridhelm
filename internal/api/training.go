package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	"github.com/jackc/pgx/v5"
)

func trainingEndpoints(mux *http.ServeMux, db store.Store, guard func(projectEndpoint) http.HandlerFunc) {
	handle := guard(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		ctx := r.Context()
		project, id := r.PathValue("project"), r.PathValue("id")
		if id != "" && !store.DownloadID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		var result any
		var err error
		status := http.StatusOK
		switch {
		case r.Method == http.MethodPost:
			contentType, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if parseErr != nil || contentType != "application/json" {
				http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
				return
			}
			var job store.TrainingJob
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
			decoder.DisallowUnknownFields()
			if id == "" {
				var req store.TrainingRequest
				if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
					http.Error(w, "invalid training request", http.StatusBadRequest)
					return
				}
				job, err = db.QueueTraining(ctx, project, actor, req)
			} else {
				var req store.TrainingResumeRequest
				if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
					http.Error(w, "invalid training resume request", http.StatusBadRequest)
					return
				}
				job, err = db.ResumeTraining(ctx, project, actor, id, req)
			}
			if trainingError(w, r, err) {
				return
			}
			w.Header().Set("Location", "/v1/projects/"+project+"/training-jobs/"+job.ID)
			result, status = job, http.StatusAccepted
		case r.Method == http.MethodDelete:
			result, err = db.CancelTraining(ctx, project, actor, id)
		case id == "":
			result, err = db.TrainingJobs(ctx, project, actor)
		default:
			result, err = db.TrainingJob(ctx, project, actor, id)
		}
		if trainingError(w, r, err) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(result)
	})
	for _, pattern := range []string{
		"POST /v1/projects/{project}/training-jobs", "GET /v1/projects/{project}/training-jobs",
		"GET /v1/projects/{project}/training-jobs/{id}", "DELETE /v1/projects/{project}/training-jobs/{id}",
		"POST /v1/projects/{project}/training-jobs/{id}/resume",
	} {
		mux.HandleFunc(pattern, handle)
	}
	mux.HandleFunc("POST /v1/projects/{project}/training-jobs/{id}/deploy", guard(func(w http.ResponseWriter, r *http.Request, actor store.Actor) {
		id := r.PathValue("id")
		if !store.DownloadID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Name string `json:"name"`
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || !store.DeploymentName.MatchString(req.Name) {
			http.Error(w, "invalid candidate deployment name", http.StatusBadRequest)
			return
		}
		d, err := db.PlaceCandidate(r.Context(), r.PathValue("project"), actor, id, req.Name)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrForbidden):
				http.Error(w, "project operator access required", http.StatusForbidden)
			case errors.Is(err, store.ErrTrainingCandidate), errors.Is(err, store.ErrConflict), errors.Is(err, docker.ErrCapacity):
				http.Error(w, err.Error(), http.StatusConflict)
			default:
				http.Error(w, "candidate deployment unavailable", http.StatusServiceUnavailable)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Location", "/v1/deployments/"+d.Name)
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(d)
	}))
}

func trainingError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrForbidden):
		http.Error(w, "project access denied", http.StatusForbidden)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, store.ErrTrainingRequest), errors.Is(err, store.ErrTrainingResumeRequest):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, store.ErrTrainingDataset), errors.Is(err, store.ErrEvaluationDataset):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
	case errors.Is(err, store.ErrConflict):
		http.Error(w, "idempotency key already used for different training input", http.StatusConflict)
	case errors.Is(err, store.ErrTrainingCheckpoint):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "training job operation unavailable", http.StatusServiceUnavailable)
	}
	return true
}
