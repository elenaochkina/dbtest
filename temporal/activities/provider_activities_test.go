package activities

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/elenaochkina/dbtest/provider"
	"go.temporal.io/sdk/temporal"
)

func TestCheckSupportedRejectsParametersTheServiceDoesNotSet(t *testing.T) {
	activities := NewProviderActivities(nil)
	parameters := provider.PGParameters{MaxWALSizeMiB: 4096, SharedBuffersMiB: 1024}

	docker := CheckSupportedInput{Cloud: provider.Local, Provider: provider.Docker}
	docker.Request.Parameters = parameters
	if err := activities.CheckSupported(context.Background(), docker); err != nil {
		t.Fatalf("docker sets both parameters: %v", err)
	}

	neon := CheckSupportedInput{Cloud: provider.AWS, Provider: provider.Neon}
	if err := activities.CheckSupported(context.Background(), neon); err != nil {
		t.Fatalf("neon without parameters: %v", err)
	}
	neon.Request.Parameters = parameters
	err := activities.CheckSupported(context.Background(), neon)
	var applicationError *temporal.ApplicationError
	if !errors.As(err, &applicationError) || applicationError.Type() != "UnsupportedParameter" || !applicationError.NonRetryable() {
		t.Fatalf("err = %v, want a non-retryable UnsupportedParameter error", err)
	}
	if !strings.Contains(err.Error(), "max_wal_size, shared_buffers") {
		t.Errorf("err = %v, want it to name max_wal_size and shared_buffers", err)
	}
}
