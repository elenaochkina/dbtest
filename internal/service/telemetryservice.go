package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/elenaochkina/dbtest/telemetry"
)

// telemetryService runs the Prometheus metrics server in this process.
type telemetryService struct {
	logs slog.Handler
	port int // the port the console that runs the worker serves

	lock sync.Mutex
	tel  *telemetry.Telemetry
	url  string
	// shared is true when another console serves port 9464 and runs the worker.
	shared bool
	// reported is what the last start reported for shared.
	reported bool
}

// newTelemetryService returns a telemetry service whose logger writes to logs.
func newTelemetryService(logs slog.Handler) *telemetryService {
	return &telemetryService{logs: logs, port: 9464}
}

// start serves telemetry (see serve), then checks that metrics are
// available. It returns the metrics URL.
func (s *telemetryService) start(ctx context.Context) (string, error) {
	s.lock.Lock()
	_, shared, err := s.serve(ctx)
	url := s.url
	s.reported = shared
	s.lock.Unlock()
	if err != nil {
		return "", err
	}
	if err := s.check(ctx); err != nil {
		return "", err
	}
	if shared {
		return fmt.Sprintf("%s\nanother console serves port %d and runs the worker", url, s.port), nil
	}
	return url, nil
}

// current serves telemetry (see serve) and returns it, and whether another
// console runs the worker.
func (s *telemetryService) current(ctx context.Context) (*telemetry.Telemetry, bool, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	return s.serve(ctx)
}

// serve starts telemetry on s.port, or on a free port while another console
// serves s.port. Telemetry on a free port moves to s.port once that console
// stops. The caller holds lock.
func (s *telemetryService) serve(ctx context.Context) (*telemetry.Telemetry, bool, error) {
	if s.tel != nil && (!s.shared || consoleRunning(ctx, s.port)) {
		return s.tel, s.shared, nil
	}
	if s.tel != nil {
		s.tel.Shutdown()
		s.tel = nil
	}
	port := s.port
	s.shared = consoleRunning(ctx, s.port)
	if s.shared {
		port = 0
	}
	tel, err := telemetry.Init(telemetry.Config{
		Log:     telemetry.LogConfig{Handler: s.logs},
		Metrics: telemetry.MetricsConfig{MetricsPort: port},
	})
	if err != nil {
		return nil, false, err
	}
	s.tel = tel
	s.url = fmt.Sprintf("http://localhost:%d/metrics", tel.Metrics.Port())
	return s.tel, s.shared, nil
}

// consoleRunning reports whether a console serves dbtest metrics on port.
func consoleRunning(ctx context.Context, port int) bool {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://localhost:%d/metrics", port), nil)
	if err != nil {
		return false
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	return err == nil && response.StatusCode == http.StatusOK && strings.Contains(string(body), "dbtest_")
}

// check fetches the metrics page. It fails when the console that served
// s.port stopped, and after the worker moved telemetry to s.port, until start
// reports the new URL.
func (s *telemetryService) check(ctx context.Context) error {
	s.lock.Lock()
	url, shared, reported, port := s.url, s.shared, s.reported, s.port
	s.lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("metrics server returned %s", response.Status)
	}
	if shared && !consoleRunning(ctx, port) {
		return fmt.Errorf("the console serving port %d stopped; retry to serve it here", port)
	}
	if shared != reported {
		return fmt.Errorf("telemetry moved to port %d; retry to show it", port)
	}
	return nil
}

func (s *telemetryService) stop() {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.tel != nil {
		s.tel.Shutdown()
		s.tel = nil
	}
}
