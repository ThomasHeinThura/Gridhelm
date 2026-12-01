package dataset

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestTrainingAdapterPublicationIsPrivateAndImmutable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "artifacts")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	artifacts, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer artifacts.Close()
	id := "00000000-0000-0000-0000-000000000001"
	files := AdapterFiles{Config: []byte("config"), Weights: []byte("weights")}
	digest := func(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
	configSHA, weightsSHA := digest(files.Config), digest(files.Weights)
	for range 2 {
		if err := artifacts.PublishTrainingAdapter(id, files, configSHA, weightsSHA); err != nil {
			t.Fatal(err)
		}
	}
	published, err := artifacts.TrainingAdapter(id, configSHA, weightsSHA)
	if err != nil || !bytes.Equal(published.Weights, files.Weights) || !bytes.Equal(published.Config, files.Config) {
		t.Fatal("wrong durable adapter bytes", err)
	}
	target := filepath.Join(dir, "training-adapter-"+id, "adapter_config.json")
	if info, err := os.Stat(target); err != nil || info.Mode().Perm() != 0400 {
		t.Fatal("adapter files must be private", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("alter!"), 0400); err != nil {
		t.Fatal(err)
	}
	if _, err := artifacts.TrainingAdapter(id, configSHA, weightsSHA); err == nil {
		t.Fatal("read accepted same-size corruption")
	}
	if err := artifacts.PublishTrainingAdapter(id, files, configSHA, weightsSHA); err == nil {
		t.Fatal("replay overwrote a corrupted published adapter")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, files.Config, 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../other", target); err != nil {
		t.Fatal(err)
	}
	if _, err := artifacts.TrainingAdapter(id, configSHA, weightsSHA); err == nil {
		t.Fatal("read accepted a linked file")
	}
}
