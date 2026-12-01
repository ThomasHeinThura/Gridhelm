package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
)

func vllmCache(dir string, verify bool) (int64, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var need int64
	allowed := map[string]bool{}
	for _, a := range vllm.Artifacts {
		allowed[a.Name] = true
		allowed[a.Name+".gridhelm-part"] = true
		path := filepath.Join(vllm.Directory, a.Name)
		fi, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			need += a.Size
			continue
		}
		if err != nil {
			return 0, err
		}
		if !fi.Mode().IsRegular() || fi.Size() != a.Size {
			return 0, errors.New("invalid vLLM artifact")
		}
		if verify {
			if err := verifyFile(root, path, a.Size, "sha256:"+a.SHA256); err != nil {
				return 0, err
			}
		}
	}
	entries, err := fs.ReadDir(root.FS(), vllm.Directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] {
			return 0, errors.New("unexpected file in pinned vLLM model directory")
		}
	}
	return need, nil
}
func installVLLM(ctx context.Context, dir string, verified func(int64)) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(vllm.Directory, 0755); err != nil {
		return err
	}
	for _, a := range vllm.Artifacts {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(vllm.Directory, a.Name)
		err := verifyFile(root, path, a.Size, "sha256:"+a.SHA256)
		if errors.Is(err, os.ErrNotExist) {
			err = fetchVerified(ctx, root, vllm.BaseURL+a.Name, path, a.Size, a.SHA256)
		}
		if err != nil {
			return err
		}
		verified(a.Size)
	}
	return nil
}
func vllmReady(ctx context.Context, base string, adapter bool) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/v1/models", nil)
	if err != nil {
		return false
	}
	req.Close = true
	resp, err := (&http.Client{Timeout: 4 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var models struct{ Data []struct{ ID, Parent string } }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&models) != nil {
		return false
	}
	if !adapter {
		return len(models.Data) == 1 && models.Data[0].ID == Profile
	}
	if len(models.Data) != 2 {
		return false
	}
	var baseFound, adapterFound bool
	for _, model := range models.Data {
		baseFound = baseFound || model.ID == Profile
		adapterFound = adapterFound || model.ID == vllm.AdapterModel && model.Parent == Profile
	}
	return baseFound && adapterFound
}
