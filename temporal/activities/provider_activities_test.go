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
	input := CheckSupportedInput{Cloud: provider.Local, Provider: provider.Docker}
	if err := activities.CheckSupported(context.Background(), input); err != nil {
		t.Fatalf("no parameters: %v", err)
	}

	input.Request.Parameters = provider.PGParameters{MaxWALSizeMiB: 4096, SharedBuffersMiB: 1024}
	err := activities.CheckSupported(context.Background(), input)
	var applicationError *temporal.ApplicationError
	if !errors.As(err, &applicationError) || applicationError.Type() != "UnsupportedParameter" || !applicationError.NonRetryable() {
		t.Fatalf("err = %v, want a non-retryable UnsupportedParameter error", err)
	}
	if !strings.Contains(err.Error(), "max_wal_size, shared_buffers") {
		t.Errorf("err = %v, want it to name max_wal_size and shared_buffers", err)
	}
}
