package dbservice

import (
	"slices"
	"testing"
	"time"

	"github.com/elenaochkina/dbtest/provider"
)

func TestDockerRegistersInLocal(t *testing.T) {
	registration, ok := Get(provider.Docker)
	if !ok || !slices.Equal(registration.Clouds(), []provider.CloudName{provider.Local}) || registration.SupportsHighAvailability() {
		t.Fatalf("Get(docker) = %+v, %v", registration, ok)
	}
}

func TestDockerDisruptions(t *testing.T) {
	got := (dockerRegistration{}).Disruptions(provider.ProvisionRequest{HighAvailability: true})
	if !slices.Equal(got, []provider.Disruption{provider.Restart, provider.Crash}) {
		t.Errorf("dockerDisruptions = %v", got)
	}
}

func TestDockerBuildRejectsOtherCloud(t *testing.T) {
	if _, err := (dockerRegistration{}).Build(testCloud{name: provider.AWS}, nil); err == nil {
		t.Fatal("Build returned no error for a non-local cloud")
	}
}

func TestDockerResources(t *testing.T) {
	res := dockerResources(provider.ProvisionRequest{VCPU: 1.5, MemoryMiB: 512})
	if res.NanoCPUs != 1_500_000_000 || res.Memory != 512*1024*1024 {
		t.Errorf("dockerResources = %+v", res)
	}
}

func TestDockerCommandPassesSetParametersSortedByName(t *testing.T) {
	if got := dockerCommand(provider.PGParameters{}); got != nil {
		t.Errorf("no parameters: %v, want the image's command", got)
	}
	got := dockerCommand(provider.PGParameters{MaxWALSizeMiB: 4096, SharedBuffersMiB: 1024, CheckpointTimeout: 15 * time.Minute})
	want := []string{"postgres", "-c", "checkpoint_timeout=900", "-c", "max_wal_size=4096", "-c", "shared_buffers=131072"}
	if !slices.Equal(got, want) {
		t.Errorf("dockerCommand = %v, want %v", got, want)
	}
}
