package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

func keyCommand(args []string, out io.Writer) error {
	const usage = "usage: gridhelm keys list PROJECT | issue PROJECT NAME --aliases a,b --ttl 24h | revoke PROJECT NAME"
	if len(args) < 2 || !store.DeploymentName.MatchString(args[1]) {
		return errors.New(usage)
	}
	path := "/v1/projects/" + args[1] + "/keys"
	var method string
	var payload []byte
	switch args[0] {
	case "list":
		if len(args) != 2 {
			return errors.New(usage)
		}
		method = "GET"
	case "revoke":
		if len(args) != 3 || !store.DeploymentName.MatchString(args[2]) {
			return errors.New(usage)
		}
		method = "DELETE"
		path += "/" + args[2]
	case "issue":
		if len(args) < 3 || !store.DeploymentName.MatchString(args[2]) {
			return errors.New(usage)
		}
		flags := flag.NewFlagSet("keys issue", flag.ContinueOnError)
		aliases := flags.String("aliases", "", "allowed model aliases, comma separated")
		ttl := flags.Duration("ttl", 24*time.Hour, "key lifetime")
		if err := flags.Parse(args[3:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || *aliases == "" || *ttl < time.Second || *ttl > 30*24*time.Hour || *ttl%time.Second != 0 {
			return errors.New(usage)
		}
		b, err := json.Marshal(store.KeyRequest{Name: args[2], Aliases: strings.Split(*aliases, ","), TTL: int(*ttl / time.Second)})
		if err != nil {
			return err
		}
		payload = b
		method = "POST"
	default:
		return errors.New(usage)
	}
	resp, err := projectRequest(method, path, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("project key operation: HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(out, resp.Body)
	return err
}

func projectRequest(method, path, contentType string, body io.Reader) (*http.Response, error) {
	raw := os.Getenv("GRIDHELM_PROJECT_URL")
	if raw == "" {
		raw = "http://127.0.0.1:18090"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, errors.New("project URL must be HTTPS or loopback HTTP")
	}
	token := os.Getenv("GRIDHELM_OPERATOR_TOKEN")
	if token == "" {
		return nil, errors.New("set GRIDHELM_OPERATOR_TOKEN to your operator token")
	}
	req, err := http.NewRequest(method, u.JoinPath(path).String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return client.Do(req)
}
