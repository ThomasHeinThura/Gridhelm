package dataset

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

const marker = ".gridhelm-dataset-v1"

var (
	versionID   = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
	stagingName = regexp.MustCompile(`^staging-[0-9]+$`)
)

type Artifacts struct {
	root      *os.Root
	directory *os.File
}

func Open(dir string) (*Artifacts, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	f, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	a := &Artifacts{root: root, directory: f}
	if err := a.initialize(); err != nil {
		a.Close()
		return nil, err
	}
	return a, nil
}

func (a *Artifacts) initialize() error {
	info, err := a.directory.Stat()
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("dataset artifact root must be a private directory")
	}
	if err := syscall.Flock(int(a.directory.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("lock dataset artifact root: %w", err)
	}
	info, err = a.root.Lstat(marker)
	if err == nil && info.Mode().IsRegular() && info.Size() == 0 {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return errors.New("invalid dataset artifact root marker")
	}
	entries, err := fs.ReadDir(a.root.FS(), ".")
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("dataset artifact root is populated without its ownership marker")
	}
	if err := a.root.WriteFile(marker, nil, 0600); err != nil {
		return err
	}
	return a.directory.Sync()
}

func (a *Artifacts) Close() {
	a.directory.Close()
	a.root.Close()
}

// ClearStaging runs with the exclusive lock before the server accepts uploads.
func (a *Artifacts) ClearStaging() error {
	entries, err := fs.ReadDir(a.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !stagingName.MatchString(e.Name()) {
			continue
		}
		if !e.IsDir() {
			return errors.New("unexpected entry in dataset artifact root")
		}
		if err := a.root.RemoveAll(e.Name()); err != nil {
			return err
		}
	}
	return a.directory.Sync()
}

type Staged struct {
	artifacts *Artifacts
	name      string
	Manifest  Manifest
	Splits    map[string]Split
}

func (a *Artifacts) Stage(ctx context.Context, parts *multipart.Reader) (*Staged, error) {
	manifest, err := readManifest(parts)
	if err != nil {
		return nil, err
	}
	path, err := os.MkdirTemp(a.root.Name(), "staging-")
	if err != nil {
		return nil, err
	}
	s := &Staged{artifacts: a, name: filepath.Base(path), Manifest: manifest, Splits: make(map[string]Split, 3)}
	if err := s.stageSplits(ctx, parts); err != nil {
		if cleanup := s.Close(); cleanup != nil {
			return nil, cleanup
		}
		return nil, err
	}
	return s, nil
}

func (s *Staged) stageSplits(ctx context.Context, parts *multipart.Reader) error {
	dir, err := s.artifacts.root.OpenRoot(s.name)
	if err != nil {
		return err
	}
	defer dir.Close()
	seen := make(map[[32]byte]promptLocation)
	for _, name := range splitNames {
		part, err := parts.NextRawPart()
		if err != nil || part.FormName() != name || part.Header.Get("Content-Transfer-Encoding") != "" {
			return fmt.Errorf("%w: expected %s split", ErrInvalid, name)
		}
		f, err := dir.OpenFile(name+".jsonl", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
		if err != nil {
			return err
		}
		info, readErr := readSplit(ctx, name, part, f, seen)
		if readErr == nil && info.SHA256 != s.Manifest.Splits[name] {
			readErr = fmt.Errorf("%w: %s SHA-256 does not match the manifest", ErrInvalid, name)
		}
		if readErr == nil {
			readErr = f.Sync()
		}
		if err := errors.Join(readErr, f.Close()); err != nil {
			return err
		}
		s.Splits[name] = info
	}
	if _, err := parts.NextRawPart(); err != io.EOF {
		return fmt.Errorf("%w: unexpected part after test split", ErrInvalid)
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func (s *Staged) Publish(id string) error {
	if !versionID.MatchString(id) {
		return errors.New("invalid dataset version ID")
	}
	target := "version-" + id
	if _, err := s.artifacts.root.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("dataset version directory already exists or is unavailable")
	}
	if err := s.artifacts.root.Rename(s.name, target); err != nil {
		return err
	}
	s.name = target
	return s.artifacts.directory.Sync()
}

func (s *Staged) Keep() { s.name = "" }

func (s *Staged) Close() error {
	if s.name == "" {
		return nil
	}
	err := s.artifacts.root.RemoveAll(s.name)
	if err == nil {
		s.name = ""
	}
	return err
}

func (a *Artifacts) Split(id, split string) (*os.File, error) {
	if !versionID.MatchString(id) || (split != "train" && split != "validation" && split != "test") {
		return nil, ErrInvalid
	}
	return a.root.Open(filepath.Join("version-"+id, split+".jsonl"))
}
