package docker

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

//go:embed qwen3-0.6b.manifest
var manifestData []byte

const manifestPath = "models/manifests/registry.ollama.ai/library/qwen3/0.6b"
const registry = "https://registry.ollama.ai/v2/library/qwen3/blobs/"

type ModelBlob struct {
	Digest string
	Size   int64
}

func ModelBlobs() ([]ModelBlob, error) {
	if fmt.Sprintf("%x", sha256.Sum256(manifestData)) != Manifest {
		return nil, errors.New("invalid embedded manifest")
	}
	var m struct {
		Config ModelBlob
		Layers []ModelBlob
	}
	if err := json.Unmarshal(manifestData, &m); err != nil {
		return nil, err
	}
	return append(m.Layers, m.Config), nil
}

func (b ModelBlob) path() string { return "models/blobs/" + strings.Replace(b.Digest, ":", "-", 1) }
func (b ModelBlob) verify(root *os.Root) error {
	return verifyFile(root, b.path(), b.Size, b.Digest)
}
func verifyFile(root *os.Root, path string, size int64, digest string) error {
	f, err := root.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return errors.New("invalid cached blob size")
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, size+1)); err != nil {
		return err
	}
	if "sha256:"+hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("cached model blob failed verification")
	}
	return nil
}

func modelFile(root *os.Root) (bool, error) {
	f, err := root.Open(manifestPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(len(manifestData))+1))
	if err != nil {
		return false, err
	}
	if !bytes.Equal(data, manifestData) {
		return false, errors.New("existing model manifest differs from pinned revision")
	}
	return true, nil
}

// missingBytes counts absent blobs. Integrity is checked before the engine starts.
func missingBytes(dir string) (int64, bool, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, false, err
	}
	defer root.Close()
	present, err := modelFile(root)
	if err != nil {
		return 0, false, err
	}
	blobs, err := ModelBlobs()
	if err != nil {
		return 0, false, err
	}
	var need int64
	for _, b := range blobs {
		fi, e := root.Stat(b.path())
		if errors.Is(e, os.ErrNotExist) {
			need += b.Size
			continue
		}
		if e != nil {
			return 0, false, e
		}
		if !fi.Mode().IsRegular() || fi.Size() != b.Size {
			return 0, false, errors.New("invalid cached blob size")
		}
	}
	return need, present, nil
}

func installCache(ctx context.Context, dir, base string, verified func(int64)) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	present, err := modelFile(root)
	if err != nil {
		return err
	}
	blobs, err := ModelBlobs()
	if err != nil {
		return err
	}
	if err = root.MkdirAll("models/blobs", 0755); err != nil {
		return err
	}
	for _, b := range blobs {
		if err = ctx.Err(); err != nil {
			return err
		}
		e := b.verify(root)
		if errors.Is(e, os.ErrNotExist) {
			e = fetchVerified(ctx, root, base+b.Digest, b.path(), b.Size, strings.TrimPrefix(b.Digest, "sha256:"))
		}
		if e != nil {
			return e
		}
		verified(b.Size)
	}
	if present {
		return nil
	}
	if err = root.MkdirAll(filepath.Dir(manifestPath), 0755); err != nil {
		return err
	}
	return writeVerified(root, manifestPath, bytes.NewReader(manifestData), int64(len(manifestData)), Manifest)
}

func fetchVerified(ctx context.Context, root *os.Root, url, path string, size int64, digest string) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("model registry request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("model registry returned HTTP %d", resp.StatusCode)
	}
	return writeVerified(root, path, resp.Body, size, digest)
}

// Called under the exclusive writer lock before the first disk sample.
func clearPartials(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	blobs, err := ModelBlobs()
	if err != nil {
		return err
	}
	paths := []string{manifestPath}
	for _, a := range vllm.Artifacts {
		paths = append(paths, filepath.Join(vllm.Directory, a.Name))
	}
	for _, b := range blobs {
		paths = append(paths, b.path())
	}
	for _, path := range paths {
		if err := root.Remove(path + ".gridhelm-part"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func writeVerified(root *os.Root, path string, r io.Reader, size int64, digest string) error {
	tmp := path + ".gridhelm-part"
	// The worker holds the exclusive cache lock. Remove only its interrupted transfer.
	if err := root.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, size+1))
	if err == nil && (n != size || hex.EncodeToString(h.Sum(nil)) != digest) {
		err = errors.New("download failed size or SHA-256 verification")
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, path)
}

func (w *Worker) finishDownload(cancel bool) (bool, error) {
	if w.transfer == nil {
		return true, nil
	}
	if cancel {
		w.cancel()
		<-w.transfer
		w.transfer = nil
		return true, nil
	}
	select {
	case err := <-w.transfer:
		w.cancel()
		w.transfer = nil
		return true, err
	default:
		return false, nil
	}
}

func (w *Worker) startDownload() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	done := make(chan error, 1)
	w.transfer = done
	w.cancel = cancel
	w.verifiedBytes.Store(0)
	verified := func(size int64) { w.verifiedBytes.Add(size) }
	go func() {
		if w.Revision == vllm.Revision {
			done <- installVLLM(ctx, cache, verified)
		} else {
			done <- installCache(ctx, cache, registry, verified)
		}
	}()
}

func (w *Worker) CacheRequirement() (int64, bool, error) {
	if w.Revision == vllm.Revision {
		need, err := vllmCache(cache, false)
		if err == nil && need > 0 && !w.writable {
			return need, false, errors.New("read-only vLLM cache incomplete")
		}
		return need, need == 0 && err == nil, err
	}
	need, present, err := missingBytes(cache)
	if err == nil && !w.writable && (need > 0 || !present) {
		return need, false, errors.New("read-only model cache incomplete")
	}
	return need, need == 0 && present && err == nil, err
}

// ApplyDownload uses the same exclusive cache writer as Apply, without an engine.
func (w *Worker) ApplyDownload(d *pb.DesiredDownload, disk int64) *pb.DownloadObservation {
	state, detail := w.applyDownload(d, disk)
	return &pb.DownloadObservation{Id: d.Id, State: state, Detail: detail, VerifiedBytes: w.verifiedBytes.Load()}
}

func (w *Worker) applyDownload(d *pb.DesiredDownload, disk int64) (state, detail string) {
	if !uuid.MatchString(d.Id) {
		return "failed", "invalid download ID"
	}
	if d.Cancel {
		w.finishDownload(true)
		return "cancelled", ""
	}
	if d.ProfileRevision != w.Revision {
		return "failed", "unsupported download profile revision"
	}
	if w.transfer != nil {
		finished, err := w.finishDownload(false)
		switch {
		case err != nil:
			return "failed", err.Error()
		case finished:
			return "succeeded", ""
		default:
			return "downloading", ""
		}
	}
	w.verifiedBytes.Store(0)
	need, _, err := w.CacheRequirement()
	if err != nil {
		return "failed", err.Error()
	}
	if need > disk || disk-need < DiskMin {
		return "failed", "insufficient free cache disk"
	}
	w.startDownload()
	return "downloading", ""
}
