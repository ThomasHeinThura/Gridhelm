package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

func trainingCommand(args []string, out io.Writer) error {
	const usage = "usage: gridhelm training {list PROJECT | status PROJECT ID | cancel PROJECT ID | submit PROJECT DATASET_ID --key KEY | resume PROJECT JOB_ID --checkpoint SHA256 --key KEY}"
	if len(args) < 2 || !store.DeploymentName.MatchString(args[1]) {
		return errors.New(usage)
	}
	path := "/v1/projects/" + args[1] + "/training-jobs"
	method, contentType := http.MethodGet, ""
	var body io.Reader
	switch args[0] {
	case "list":
		if len(args) != 2 {
			return errors.New(usage)
		}
	case "status", "cancel":
		if len(args) != 3 || !store.DownloadID.MatchString(args[2]) {
			return errors.New(usage)
		}
		path += "/" + args[2]
		if args[0] == "cancel" {
			method = http.MethodDelete
		}
	case "submit", "resume":
		if len(args) < 3 || !store.DownloadID.MatchString(args[2]) {
			return errors.New(usage)
		}
		flags := flag.NewFlagSet("training "+args[0], flag.ContinueOnError)
		flags.SetOutput(out)
		key := flags.String("key", "", "stable idempotency key for this request")
		var checkpoint *string
		if args[0] == "resume" {
			checkpoint = flags.String("checkpoint", "", "SHA-256 from the completed attempt")
			path += "/" + args[2] + "/resume"
		}
		if err := flags.Parse(args[3:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *key == "" || checkpoint != nil && *checkpoint == "" {
			return errors.New(usage)
		}
		var req any = store.TrainingRequest{DatasetID: args[2], Recipe: store.CPUTrainingRecipe, Key: *key}
		if checkpoint != nil {
			req = store.TrainingResumeRequest{CheckpointSHA256: *checkpoint, Key: *key}
		}
		payload, err := json.Marshal(req)
		if err != nil {
			return err
		}
		method, contentType, body = http.MethodPost, "application/json", bytes.NewReader(payload)
	default:
		return errors.New(usage)
	}
	resp, err := projectRequest(method, path, contentType, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("training job: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
