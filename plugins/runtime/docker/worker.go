package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

const cache = "/cache"

var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func command(ctx context.Context, args ...string) (string, error) {
	args = append([]string{"--host", "unix:///var/run/docker.sock"}, args...)
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) {
			return "", fmt.Errorf("docker %s: %w: %.512s", args[2], err, failure.Stderr)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

type Worker struct {
	Node, Network, Volume, Revision   string
	ActivationEndpoint, ProxyEndpoint string
	lock                              *os.File
	writable                          bool
	transfer                          chan error
	cancel                            context.CancelFunc
	verifiedBytes                     atomic.Int64
}

func Open(ctx context.Context, node, network string) (*Worker, error) {
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	volume, err := command(ctx, "inspect", "--format", `{{range .Mounts}}{{if and (eq .Destination "/cache") (eq .Type "volume") }}{{.Name}} {{.RW}}{{end}}{{end}}`, host)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(volume)
	if len(fields) != 2 {
		return nil, errors.New("worker needs a Docker volume mounted at /cache")
	}
	f, err := os.Open(cache)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock worker cache: %w", err)
	}
	revision := Revision
	switch os.Getenv("GRIDHELM_DOCKER_PROFILE") {
	case "", Profile:
	case vllm.Profile:
		revision = vllm.Revision
	default:
		f.Close()
		return nil, errors.New("unknown Docker worker profile")
	}
	w := &Worker{Revision: revision, Node: node, Network: network, Volume: fields[0], writable: fields[1] == "true", lock: f}
	if os.Getenv("GRIDHELM_ACTIVATION_PROXY") == "1" {
		container, err := command(ctx, "inspect", "--format", "{{.Name}}", host)
		if err != nil {
			f.Close()
			return nil, err
		}
		addr, err := command(ctx, "port", host, "11435/tcp")
		if err != nil || !strings.HasPrefix(addr, "127.0.0.1:") {
			f.Close()
			return nil, errors.New("activation proxy needs a loopback-published port 11435")
		}
		w.ActivationEndpoint = "http://" + strings.TrimPrefix(container, "/") + ":11435"
		w.ProxyEndpoint = "http://" + addr
	}
	if w.writable {
		if err := clearPartials(cache); err != nil {
			f.Close()
			return nil, err
		}
	}
	return w, nil
}

func (w *Worker) Close() { w.finishDownload(true); w.lock.Close() }

func (w *Worker) checkImage(ctx context.Context) error {
	image := Image
	if w.Revision == vllm.Revision {
		image = vllm.Image
	}
	platform, err := command(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image)
	if err != nil {
		return err
	}
	if w.Revision == vllm.Revision {
		host, err := command(ctx, "version", "--format", "{{.Server.Os}}/{{.Server.Arch}}")
		if err != nil {
			return err
		}
		if host != "linux/arm64" || platform != host {
			return fmt.Errorf("vLLM CPU profile requires native linux/arm64: Docker server %s, image %s", host, platform)
		}
	}
	return nil
}

func (w *Worker) CheckProfile(ctx context.Context) error {
	if err := w.checkImage(ctx); err != nil {
		return err
	}
	if w.writable {
		return nil
	}
	if w.Revision == vllm.Revision {
		need, err := vllmCache(cache, true)
		if err != nil {
			return err
		}
		if need != 0 {
			return errors.New("vLLM cache incomplete")
		}
		return nil
	}
	return verifyCache()
}

func FreeDisk() (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(cache, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

func verifyCache() error {
	root, err := os.OpenRoot(cache)
	if err != nil {
		return err
	}
	defer root.Close()
	present, err := modelFile(root)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("model manifest missing")
	}
	blobs, err := ModelBlobs()
	if err != nil {
		return err
	}
	for _, b := range blobs {
		if err := b.verify(root); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) Apply(ctx context.Context, d *pb.DesiredContainer, mem, disk int64, trainer *TrainingRunner) (state, endpoint string, err error) {
	if !uuid.MatchString(d.Id) {
		return "failed", "", errors.New("invalid deployment ID")
	}
	name := "gridhelm-" + d.Id
	id, err := command(ctx, "ps", "-aq", "--no-trunc", "--filter", "label=gridhelm.deployment="+d.Id, "--filter", "label=gridhelm.node="+w.Node)
	if err != nil {
		return "failed", "", err
	}
	if strings.Contains(id, "\n") {
		return "failed", "", errors.New("ambiguous container ownership")
	}
	if d.Stop {
		w.finishDownload(true)
		if id != "" {
			if d.Drain {
				live, err := command(ctx, "inspect", "--format", "{{.State.Running}}", id)
				if err != nil {
					return "failed", "", err
				}
				if live == "true" {
					table, err := command(ctx, "exec", id, "cat", "/proc/net/tcp", "/proc/net/tcp6")
					if err != nil {
						return "failed", "", err
					}
					if servingConnections(table) {
						return "draining", "", nil
					}
				}
			}
			if _, err := command(ctx, "stop", "--time", "5", id); err != nil {
				return "failed", "", err
			}
			if _, err := command(ctx, "rm", id); err != nil {
				return "failed", "", err
			}
		}
		return "stopped", "", nil
	}
	if d.ProfileRevision != w.Revision {
		return "failed", "", errors.New("unsupported deployment profile revision")
	}
	if w.Revision == vllm.Revision && d.MemoryBytes < vllm.MemoryMin {
		return "failed", "", errors.New("vLLM requires 6144 MiB container memory")
	}
	if a := d.Adapter; a != nil {
		if w.Revision != vllm.Revision || d.Mode != "always" || trainer == nil || !uuid.MatchString(a.AttemptId) ||
			!trainerDigest.MatchString(a.AdapterSha256) || !trainerDigest.MatchString(a.ConfigSha256) {
			return "failed", "", errors.New("invalid candidate serving assignment")
		}
		if _, err := dataset.ReadAdapterFiles(trainer.root, a.AttemptId+"/adapter", a.ConfigSha256, a.AdapterSha256); err != nil {
			return "failed", "", errors.New("candidate adapter verification failed")
		}
		if id != "" {
			got, err := command(ctx, "inspect", "--format", `{{index .Config.Labels "gridhelm.adapter"}}`, id)
			if err != nil || got != a.AttemptId+"/"+a.ConfigSha256+"/"+a.AdapterSha256 {
				return "failed", "", errors.New("running container has different adapter identity")
			}
		}
	}
	if id == "" {
		finished, err := w.finishDownload(false)
		if err != nil {
			return "failed", "", err
		}
		if !finished {
			return "starting", "", nil
		}
		if err := w.checkImage(ctx); err != nil {
			return "failed", "", err
		}
		need, present, err := w.CacheRequirement()
		if err != nil {
			return "failed", "", err
		}
		if !present {
			if d.CacheOnly {
				return "failed", "", errors.New("verified cache is incomplete")
			}
			if !w.writable {
				return "failed", "", errors.New("model cache is read-only")
			}
			if err := Check(d.MemoryBytes, d.DiskBytes, mem, disk-need); err != nil {
				return "failed", "", err
			}
			w.startDownload()
			return "starting", "", nil
		}
		if err := Check(d.MemoryBytes, d.DiskBytes, mem, disk); err != nil {
			return "failed", "", err
		}
		args := []string{"create", "--pull=never", "--name", name,
			"--label", "gridhelm.deployment=" + d.Id, "--label", "gridhelm.node=" + w.Node,
			"--network", w.Network, "--publish", "127.0.0.1::11434",
			"--memory", fmt.Sprint(d.MemoryBytes), "--memory-swap", fmt.Sprint(d.MemoryBytes),
			"--mount", "type=volume,src=" + w.Volume + ",dst=/cache,readonly"}
		if w.Revision == vllm.Revision {
			if need, err := vllmCache(cache, true); err != nil || need != 0 {
				return "failed", "", errors.New("vLLM artifact verification failed")
			}
			if a := d.Adapter; a != nil {
				args = append(args, "--label", "gridhelm.adapter="+a.AttemptId+"/"+a.ConfigSha256+"/"+a.AdapterSha256,
					"--mount", "type=volume,src="+trainer.volume+",dst=/adapter,volume-subpath="+a.AttemptId+"/adapter,readonly")
				args = append(args, vllm.AdapterArgs()...)
			} else {
				args = append(args, vllm.Args()...)
			}
		} else {
			if err := verifyCache(); err != nil {
				return "failed", "", err
			}
			args = append(args, "-e", "OLLAMA_MODELS=/cache/models", "-e", "OLLAMA_KEEP_ALIVE=-1", "-e", "OLLAMA_CONTEXT_LENGTH=2048", Image)
		}
		id, err = command(ctx, args...)
		if err != nil {
			return "failed", "", err
		}
	}
	status, err := command(ctx, "inspect", "--format", "{{.State.Status}}", id)
	if err != nil {
		return "failed", "", err
	}
	if status == "created" {
		if err := Check(d.MemoryBytes, d.DiskBytes, mem, disk); err != nil {
			return "failed", "", err
		}
		if _, err := command(ctx, "start", id); err != nil {
			return "failed", "", err
		}
	} else if status != "running" {
		return "failed", "", fmt.Errorf("container state %s", status)
	}
	addr, err := command(ctx, "port", id, "11434/tcp")
	if err != nil {
		return "failed", "", err
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		return "failed", "", errors.New("missing loopback binding")
	}
	base := "http://" + name + ":11434"
	if w.Revision == vllm.Revision {
		if vllmReady(ctx, base, d.Adapter != nil) {
			return "ready", "http://" + addr, nil
		}
		return "starting", "", nil
	}
	client := http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/ps", nil)
	if err != nil {
		return "failed", "", err
	}
	req.Close = true
	resp, err := client.Do(req)
	if err != nil {
		return "starting", "", err
	}
	var loaded struct {
		Models []struct{ Name, Digest string }
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&loaded)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		return "failed", "", errors.New("engine model inventory unavailable")
	}
	for _, m := range loaded.Models {
		if m.Name == Profile {
			if m.Digest != Manifest {
				return "failed", "", errors.New("loaded model digest mismatch")
			}
			return "ready", "http://" + addr, nil
		}
	}
	// An empty generate request warms the model. The next observation verifies its digest.
	req, err = http.NewRequestWithContext(ctx, "POST", base+"/api/generate", strings.NewReader(`{"model":"qwen3:0.6b","stream":false,"keep_alive":-1}`))
	if err != nil {
		return "failed", "", err
	}
	resp, err = client.Do(req)
	if err != nil {
		return "starting", "", err
	}
	defer resp.Body.Close()
	var load struct {
		Model string
		Done  bool
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&load) != nil || !load.Done || load.Model != Profile {
		return "failed", "", fmt.Errorf("model readiness failed (HTTP %d)", resp.StatusCode)
	}
	return "starting", "", nil
}

// Linux socket tables record the serving port in hexadecimal. An idle pooled connection
// can delay a stop, so the worker keeps reporting draining until the peer disconnects.
func servingConnections(table string) bool {
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasSuffix(f[1], ":2CAA") {
			continue
		}
		switch f[3] {
		case "0A", "06", "07":
			continue
		default:
			return true
		}
	}
	return false
}
