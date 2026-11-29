package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

const NodesPath = "/v1/nodes"

type NodeReader interface {
	ListNodes(context.Context) ([]store.Node, error)
}

func Handler(reader NodeReader) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+NodesPath, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		nodes, err := reader.ListNodes(ctx)
		if err != nil {
			log.Printf("list nodes: %v", err)
			http.Error(w, "could not list nodes", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(nodes); err != nil {
			log.Printf("write node list: %v", err)
		}
	})
	return mux
}
