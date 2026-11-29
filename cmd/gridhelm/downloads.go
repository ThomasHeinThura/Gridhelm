package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
)

func downloadCommand(args []string, out io.Writer) error {
	const usage = "usage: gridhelm downloads {list | start --node NODE --profile PROFILE --revision REVISION --key KEY | status ID | cancel ID} [--server URL]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("downloads "+args[0], flag.ContinueOnError)
	flags.SetOutput(out)
	address := os.Getenv("GRIDHELM_SERVER_URL")
	if address == "" {
		address = "http://127.0.0.1:8080"
	}
	server := flags.String("server", address, "control plane URL")
	input := struct {
		store.DownloadRequest
		Key string `json:"idempotency_key"`
	}{}
	path, method, want := "v1/downloads", http.MethodGet, http.StatusOK
	options := args[1:]
	switch args[0] {
	case "list":
	case "start":
		method, want = http.MethodPost, http.StatusAccepted
		flags.StringVar(&input.Node, "node", "", "managed worker name")
		flags.StringVar(&input.Profile, "profile", "", "curated profile")
		flags.StringVar(&input.Revision, "revision", "", "pinned catalog revision")
		flags.StringVar(&input.Key, "key", "", "stable idempotency key for this request")
	case "status", "cancel":
		if len(options) == 0 || !store.DownloadID.MatchString(options[0]) {
			return errors.New(usage)
		}
		path += "/" + options[0]
		options = options[1:]
		if args[0] == "cancel" {
			method = http.MethodDelete
		}
	default:
		return errors.New(usage)
	}
	if err := flags.Parse(options); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}
	var body io.Reader
	if method == http.MethodPost {
		if input.Node == "" || input.Profile == "" || input.Revision == "" || input.Key == "" {
			return errors.New(usage)
		}
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	resp, err := request(*server, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("downloads %s: HTTP %d: %s", args[0], resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
