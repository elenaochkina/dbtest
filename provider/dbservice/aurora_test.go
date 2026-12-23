package dbservice

import (
	"maps"
	"slices"
	"testing"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
)

func TestAuroraRegistersInAWS(t *testing.T) {
	registration, ok := Get(provider.Aurora)
	if !ok || !slices.Equal(registration.Clouds(), []provider.CloudName{provider.AWS}) || !registration.SupportsHighAvailability() {
		t.Fatalf("Get(aurora) = %+v, %v", registration, ok)
	}
	if !cloud.Supports(provider.AWS, provider.Aurora) {
		t.Error("aws does not support aurora")
	}
}

func TestAuroraDisruptions(t *testing.T) {
	if got := (auroraRegistration{}).Disruptions(provider.ProvisionRequest{}); !slices.Equal(got, []provider.Disruption{provider.Restart, provider.Crash}) {
		t.Errorf("without a reader: %v", got)
	}
	got := (auroraRegistration{}).Disruptions(provider.ProvisionRequest{HighAvailability: true})
	if !slices.Equal(got, []provider.Disruption{provider.Restart, provider.Crash, provider.Failover}) {
		t.Errorf("with a reader: %v", got)
	}
}

func TestAuroraBuildRejectsOtherCloud(t *testing.T) {
	if _, err := (auroraRegistration{}).Build(testCloud{name: provider.GCP}, nil); err == nil {
		t.Fatal("Build returned no error for a non-AWS cloud")
	}
}

func TestResolveAuroraClass(t *testing.T) {
	if got := resolveAuroraClass(provider.ProvisionRequest{VCPU: 2, MemoryMiB: 4096}, ""); got != "db.r6g.large" {
		t.Errorf("smallest: %s", got)
	}
	if got := resolveAuroraClass(provider.ProvisionRequest{VCPU: 64}, ""); got != "db.r6g.4xlarge" {
		t.Errorf("largest: %s", got)
	}
	if got := resolveAuroraClass(provider.ProvisionRequest{}, "db.r7g.large"); got != "db.r7g.large" {
		t.Errorf("override ignored: %s", got)
	}
}

func TestSplitAuroraSettingsSeparatesClusterParameters(t *testing.T) {
	if cluster, instance := splitAuroraSettings(provider.PGParameters{}.Settings()); cluster != nil || instance != nil {
		t.Errorf("no parameters set: cluster %v, instance %v, want none", cluster, instance)
	}
	cluster, instance := splitAuroraSettings(provider.PGParameters{SharedBuffersMiB: 1024, SynchronousCommit: "off", AutovacuumVacuumCostLimit: 2000}.Settings())
	if got, want := slices.Sorted(maps.Keys(cluster)), []string{"autovacuum_vacuum_cost_limit", "synchronous_commit"}; !slices.Equal(got, want) {
		t.Errorf("cluster parameters = %v, want %v", got, want)
	}
	if got, want := slices.Sorted(maps.Keys(instance)), []string{"shared_buffers"}; !slices.Equal(got, want) {
		t.Errorf("instance parameters = %v, want %v", got, want)
	}
}
