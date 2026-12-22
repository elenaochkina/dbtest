package activities

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/probe"
	"github.com/elenaochkina/dbtest/provider"
	"go.temporal.io/sdk/temporal"
)

func TestCheckSupportedRejectsParametersTheServiceDoesNotSet(t *testing.T) {
	activities := NewProviderActivities(nil)
	parameters := provider.PGParameters{MaxWALSizeMiB: 4096, SharedBuffersMiB: 1024}

	docker := CheckSupportedInput{Cloud: provider.Local, Provider: provider.Docker}
	docker.Request.PGParameters = parameters
	if err := activities.CheckSupported(context.Background(), docker); err != nil {
		t.Fatalf("docker sets both parameters: %v", err)
	}

	neon := CheckSupportedInput{Cloud: provider.AWS, Provider: provider.Neon}
	if err := activities.CheckSupported(context.Background(), neon); err != nil {
		t.Fatalf("neon without parameters: %v", err)
	}
	neon.Request.PGParameters = parameters
	err := activities.CheckSupported(context.Background(), neon)
	var applicationError *temporal.ApplicationError
	if !errors.As(err, &applicationError) || applicationError.Type() != "UnsupportedParameter" || !applicationError.NonRetryable() {
		t.Fatalf("err = %v, want a non-retryable UnsupportedParameter error", err)
	}
	if !strings.Contains(err.Error(), "max_wal_size, shared_buffers") {
		t.Errorf("err = %v, want it to name max_wal_size and shared_buffers", err)
	}
}

func TestCheckPGParametersDoesNothingWithoutParameters(t *testing.T) {
	// An unknown cloud fails as soon as the activity builds it.
	input := CheckPGParametersInput{Cloud: "test-no-cloud"}
	if err := NewProviderActivities(nil).CheckPGParameters(context.Background(), input); err != nil {
		t.Fatalf("no parameters set: %v", err)
	}
}

func TestPGParameterMismatchesListsDifferentMissingAndPendingParameters(t *testing.T) {
	requested := map[string]string{
		"max_wal_size":       "4096",
		"random_page_cost":   "1.1",
		"shared_buffers":     "131072",
		"synchronous_commit": "off",
		"work_mem":           "65536",
	}
	actual := probe.PGParameters{Parameters: map[string]probe.PGParameter{
		"max_wal_size":       {Value: "4096"},
		"random_page_cost":   {Value: "4"},
		"shared_buffers":     {Value: "131072", PendingRestart: true},
		"synchronous_commit": {Value: "off"},
	}}
	got := pgParameterMismatches(requested, actual)
	want := []string{
		"random_page_cost: requested 1.1, got 4",
		"shared_buffers: waits for a restart",
		"work_mem: not reported",
	}
	if !slices.Equal(got, want) {
		t.Errorf("mismatches = %q, want %q", got, want)
	}
	if got := pgParameterMismatches(map[string]string{"max_wal_size": "4096"}, actual); got != nil {
		t.Errorf("matching parameters: %q, want none", got)
	}
}
