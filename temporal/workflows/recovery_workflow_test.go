package workflows

import (
	"errors"
	"testing"

	"github.com/elenaochkina/dbtest/harness"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/activities"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/temporal"
)

func TestRecoveryWorkflowStopsWhenParametersAreNotApplied(t *testing.T) {
	env := databaseEnv(activities.ResolvedRunner{Name: harness.Docker})
	env.ExecuteWorkflow(RecoveryWorkflow, RecoveryWorkflowConfig{
		Cloud:       provider.Local,
		Provider:    provider.Docker,
		Request:     provider.ProvisionRequest{PGParameters: provider.PGParameters{SharedBuffersMiB: 1024}},
		Disruption:  provider.Restart,
		Repetitions: 1,
	})
	var applicationError *temporal.ApplicationError
	if err := env.GetWorkflowError(); !errors.As(err, &applicationError) || applicationError.Type() != "ParameterNotApplied" {
		t.Fatalf("err = %v, want ParameterNotApplied", err)
	}
	env.AssertNotCalled(t, "InitializeBenchContainer", mock.Anything, mock.Anything)
	env.AssertCalled(t, "Deprovision", mock.Anything, mock.Anything)
}
