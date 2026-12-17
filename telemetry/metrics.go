package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// MetricsConfig holds configuration for the Prometheus metrics server.
type MetricsConfig struct {
	MetricsPort int // port to serve /metrics on, e.g. 9090; 0 picks a free port
}

// Metrics holds all Prometheus metric collectors and the HTTP server.
type Metrics struct {
	// ConnectionDuration tracks how long it takes to open a database connection.
	ConnectionDuration prometheus.Histogram

	// SeedRowsTotal counts rows inserted during seeding, labelled by table.
	SeedRowsTotal *prometheus.CounterVec

	// ChecksumDuration tracks how long a table checksum query takes.
	ChecksumDuration prometheus.Histogram

	// BenchmarkTPS holds the latest TPS from the most recent pgbench run, labelled by provider.
	BenchmarkTPS *prometheus.GaugeVec

	// BenchmarkLatencyAvgMs holds the latest average transaction latency (ms) from pgbench, labelled by provider.
	BenchmarkLatencyAvgMs *prometheus.GaugeVec

	// BenchmarkLatencyStddevMs holds the latest latency standard deviation (ms) from pgbench, labelled by provider.
	BenchmarkLatencyStddevMs *prometheus.GaugeVec

	// BenchTPS holds the running pgbench's newest 5-second TPS reading,
	// labelled by workflow ID.
	BenchTPS *prometheus.GaugeVec

	// PeakTrialThroughput holds each peak search trial's throughput, labelled
	// by workflow ID, client count, whether it is the repeat run, and metric
	// (tps or nopm).
	PeakTrialThroughput *prometheus.GaugeVec

	// PgbenchRunTPS holds each pgbench run's TPS, labelled by workflow ID,
	// repetition and client count.
	PgbenchRunTPS *prometheus.GaugeVec

	// HammerDBRunNOPM holds each hammerdb run's NOPM, labelled by workflow ID
	// and repetition.
	HammerDBRunNOPM *prometheus.GaugeVec

	// RecoveryDowntime holds each outage's writable downtime in seconds,
	// labelled by workflow ID and outage number.
	RecoveryDowntime *prometheus.GaugeVec

	// ProviderProvisionDuration tracks how long it takes to provision a database cluster, labelled by provider.
	ProviderProvisionDuration *prometheus.HistogramVec

	// ProviderDeprovisionTotal counts cluster deprovisions, labelled by provider.
	ProviderDeprovisionTotal *prometheus.CounterVec

	server *http.Server
	port   int
}

// InitMetrics creates and registers all Prometheus metrics, then starts an
// HTTP server at /metrics in the background. It returns an error if the port
// cannot be bound. Use Telemetry.Shutdown() to stop it cleanly.
func InitMetrics(cfg MetricsConfig) (*Metrics, error) {
	registry := prometheus.NewRegistry()

	connectionDuration := prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "dbtest_adapter_connect_duration_seconds",
		Help:    "How long it takes to open a connection to the database.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1.0},
	})
	seedRowsTotal := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "dbtest_benchmark_seed_rows_total",
		Help: "Total number of rows inserted during seeding, by table.",
	}, []string{"table"})
	checksumDuration := prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "dbtest_validator_checksum_duration_seconds",
		Help:    "How long it takes to compute a table checksum.",
		Buckets: []float64{0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1.0},
	})

	benchmarkTPS := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_benchmark_tps",
		Help: "Transactions per second from the most recent pgbench run.",
	}, []string{"provider"})
	benchmarkLatencyAvgMs := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_benchmark_latency_avg_ms",
		Help: "Average transaction latency in milliseconds from the most recent pgbench run.",
	}, []string{"provider"})
	benchmarkLatencyStddevMs := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_benchmark_latency_stddev_ms",
		Help: "Standard deviation of transaction latency in milliseconds from the most recent pgbench run.",
	}, []string{"provider"})

	benchTPS := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_bench_tps",
		Help: "Newest 5-second TPS reading of the running pgbench.",
	}, []string{"workflow_id"})
	peakTrialThroughput := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_peak_trial_throughput",
		Help: "Throughput of each peak search trial, set as the trial ends.",
	}, []string{"workflow_id", "clients", "repeat", "metric"})

	pgbenchRunTPS := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_pgbench_run_tps",
		Help: "TPS of each pgbench run, set as the run ends.",
	}, []string{"workflow_id", "repetition", "clients"})
	hammerDBRunNOPM := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_hammerdb_run_nopm",
		Help: "NOPM of each hammerdb run, set as the run ends.",
	}, []string{"workflow_id", "repetition"})
	recoveryDowntime := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "dbtest_recovery_downtime_seconds",
		Help: "Writable downtime of each outage the probe saw, set as the outage ends.",
	}, []string{"workflow_id", "outage"})

	providerProvisionDuration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "dbtest_provider_provision_duration_seconds",
		Help:    "How long it takes to provision a database cluster.",
		Buckets: []float64{0.5, 1, 2, 5, 10, 30, 60},
	}, []string{"provider"})
	providerDeprovisionTotal := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "dbtest_provider_deprovision_total",
		Help: "Total number of cluster deprovisions.",
	}, []string{"provider"})

	registry.MustRegister(connectionDuration, seedRowsTotal, checksumDuration, benchmarkTPS, benchmarkLatencyAvgMs, benchmarkLatencyStddevMs, benchTPS, peakTrialThroughput, pgbenchRunTPS, hammerDBRunNOPM, recoveryDowntime, providerProvisionDuration, providerDeprovisionTotal)

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))

	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.MetricsPort))
	if err != nil {
		return nil, fmt.Errorf("metrics server: %w", err)
	}
	server := &http.Server{Handler: mux}

	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			slog.Warn("metrics server stopped", "error", err)
		}
	}()

	return &Metrics{
		ConnectionDuration:        connectionDuration,
		SeedRowsTotal:             seedRowsTotal,
		ChecksumDuration:          checksumDuration,
		BenchmarkTPS:              benchmarkTPS,
		BenchmarkLatencyAvgMs:     benchmarkLatencyAvgMs,
		BenchmarkLatencyStddevMs:  benchmarkLatencyStddevMs,
		BenchTPS:                  benchTPS,
		PeakTrialThroughput:       peakTrialThroughput,
		PgbenchRunTPS:             pgbenchRunTPS,
		HammerDBRunNOPM:           hammerDBRunNOPM,
		RecoveryDowntime:          recoveryDowntime,
		ProviderProvisionDuration: providerProvisionDuration,
		ProviderDeprovisionTotal:  providerDeprovisionTotal,
		server:                    server,
		port:                      listener.Addr().(*net.TCPAddr).Port,
	}, nil
}

// Port returns the port the metrics server listens on.
func (m *Metrics) Port() int {
	return m.port
}

// shutdown stops the HTTP metrics server cleanly.
func (m *Metrics) shutdown() {
	if err := m.server.Shutdown(context.Background()); err != nil {
		slog.Warn("metrics server shutdown error", "error", err)
	}
}
