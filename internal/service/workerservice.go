package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	sdkworker "go.temporal.io/sdk/worker"

	"github.com/elenaochkina/dbtest/state"
	dbtemporal "github.com/elenaochkina/dbtest/temporal"
	dbworker "github.com/elenaochkina/dbtest/temporal/worker"
)

// workerService runs the Temporal worker in this process.
//
//	stateDB, the Temporal server and the telemetry service, which must be up before.
type workerService struct {
	stateDB   *stateDB
	temporal  *temporalServer
	telemetry *telemetryService
	logs      slog.Handler

	dsn     string
	address string

	statePool      *pgxpool.Pool
	temporalClient client.Client
	worker         sdkworker.Worker
}

func newWorkerService(stateDB *stateDB, temporal *temporalServer, telemetry *telemetryService, logs slog.Handler) *workerService {
	return &workerService{stateDB: stateDB, temporal: temporal, telemetry: telemetry, logs: logs}
}

// connects to the state db and Temporal and starts the worker, unless they
// are running, then checks its connections. While another console runs the
// worker, it connects without starting one; once that console stops, it
// moves telemetry to port 9464 and starts the worker here. It returns the
// task queue.
func (s *workerService) start(ctx context.Context) (string, error) {
	if s.dsn == "" {
		s.dsn = s.stateDB.dsn
		s.address = s.temporal.address
	}
	tel, shared, err := s.telemetry.current(ctx)
	if err != nil {
		return "", err
	}
	if s.temporalClient == nil {
		statePool, err := state.Connect(s.dsn, tel)
		if err != nil {
			return "", err
		}
		temporalClient, err := client.DialContext(ctx, client.Options{
			HostPort: s.address,
			Logger:   log.NewStructuredLogger(slog.New(s.logs)),
		})
		if err != nil {
			statePool.Close()
			return "", fmt.Errorf("temporal dial: %w", err)
		}
		s.statePool, s.temporalClient = statePool, temporalClient
	}
	if s.worker == nil && !shared {
		worker := dbworker.New(s.temporalClient, s.statePool, tel)
		if err := worker.Start(); err != nil {
			return "", fmt.Errorf("worker start: %w", err)
		}
		s.worker = worker
	}
	if err := s.check(ctx); err != nil {
		return "", err
	}
	if s.worker == nil {
		return "in another console, task queue " + dbtemporal.TaskQueue, nil
	}
	return "task queue " + dbtemporal.TaskQueue, nil
}

// check pings the stateDB and asks the Temporal server for its health. When
// another console runs the worker, it also checks that console still runs.
func (s *workerService) check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.statePool.Ping(ctx); err != nil {
		return fmt.Errorf("state db: %w", err)
	}
	if _, err := s.temporalClient.CheckHealth(ctx, &client.CheckHealthRequest{}); err != nil {
		return fmt.Errorf("temporal: %w", err)
	}
	if s.worker == nil && !consoleRunning(ctx, s.telemetry.port) {
		return errors.New("the console that ran the worker stopped; retry to run it here")
	}
	return nil
}

// stops the worker and closes its connections.
func (s *workerService) stop() {
	if s.worker != nil {
		s.worker.Stop()
		s.worker = nil
	}
	if s.temporalClient != nil {
		s.temporalClient.Close()
		s.statePool.Close()
		s.temporalClient, s.statePool = nil, nil
	}
}
