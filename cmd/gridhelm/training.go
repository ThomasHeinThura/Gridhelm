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
	const usage = "usage: gridhelm training {list PROJECT | status PROJECT ID | cancel PROJECT ID | submit PROJECT DATASET_ID --key KEY [--evaluate] | resume PROJECT JOB_ID --checkpoint SHA256 --key KEY | deploy PROJECT JOB_ID --name DEPLOYMENT}"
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
	case "deploy":
		if len(args) != 5 || !store.DownloadID.MatchString(args[2]) || args[3] != "--name" || !store.DeploymentName.MatchString(args[4]) {
			return errors.New(usage)
		}
		path += "/" + args[2] + "/deploy"
		payload, err := json.Marshal(map[string]string{"name": args[4]})
		if err != nil {
			return err
		}
		method, contentType, body = http.MethodPost, "application/json", bytes.NewReader(payload)
	case "submit", "resume":
		if len(args) < 3 || !store.DownloadID.MatchString(args[2]) {
			return errors.New(usage)
		}
		flags := flag.NewFlagSet("training "+args[0], flag.ContinueOnError)
		flags.SetOutput(out)
		key := flags.String("key", "", "stable idempotency key for this request")
		var checkpoint *string
		var evaluate bool
		if args[0] == "resume" {
			checkpoint = flags.String("checkpoint", "", "SHA-256 from the completed attempt")
			path += "/" + args[2] + "/resume"
		} else {
			flags.BoolVar(&evaluate, "evaluate", false, "score the adapter against the registered two-row test split")
		}
		if err := flags.Parse(args[3:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *key == "" || checkpoint != nil && *checkpoint == "" {
			return errors.New(usage)
		}
		recipe := store.CPUTrainingRecipe
		if evaluate {
			recipe = store.CPUEvaluationRecipe
		}
		var req any = store.TrainingRequest{DatasetID: args[2], Recipe: recipe, Key: *key}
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
