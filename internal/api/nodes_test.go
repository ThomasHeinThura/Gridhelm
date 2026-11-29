package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

type nodeReaderFunc func(context.Context) ([]store.Node, error)

func (f nodeReaderFunc) ListNodes(ctx context.Context) ([]store.Node, error) { return f(ctx) }

func TestNodes(t *testing.T) {
	handler := Handler(nodeReaderFunc(func(context.Context) ([]store.Node, error) {
		return []store.Node{}, nil
	}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", NodesPath, nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != "[]\n" {
		t.Fatalf("got %d %q", recorder.Code, recorder.Body.String())
	}
	handler = Handler(nodeReaderFunc(func(context.Context) ([]store.Node, error) {
		return nil, errors.New("database unavailable")
	}))
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest("GET", NodesPath, nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503", recorder.Code)
	}
}
