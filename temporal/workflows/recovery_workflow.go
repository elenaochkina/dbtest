package workflows

import (
	"time"

	"github.com/elenaochkina/dbtest/harness"
	"github.com/elenaochkina/dbtest/probe"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/activities"
	"github.com/google/uuid"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type RecoveryWorkflowConfig struct {
	Cloud       provider.CloudName
	Provider    provider.DBServiceName
	Request     provider.ProvisionRequest
	Disruption  provider.Disruption
	Repetitions int
	// Settle is how long to wait after each disruption before the next one,
	Settle time.Duration

	Scale             int
	ProbeInterval     time.Duration
	ProbeTimeout      time.Duration
	ProbeWriteTimeout time.Duration
}

// onceOnly is for activities a retry would corrupt: disrupting twice is two
// disruptions, and stopping a container twice finds it already gone.
var onceOnly = workflow.ActivityOptions{
	StartToCloseTimeout: 20 * time.Minute,
	RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 1},
}

// RecoveryWorkflow measures how long a database is unavailable across repeate disruptions.
// It seeds the database, starts a prober, disrupts N times, then
// stops the prober and records one row per disruption.
func RecoveryWorkflow(ctx workflow.Context, cfg RecoveryWorkflowConfig) (err error) {
	ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions)
	var (
		runs *activities.StateDBActivities
		prov *activities.ProviderActivities
		harn *activities.HarnessActivities
	)

	// Cheapest possible failure: before anything is provisioned.
	if err = workflow.ExecuteActivity(ctx, prov.CheckSupported, activities.CheckSupportedInput{
		Cloud:      cfg.Cloud,
		Provider:   cfg.Provider,
		Request:    cfg.Request,
		Disruption: cfg.Disruption,
	}).Get(ctx, nil); err != nil {
		return err
	}

	var runner activities.ResolvedRunner
	if err = workflow.ExecuteActivity(ctx, harn.ResolveRunner, activities.RunnerInput{
		Cloud: cfg.Cloud,
	}).Get(ctx, &runner); err != nil {
		return err
	}

	var runID uuid.UUID
	if err = workflow.ExecuteActivity(ctx, runs.StartRun, activities.StartRunInput{
		Scenario:    "recovery",
		Cloud:       cfg.Cloud,
		Provider:    cfg.Provider,
		Request:     cfg.Request,
		Repetitions: cfg.Repetitions,
	}).Get(ctx, &runID); err != nil {
		return err
	}
	end := activities.EndRunInput{RunID: runID}
	defer func() {
		dctx, _ := workflow.NewDisconnectedContext(ctx)
		dctx = workflow.WithActivityOptions(dctx, defaultActivityOptions)
		end.Passed = err == nil
		_ = workflow.ExecuteActivity(dctx, runs.EndRun, end).Get(dctx, nil)
	}()

	var password string
	if err = workflow.SideEffect(ctx, func(workflow.Context) any {
		return uuid.NewString()
	}).Get(&password); err != nil {
		return err
	}

	// Assign clusterID before it exists, so cleanup is registered before Provision can fail.
	// Deprovision treats a missing cluster as success.
	clusterID := "dbtest-" + runID.String()
	defer func() {
		dctx, _ := workflow.NewDisconnectedContext(ctx)
		dctx = workflow.WithActivityOptions(dctx, defaultActivityOptions)
		end.DeleteStartedAt = workflow.Now(dctx)
		derr := workflow.ExecuteActivity(dctx, prov.Deprovision, activities.DeprovisionInput{
			Cloud:     cfg.Cloud,
			Provider:  cfg.Provider,
			ClusterID: clusterID,
		}).Get(dctx, nil)
		if derr == nil {
			end.DeletedAt = workflow.Now(dctx)
		} else if err == nil {
			err = derr
		}
	}()

	var cluster provider.ClusterInfo
	end.ProvisionStartedAt = workflow.Now(ctx)
	if err = workflow.ExecuteActivity(ctx, prov.Provision, activities.ProvisionInput{
		Cloud:    cfg.Cloud,
		Provider: cfg.Provider,
		Request:  cfg.Request,
		Token:    clusterID,
		Password: password,
	}).Get(ctx, &cluster); err != nil {
		return err
	}
	end.Region = cluster.Region
	end.InstanceClass = cluster.InstanceClass

	if err = workflow.ExecuteActivity(ctx, prov.WaitForReady, activities.WaitForReadyInput{
		Cloud:    cfg.Cloud,
		Provider: cfg.Provider,
		Cluster:  cluster,
	}).Get(ctx, nil); err != nil {
		return err
	}
	end.ReadyAt = workflow.Now(ctx)

	if err = workflow.ExecuteActivity(ctx, prov.CheckPGParameters, activities.CheckPGParametersInput{
		Cloud:        cfg.Cloud,
		Cluster:      cluster,
		PGParameters: cfg.Request.PGParameters,
	}).Get(ctx, nil); err != nil {
		return err
	}

	// Seeding finishes before the prober starts
	if err = workflow.ExecuteActivity(ctx, harn.InitializeBenchContainer, activities.BenchContainerInput{
		Cloud:    cfg.Cloud,
		Runner:   runner.Name,
		Image:    runner.Images.Bench,
		Name:     "dbtest-seed-" + runID.String(),
		DSN:      cluster.PrivateConnInfo.URL(cluster.Password),
		Workload: "pgbench",
		Scale:    cfg.Scale,
	}).Get(ctx, nil); err != nil {
		return err
	}

	var probeHandle harness.Handle
	if err = workflow.ExecuteActivity(ctx, harn.StartProbe, activities.ProbeInput{
		Cloud:        cfg.Cloud,
		Runner:       runner.Name,
		Image:        runner.Images.Probe,
		Name:         "dbtest-probe-" + runID.String(),
		DSN:          cluster.PrivateConnInfo.URL(cluster.Password),
		Interval:     cfg.ProbeInterval,
		Timeout:      cfg.ProbeTimeout,
		WriteTimeout: cfg.ProbeWriteTimeout,
	}).Get(ctx, &probeHandle); err != nil {
		return err
	}
	// Stops the probe when the workflow returns before the stop below succeeds.
	probeStopped := false
	defer func() {
		if probeStopped {
			return
		}
		dctx, _ := workflow.NewDisconnectedContext(ctx)
		dctx = workflow.WithActivityOptions(dctx, onceOnly)
		_ = workflow.ExecuteActivity(dctx, harn.StopProbe, activities.ContainerInput{
			Cloud:  cfg.Cloud,
			Runner: runner.Name,
			Handle: probeHandle,
		}).Get(dctx, nil)
	}()

	var probing bool
	if err = workflow.ExecuteActivity(ctx, harn.CheckProbeReadiness, activities.ProbeReadyInput{
		Cloud:  cfg.Cloud,
		Runner: runner.Name,
		Image:  runner.Images.Probe,
		Name:   "dbtest-sampling-" + runID.String(),
		DSN:    cluster.PrivateConnInfo.URL(cluster.Password),
	}).Get(ctx, &probing); err != nil {
		return err
	}
	if !probing {
		return temporal.NewNonRetryableApplicationError(
			"probe never advanced its counter", "ProbeNotSampling", nil)
	}

	// A baseline before the first disruption.
	// The prober needs successful samples to establish lastOK before the first
	// disruption has something to measure from.
	if err = workflow.Sleep(ctx, cfg.Settle); err != nil {
		return err
	}

	// A timestamp per each disruption; when workflow starts it.
	disruptedAt := make([]time.Time, 0, cfg.Repetitions)

	for i := 0; i < cfg.Repetitions; i++ {
		if err = waitForSwitchoverReadiness(ctx, prov, cfg, cluster); err != nil {
			return err
		}
		octx := workflow.WithActivityOptions(ctx, onceOnly)
		disruptedAt = append(disruptedAt, workflow.Now(ctx))
		if err = workflow.ExecuteActivity(octx, prov.Disrupt, activities.DisruptInput{
			Cloud:      cfg.Cloud,
			Provider:   cfg.Provider,
			Cluster:    cluster,
			Disruption: cfg.Disruption,
			// Disrupt returns refreshed connection info: a restarted container
			// comes back on a different port.
		}).Get(ctx, &cluster); err != nil {
			return err
		}
		if err = workflow.ExecuteActivity(ctx, prov.WaitForReady, activities.WaitForReadyInput{
			Cloud:    cfg.Cloud,
			Provider: cfg.Provider,
			Cluster:  cluster,
		}).Get(ctx, nil); err != nil {
			return err
		}
		if err = workflow.Sleep(ctx, cfg.Settle); err != nil {
			return err
		}
		_ = workflow.ExecuteActivity(ctx, harn.PublishOutages, activities.ContainerInput{
			Cloud:  cfg.Cloud,
			Runner: runner.Name,
			Handle: probeHandle,
		}).Get(ctx, nil)
	}

	// Stopped here rather than in a defer: the result feeds SaveDowntimeResults,
	// and a defer runs too late to hand it anywhere.
	var result probe.Result
	octx := workflow.WithActivityOptions(ctx, onceOnly)
	if err = workflow.ExecuteActivity(octx, harn.StopProbe, activities.ContainerInput{
		Cloud:  cfg.Cloud,
		Runner: runner.Name,
		Handle: probeHandle,
	}).Get(ctx, &result); err != nil {
		return err
	}
	probeStopped = true

	return workflow.ExecuteActivity(ctx, runs.SaveDowntimeResults, activities.SaveDowntimeInput{
		RunID:       runID,
		Provider:    cfg.Provider,
		Disruption:  cfg.Disruption,
		Result:      result,
		DisruptedAt: disruptedAt,
	}).Get(ctx, nil)
}

// waitForSwitchoverReadiness checks every minute, for up to 30 minutes, until the cluster
// accepts the next disruption.
func waitForSwitchoverReadiness(ctx workflow.Context, prov *activities.ProviderActivities, cfg RecoveryWorkflowConfig, cluster provider.ClusterInfo) error {
	for range 30 {
		var ready bool
		if err := workflow.ExecuteActivity(ctx, prov.SwitchoverReadiness, activities.SwitchoverReadinessInput{
			Cloud:    cfg.Cloud,
			Provider: cfg.Provider,
			Cluster:  cluster,
		}).Get(ctx, &ready); err != nil {
			return err
		}
		if ready {
			return nil
		}
		if err := workflow.Sleep(ctx, time.Minute); err != nil {
			return err
		}
	}
	return temporal.NewNonRetryableApplicationError(
		"cluster did not accept the next disruption within 30 minutes", "SwitchoverReadinessTimeout", nil)
}
