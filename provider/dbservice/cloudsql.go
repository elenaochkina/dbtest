package dbservice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	gcpcloud "github.com/elenaochkina/dbtest/provider/cloud/gcp"
	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/google/uuid"
	"google.golang.org/api/googleapi"
	sqladmin "google.golang.org/api/sqladmin/v1"
)

// cloudsqlservice provisions Postgres on Cloud SQL.
type cloudsqlservice struct {
	client  *sqladmin.Service
	project string
	region  string
	cfg     cloudSQLConfig
	cloud   cloud.Cloud
	tel     *telemetry.Telemetry
}

// cloudSQLRegistration registers Cloud SQL; Build returns the service that provisions it.
type cloudSQLRegistration struct{}

func (cloudSQLRegistration) Name() provider.DBServiceName { return provider.CloudSQL }

func (cloudSQLRegistration) Clouds() []provider.CloudName { return []provider.CloudName{provider.GCP} }

func (cloudSQLRegistration) SupportsHighAvailability() bool { return true }

// PGParameters lists the parameters Cloud SQL accepts as database flags: every
// parameter PGParameters sets except synchronous_commit.
func (cloudSQLRegistration) PGParameters() []string {
	return []string{
		"shared_buffers",
		"effective_cache_size",
		"work_mem",
		"maintenance_work_mem",
		"max_connections",
		"max_wal_size",
		"checkpoint_timeout",
		"wal_compression",
		"random_page_cost",
		"autovacuum_vacuum_cost_limit",
		"autovacuum_vacuum_scale_factor",
	}
}

// Build builds Cloud SQL in the GCP cloud.
func (cloudSQLRegistration) Build(c cloud.Cloud, tel *telemetry.Telemetry) (DBService, error) {
	gcpCloud, ok := c.(*gcpcloud.GCPCloud)
	if !ok {
		return nil, fmt.Errorf("cloudsql needs the gcp cloud, got %s", c.Name())
	}
	if gcpCloud.Project() == "" {
		return nil, errors.New("GCP_PROJECT is not set")
	}
	cfg := loadCloudSQLConfig()
	if len(cfg.authorizedNetworks) == 0 {
		return nil, errors.New("GCP_AUTHORIZED_NETWORKS is not set")
	}
	client, err := sqladmin.NewService(context.Background())
	if err != nil {
		return nil, fmt.Errorf("create cloud sql admin client: %w", err)
	}
	return &cloudsqlservice{client: client, project: gcpCloud.Project(), region: gcpCloud.Region(), cfg: cfg, cloud: c, tel: tel}, nil
}

// cloudSQLConfig holds the Cloud SQL settings from the GCP_* environment.
type cloudSQLConfig struct {
	tierOverride       string
	authorizedNetworks []string
	network            string
}

// loadCloudSQLConfig reads GCP_SQL_TIER, GCP_AUTHORIZED_NETWORKS and GCP_NETWORK (default dbtest) into a cloudSQLConfig.
func loadCloudSQLConfig() cloudSQLConfig {
	return cloudSQLConfig{
		tierOverride:       os.Getenv("GCP_SQL_TIER"),
		authorizedNetworks: splitNonEmpty(os.Getenv("GCP_AUTHORIZED_NETWORKS"), ","),
		network:            cloud.EnvOr("GCP_NETWORK", "dbtest"),
	}
}

// Provision creates a Cloud SQL instance sized from req. PublicConnInfo holds its public IP and
// PrivateConnInfo its private IP in the GCP_NETWORK VPC.
func (p *cloudsqlservice) Provision(ctx context.Context, req provider.ProvisionRequest, token, password string) (provider.ClusterInfo, error) {
	start := time.Now()

	if req.VCPU < 0 || req.MemoryMiB < 0 || req.DiskGiB < 0 {
		return provider.ClusterInfo{}, fmt.Errorf("invalid provision request: negative resource (vcpu=%v memory_mib=%d disk_gib=%d)", req.VCPU, req.MemoryMiB, req.DiskGiB)
	}
	if token == "" {
		token = "dbtest-" + uuid.NewString()
	}
	if password == "" {
		password = uuid.NewString()
	}

	instanceName := token
	tier := resolveCloudSQLTier(req, p.cfg.tierOverride)

	publicIP, privateIP, err := p.create(ctx, req, instanceName, tier, password)
	if err != nil {
		// The instance may already be billing; delete it on a fresh ctx.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		derr := p.Deprovision(cleanupCtx, instanceName)
		cancel()
		if derr != nil && p.tel != nil {
			p.tel.Logger.Warn("cleanup after failed provision did not delete instance",
				slog.String("instance", instanceName),
				slog.Any("error", derr),
			)
		}
		return provider.ClusterInfo{}, err
	}

	if p.tel != nil {
		p.tel.Metrics.ProviderProvisionDuration.WithLabelValues("cloudsql").Observe(time.Since(start).Seconds())
		p.tel.Logger.Info("provisioned cluster",
			slog.String("instance", instanceName),
			slog.String("tier", tier),
			slog.String("endpoint", publicIP),
			slog.String("internal_endpoint", privateIP),
			slog.Float64("vcpu", req.VCPU),
			slog.Int("memory_mib", req.MemoryMiB),
		)
	}

	public := provider.PGConnInfo{Host: publicIP, Port: 5432, Database: "postgres", User: "postgres"}
	private := public
	private.Host = privateIP
	return provider.ClusterInfo{
		ID:              instanceName,
		PublicConnInfo:  public,
		PrivateConnInfo: private,
		Password:        password,
		Region:          p.region,
		InstanceClass:   tier,
	}, nil
}

// create inserts the instance and waits until it is RUNNABLE, then returns its
// public and private IPs. A retried attempt finds the instance a prior attempt created.
func (p *cloudsqlservice) create(ctx context.Context, req provider.ProvisionRequest, name, tier, password string) (string, string, error) {
	version, err := gcpPostgresVersion(req.PostgresVersion)
	if err != nil {
		return "", "", err
	}

	availability := "ZONAL"
	if req.HighAvailability {
		availability = "REGIONAL"
	}
	var networks []*sqladmin.AclEntry
	for _, cidr := range p.cfg.authorizedNetworks {
		networks = append(networks, &sqladmin.AclEntry{Value: cidr})
	}

	instance := &sqladmin.DatabaseInstance{
		Name:            name,
		DatabaseVersion: version,
		Region:          p.region,
		RootPassword:    password,
		Settings: &sqladmin.Settings{
			Tier:             tier,
			Edition:          "ENTERPRISE",
			AvailabilityType: availability,
			DataDiskType:     "PD_SSD",
			DataDiskSizeGb:   cloudSQLDiskGiB(req),
			UserLabels:       map[string]string{"dbtest": "true"},
			DatabaseFlags:    cloudSQLPGParameters(req.PGParameters),
			IpConfiguration: &sqladmin.IpConfiguration{
				Ipv4Enabled:        true,
				PrivateNetwork:     fmt.Sprintf("projects/%s/global/networks/%s", p.project, p.cfg.network),
				AuthorizedNetworks: networks,
			},
			// High availability on Postgres needs backups with point-in-time recovery.
			BackupConfiguration: &sqladmin.BackupConfiguration{
				Enabled:                    req.HighAvailability,
				PointInTimeRecoveryEnabled: req.HighAvailability,
			},
		},
	}

	op, err := p.client.Instances.Insert(p.project, instance).Context(ctx).Do()
	switch {
	case err == nil:
		if err := p.waitForOperation(ctx, op.Name, 30*time.Minute); err != nil {
			return "", "", fmt.Errorf("create instance %s: %w", name, err)
		}
	case hasCode(err, http.StatusConflict):
		// A prior attempt already created the instance.
	default:
		return "", "", fmt.Errorf("create instance %s: %w", name, err)
	}

	inst, err := p.waitForState(ctx, name, "RUNNABLE", 30*time.Minute)
	if err != nil {
		return "", "", err
	}
	publicIP, privateIP := cloudSQLAddresses(inst)
	if publicIP == "" || privateIP == "" {
		return "", "", fmt.Errorf("instance %s has no public or no private IP", name)
	}
	return publicIP, privateIP, nil
}

// cloudSQLAddresses returns the instance's PRIMARY (public) and PRIVATE addresses.
func cloudSQLAddresses(inst *sqladmin.DatabaseInstance) (publicIP, privateIP string) {
	for _, ip := range inst.IpAddresses {
		switch ip.Type {
		case "PRIMARY":
			publicIP = ip.IpAddress
		case "PRIVATE":
			privateIP = ip.IpAddress
		}
	}
	return publicIP, privateIP
}

// cloudSQLPGParameters returns the set Postgres parameters as database flags,
// sorted by name.
func cloudSQLPGParameters(parameters provider.PGParameters) []*sqladmin.DatabaseFlags {
	settings := parameters.Settings()
	var flags []*sqladmin.DatabaseFlags
	for _, name := range slices.Sorted(maps.Keys(settings)) {
		flags = append(flags, &sqladmin.DatabaseFlags{Name: name, Value: settings[name]})
	}
	return flags
}

// resolveCloudSQLTier builds a db-custom-<vCPU>-<MiB> tier from req, unless override is set.
// Custom tiers take 1 or an even number of vCPUs and 0.9 to 6.5 GiB per vCPU in
// 256 MiB steps, with at least 3840 MiB.
func resolveCloudSQLTier(req provider.ProvisionRequest, override string) string {
	if override != "" {
		return override
	}
	vcpu := max(1, int(math.Ceil(req.VCPU)))
	if vcpu > 1 && vcpu%2 == 1 {
		vcpu++
	}
	for req.MemoryMiB > vcpu*6656 {
		if vcpu == 1 {
			vcpu = 2
		} else {
			vcpu += 2
		}
	}
	memory := max(req.MemoryMiB, 3840, int(math.Ceil(float64(vcpu)*0.9*1024)))
	memory = (memory + 255) / 256 * 256
	return fmt.Sprintf("db-custom-%d-%d", vcpu, memory)
}

// gcpPostgresVersion maps a Postgres version such as "18" or "16.4" to POSTGRES_18
// or POSTGRES_16. Cloud SQL and AlloyDB pick the minor version.
func gcpPostgresVersion(version string) (string, error) {
	major, _, _ := strings.Cut(version, ".")
	if major == "" {
		return "", errors.New("a postgres version is required")
	}
	return "POSTGRES_" + major, nil
}

// cloudSQLDiskGiB returns the requested disk size, at least the 20 GiB RDS uses.
func cloudSQLDiskGiB(req provider.ProvisionRequest) int64 {
	return int64(max(req.DiskGiB, 20))
}

// WaitForReady waits for the instance to be RUNNABLE and to answer the probe over
// its private address.
func (p *cloudsqlservice) WaitForReady(ctx context.Context, cluster provider.ClusterInfo) error {
	if _, err := p.waitForState(ctx, cluster.ID, "RUNNABLE", 5*time.Minute); err != nil {
		return err
	}
	return waitForConnection(ctx, p.cloud, p.tel, cluster)
}

// Deprovision deletes the instance. An instance that is already gone counts as deleted.
func (p *cloudsqlservice) Deprovision(ctx context.Context, clusterID string) error {
	var lastErr error
	for attempt := range 3 {
		_, lastErr = p.client.Instances.Delete(p.project, clusterID).Context(ctx).Do()
		if lastErr == nil {
			break
		}
		if hasCode(lastErr, http.StatusNotFound) {
			lastErr = nil
			break
		}
		if p.tel != nil {
			p.tel.Logger.Warn("deprovision attempt failed",
				slog.Int("attempt", attempt+1),
				slog.String("instance", clusterID),
				slog.Any("error", lastErr),
			)
		}
		time.Sleep(2 * time.Second)
	}
	if lastErr != nil {
		return fmt.Errorf("delete instance %s: %w", clusterID, lastErr)
	}
	if p.tel != nil {
		p.tel.Metrics.ProviderDeprovisionTotal.WithLabelValues("cloudsql").Inc()
		p.tel.Logger.Info("deprovisioned cluster", slog.String("instance", clusterID))
	}
	return nil
}

// Disruptions returns restart, and failover on a regional instance.
// Cloud SQL has no ungraceful kill.
func (cloudSQLRegistration) Disruptions(req provider.ProvisionRequest) []provider.Disruption {
	if req.HighAvailability {
		return []provider.Disruption{provider.Restart, provider.Failover}
	}
	return []provider.Disruption{provider.Restart}
}

// SwitchoverReadiness reports whether a regional instance accepts a failover now: no
// operation is running and its last failover ended at least 3 minutes ago.
// A zonal instance always reports true.
func (p *cloudsqlservice) SwitchoverReadiness(ctx context.Context, cluster provider.ClusterInfo) (bool, error) {
	inst, err := p.client.Instances.Get(p.project, cluster.ID).Context(ctx).Do()
	if err != nil {
		return false, fmt.Errorf("get instance %s: %w", cluster.ID, err)
	}
	if inst.Settings.AvailabilityType != "REGIONAL" {
		return true, nil
	}
	ops, err := p.client.Operations.List(p.project).Instance(cluster.ID).MaxResults(10).Context(ctx).Do()
	if err != nil {
		return false, fmt.Errorf("list operations of %s: %w", cluster.ID, err)
	}
	return standbyRecovered(ops.Items, time.Now()), nil
}

// standbyRecovered reports whether no operation is running and the last
// failover ended at least 3 minutes before now.
func standbyRecovered(ops []*sqladmin.Operation, now time.Time) bool {
	for _, op := range ops {
		if op.Status != "DONE" {
			return false
		}
		if op.OperationType == "FAILOVER" {
			end, err := time.Parse(time.RFC3339, op.EndTime)
			if err == nil && now.Sub(end) < 3*time.Minute {
				return false
			}
		}
	}
	return true
}

// failover requests a failover. While Cloud SQL answers 409 invalidState, it
// logs a warning and requests it again every 20 seconds for up to 10 minutes.
func (p *cloudsqlservice) failover(ctx context.Context, instance string) (*sqladmin.Operation, error) {
	deadline := time.Now().Add(10 * time.Minute)
	for attempt := 1; ; attempt++ {
		inst, err := p.client.Instances.Get(p.project, instance).Context(ctx).Do()
		if err != nil {
			return nil, fmt.Errorf("get instance %s: %w", instance, err)
		}
		op, err := p.client.Instances.Failover(p.project, instance, &sqladmin.InstancesFailoverRequest{
			FailoverContext: &sqladmin.FailoverContext{SettingsVersion: inst.Settings.SettingsVersion},
		}).Context(ctx).Do()
		if !isInvalidState(err) {
			return op, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("failover still rejected after %d attempts; see the instance's audit log for the reason: %w", attempt, err)
		}
		if p.tel != nil {
			p.tel.Logger.Warn("failover rejected, retrying",
				slog.String("instance", instance),
				slog.Int("attempt", attempt),
			)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(20 * time.Second):
		}
	}
}

// isInvalidState reports whether err is Cloud SQL's 409 invalidState.
func isInvalidState(err error) bool {
	var apiErr *googleapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != http.StatusConflict {
		return false
	}
	for _, item := range apiErr.Errors {
		if item.Reason == "invalidState" {
			return true
		}
	}
	return false
}

// Disrupt restarts or fails over the instance and returns once it is RUNNABLE again.
// The public IP survives both, so the returned ClusterInfo is unchanged.
func (p *cloudsqlservice) Disrupt(ctx context.Context, cluster provider.ClusterInfo, disruption provider.Disruption) (provider.ClusterInfo, error) {
	start := time.Now()

	var op *sqladmin.Operation
	var err error
	switch disruption {
	case provider.Restart:
		op, err = p.client.Instances.Restart(p.project, cluster.ID).Context(ctx).Do()
	case provider.Failover:
		op, err = p.failover(ctx, cluster.ID)
	default:
		return provider.ClusterInfo{}, fmt.Errorf("cloud sql cannot %s an instance", disruption)
	}
	if err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("%s instance %s: %w", disruption, cluster.ID, err)
	}

	if err := p.waitForOperation(ctx, op.Name, 15*time.Minute); err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("%s instance %s: %w", disruption, cluster.ID, err)
	}
	if _, err := p.waitForState(ctx, cluster.ID, "RUNNABLE", 15*time.Minute); err != nil {
		return provider.ClusterInfo{}, err
	}

	if p.tel != nil {
		p.tel.Logger.Info("disrupted cluster",
			slog.String("disruption", string(disruption)),
			slog.String("instance", cluster.ID),
			slog.Duration("took", time.Since(start)),
		)
	}
	return cluster, nil
}

// waitForOperation polls the operation until it is DONE and returns its error, if any.
func (p *cloudsqlservice) waitForOperation(ctx context.Context, opName string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		op, err := p.client.Operations.Get(p.project, opName).Context(ctx).Do()
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("operation %s not done within %s: %w", opName, timeout, ctx.Err())
			}
			return fmt.Errorf("get operation %s: %w", opName, err)
		}
		if op.Status == "DONE" {
			if op.Error != nil && len(op.Error.Errors) > 0 {
				e := op.Error.Errors[0]
				return fmt.Errorf("operation %s failed: %s: %s", opName, e.Code, e.Message)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("operation %s not done within %s: %w", opName, timeout, ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

// waitForState polls the instance until it reports state.
// It fails early if the instance reports FAILED.
func (p *cloudsqlservice) waitForState(ctx context.Context, name, state string, timeout time.Duration) (*sqladmin.DatabaseInstance, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		inst, err := p.client.Instances.Get(p.project, name).Context(ctx).Do()
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("instance %s not %s within %s: %w", name, state, timeout, ctx.Err())
			}
			return nil, fmt.Errorf("get instance %s: %w", name, err)
		}
		if inst.State == state {
			return inst, nil
		}
		if inst.State == "FAILED" {
			return nil, fmt.Errorf("instance %s is FAILED", name)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("instance %s not %s within %s: %w", name, state, timeout, ctx.Err())
		case <-time.After(2 * time.Second):
		}
	}
}

// hasCode reports whether err is a Google API error with the given HTTP status.
func hasCode(err error, code int) bool {
	var apiErr *googleapi.Error
	return errors.As(err, &apiErr) && apiErr.Code == code
}

func init() {
	Register(cloudSQLRegistration{})
}

var _ DBService = (*cloudsqlservice)(nil)
