package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ThomasHeinThura/gridhelm/internal/store"
	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	const usage = "Usage: gridhelm nodes [--json] | preview NAME --node NODE | deploy NAME --node NODE | status NAME | stop NAME | stage ALIAS --deployment NAME | publish ALIAS --deployment NAME [--project PROJECT] | route ALIAS | unstage ALIAS [--server URL] | keys {issue,list,revoke} PROJECT | downloads {list,start,status,cancel} | datasets {register,list,status,split} PROJECT | training {submit,list,status,cancel,resume,deploy} PROJECT"
	if len(args) > 0 {
		switch args[0] {
		case "keys":
			return keyCommand(args[1:], out)
		case "datasets":
			return datasetCommand(args[1:], out)
		case "training":
			return trainingCommand(args[1:], out)
		case "downloads":
			return downloadCommand(args[1:], out)
		case "preview", "deploy", "status", "stop", "activate", "publish", "stage", "route", "unstage":
			return deploymentCommand(args, out)
		}
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	if len(args) == 0 || args[0] != "nodes" {
		return errors.New(usage)
	}
	flags := flag.NewFlagSet("nodes", flag.ContinueOnError)
	flags.SetOutput(out)
	address := os.Getenv("GRIDHELM_SERVER_URL")
	if address == "" {
		address = "http://127.0.0.1:8080"
	}
	asJSON := flags.Bool("json", false, "print node inventory as JSON")
	server := flags.String("server", address, "Gridhelm server URL")
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}

	resp, err := request(*server, "GET", "v1/nodes", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("list nodes: server returned %s", resp.Status)
	}
	if *asJSON {
		var nodes []json.RawMessage
		if err := json.NewDecoder(resp.Body).Decode(&nodes); err != nil {
			return fmt.Errorf("decode nodes: %w", err)
		}
		return json.NewEncoder(out).Encode(nodes)
	}
	var nodes []struct {
		Name     string    `json:"name"`
		LastSeen time.Time `json:"last_seen"`
		Status   string    `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&nodes); err != nil {
		return fmt.Errorf("decode nodes: %w", err)
	}

	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "NAME\tLAST SEEN (UTC)\tSTATUS")
	for _, node := range nodes {
		fmt.Fprintf(table, "%s\t%s\t%s\n", node.Name, node.LastSeen.UTC().Format(time.RFC3339), node.Status)
	}
	return table.Flush()
}

func request(address, method, path string, body io.Reader) (*http.Response, error) {
	base, err := url.Parse(address)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" || base.User != nil {
		return nil, errors.New("server must be an HTTP or HTTPS URL")
	}
	req, err := http.NewRequest(method, base.JoinPath(path).String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: 10 * time.Second}
	return client.Do(req)
}

func deploymentCommand(args []string, out io.Writer) error {
	cmd := args[0]
	if len(args) < 2 || !store.DeploymentName.MatchString(args[1]) {
		return fmt.Errorf("usage: gridhelm %s NAME [options]", cmd)
	}
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(out)
	def := os.Getenv("GRIDHELM_SERVER_URL")
	if def == "" {
		def = "http://127.0.0.1:8080"
	}
	server := flags.String("server", def, "control plane URL")
	spec := store.DeployRequest{Name: args[1]}
	var deployment, project string
	if cmd == "stage" || cmd == "publish" {
		flags.StringVar(&deployment, "deployment", "", "ready local deployment")
	}
	if cmd == "publish" {
		flags.StringVar(&project, "project", "", "project owning the published alias")
	}
	var mem, disk int64
	placing := cmd == "deploy" || cmd == "preview"
	if placing {
		flags.StringVar(&spec.Mode, "mode", "", "always or on-demand")
		flags.IntVar(&spec.IdleSeconds, "idle-seconds", 0, "idle shutdown timeout (default 300)")
		flags.IntVar(&spec.QueueLimit, "queue-limit", 0, "maximum cold-start waiters (default 8)")
		flags.IntVar(&spec.StartupSeconds, "startup-seconds", 0, "cold-start deadline (default 300)")
		flags.StringVar(&spec.Node, "node", "", "worker name")
		flags.StringVar(&spec.Profile, "profile", docker.Profile, "qualified model profile")
		flags.StringVar(&spec.DownloadID, "download", "", "verified download ID for cache-only placement")
		flags.Int64Var(&mem, "memory-mib", docker.MemoryMin/docker.MiB, "reserved and limited container memory in MiB")
		flags.Int64Var(&disk, "disk-mib", docker.DiskMin/docker.MiB, "required free cache space in MiB")
	}
	if err := flags.Parse(args[2:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if project != "" && !store.DeploymentName.MatchString(project) {
		return errors.New("valid --project is required")
	}
	path := "v1/deployments/" + spec.Name
	method := "GET"
	var body io.Reader
	switch cmd {
	case "stage", "publish":
		if !store.DeploymentName.MatchString(deployment) {
			return errors.New("valid --deployment is required")
		}
		method = "PUT"
		path = "v1/routes/" + spec.Name + "/deployments/" + deployment
		if cmd == "publish" {
			path = "v1/publications/" + spec.Name + "/deployments/" + deployment
		}
	case "route", "unstage":
		path = "v1/routes/" + spec.Name
		if cmd == "unstage" {
			method = "DELETE"
		}
	}
	if cmd == "activate" {
		method = "POST"
		path += "/activation"
	}
	if cmd == "stop" {
		method = "DELETE"
	}
	if placing {
		if spec.Node == "" {
			return errors.New("--node is required")
		}
		var err error
		spec.Memory, err = docker.Bytes(mem)
		if err != nil {
			return err
		}
		spec.Disk, err = docker.Bytes(disk)
		if err != nil {
			return err
		}
		data, err := json.Marshal(spec)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		method = "POST"
		path = "v1/deployments"
		if cmd == "preview" {
			path = "v1/placement"
		}
	}
	var resp *http.Response
	var err error
	if project != "" {
		resp, err = projectRequest(method, "/v1/projects/"+project+"/routes/"+spec.Name+"/deployments/"+deployment, "", nil)
	} else {
		resp, err = request(*server, method, path, body)
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("%s: HTTP %d: %s", cmd, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_, err = io.Copy(out, resp.Body)
	return err
}
