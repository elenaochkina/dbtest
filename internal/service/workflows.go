package service

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"go.temporal.io/sdk/client"

	"github.com/elenaochkina/dbtest/provider"
	dbtemporal "github.com/elenaochkina/dbtest/temporal"
)

// Workflow is a workflow to start: its function and input, and the names its
// ID is built from.
type Workflow struct {
	Name     string
	Cloud    provider.CloudName
	Provider provider.DBServiceName
	Function any
	Config   any
}

// StartWorkflow starts workflow with the ID <name>-<uuid>-<cloud>-<provider>
// and returns the ID. It logs when the workflow starts, completes or fails.
func (l *Launcher) StartWorkflow(workflow Workflow) (string, error) {
	select {
	case <-l.workerUp:
	default:
		return "", errors.New("the worker is not up yet")
	}
	id := fmt.Sprintf("%s-%s-%s-%s", workflow.Name, uuid.NewString(), workflow.Cloud, workflow.Provider)
	run, err := l.worker.temporalClient.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{
		ID:        id,
		TaskQueue: dbtemporal.TaskQueue,
	}, workflow.Function, workflow.Config)
	if err != nil {
		return "", fmt.Errorf("start %s: %w", id, err)
	}
	slog.Info("workflow started", "workflow_id", id)
	l.wait.Go(func() {
		if err := run.Get(l.ctx, nil); err != nil {
			slog.Error("workflow failed", "workflow_id", id, "error", err)
			return
		}
		slog.Info("workflow completed", "workflow_id", id)
	})
	return id, nil
}
