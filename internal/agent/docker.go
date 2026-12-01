package agent

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/ThomasHeinThura/gridhelm/plugins/runtime/docker"
	pb "github.com/ThomasHeinThura/gridhelm/proto/agent/v1"
)

func manageDocker(ctx context.Context, client pb.LocalDockerServiceClient, w *docker.Worker, activation *activationProxy, trainer *docker.TrainingRunner) {
	report := &pb.WorkerSample{Node: w.Node}
	var revision string
	var checked time.Time
	for ctx.Err() == nil {
		if checked.IsZero() || (revision == "" && time.Since(checked) > 30*time.Second) {
			call, cancel := context.WithTimeout(ctx, 15*time.Second)
			err := w.CheckProfile(call)
			cancel()
			if err == nil {
				revision = w.Revision
			} else {
				log.Printf("Docker profile unavailable: %v", err)
			}
			checked = time.Now()
		}
		report.ProfileRevision = revision
		report.SupportsDownloads = true
		report.ActivationEndpoint = w.ActivationEndpoint
		report.ProxyEndpoint = w.ProxyEndpoint
		if trainer != nil {
			report.TrainingReadiness = trainer.Readiness()
		}
		data, err := os.ReadFile("/proc/meminfo")
		var total, used, disk int64
		if err == nil {
			total, used, err = parseMemory(string(data))
		}
		if err == nil {
			disk, err = docker.FreeDisk()
		}
		if err == nil {
			report.AvailableMemory = total - used
			report.AvailableDisk = disk
			need, complete, cacheErr := w.CacheRequirement()
			if cacheErr != nil {
				report.ProfileRevision = ""
			}
			report.DownloadBytes = need
			report.CacheComplete = &complete
			call, cancel := context.WithTimeout(ctx, 5*time.Second)
			desired, e := client.Sync(call, report)
			cancel()
			err = e
			if err == nil {
				previous := report.Download
				report = &pb.WorkerSample{Node: w.Node}
				if work := desired.Training; work != nil && trainer != nil && desired.Id == "" && desired.Download == nil {
					call, cancel := context.WithTimeout(ctx, 25*time.Second)
					report.TrainingStopped, err = trainer.Apply(call, work, total-used)
					cancel()
				}
				if d := desired.Download; d != nil && desired.Id == "" {
					if previous != nil && previous.Id == d.Id && previous.State != "downloading" && !d.Cancel {
						report.Download = previous
					} else {
						report.Download = w.ApplyDownload(d, disk)
					}
				}
				plan, state := activation.plan(desired)
				if desired.Id != "" {
					var endpoint string
					var actionErr error
					if plan != nil {
						call, cancel = context.WithTimeout(ctx, 25*time.Second)
						state, endpoint, actionErr = w.Apply(call, plan, total-used, disk, trainer)
						cancel()
						if state == "ready" {
							report.DeploymentAdapter = plan.Adapter
						}
						if desired.Mode == "on-demand" && !desired.Stop && plan.Stop && state == "stopped" {
							state = "idle"
						}
					}
					activation.observe(desired, state)
					report.DeploymentId = desired.Id
					report.Stopping = desired.Stop
					report.Generation = desired.Generation
					report.State = state
					report.Endpoint = endpoint
					if actionErr != nil {
						report.Detail = actionErr.Error()
					}
				}
			}
		}
		if err != nil {
			log.Printf("local Docker sync: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
