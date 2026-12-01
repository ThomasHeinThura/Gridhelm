package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"syscall"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/plugins/engine/vllm"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

const (
	CPUTrainingRecipe      = "qwen3-0.6b-cpu-lora-v1"
	CPUEvaluationRecipe    = "qwen3-0.6b-cpu-lora-eval-v1"
	CPUTrainingSplitMax    = 1 << 20
	CPUEvaluationSplitMax  = 16 << 10
	cpuEvaluationReportMax = 64 << 10
	CPUTrainingMemory      = 6 << 30
	CPUTrainingDisk        = 64 << 20
	trainerUID             = 65532
	maxCheckpointBytes     = 16 << 20
	trainingRoot           = "/training"
)

var errResumeCheckpoint = errors.New("resume checkpoint failed verification")

var trainerDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

type TrainingRunner struct {
	worker                             *Worker
	image, volume                      string
	runner                             string
	root                               *os.Root
	lock                               *os.File
	staged, stagedHash, stagedTestHash string
}

func OpenTraining(ctx context.Context, worker *Worker, enrolled bool) (*TrainingRunner, error) {
	image := os.Getenv("GRIDHELM_CPU_TRAINER_IMAGE")
	if image == "" {
		return nil, nil
	}
	if !enrolled || worker.Revision != vllm.Revision ||
		!strings.HasPrefix(image, "sha256:") || !trainerDigest.MatchString(strings.TrimPrefix(image, "sha256:")) {
		return nil, errors.New("CPU trainer requires worker enrollment, the vLLM CPU profile and a pinned Docker image ID")
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	raw, err := command(ctx, "inspect", "--format", "{{json .Mounts}}", host)
	if err != nil {
		return nil, err
	}
	var mounts []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	if err := json.Unmarshal([]byte(raw), &mounts); err != nil {
		return nil, err
	}
	runner := &TrainingRunner{worker: worker, image: image}
	for _, mount := range mounts {
		if mount.Destination == trainingRoot && mount.Type == "volume" && mount.RW {
			runner.volume = mount.Name
		}
		if mount.Destination == "/runner" && mount.Type == "bind" && !mount.RW {
			runner.runner = mount.Source
		}
	}
	if runner.volume == "" || runner.volume == worker.Volume || runner.runner == "" ||
		strings.ContainsAny(runner.volume+runner.runner, ",\n") {
		return nil, errors.New("CPU trainer requires a separate /training volume and read-only /runner bind")
	}
	platform, err := command(ctx, "image", "inspect", "--format", "{{.Os}}/{{.Architecture}}", image)
	if err != nil || platform != "linux/arm64" {
		return nil, errors.New("CPU trainer image must be local Linux arm64")
	}
	if err := worker.checkImage(ctx); err != nil {
		return nil, err
	}
	const versions = `from importlib.metadata import version
import sys
assert sys.version_info[:3] == (3, 12, 13)
assert [version(p) for p in ["torch", "transformers", "peft"]] == ["2.9.1+cpu", "4.57.3", "0.18.0"]`
	if _, err := command(ctx, "run", "--rm", "--pull=never", "--network=none", "--memory=512m", "--read-only",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--entrypoint=python", image, "-c", versions); err != nil {
		return nil, fmt.Errorf("trainer version preflight: %w", err)
	}
	dir, err := os.Open(trainingRoot)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat()
	if err == nil && info.Mode().Perm() != 0700 {
		err = errors.New("CPU trainer volume must be private (0700)")
	}
	if err == nil {
		err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	root, err := os.OpenRoot(trainingRoot)
	if err != nil {
		dir.Close()
		return nil, err
	}
	runner.lock, runner.root = dir, root
	return runner, nil
}

func (t *TrainingRunner) Close() {
	t.root.Close()
	t.lock.Close()
}

func (t *TrainingRunner) Readiness() *pb.TrainingReadiness {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(trainingRoot, &stat); err != nil {
		return &pb.TrainingReadiness{}
	}
	return &pb.TrainingReadiness{ArtifactDiskBytes: int64(stat.Bavail) * int64(stat.Bsize),
		StagedAttemptId: t.staged, StagedTrainSha256: t.stagedHash,
		SupportsEvaluation: true, StagedTestSha256: t.stagedTestHash, SupportsAdapterExport: true, SupportsLoraServing: true}
}

func ValidTrainingEvaluation(e *pb.TrainingEvaluation) bool {
	return trainerDigest.MatchString(e.TestSha256) && trainerDigest.MatchString(e.ReportSha256) &&
		e.Samples == 2 && e.BaseExactMatches >= 0 && e.BaseExactMatches <= e.Samples &&
		e.CandidateExactMatches >= 0 && e.CandidateExactMatches <= e.Samples &&
		e.BaseMeanLatencyNs > 0 && e.CandidateMeanLatencyNs > 0 &&
		e.Promotable == (e.CandidateExactMatches == 2 && e.CandidateExactMatches > e.BaseExactMatches)
}

func (t *TrainingRunner) Apply(ctx context.Context, d *pb.DesiredTraining, memory int64) (*pb.TrainingStopped, error) {
	evaluate := d.Recipe == CPUEvaluationRecipe
	if !uuid.MatchString(d.AttemptId) || !uuid.MatchString(d.JobId) ||
		(d.ResumeAttemptId != "" || d.ResumeCheckpointSha256 != "") &&
			(!uuid.MatchString(d.ResumeAttemptId) || d.ResumeAttemptId == d.AttemptId || !trainerDigest.MatchString(d.ResumeCheckpointSha256)) ||
		!evaluate && d.Recipe != CPUTrainingRecipe || d.BaseRevision != vllm.Commit || !trainerDigest.MatchString(d.TrainSha256) ||
		evaluate && !trainerDigest.MatchString(d.TestSha256) || !evaluate && (d.TestSha256 != "" || len(d.TestSplit) != 0 || d.ExportAdapter) ||
		d.MemoryBytes != CPUTrainingMemory || d.DiskBytes != CPUTrainingDisk {
		return nil, errors.New("invalid CPU training assignment")
	}
	id, err := command(ctx, "ps", "-aq", "--no-trunc",
		"--filter", "label=gridhelm.training="+d.AttemptId, "--filter", "label=gridhelm.node="+t.worker.Node)
	if err != nil {
		return nil, err
	}
	if strings.Contains(id, "\n") {
		return nil, errors.New("ambiguous trainer container ownership")
	}
	if d.Cancel {
		if id != "" {
			state, err := command(ctx, "inspect", "--format", "{{.State.Running}}", id)
			if err != nil {
				return nil, err
			}
			if state == "true" {
				if _, err := command(ctx, "stop", "--time", "15", id); err != nil {
					return nil, err
				}
				state, err = command(ctx, "inspect", "--format", "{{.State.Running}}", id)
			}
			if err != nil || state != "false" {
				return nil, errors.New("trainer stop is unconfirmed")
			}
		}
		return t.stopped(ctx, d, id, "cancelled")
	}
	if id == "" {
		if _, err := t.root.Stat(d.AttemptId + "/launched"); err == nil {
			return t.stopped(ctx, d, id, "failed")
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if memory < CPUTrainingMemory+MemoryHeadroom || t.Readiness().ArtifactDiskBytes < CPUTrainingDisk {
			return nil, errors.New("trainer reservation no longer fits the worker")
		}
		if err := t.stage(d); err != nil {
			t.staged, t.stagedHash, t.stagedTestHash = "", "", ""
			if errors.Is(err, errResumeCheckpoint) {
				return &pb.TrainingStopped{AttemptId: d.AttemptId, Outcome: "failed"}, nil
			}
			return nil, err
		}
		args := []string{"create", "--pull=never", "--init", "--name", "gridhelm-train-" + d.AttemptId,
			"--label", "gridhelm.training=" + d.AttemptId, "--label", "gridhelm.node=" + t.worker.Node,
			"--network=none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
			"--memory", fmt.Sprint(d.MemoryBytes), "--memory-swap", fmt.Sprint(d.MemoryBytes), "--cpus=4",
			"--user=65532:65532", "--tmpfs", "/tmp:rw,nosuid,nodev,size=64m",
			"-e", "HOME=/tmp", "-e", "PYTHONHASHSEED=0", "-e", "PYTHONDONTWRITEBYTECODE=1",
			"--mount", "type=bind,src=" + t.runner + ",dst=/runner,readonly",
			"--mount", "type=volume,src=" + t.worker.Volume + ",dst=/cache,readonly",
			"--mount", "type=volume,src=" + t.volume + ",dst=/work,volume-subpath=" + d.AttemptId,
			"--entrypoint", "python", t.image, "/runner/cpu_lora.py", "--base", "/cache/" + vllm.Directory,
			"--adapter", "/work/adapter", "train", "--train", "/work/train.jsonl",
			"--train-sha256", d.TrainSha256, "--checkpoint", "/work/checkpoint.safetensors"}
		if d.ResumeAttemptId != "" {
			args = append(args, "--resume", "/work/resume.safetensors", "--resume-sha256", d.ResumeCheckpointSha256)
		}
		if evaluate {
			args = append(args, "--test", "/work/test.jsonl", "--test-sha256", d.TestSha256, "--report", "/work/evaluation.json")
		}
		id, err = command(ctx, args...)
		if err != nil {
			return nil, err
		}
	}
	state, err := command(ctx, "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}}", id)
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasPrefix(state, "created "):
		if memory < CPUTrainingMemory+MemoryHeadroom {
			return nil, errors.New("trainer reservation no longer fits the worker")
		}
		if err := t.markLaunched(d.AttemptId); err != nil {
			return nil, err
		}
		_, err := command(ctx, "start", id)
		return nil, err
	case strings.HasPrefix(state, "running "):
		return nil, nil
	case state == "exited 0":
		return t.stopped(ctx, d, id, "succeeded")
	case strings.HasPrefix(state, "exited "), strings.HasPrefix(state, "dead "):
		return t.stopped(ctx, d, id, "failed")
	default:
		return nil, errors.New("trainer status is unconfirmed")
	}
}

func (t *TrainingRunner) stage(d *pb.DesiredTraining) error {
	if err := t.root.Mkdir(d.AttemptId, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := t.root.OpenRoot(d.AttemptId)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Chown(".", trainerUID, trainerUID); err != nil {
		return err
	}
	if err := stageTrainingSplit(dir, "train.jsonl", d.TrainSha256, d.TrainSplit, CPUTrainingSplitMax); err != nil {
		return err
	}
	if d.TestSha256 != "" {
		if err := stageTrainingSplit(dir, "test.jsonl", d.TestSha256, d.TestSplit, CPUEvaluationSplitMax); err != nil {
			return err
		}
	}
	if d.ResumeAttemptId != "" {
		if err := t.stageCheckpoint(dir, d); err != nil {
			return err
		}
	}
	if err := syncTrainingDir(t.root); err != nil {
		return err
	}
	t.staged, t.stagedHash, t.stagedTestHash = d.AttemptId, d.TrainSha256, d.TestSha256
	return nil
}

func stageTrainingSplit(dir *os.Root, name, digest string, data []byte, limit int64) error {
	existing, err := trainingFileDigest(dir, name, limit)
	switch {
	case err == nil && existing == digest:
		return nil
	case err == nil:
		return fmt.Errorf("staged %s failed verification", name)
	case !errors.Is(err, fs.ErrNotExist):
		return err
	case len(data) == 0 || int64(len(data)) > limit || fmt.Sprintf("%x", sha256.Sum256(data)) != digest:
		return fmt.Errorf("%s failed verification", name)
	default:
		return stageTrainingFile(dir, name, data)
	}
}

func (t *TrainingRunner) stageCheckpoint(dir *os.Root, d *pb.DesiredTraining) error {
	if existing, err := trainingFileDigest(dir, "resume.safetensors", maxCheckpointBytes); err == nil {
		if existing != d.ResumeCheckpointSha256 {
			return errResumeCheckpoint
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errResumeCheckpoint
	}
	f, err := t.root.Open(d.ResumeAttemptId + "/checkpoint.safetensors")
	if errors.Is(err, fs.ErrNotExist) {
		return errResumeCheckpoint
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errResumeCheckpoint
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCheckpointBytes+1))
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxCheckpointBytes ||
		fmt.Sprintf("%x", sha256.Sum256(data)) != d.ResumeCheckpointSha256 {
		return errResumeCheckpoint
	}
	return stageTrainingFile(dir, "resume.safetensors", data)
}

func stageTrainingFile(dir *os.Root, name string, data []byte) error {
	temp := "." + name
	if err := dir.Remove(temp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := dir.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Chown(trainerUID, trainerUID), f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := dir.Rename(temp, name); err != nil {
		return err
	}
	return syncTrainingDir(dir)
}

func syncTrainingDir(dir *os.Root) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func (t *TrainingRunner) markLaunched(id string) error {
	dir, err := t.root.OpenRoot(id)
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := dir.OpenFile("launched", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close(), syncTrainingDir(dir))
}

func trainingFileDigest(root *os.Root, path string, limit int64) (string, error) {
	f, err := root.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("invalid training artifact file")
	}
	sum := sha256.New()
	n, err := io.Copy(sum, io.LimitReader(f, limit+1))
	if err != nil || n == 0 || n > limit {
		return "", errors.New("invalid training artifact size")
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (t *TrainingRunner) stopped(ctx context.Context, d *pb.DesiredTraining, id, outcome string) (*pb.TrainingStopped, error) {
	report := &pb.TrainingStopped{AttemptId: d.AttemptId, Outcome: outcome}
	if id == "" {
		return report, nil
	}
	log, err := command(ctx, "logs", "--tail=20", id)
	if err != nil {
		return nil, err
	}
	var result struct {
		Adapter    map[string]string      `json:"adapter"`
		Checkpoint string                 `json:"checkpoint_sha256"`
		Evaluation *pb.TrainingEvaluation `json:"evaluation"`
	}
	if log != "" {
		// The runner writes its result to stdout and per-step progress to stderr.
		if err := json.Unmarshal([]byte(log), &result); err != nil {
			if outcome == "succeeded" {
				report.Outcome = "failed"
			}
			return report, nil
		}
	}
	if outcome == "succeeded" {
		adapter, err := trainingFileDigest(t.root, d.AttemptId+"/adapter/adapter_model.safetensors", 16<<20)
		config, configErr := trainingFileDigest(t.root, d.AttemptId+"/adapter/adapter_config.json", 64<<10)
		if err != nil || configErr != nil ||
			adapter != result.Adapter["adapter_model.safetensors"] || config != result.Adapter["adapter_config.json"] {
			report.Outcome = "failed"
			return report, nil
		}
		if d.TestSha256 != "" {
			e := result.Evaluation
			digest, err := trainingFileDigest(t.root, d.AttemptId+"/evaluation.json", cpuEvaluationReportMax)
			if err != nil || e == nil || !ValidTrainingEvaluation(e) || e.TestSha256 != d.TestSha256 || e.ReportSha256 != digest {
				report.Outcome = "failed"
				return report, nil
			}
			if d.ExportAdapter && e.Promotable {
				files, err := dataset.ReadAdapterFiles(t.root, d.AttemptId+"/adapter", config, adapter)
				if err != nil {
					report.Outcome = "failed"
					return report, nil
				}
				report.AdapterExport = &pb.TrainingAdapter{Config: files.Config, Weights: files.Weights}
			}
			report.Evaluation = e
		}
		report.AdapterSha256, report.ConfigSha256 = adapter, config
	} else if trainerDigest.MatchString(result.Checkpoint) {
		digest, err := trainingFileDigest(t.root, d.AttemptId+"/checkpoint.safetensors", maxCheckpointBytes)
		if err == nil && digest == result.Checkpoint {
			report.CheckpointSha256 = digest
		}
	}
	return report, nil
}
