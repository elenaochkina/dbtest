package dbservice

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/elenaochkina/dbtest/harness"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	"github.com/elenaochkina/dbtest/telemetry"
)

type testCloud struct{ name provider.CloudName }

func (c testCloud) Name() provider.CloudName { return c.name }
func (c testCloud) Check(context.Context) provider.Status {
	return provider.Status{State: provider.StateReady}
}
func (c testCloud) Runners() []harness.RunnerName { return []harness.RunnerName{harness.Docker} }
func (c testCloud) NewRunner(harness.RunnerName, *telemetry.Telemetry) (harness.Runner, error) {
	return nil, errors.New("test cloud runs no containers")
}
func (c testCloud) Images(harness.RunnerName) harness.Images { return harness.Images{} }
func (c testCloud) Supports(s provider.DBServiceName) bool   { return cloud.Supports(c.name, s) }

type testService struct{}

func (testService) Provision(context.Context, provider.ProvisionRequest, string, string) (provider.ClusterInfo, error) {
	return provider.ClusterInfo{}, nil
}
func (testService) WaitForReady(context.Context, provider.ClusterInfo) error { return nil }
func (testService) Deprovision(context.Context, string) error                { return nil }
func (testService) Disrupt(_ context.Context, cluster provider.ClusterInfo, _ provider.Disruption) (provider.ClusterInfo, error) {
	return cluster, nil
}
func (testService) SwitchoverReadiness(context.Context, provider.ClusterInfo) (bool, error) {
	return true, nil
}

// testRegistration is a service that runs in the given clouds and fails over
// only with a standby.
type testRegistration struct {
	name   provider.DBServiceName
	clouds []provider.CloudName
}

func (r testRegistration) Name() provider.DBServiceName { return r.name }
func (r testRegistration) Clouds() []provider.CloudName { return r.clouds }
func (testRegistration) SupportsHighAvailability() bool { return true }
func (testRegistration) Disruptions(req provider.ProvisionRequest) []provider.Disruption {
	if req.HighAvailability {
		return []provider.Disruption{provider.Restart, provider.Failover}
	}
	return []provider.Disruption{provider.Restart}
}
func (testRegistration) PGParameters() []string { return []string{"max_wal_size", "work_mem"} }
func (testRegistration) Build(cloud.Cloud, *telemetry.Telemetry) (DBService, error) {
	return testService{}, nil
}

// register adds a testRegistration.
func register(name provider.DBServiceName, clouds ...provider.CloudName) {
	Register(testRegistration{name: name, clouds: clouds})
}

func TestRegisterRecordsServiceInItsClouds(t *testing.T) {
	register("test-registered", "test-cloud-a", "test-cloud-b")

	for _, name := range []provider.CloudName{"test-cloud-a", "test-cloud-b"} {
		if !cloud.Supports(name, "test-registered") {
			t.Errorf("cloud.Supports(%s, test-registered) = false, want true", name)
		}
	}
	if cloud.Supports("test-cloud-c", "test-registered") {
		t.Error("cloud.Supports(test-cloud-c, test-registered) = true, want false")
	}
}

func TestNewDBServiceBuildsServiceInItsCloud(t *testing.T) {
	register("test-new", "test-cloud-new")

	service, err := NewDBService("test-new", testCloud{name: "test-cloud-new"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := service.(testService); !ok {
		t.Errorf("NewDBService returned %T, want testService", service)
	}
}

func TestNewDBServiceRejectsServiceInOtherCloud(t *testing.T) {
	register("test-placed", "test-cloud-home")

	if _, err := NewDBService("test-placed", testCloud{name: "test-cloud-away"}, nil); err == nil {
		t.Fatal("NewDBService returned no error for a cloud the service does not run in")
	}
}

func TestNewDBServiceRejectsUnknownService(t *testing.T) {
	if _, err := NewDBService("test-missing", testCloud{name: "test-cloud-any"}, nil); err == nil {
		t.Fatal("NewDBService returned no error for an unknown service")
	}
}

func TestDisruptionsFollowRequest(t *testing.T) {
	register("test-disrupted", "test-cloud-disrupted")

	if got := Disruptions("test-disrupted", provider.ProvisionRequest{}); !slices.Equal(got, []provider.Disruption{provider.Restart}) {
		t.Errorf("without a standby: %v, want [restart]", got)
	}
	got := Disruptions("test-disrupted", provider.ProvisionRequest{HighAvailability: true})
	if !slices.Equal(got, []provider.Disruption{provider.Restart, provider.Failover}) {
		t.Errorf("with a standby: %v, want [restart failover]", got)
	}
	if got := Disruptions("test-missing", provider.ProvisionRequest{}); got != nil {
		t.Errorf("unknown service: %v, want none", got)
	}
}

func TestUnsupportedParametersListsSetParametersTheServiceDoesNotSet(t *testing.T) {
	register("test-parameters", "test-cloud-parameters")

	if got := UnsupportedParameters("test-parameters", provider.PGParameters{}); got != nil {
		t.Errorf("no parameters set: %v, want none", got)
	}
	supported := provider.PGParameters{MaxWALSizeMiB: 4096, WorkMemKiB: 65536}
	if got := UnsupportedParameters("test-parameters", supported); got != nil {
		t.Errorf("supported parameters: %v, want none", got)
	}
	mixed := provider.PGParameters{MaxWALSizeMiB: 4096, SharedBuffersMiB: 1024, MaxConnections: 600}
	if got, want := UnsupportedParameters("test-parameters", mixed), []string{"max_connections", "shared_buffers"}; !slices.Equal(got, want) {
		t.Errorf("mixed parameters: %v, want %v", got, want)
	}
	if got, want := UnsupportedParameters("test-missing", supported), []string{"max_wal_size", "work_mem"}; !slices.Equal(got, want) {
		t.Errorf("unknown service: %v, want %v", got, want)
	}
}

// TestServicesListOnlyParametersPGParametersSets checks each service's list
// against the names Settings produces, so a misspelled name fails here.
func TestServicesListOnlyParametersPGParametersSets(t *testing.T) {
	known := provider.PGParameters{
		SharedBuffersMiB: 1, EffectiveCacheSizeMiB: 1, WorkMemKiB: 1, MaintenanceWorkMemMiB: 1,
		MaxConnections: 1, MaxWALSizeMiB: 1, CheckpointTimeout: time.Minute, WALCompression: "lz4",
		RandomPageCost: 1, SynchronousCommit: "on", AutovacuumVacuumCostLimit: 1, AutovacuumVacuumScaleFactor: 1,
	}.Settings()
	for _, name := range []provider.DBServiceName{provider.Docker, provider.CloudSQL, provider.AlloyDB, provider.RDS, provider.Aurora, provider.Neon} {
		registration, ok := Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		for _, parameter := range registration.PGParameters() {
			if _, ok := known[parameter]; !ok {
				t.Errorf("%s lists %q, which PGParameters does not set", name, parameter)
			}
		}
	}
}

func TestGetAndNames(t *testing.T) {
	register("test-b", "test-cloud-names")
	register("test-a", "test-cloud-names")

	registration, ok := Get("test-a")
	if !ok || !registration.SupportsHighAvailability() {
		t.Errorf("Get(test-a) = %+v, %v", registration, ok)
	}
	if _, ok := Get("test-missing"); ok {
		t.Error("Get(test-missing) found a service")
	}
	names := Names()
	if !slices.IsSorted(names) || !slices.Contains(names, "test-a") || !slices.Contains(names, "test-b") {
		t.Errorf("Names() = %v", names)
	}
}
