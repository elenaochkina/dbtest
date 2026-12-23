// Package activities holds the side-effecting step logic the workflows schedule.
package activities

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/elenaochkina/dbtest/probe"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	"github.com/elenaochkina/dbtest/provider/dbservice"
	"github.com/elenaochkina/dbtest/telemetry"
	"go.temporal.io/sdk/temporal"
)

type ProvisionInput struct {
	Cloud    provider.CloudName
	Provider provider.DBServiceName
	Request  provider.ProvisionRequest
	Token    string
	Password string
}

type WaitForReadyInput struct {
	Cloud    provider.CloudName
	Provider provider.DBServiceName
	Cluster  provider.ClusterInfo
}

type DeprovisionInput struct {
	Cloud     provider.CloudName
	Provider  provider.DBServiceName
	ClusterID string
}

type DisruptInput struct {
	Cloud      provider.CloudName
	Provider   provider.DBServiceName
	Cluster    provider.ClusterInfo
	Disruption provider.Disruption
}

// SwitchoverReadinessInput names the cluster to check.
type SwitchoverReadinessInput struct {
	Cloud    provider.CloudName
	Provider provider.DBServiceName
	Cluster  provider.ClusterInfo
}

type CheckSupportedInput struct {
	Cloud      provider.CloudName
	Provider   provider.DBServiceName
	Request    provider.ProvisionRequest
	Disruption provider.Disruption
}

// CheckPGParametersInput names the cluster and the parameters it was created with.
type CheckPGParametersInput struct {
	Cloud        provider.CloudName
	Cluster      provider.ClusterInfo
	PGParameters provider.PGParameters
}

// ProviderActivities own the cluster lifecycle — provision, wait for ready, and
// tear down — through a provider.
type ProviderActivities struct {
	tel *telemetry.Telemetry
}

func NewProviderActivities(tel *telemetry.Telemetry) *ProviderActivities {
	return &ProviderActivities{tel: tel}
}

func (a *ProviderActivities) Provision(ctx context.Context, input ProvisionInput) (provider.ClusterInfo, error) {
	p, err := a.service(input.Cloud, input.Provider)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	cluster, err := p.Provision(ctx, input.Request, input.Token, input.Password)
	if err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("provision: %w", err)
	}
	return cluster, nil
}

func (a *ProviderActivities) WaitForReady(ctx context.Context, input WaitForReadyInput) error {
	p, err := a.service(input.Cloud, input.Provider)
	if err != nil {
		return err
	}
	return p.WaitForReady(ctx, input.Cluster)
}

// TODO: expired AWS credentials exhaust the default retries within seconds and
// leave the cluster running. Schedule this activity with a slower retry policy
// (30s backoff up to 5m, bounded by a ScheduleToCloseTimeout).
func (a *ProviderActivities) Deprovision(ctx context.Context, input DeprovisionInput) error {
	p, err := a.service(input.Cloud, input.Provider)
	if err != nil {
		return err
	}
	return p.Deprovision(ctx, input.ClusterID)
}

// Disrupt interrupts the running cluster and returns refreshed connection info.
// It returns once the cluster has settled, so a caller disrupting repeatedly
// does not overlap one recovery with the next.
func (a *ProviderActivities) Disrupt(ctx context.Context, input DisruptInput) (provider.ClusterInfo, error) {
	p, err := a.service(input.Cloud, input.Provider)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	cluster, err := p.Disrupt(ctx, input.Cluster, input.Disruption)
	if err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("%s cluster: %w", input.Disruption, err)
	}
	return cluster, nil
}

// SwitchoverReadiness reports whether the cluster accepts the next disruption now.
func (a *ProviderActivities) SwitchoverReadiness(ctx context.Context, input SwitchoverReadinessInput) (bool, error) {
	p, err := a.service(input.Cloud, input.Provider)
	if err != nil {
		return false, err
	}
	return p.SwitchoverReadiness(ctx, input.Cluster)
}

// CheckSupported reports whether the service runs in the cloud, sets the
// requested Postgres parameters and supports the disruption, from the
// registries alone, before anything is provisioned. An empty disruption skips
// the disruption check.
func (a *ProviderActivities) CheckSupported(ctx context.Context, input CheckSupportedInput) error {
	// Retrying cannot change any answer.
	if !cloud.Supports(input.Cloud, input.Provider) {
		return temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("%s does not run in %s", input.Provider, input.Cloud),
			"UnsupportedCloud", nil,
		)
	}
	if unsupported := dbservice.UnsupportedParameters(input.Provider, input.Request.PGParameters); len(unsupported) > 0 {
		return temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("%s cannot set Postgres parameters %s", input.Provider, strings.Join(unsupported, ", ")),
			"UnsupportedParameter", nil,
		)
	}
	if input.Disruption == "" {
		return nil
	}
	if !slices.Contains(dbservice.Disruptions(input.Provider, input.Request), input.Disruption) {
		return temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("provider %q cannot %s this cluster", input.Provider, input.Disruption),
			"UnsupportedDisruption", nil,
		)
	}
	if a.tel != nil {
		a.tel.Logger.Info("disruption supported",
			slog.String("cloud", string(input.Cloud)),
			slog.String("provider", string(input.Provider)),
			slog.String("disruption", string(input.Disruption)),
		)
	}
	return nil
}

// CheckPGParameters reads the set Postgres parameters from the cluster and
// fails if one differs from the request or waits for a restart. It does nothing
// when no parameter is set.
func (a *ProviderActivities) CheckPGParameters(ctx context.Context, input CheckPGParametersInput) error {
	requested := input.PGParameters.Settings()
	if len(requested) == 0 {
		return nil
	}
	c, err := cloud.NewCloudProvider(input.Cloud)
	if err != nil {
		return fmt.Errorf("cloud %q: %w", input.Cloud, err)
	}
	actual, err := dbservice.ReadPGParameters(ctx, c, a.tel, input.Cluster, slices.Sorted(maps.Keys(requested)))
	if err != nil {
		return err
	}
	if mismatches := pgParameterMismatches(requested, actual); len(mismatches) > 0 {
		return temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("%s did not apply Postgres parameters: %s", input.Cluster.ID, strings.Join(mismatches, "; ")),
			"ParameterNotApplied", nil,
		)
	}
	if a.tel != nil {
		a.tel.Logger.Info("Postgres parameters applied", slog.String("cluster", input.Cluster.ID))
	}
	return nil
}

// pgParameterMismatches returns, sorted by name, each requested parameter
// whose actual value differs or waits for a restart.
func pgParameterMismatches(requested map[string]string, actual probe.PGParameters) []string {
	var mismatches []string
	for _, name := range slices.Sorted(maps.Keys(requested)) {
		parameter, ok := actual.Parameters[name]
		switch {
		case !ok:
			mismatches = append(mismatches, name+": not reported")
		case parameter.Value != requested[name]:
			mismatches = append(mismatches, fmt.Sprintf("%s: requested %s, got %s", name, requested[name], parameter.Value))
		case parameter.PendingRestart:
			mismatches = append(mismatches, name+": waits for a restart")
		}
	}
	return mismatches
}

// service builds the named database service in the named cloud.
func (a *ProviderActivities) service(cloudName provider.CloudName, name provider.DBServiceName) (dbservice.DBService, error) {
	c, err := cloud.NewCloudProvider(cloudName)
	if err != nil {
		return nil, fmt.Errorf("cloud %q: %w", cloudName, err)
	}
	service, err := dbservice.NewDBService(name, c, a.tel)
	if err != nil {
		return nil, fmt.Errorf("database service %q: %w", name, err)
	}
	return service, nil
}
