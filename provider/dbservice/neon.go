package dbservice

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	awscloud "github.com/elenaochkina/dbtest/provider/cloud/aws"
	"github.com/elenaochkina/dbtest/telemetry"
	"github.com/google/uuid"
)

// neonservice provisions Postgres on Neon: one project per cluster with a
// fixed-size read-write compute in the AWS cloud's region.
type neonservice struct {
	client       *http.Client
	baseURL      string
	region       string
	pollInterval time.Duration
	cfg          neonConfig
	cloud        cloud.Cloud
	tel          *telemetry.Telemetry
}

// neonRegistration registers Neon; Build returns the service that provisions it.
type neonRegistration struct{}

func (neonRegistration) Name() provider.DBServiceName { return provider.Neon }

func (neonRegistration) Clouds() []provider.CloudName { return []provider.CloudName{provider.AWS} }

func (neonRegistration) SupportsHighAvailability() bool { return false }

// PGParameters returns none: Provision does not apply Postgres parameters yet.
func (neonRegistration) PGParameters() []string { return nil }

// Disruptions returns restart. Neon has no crash or failover.
func (neonRegistration) Disruptions(provider.ProvisionRequest) []provider.Disruption {
	return []provider.Disruption{provider.Restart}
}

// Build builds Neon in the AWS cloud's region.
func (neonRegistration) Build(c cloud.Cloud, tel *telemetry.Telemetry) (DBService, error) {
	awsCloud, ok := c.(*awscloud.AWSCloud)
	if !ok {
		return nil, fmt.Errorf("neon needs the aws cloud, got %s", c.Name())
	}
	cfg := loadNeonConfig()
	if cfg.apiKey == "" {
		return nil, errors.New("NEON_API_KEY is not set")
	}
	if cfg.orgID == "" {
		return nil, errors.New("NEON_ORG_ID is not set")
	}
	region := awsCloud.Config().Region
	if region == "" {
		return nil, errors.New("AWS_REGION is not set")
	}
	return &neonservice{
		client:       &http.Client{Timeout: 30 * time.Second},
		baseURL:      "https://console.neon.tech/api/v2",
		region:       "aws-" + region,
		pollInterval: 2 * time.Second,
		cfg:          cfg,
		cloud:        c,
		tel:          tel,
	}, nil
}

// neonConfig holds the Neon settings from the NEON_* environment.
type neonConfig struct {
	apiKey string
	orgID  string
}

// loadNeonConfig reads NEON_API_KEY and NEON_ORG_ID into a neonConfig.
func loadNeonConfig() neonConfig {
	return neonConfig{apiKey: os.Getenv("NEON_API_KEY"), orgID: os.Getenv("NEON_ORG_ID")}
}

// neonProject, neonEndpoint and neonOperation are the parts of Neon API
// responses the service reads.
type neonProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type neonEndpoint struct {
	ID       string `json:"id"`
	Host     string `json:"host"`
	BranchID string `json:"branch_id"`
	Type     string `json:"type"`
}

type neonOperation struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// Provision creates a project named token with a fixed-size compute sized from
// req, or finds the one a prior attempt created. Neon generates the password,
// so the password argument is unused. PublicConnInfo and PrivateConnInfo are
// both the compute's direct host.
func (p *neonservice) Provision(ctx context.Context, req provider.ProvisionRequest, token, _ string) (provider.ClusterInfo, error) {
	start := time.Now()

	if req.HighAvailability {
		return provider.ClusterInfo{}, errors.New("neon has no standby")
	}
	if req.VCPU < 0 || req.MemoryMiB < 0 {
		return provider.ClusterInfo{}, fmt.Errorf("invalid provision request: negative resource (vcpu=%v memory_mib=%d)", req.VCPU, req.MemoryMiB)
	}
	if token == "" {
		token = "dbtest-" + uuid.NewString()
	}
	units := neonComputeUnits(req)

	cluster, err := p.create(ctx, req, token, units)
	if err != nil {
		// Delete the project on a fresh ctx.
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		derr := p.Deprovision(cleanupCtx, token)
		cancel()
		if derr != nil && p.tel != nil {
			p.tel.Logger.Warn("cleanup after failed provision did not delete project",
				slog.String("cluster", token),
				slog.Any("error", derr),
			)
		}
		return provider.ClusterInfo{}, err
	}

	if p.tel != nil {
		p.tel.Metrics.ProviderProvisionDuration.WithLabelValues("neon").Observe(time.Since(start).Seconds())
		p.tel.Logger.Info("provisioned cluster",
			slog.String("cluster", token),
			slog.Float64("compute_units", units),
			slog.String("endpoint", cluster.PublicConnInfo.Host),
		)
	}
	cluster.Region = p.region
	cluster.InstanceClass = fmt.Sprintf("%g CU", units)
	return cluster, nil
}

// create creates the project unless a prior attempt did, waits for its
// operations, and returns the read-write compute's host and the owner's password.
func (p *neonservice) create(ctx context.Context, req provider.ProvisionRequest, token string, units float64) (provider.ClusterInfo, error) {
	project, err := p.findProject(ctx, token)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	if project == nil {
		version, err := strconv.Atoi(req.PostgresVersion)
		if err != nil {
			return provider.ClusterInfo{}, fmt.Errorf("neon needs a major Postgres version, got %q", req.PostgresVersion)
		}
		body := map[string]any{"project": map[string]any{
			"name":       token,
			"region_id":  p.region,
			"pg_version": version,
			"org_id":     p.cfg.orgID,
			"branch":     map[string]any{"role_name": "neondb_owner", "database_name": "neondb"},
			"default_endpoint_settings": map[string]any{
				"autoscaling_limit_min_cu": units,
				"autoscaling_limit_max_cu": units,
				"suspend_timeout_seconds":  -1,
			},
		}}
		var created struct {
			Project    neonProject     `json:"project"`
			Operations []neonOperation `json:"operations"`
		}
		if err := p.call(ctx, http.MethodPost, "/projects", body, &created); err != nil {
			return provider.ClusterInfo{}, fmt.Errorf("create project %s: %w", token, err)
		}
		project = &created.Project
		if err := p.waitForOperations(ctx, project.ID, created.Operations); err != nil {
			return provider.ClusterInfo{}, fmt.Errorf("create project %s: %w", token, err)
		}
	}

	endpoint, err := p.readWriteEndpoint(ctx, project.ID)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	var revealed struct {
		Password string `json:"password"`
	}
	path := fmt.Sprintf("/projects/%s/branches/%s/roles/neondb_owner/reveal_password", project.ID, endpoint.BranchID)
	if err := p.call(ctx, http.MethodGet, path, nil, &revealed); err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("reveal password in project %s: %w", token, err)
	}

	conn := provider.PGConnInfo{Host: endpoint.Host, Port: 5432, Database: "neondb", User: "neondb_owner"}
	return provider.ClusterInfo{ID: token, PublicConnInfo: conn, PrivateConnInfo: conn, Password: revealed.Password}, nil
}

// neonComputeUnits returns the smallest compute with req's vCPUs and memory.
// One compute unit has 1 vCPU and 4 GiB; sizes are 0.25, 0.5, then whole units up to 16.
func neonComputeUnits(req provider.ProvisionRequest) float64 {
	need := max(req.VCPU, float64(req.MemoryMiB)/4096)
	switch {
	case need <= 0.25:
		return 0.25
	case need <= 0.5:
		return 0.5
	}
	return min(math.Ceil(need), 16)
}

// WaitForReady waits for the compute to answer the probe.
func (p *neonservice) WaitForReady(ctx context.Context, cluster provider.ClusterInfo) error {
	return waitForConnection(ctx, p.cloud, p.tel, cluster)
}

// Deprovision deletes the project named clusterID. A project that is already
// gone counts as deleted.
func (p *neonservice) Deprovision(ctx context.Context, clusterID string) error {
	project, err := p.findProject(ctx, clusterID)
	if err != nil {
		return fmt.Errorf("delete project %s: %w", clusterID, err)
	}
	if project != nil {
		err := p.call(ctx, http.MethodDelete, "/projects/"+project.ID, nil, nil)
		if err != nil && !isNeonStatus(err, http.StatusNotFound) {
			return fmt.Errorf("delete project %s: %w", clusterID, err)
		}
	}
	if p.tel != nil {
		p.tel.Metrics.ProviderDeprovisionTotal.WithLabelValues("neon").Inc()
		p.tel.Logger.Info("deprovisioned cluster", slog.String("cluster", clusterID))
	}
	return nil
}

// Disrupt restarts the read-write compute and returns once Neon reports the
// restart finished. The host survives, so the returned ClusterInfo is unchanged.
func (p *neonservice) Disrupt(ctx context.Context, cluster provider.ClusterInfo, disruption provider.Disruption) (provider.ClusterInfo, error) {
	if disruption != provider.Restart {
		return provider.ClusterInfo{}, fmt.Errorf("neon cannot %s a compute", disruption)
	}
	start := time.Now()
	project, err := p.findProject(ctx, cluster.ID)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	if project == nil {
		return provider.ClusterInfo{}, fmt.Errorf("project %s not found", cluster.ID)
	}
	endpoint, err := p.readWriteEndpoint(ctx, project.ID)
	if err != nil {
		return provider.ClusterInfo{}, err
	}
	var restarted struct {
		Operations []neonOperation `json:"operations"`
	}
	path := fmt.Sprintf("/projects/%s/endpoints/%s/restart", project.ID, endpoint.ID)
	if err := p.call(ctx, http.MethodPost, path, nil, &restarted); err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("restart cluster %s: %w", cluster.ID, err)
	}
	if err := p.waitForOperations(ctx, project.ID, restarted.Operations); err != nil {
		return provider.ClusterInfo{}, fmt.Errorf("restart cluster %s: %w", cluster.ID, err)
	}
	if p.tel != nil {
		p.tel.Logger.Info("disrupted cluster",
			slog.String("disruption", string(disruption)),
			slog.String("cluster", cluster.ID),
			slog.Duration("took", time.Since(start)),
		)
	}
	return cluster, nil
}

// SwitchoverReadiness always reports true: a compute accepts a restart at any time.
func (p *neonservice) SwitchoverReadiness(context.Context, provider.ClusterInfo) (bool, error) {
	return true, nil
}

// findProject returns the project named name, or nil if there is none.
func (p *neonservice) findProject(ctx context.Context, name string) (*neonProject, error) {
	query := url.Values{"search": {name}, "org_id": {p.cfg.orgID}}
	var listed struct {
		Projects []neonProject `json:"projects"`
	}
	if err := p.call(ctx, http.MethodGet, "/projects?"+query.Encode(), nil, &listed); err != nil {
		return nil, fmt.Errorf("find project %s: %w", name, err)
	}
	for _, project := range listed.Projects {
		if project.Name == name {
			return &project, nil
		}
	}
	return nil, nil
}

// readWriteEndpoint returns the project's read-write compute.
func (p *neonservice) readWriteEndpoint(ctx context.Context, projectID string) (neonEndpoint, error) {
	var listed struct {
		Endpoints []neonEndpoint `json:"endpoints"`
	}
	if err := p.call(ctx, http.MethodGet, "/projects/"+projectID+"/endpoints", nil, &listed); err != nil {
		return neonEndpoint{}, fmt.Errorf("list endpoints of project %s: %w", projectID, err)
	}
	for _, endpoint := range listed.Endpoints {
		if endpoint.Type == "read_write" {
			return endpoint, nil
		}
	}
	return neonEndpoint{}, fmt.Errorf("project %s has no read-write endpoint", projectID)
}

// waitForOperations polls each operation until it finishes, for up to 10 minutes.
func (p *neonservice) waitForOperations(ctx context.Context, projectID string, operations []neonOperation) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	for _, operation := range operations {
		for {
			switch operation.Status {
			case "finished", "skipped":
			case "failed", "error", "cancelled":
				return fmt.Errorf("operation %s %s", operation.ID, operation.Status)
			default:
				select {
				case <-ctx.Done():
					return fmt.Errorf("operation %s not finished: %w", operation.ID, ctx.Err())
				case <-time.After(p.pollInterval):
				}
				var got struct {
					Operation neonOperation `json:"operation"`
				}
				if err := p.call(ctx, http.MethodGet, "/projects/"+projectID+"/operations/"+operation.ID, nil, &got); err != nil {
					return err
				}
				operation = got.Operation
				continue
			}
			break
		}
	}
	return nil
}

// neonError is a Neon API response with an error status.
type neonError struct {
	status  int
	message string
}

func (e *neonError) Error() string { return fmt.Sprintf("neon api %d: %s", e.status, e.message) }

// isNeonStatus reports whether err is a Neon API response with status.
func isNeonStatus(err error, status int) bool {
	var apiErr *neonError
	return errors.As(err, &apiErr) && apiErr.status == status
}

// call sends a request to the Neon API and decodes the JSON response into out.
// It retries 423 Locked and 429 Too Many Requests for up to 2 minutes.
func (p *neonservice) call(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		req, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+p.cfg.apiKey)
		req.Header.Set("Accept", "application/json")
		if in != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := p.client.Do(req)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode < 300 {
			if out == nil {
				return nil
			}
			return json.Unmarshal(data, out)
		}
		var apiErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &apiErr)
		err = &neonError{status: resp.StatusCode, message: cmp.Or(apiErr.Message, strings.TrimSpace(string(data)))}
		retry := resp.StatusCode == http.StatusLocked || resp.StatusCode == http.StatusTooManyRequests
		if !retry || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(p.pollInterval):
		}
	}
}

func init() {
	Register(neonRegistration{})
}

var _ DBService = (*neonservice)(nil)
