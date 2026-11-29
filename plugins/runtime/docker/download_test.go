package docker

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

func TestVerifiedWriteAndCacheMiss(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const payload = "model bytes"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
	for _, bad := range []string{"short", payload + "!", strings.Repeat("x", len(payload))} {
		if writeVerified(root, "blob", strings.NewReader(bad), int64(len(payload)), digest) == nil {
			t.Fatal("accepted corrupt transfer")
		}
		for _, p := range []string{"blob", "blob.gridhelm-part"} {
			if _, err := root.Stat(p); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("unexpected file", p, err)
			}
		}
	}
	if err := writeVerified(root, "blob", strings.NewReader(payload), int64(len(payload)), digest); err != nil {
		t.Fatal(err)
	}
	need, present, err := missingBytes(dir)
	if err != nil || present || need < 500_000_000 {
		t.Fatal(need, present, err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unavailable", 503) }))
	defer upstream.Close()
	if err := installCache(context.Background(), dir, upstream.URL+"/", func(int64) {}); err == nil {
		t.Fatal("accepted failed download")
	}
	if present, err := modelFile(root); err != nil || present {
		t.Fatal("published incomplete model", err)
	}
}

func TestCanceledTransferCanBeRetried(t *testing.T) {
	dir := t.TempDir()
	received := make(chan struct{})
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		close(received)
		<-r.Context().Done()
	}))
	defer registry.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- installCache(ctx, dir, registry.URL+"/", func(int64) {}) }()
	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("no download")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled transfer succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("download did not stop")
	}
	blobs, err := ModelBlobs()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, blobs[0].path()+".gridhelm-part")
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial survived cancellation", err)
	}
	if err := os.WriteFile(path, []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := clearPartials(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial survived restart", err)
	}
	if _, present, err := missingBytes(dir); present || err != nil {
		t.Fatal("incomplete cache", present, err)
	}
}

func TestVLLMCacheRefusesUnpinnedFiles(t *testing.T) {
	dir := t.TempDir()
	var total int64
	for _, artifact := range vllm.Artifacts {
		total += artifact.Size
	}
	if need, err := vllmCache(dir, false); err != nil || need != total {
		t.Fatal(need, err)
	}
	model := filepath.Join(dir, vllm.Directory)
	if err := os.Mkdir(model, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(model, "other.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := vllmCache(dir, true); err == nil {
		t.Fatal("accepted unpinned model directory contents")
	}
}
