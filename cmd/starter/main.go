package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/elenaochkina/dbtest/provider"
	dbtemporal "github.com/elenaochkina/dbtest/temporal"
	"github.com/elenaochkina/dbtest/temporal/workflows"

	"go.temporal.io/sdk/client"
)

// starter triggers one workflow execution and waits for it. It talks only to the Temporal server;
func main() {
	// Parse flags.
	cloudName := flag.String("cloud", "local", "cloud name (local, aws, gcp)")
	providerName := flag.String("provider", "docker", "provider name (docker, rds, aurora, cloudsql)")
	vcpu := flag.Float64("vcpu", 2, "cluster vCPU")
	memoryMiB := flag.Int("memory-mib", 8192, "cluster memory (MiB)")
	diskGiB := flag.Int("disk-gib", 0, "cluster disk (GiB); 0 = provider default")
	pgVersion := flag.String("pg-version", "18", "postgres engine version")
	scaleFactor := flag.Int("scale", 1, "pgbench scale factor")
	workflowName := flag.String("workflow", "recovery", "workflow to run (recovery)")
	workflowID := flag.String("id", "", "workflow id (default: workflow name)")

	// recovery only.
	disruption := flag.String("disruption", "crash", "disruption to apply (restart, failover, crash)")
	repetitions := flag.Int("repetitions", 3, "how many times to disrupt")
	settle := flag.Duration("settle", 30*time.Second, "wait after each disruption before the next")
	highAvailability := flag.Bool("ha", false, "provision with a standby, which failover needs")
	probeInterval := flag.Duration("probe-interval", 0, "time between probe samples; 0 leaves the prober's default")
	probeTimeout := flag.Duration("probe-timeout", 0, "probe connect and read timeout; 0 leaves the prober's default")
	probeWriteTimeout := flag.Duration("probe-write-timeout", 0, "probe write timeout; 0 leaves the prober's default")
	flag.Parse()

	if *workflowID == "" {
		*workflowID = *workflowName
	}

	hostPort := os.Getenv("TEMPORAL_ADDRESS")
	if hostPort == "" {
		hostPort = client.DefaultHostPort // localhost:7233
	}
	c, err := client.Dial(client.Options{HostPort: hostPort})
	if err != nil {
		slog.Error("temporal dial failed", "error", err)
		os.Exit(1)
	}
	defer c.Close()

	// Build the workflow config.
	request := provider.ProvisionRequest{
		VCPU:             *vcpu,
		MemoryMiB:        *memoryMiB,
		DiskGiB:          *diskGiB,
		PostgresVersion:  *pgVersion,
		HighAvailability: *highAvailability,
	}
	var (
		wf  any
		cfg any
	)
	switch *workflowName {
	case "recovery":
		wf = workflows.RecoveryWorkflow
		cfg = workflows.RecoveryWorkflowConfig{
			Cloud:             provider.CloudName(*cloudName),
			Provider:          provider.DBServiceName(*providerName),
			Request:           request,
			Disruption:        provider.Disruption(*disruption),
			Repetitions:       *repetitions,
			Settle:            *settle,
			Scale:             *scaleFactor,
			ProbeInterval:     *probeInterval,
			ProbeTimeout:      *probeTimeout,
			ProbeWriteTimeout: *probeWriteTimeout,
		}
	default:
		slog.Error("unknown workflow", "workflow", *workflowName)
		os.Exit(1)
	}

	// Submit it and wait.
	we, err := c.ExecuteWorkflow(context.Background(), client.StartWorkflowOptions{
		ID:        *workflowID,
		TaskQueue: dbtemporal.TaskQueue,
	}, wf, cfg)
	if err != nil {
		slog.Error("start workflow failed", "error", err)
		os.Exit(1)
	}
	slog.Info("workflow started", "workflow_id", we.GetID(), "run_id", we.GetRunID())

	if err := we.Get(context.Background(), nil); err != nil {
		slog.Error("workflow failed", "error", err)
		os.Exit(1)
	}
	slog.Info("workflow completed")
}
