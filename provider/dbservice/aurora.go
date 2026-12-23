package dbservice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	awscloud "github.com/elenaochkina/dbtest/provider/cloud/aws"
	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// auroraservice provisions Aurora PostgreSQL clusters.
type auroraservice struct {
	client *rds.Client
	cfg    auroraConfig
	cloud  cloud.Cloud
	tel    *telemetry.Telemetry
}

// auroraRegistration registers Aurora; Build returns the service that provisions it.
type auroraRegistration struct{}

func (auroraRegistration) Name() provider.DBServiceName { return provider.Aurora }

func (auroraRegistration) Clouds() []provider.CloudName { return []provider.CloudName{provider.AWS} }

func (auroraRegistration) SupportsHighAvailability() bool { return true }

// PGParameters lists the parameters Aurora applies from its DB cluster and DB
// parameter groups.
func (auroraRegistration) PGParameters() []string {
	return []string{
		"shared_buffers",
		"effective_cache_size",
		"work_mem",
		"maintenance_work_mem",
		"max_connections",
		"random_page_cost",
		"synchronous_commit",
		"autovacuum_vacuum_cost_limit",
		"autovacuum_vacuum_scale_factor",
	}
}

// Build builds Aurora in the AWS cloud.
func (auroraRegistration) Build(c cloud.Cloud, tel *telemetry.Telemetry) (DBService, error) {
	awsCloud, ok := c.(*awscloud.AWSCloud)
	if !ok {
		return nil, fmt.Errorf("aurora needs the aws cloud, got %s", c.Name())
	}
	return &auroraservice{client: rds.NewFromConfig(awsCloud.Config()), cfg: loadAuroraConfig(), cloud: c, tel: tel}, nil
}

// auroraConfig holds the RDS settings Aurora shares and its own instance class.
type auroraConfig struct {
	rdsConfig
	InstanceClass string
}

// loadAuroraConfig reads the AWS_RDS_* and AWS_AURORA_* environment into an auroraConfig.
func loadAuroraConfig() auroraConfig {
	return auroraConfig{rdsConfig: loadRDSConfig(), InstanceClass: os.Getenv("AWS_AURORA_INSTANCE_CLASS")}
}

// Provision creates a cluster with a writer and, for high availability, one reader.
func (p *auroraservice) Provision(ctx context.Context, req provider.ProvisionRequest, token, password string) (provider.ClusterInfo, error) {
	start := time.Now()

	if req.VCPU < 0 || req.MemoryMiB < 0 {
		return provider.ClusterInfo{}, fmt.Errorf("invalid provision request: negative resource (vcpu=%v memory_mib=%d)", req.VCPU, req.MemoryMiB)
	}
	if token == "" {
		token = "dbtest-" + uuid.NewString()
	}
	if password == "" {
		password = uuid.NewString()
	}

	clusterID := token
	instanceClass := resolveAuroraClass(req, p.cfg.InstanceClass)
	instanceIDs := []string{clusterID + "-1"}
	if req.HighAvailability {
		instanceIDs = append(instanceIDs, clusterID+"-2")
	}

	host, port, err := p.create(ctx, req, clusterID, instanceIDs, instanceClass, password)
	if err != nil {
		// The cluster may already be billing; delete it on a fresh ctx.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
		derr := p.Deprovision(cleanupCtx, clusterID)
		cancel()
		if derr != nil && p.tel != nil {
			p.tel.Logger.Warn("cleanup after failed provision did not delete cluster",
				slog.String("cluster_id", clusterID),
				slog.Any("error", derr),
			)
		}
		return provider.ClusterInfo{}, err
	}

	if p.tel != nil {
		p.tel.Metrics.ProviderProvisionDuration.WithLabelValues("aurora").Observe(time.Since(start).Seconds())
		p.tel.Logger.Info("provisioned cluster",
			slog.String("cluster_id", clusterID),
			slog.String("instance_class", instanceClass),
			slog.Int("instances", len(instanceIDs)),
			slog.String("endpoint", host),
		)
	}

	connInfo := provider.PGConnInfo{Host: host, Port: port, Database: p.cfg.Database, User: p.cfg.Username}
	return provider.ClusterInfo{
		ID:              clusterID,
		PublicConnInfo:  connInfo,
		PrivateConnInfo: connInfo,
		Password:        password,
		Region:          p.client.Options().Region,
		InstanceClass:   instanceClass,
	}, nil
}

// create creates the cluster and its instances, then waits for the writer endpoint.
// A retried attempt finds what a prior attempt created.
func (p *auroraservice) create(ctx context.Context, req provider.ProvisionRequest, clusterID string, instanceIDs []string, instanceClass, password string) (string, int, error) {
	version, err := p.engineVersion(ctx, req.PostgresVersion)
	if err != nil {
		return "", 0, err
	}

	tags := []rdstypes.Tag{{Key: aws.String("dbtest"), Value: aws.String("true")}}
	input := &rds.CreateDBClusterInput{
		DBClusterIdentifier: aws.String(clusterID),
		Engine:              aws.String("aurora-postgresql"),
		EngineVersion:       version,
		MasterUsername:      aws.String(p.cfg.Username),
		MasterUserPassword:  aws.String(password),
		Tags:                tags,
	}
	if p.cfg.Database != "postgres" {
		input.DatabaseName = aws.String(p.cfg.Database)
	}
	if p.cfg.SubnetGroup != "" {
		input.DBSubnetGroupName = aws.String(p.cfg.SubnetGroup)
	}
	if len(p.cfg.SecurityGroupIDs) > 0 {
		input.VpcSecurityGroupIds = p.cfg.SecurityGroupIDs
	}
	clusterSettings, instanceSettings := splitAuroraSettings(req.PGParameters.Settings())
	var instanceParameterGroup *string
	if len(clusterSettings) > 0 || len(instanceSettings) > 0 {
		family, err := parameterGroupFamily("aurora-postgresql", req.PostgresVersion)
		if err != nil {
			return "", 0, err
		}
		if len(clusterSettings) > 0 {
			if err := createClusterParameterGroup(ctx, p.client, clusterID, family, clusterSettings); err != nil {
				return "", 0, err
			}
			input.DBClusterParameterGroupName = aws.String(clusterID)
		}
		if len(instanceSettings) > 0 {
			if err := createParameterGroup(ctx, p.client, clusterID, family, instanceSettings); err != nil {
				return "", 0, err
			}
			instanceParameterGroup = aws.String(clusterID)
		}
	}
	if _, err := p.client.CreateDBCluster(ctx, input); err != nil {
		var exists *rdstypes.DBClusterAlreadyExistsFault
		if !errors.As(err, &exists) {
			return "", 0, fmt.Errorf("create db cluster: %w", err)
		}
	}

	// The first instance becomes the writer.
	for _, id := range instanceIDs {
		_, err := p.client.CreateDBInstance(ctx, &rds.CreateDBInstanceInput{
			DBInstanceIdentifier: aws.String(id),
			DBClusterIdentifier:  aws.String(clusterID),
			Engine:               aws.String("aurora-postgresql"),
			DBInstanceClass:      aws.String(instanceClass),
			DBParameterGroupName: instanceParameterGroup,
			PubliclyAccessible:   aws.Bool(p.cfg.Public),
			Tags:                 tags,
		})
		if err != nil {
			var exists *rdstypes.DBInstanceAlreadyExistsFault
			if !errors.As(err, &exists) {
				return "", 0, fmt.Errorf("create db instance %s: %w", id, err)
			}
		}
	}

	return p.waitForEndpoint(ctx, clusterID, len(instanceIDs))
}

// splitAuroraSettings splits settings into those Aurora sets for the whole
// cluster and those it sets for each instance.
func splitAuroraSettings(settings map[string]string) (cluster, instance map[string]string) {
	for name, value := range settings {
		switch name {
		case "synchronous_commit", "autovacuum_vacuum_cost_limit", "autovacuum_vacuum_scale_factor":
			if cluster == nil {
				cluster = map[string]string{}
			}
			cluster[name] = value
		default:
			if instance == nil {
				instance = map[string]string{}
			}
			instance[name] = value
		}
	}
	return cluster, instance
}

// createClusterParameterGroup creates the DB cluster parameter group name in
// family and sets settings in it. A group that already exists is reused.
func createClusterParameterGroup(ctx context.Context, client *rds.Client, name, family string, settings map[string]string) error {
	_, err := client.CreateDBClusterParameterGroup(ctx, &rds.CreateDBClusterParameterGroupInput{
		DBClusterParameterGroupName: aws.String(name),
		DBParameterGroupFamily:      aws.String(family),
		Description:                 aws.String("dbtest Postgres parameters for " + name),
		Tags: []rdstypes.Tag{
			{Key: aws.String("dbtest"), Value: aws.String("true")},
		},
	})
	var exists *rdstypes.DBParameterGroupAlreadyExistsFault
	if err != nil && !errors.As(err, &exists) {
		return fmt.Errorf("create db cluster parameter group: %w", err)
	}
	if _, err := client.ModifyDBClusterParameterGroup(ctx, &rds.ModifyDBClusterParameterGroupInput{
		DBClusterParameterGroupName: aws.String(name),
		Parameters:                  rdsParameters(settings),
	}); err != nil {
		return fmt.Errorf("set db cluster parameter group parameters: %w", err)
	}
	return nil
}

// deleteParameterGroups waits until the cluster is deleted, then deletes the
// DB cluster and DB parameter groups named after it, if there are any.
func (p *auroraservice) deleteParameterGroups(ctx context.Context, clusterID string) error {
	var notFound *rdstypes.DBParameterGroupNotFoundFault
	_, err := p.client.DescribeDBClusterParameterGroups(ctx, &rds.DescribeDBClusterParameterGroupsInput{
		DBClusterParameterGroupName: aws.String(clusterID),
	})
	if err != nil && !errors.As(err, &notFound) {
		return fmt.Errorf("describe db cluster parameter group: %w", err)
	}
	clusterGroup := err == nil
	instanceGroup, err := parameterGroupExists(ctx, p.client, clusterID)
	if err != nil {
		return err
	}
	if !clusterGroup && !instanceGroup {
		return nil
	}
	waiter := rds.NewDBClusterDeletedWaiter(p.client)
	if err := waiter.Wait(ctx, &rds.DescribeDBClustersInput{DBClusterIdentifier: aws.String(clusterID)}, 15*time.Minute); err != nil {
		return fmt.Errorf("wait for cluster deletion: %w", err)
	}
	if clusterGroup {
		_, err := p.client.DeleteDBClusterParameterGroup(ctx, &rds.DeleteDBClusterParameterGroupInput{
			DBClusterParameterGroupName: aws.String(clusterID),
		})
		if err != nil && !errors.As(err, &notFound) {
			return fmt.Errorf("delete db cluster parameter group: %w", err)
		}
	}
	if instanceGroup {
		return deleteParameterGroup(ctx, p.client, clusterID)
	}
	return nil
}

// engineVersion resolves a major version such as "16" to Aurora's default minor.
// A full version is used as given, and an empty one leaves the choice to AWS.
func (p *auroraservice) engineVersion(ctx context.Context, version string) (*string, error) {
	if version == "" {
		return nil, nil
	}
	if strings.Contains(version, ".") {
		return aws.String(version), nil
	}
	out, err := p.client.DescribeDBEngineVersions(ctx, &rds.DescribeDBEngineVersionsInput{
		Engine:        aws.String("aurora-postgresql"),
		EngineVersion: aws.String(version),
		DefaultOnly:   aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("describe aurora-postgresql versions: %w", err)
	}
	if len(out.DBEngineVersions) == 0 {
		return nil, fmt.Errorf("no aurora-postgresql version for %q", version)
	}
	return out.DBEngineVersions[0].EngineVersion, nil
}

// waitForEndpoint waits until the cluster and all of its instances are available,
// then returns the writer endpoint.
func (p *auroraservice) waitForEndpoint(ctx context.Context, clusterID string, instances int) (string, int, error) {
	var host string
	var port int
	ready, err := poll(ctx, 20*time.Minute, 15*time.Second, func(ctx context.Context) (bool, error) {
		cluster, err := p.describeCluster(ctx, clusterID)
		if err != nil {
			return false, err
		}
		if aws.ToString(cluster.Status) != "available" || cluster.Endpoint == nil {
			return false, nil
		}
		out, err := p.client.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{
			Filters: []rdstypes.Filter{{Name: aws.String("db-cluster-id"), Values: []string{clusterID}}},
		})
		if err != nil {
			return false, fmt.Errorf("describe instances of cluster %s: %w", clusterID, err)
		}
		available := 0
		for _, inst := range out.DBInstances {
			if aws.ToString(inst.DBInstanceStatus) == "available" {
				available++
			}
		}
		if available < instances {
			return false, nil
		}
		host, port = aws.ToString(cluster.Endpoint), int(aws.ToInt32(cluster.Port))
		return true, nil
	})
	if err != nil {
		return "", 0, err
	}
	if !ready {
		return "", 0, fmt.Errorf("cluster %s did not become available within 20m", clusterID)
	}
	return host, port, nil
}

// resolveAuroraClass maps the ProvisionRequest onto an Aurora instance class.
// The table starts at db.r6g.large because Aurora's smaller classes are burstable.
func resolveAuroraClass(req provider.ProvisionRequest, override string) string {
	if override != "" {
		return override
	}
	table := []struct {
		name      string
		vcpu      float64
		memoryMiB int
	}{
		{"db.r6g.large", 2, 16384},
		{"db.r6g.xlarge", 4, 32768},
		{"db.r6g.2xlarge", 8, 65536},
		{"db.r6g.4xlarge", 16, 131072},
	}
	for _, c := range table {
		if c.vcpu >= req.VCPU && c.memoryMiB >= req.MemoryMiB {
			return c.name
		}
	}
	return table[len(table)-1].name
}

// WaitForReady waits until the writer endpoint answers the probe over its private
// address.
func (p *auroraservice) WaitForReady(ctx context.Context, cluster provider.ClusterInfo) error {
	return waitForConnection(ctx, p.cloud, p.tel, cluster)
}

// Deprovision deletes the cluster's instances, then the cluster. A missing
// cluster counts as success.
func (p *auroraservice) Deprovision(ctx context.Context, clusterID string) error {
	cluster, err := p.describeCluster(ctx, clusterID)
	var clusterGone *rdstypes.DBClusterNotFoundFault
	if errors.As(err, &clusterGone) {
		return p.deleteParameterGroups(ctx, clusterID)
	}
	if err != nil {
		return err
	}

	for _, m := range cluster.DBClusterMembers {
		id := aws.ToString(m.DBInstanceIdentifier)
		if _, err := p.client.DeleteDBInstance(ctx, &rds.DeleteDBInstanceInput{
			DBInstanceIdentifier: aws.String(id),
		}); err != nil {
			var gone *rdstypes.DBInstanceNotFoundFault
			var busy *rdstypes.InvalidDBInstanceStateFault
			if !errors.As(err, &gone) && !errors.As(err, &busy) {
				return fmt.Errorf("delete db instance %s: %w", id, err)
			}
		}
	}

	// AWS refuses to delete the cluster until every member is deleting.
	for {
		_, err := p.client.DeleteDBCluster(ctx, &rds.DeleteDBClusterInput{
			DBClusterIdentifier:    aws.String(clusterID),
			SkipFinalSnapshot:      aws.Bool(true),
			DeleteAutomatedBackups: aws.Bool(true),
		})
		if err == nil || errors.As(err, &clusterGone) {
			break
		}
		var busy *rdstypes.InvalidDBClusterStateFault
		if !errors.As(err, &busy) {
			return fmt.Errorf("delete db cluster %s: %w", clusterID, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("delete db cluster %s: %w", clusterID, ctx.Err())
		case <-time.After(15 * time.Second):
		}
	}
	if err := p.deleteParameterGroups(ctx, clusterID); err != nil {
		return err
	}

	if p.tel != nil {
		p.tel.Metrics.ProviderDeprovisionTotal.WithLabelValues("aurora").Inc()
		p.tel.Logger.Info("deprovisioned cluster", slog.String("cluster_id", clusterID))
	}
	return nil
}

// Disruptions lists what Aurora can apply. A failover needs a reader to
// promote.
func (auroraRegistration) Disruptions(req provider.ProvisionRequest) []provider.Disruption {
	if req.HighAvailability {
		return []provider.Disruption{provider.Restart, provider.Crash, provider.Failover}
	}
	return []provider.Disruption{provider.Restart, provider.Crash}
}

// SwitchoverReadiness reports true: Aurora accepts a disruption once the cluster is available.
func (p *auroraservice) SwitchoverReadiness(context.Context, provider.ClusterInfo) (bool, error) {
	return true, nil
}

// Disrupt reboots the writer, crashes it, or promotes the reader, and returns
// once the cluster has settled. The writer endpoint follows the promotion, so
// the returned ClusterInfo is unchanged.
func (p *auroraservice) Disrupt(ctx context.Context, cluster provider.ClusterInfo, disruption provider.Disruption) (provider.ClusterInfo, error) {
	before, err := p.describeCluster(ctx, cluster.ID)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	writer, reader := roles(before)
	start := time.Now()

	switch disruption {
	case provider.Restart:
		if writer == "" {
			return provider.ClusterInfo{}, fmt.Errorf("cluster %s has no writer", cluster.ID)
		}
		if _, err := p.client.RebootDBInstance(ctx, &rds.RebootDBInstanceInput{
			DBInstanceIdentifier: aws.String(writer),
		}); err != nil {
			return provider.ClusterInfo{}, fmt.Errorf("reboot db instance %s: %w", writer, err)
		}
		if err := p.waitForReboot(ctx, writer); err != nil {
			return provider.ClusterInfo{}, err
		}

	case provider.Crash:
		if err := injectCrash(ctx, cluster); err != nil {
			return provider.ClusterInfo{}, err
		}
		// Aurora restarts the writer in place; the endpoint answering again is the settle.
		if err := p.WaitForReady(ctx, cluster); err != nil {
			return provider.ClusterInfo{}, err
		}
		after, err := p.describeCluster(ctx, cluster.ID)
		if err != nil {
			return provider.ClusterInfo{}, err
		}
		if w, _ := roles(after); w != writer && p.tel != nil {
			p.tel.Logger.Warn("crash moved the writer",
				slog.String("cluster_id", cluster.ID),
				slog.String("before", writer),
				slog.String("after", w),
			)
		}

	case provider.Failover:
		if reader == "" {
			return provider.ClusterInfo{}, fmt.Errorf("cluster %s has no reader to fail over to", cluster.ID)
		}
		if _, err := p.client.FailoverDBCluster(ctx, &rds.FailoverDBClusterInput{
			DBClusterIdentifier:        aws.String(cluster.ID),
			TargetDBInstanceIdentifier: aws.String(reader),
		}); err != nil {
			return provider.ClusterInfo{}, fmt.Errorf("failover db cluster %s: %w", cluster.ID, err)
		}
		promoted, err := poll(ctx, 15*time.Minute, 2*time.Second, func(ctx context.Context) (bool, error) {
			c, err := p.describeCluster(ctx, cluster.ID)
			if err != nil {
				return false, err
			}
			w, _ := roles(c)
			return w == reader && aws.ToString(c.Status) == "available", nil
		})
		if err != nil {
			return provider.ClusterInfo{}, err
		}
		if !promoted {
			return provider.ClusterInfo{}, fmt.Errorf("cluster %s did not promote %s within 15m", cluster.ID, reader)
		}

	default:
		return provider.ClusterInfo{}, fmt.Errorf("aurora cannot %s a cluster", disruption)
	}

	if p.tel != nil {
		p.tel.Logger.Info("disrupted cluster",
			slog.String("disruption", string(disruption)),
			slog.String("cluster_id", cluster.ID),
			slog.Duration("took", time.Since(start)),
		)
	}
	return cluster, nil
}

// injectCrash crashes the writer's Postgres with Aurora's fault injection query.
// A lost connection or a crash-shutdown error is success.
func injectCrash(ctx context.Context, cluster provider.ClusterInfo) error {
	connCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(connCtx, cluster.PublicConnInfo.URL(cluster.Password))
	if err != nil {
		return fmt.Errorf("connect to writer of %s: %w", cluster.ID, err)
	}
	defer conn.Close(context.Background())

	_, err = conn.Exec(connCtx, "SELECT aurora_inject_crash('instance')")
	if err == nil {
		return fmt.Errorf("aurora_inject_crash returned without crashing %s", cluster.ID)
	}
	if connCtx.Err() != nil {
		return fmt.Errorf("aurora_inject_crash on %s timed out: %w", cluster.ID, err)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && !strings.HasPrefix(pgErr.Code, "57P") {
		return fmt.Errorf("aurora_inject_crash on %s: %w", cluster.ID, err)
	}
	// TODO: a network failure also breaks the connection; compare
	// pg_postmaster_start_time before and after to confirm the restart.
	return nil
}

// waitForReboot waits for the instance to leave "available" and come back.
func (p *auroraservice) waitForReboot(ctx context.Context, instanceID string) error {
	status := func(want func(string) bool) func(context.Context) (bool, error) {
		return func(ctx context.Context) (bool, error) {
			out, err := p.client.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{
				DBInstanceIdentifier: aws.String(instanceID),
			})
			if err != nil {
				return false, fmt.Errorf("describe db instance %s: %w", instanceID, err)
			}
			return len(out.DBInstances) > 0 && want(aws.ToString(out.DBInstances[0].DBInstanceStatus)), nil
		}
	}

	left, err := poll(ctx, 2*time.Minute, 2*time.Second, status(func(s string) bool { return s != "available" }))
	if err != nil {
		return err
	}
	if !left {
		return fmt.Errorf("instance %s never left available after a reboot request", instanceID)
	}
	back, err := poll(ctx, 15*time.Minute, 2*time.Second, status(func(s string) bool { return s == "available" }))
	if err != nil {
		return err
	}
	if !back {
		return fmt.Errorf("instance %s was not available again within 15m", instanceID)
	}
	return nil
}

// describeCluster returns the cluster's current state.
func (p *auroraservice) describeCluster(ctx context.Context, clusterID string) (rdstypes.DBCluster, error) {
	out, err := p.client.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{
		DBClusterIdentifier: aws.String(clusterID),
	})
	if err != nil {
		return rdstypes.DBCluster{}, fmt.Errorf("describe db cluster %s: %w", clusterID, err)
	}
	if len(out.DBClusters) == 0 {
		return rdstypes.DBCluster{}, fmt.Errorf("cluster %s not found", clusterID)
	}
	return out.DBClusters[0], nil
}

// roles returns the cluster's writer and its first reader.
func roles(c rdstypes.DBCluster) (writer, reader string) {
	for _, m := range c.DBClusterMembers {
		id := aws.ToString(m.DBInstanceIdentifier)
		if aws.ToBool(m.IsClusterWriter) {
			writer = id
		} else if reader == "" {
			reader = id
		}
	}
	return writer, reader
}

// poll calls check every interval until it returns true. It returns false if
// the timeout passes first, and an error only if a check fails.
func poll(ctx context.Context, timeout, interval time.Duration, check func(context.Context) (bool, error)) (bool, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	for {
		ok, err := check(ctx)
		if err != nil {
			if parent.Err() != nil {
				return false, parent.Err()
			}
			// The deadline expiring mid-call is the timeout, not a failed check.
			if ctx.Err() != nil {
				return false, nil
			}
			return false, err
		}
		if ok {
			return true, nil
		}
		select {
		case <-ctx.Done():
			if parent.Err() != nil {
				return false, parent.Err()
			}
			return false, nil
		case <-time.After(interval):
		}
	}
}

func init() {
	Register(auroraRegistration{})
}

var _ DBService = (*auroraservice)(nil)
