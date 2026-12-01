package dataset

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

const (
	AdapterConfigName  = "adapter_config.json"
	AdapterWeightsName = "adapter_model.safetensors"
	AdapterConfigMax   = 64 << 10
	AdapterBundleMax   = 3 << 20
)

type AdapterFiles struct {
	Config, Weights []byte
}

func (f AdapterFiles) Verify(configSHA, weightsSHA string) bool {
	return len(f.Config) > 0 && len(f.Config) <= AdapterConfigMax && len(f.Weights) > 0 &&
		len(f.Config)+len(f.Weights) <= AdapterBundleMax &&
		fmt.Sprintf("%x", sha256.Sum256(f.Config)) == configSHA &&
		fmt.Sprintf("%x", sha256.Sum256(f.Weights)) == weightsSHA
}

func ReadAdapterFiles(parent *os.Root, path, configSHA, weightsSHA string) (AdapterFiles, error) {
	info, err := parent.Lstat(path)
	if err != nil {
		return AdapterFiles{}, err
	}
	if !info.IsDir() {
		return AdapterFiles{}, errors.New("adapter directory is invalid")
	}
	dir, err := parent.OpenRoot(path)
	if err != nil {
		return AdapterFiles{}, err
	}
	defer dir.Close()
	config, err := readAdapterFile(dir, AdapterConfigName, AdapterConfigMax)
	if err != nil {
		return AdapterFiles{}, err
	}
	weights, err := readAdapterFile(dir, AdapterWeightsName, int64(AdapterBundleMax-len(config)))
	if err != nil {
		return AdapterFiles{}, err
	}
	files := AdapterFiles{Config: config, Weights: weights}
	if !files.Verify(configSHA, weightsSHA) {
		return AdapterFiles{}, errors.New("training adapter digest mismatch")
	}
	return files, nil
}

func readAdapterFile(dir *os.Root, name string, limit int64) ([]byte, error) {
	file, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, errors.New("invalid training adapter file")
	}
	return io.ReadAll(io.LimitReader(file, limit+1))
}

func (a *Artifacts) TrainingAdapter(attempt, configSHA, weightsSHA string) (AdapterFiles, error) {
	if !versionID.MatchString(attempt) {
		return AdapterFiles{}, errors.New("invalid training adapter attempt")
	}
	return ReadAdapterFiles(a.root, "training-adapter-"+attempt, configSHA, weightsSHA)
}

func (a *Artifacts) PublishTrainingAdapter(attempt string, files AdapterFiles, configSHA, weightsSHA string) error {
	if !versionID.MatchString(attempt) || !files.Verify(configSHA, weightsSHA) {
		return errors.New("invalid training adapter to publish")
	}
	target := "training-adapter-" + attempt
	if _, err := a.root.Lstat(target); err == nil {
		if _, err := a.TrainingAdapter(attempt, configSHA, weightsSHA); err != nil {
			return err
		}
		return a.directory.Sync()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(a.root.Name(), "staging-")
	if err != nil {
		return err
	}
	name := filepath.Base(stage)
	defer a.root.RemoveAll(name)
	dir, err := a.root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer dir.Close()
	for _, item := range []struct {
		name string
		data []byte
	}{{AdapterConfigName, files.Config}, {AdapterWeightsName, files.Weights}} {
		file, err := dir.OpenFile(item.name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0400)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(item.data)
		if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
			return err
		}
	}
	stageDir, err := dir.Open(".")
	if err != nil {
		return err
	}
	if err := errors.Join(stageDir.Sync(), stageDir.Close()); err != nil {
		return err
	}
	if err := a.root.Rename(name, target); err != nil {
		return err
	}
	return a.directory.Sync()
}
