package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"

	"github.com/ThomasHeinThura/gridhelm/internal/dataset"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

func datasetCommand(args []string, out io.Writer) error {
	const usage = "usage: gridhelm datasets {list PROJECT | status PROJECT ID | split PROJECT ID SPLIT | register PROJECT NAME --key KEY --train FILE --validation FILE --test FILE}"
	if len(args) < 2 || !store.DeploymentName.MatchString(args[1]) {
		return errors.New(usage)
	}
	path := "/v1/projects/" + args[1] + "/datasets"
	switch args[0] {
	case "list":
		if len(args) != 2 {
			return errors.New(usage)
		}
	case "status", "split":
		argCount := 3
		if args[0] == "split" {
			argCount = 4
		}
		if len(args) != argCount || !store.DownloadID.MatchString(args[2]) {
			return errors.New(usage)
		}
		path += "/" + args[2]
		if argCount == 4 {
			if args[3] != "train" && args[3] != "validation" && args[3] != "test" {
				return errors.New(usage)
			}
			path += "/splits/" + args[3]
		}
	case "register":
		if len(args) < 3 || !store.DeploymentName.MatchString(args[2]) {
			return errors.New(usage)
		}
		return registerDataset(path, args[2:], out)
	default:
		return errors.New(usage)
	}
	resp, err := projectRequest(http.MethodGet, path, "", nil)
	return datasetResponse(resp, err, out)
}

func registerDataset(path string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("datasets register", flag.ContinueOnError)
	flags.SetOutput(out)
	meta := dataset.Manifest{Name: args[0], Splits: make(map[string]string, 3)}
	flags.StringVar(&meta.Key, "key", "", "stable idempotency key for this dataset version")
	names := []string{"train", "validation", "test"}
	paths := make([]string, len(names))
	for i, name := range names {
		flags.StringVar(&paths[i], name, "", name+" JSONL file")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if meta.Key == "" || flags.NArg() != 0 {
		return errors.New("provide --key and all three split files")
	}
	files := make([]*os.File, 0, len(names))
	for i, name := range names {
		info, err := os.Stat(paths[i])
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > dataset.MaxSplitBytes {
			return fmt.Errorf("%s must be a nonempty regular file no larger than %d bytes", name, dataset.MaxSplitBytes)
		}
		f, err := os.Open(paths[i])
		if err != nil {
			return err
		}
		defer f.Close()
		digest := sha256.New()
		n, err := io.Copy(digest, io.LimitReader(f, dataset.MaxSplitBytes+1))
		if err != nil {
			return err
		}
		if n != info.Size() {
			return fmt.Errorf("%s changed while reading", name)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
		meta.Splits[name] = hex.EncodeToString(digest.Sum(nil))
		files = append(files, f)
	}
	manifest, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	r, w := io.Pipe()
	defer r.Close()
	body := multipart.NewWriter(w)
	contentType := body.FormDataContentType()
	go func() {
		err := body.WriteField("manifest", string(manifest))
		for i, name := range names {
			if err != nil {
				break
			}
			var part io.Writer
			part, err = body.CreateFormFile(name, name+".jsonl")
			if err == nil {
				_, err = io.Copy(part, io.LimitReader(files[i], dataset.MaxSplitBytes+1))
			}
		}
		if err == nil {
			err = body.Close()
		}
		w.CloseWithError(err)
	}()
	resp, err := projectRequest(http.MethodPost, path, contentType, r)
	return datasetResponse(resp, err, out)
}

func datasetResponse(resp *http.Response, err error, out io.Writer) error {
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("dataset operation: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
