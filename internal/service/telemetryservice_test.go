package service

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"testing"
)

func TestTelemetryServiceLifecycle(t *testing.T) {
	ctx := context.Background()
	service := newTelemetryService(slog.DiscardHandler)

	url, err := service.start(ctx)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Logf("metrics at %s", url)

	if again, err := service.start(ctx); err != nil || again != url {
		t.Fatalf("second start = %q, %v; want %q, nil", again, err, url)
	}

	service.stop()
	if err := service.check(ctx); err == nil {
		t.Fatal("check passed after stop")
	}
}

func TestTelemetryServiceSharesPortWithAnotherConsole(t *testing.T) {
	ctx := context.Background()
	first := newTelemetryService(slog.DiscardHandler)
	if _, err := first.start(ctx); err != nil {
		t.Fatalf("first start: %v", err)
	}
	defer first.stop()

	second := newTelemetryService(slog.DiscardHandler)
	if _, err := second.start(ctx); err != nil {
		t.Fatalf("second start: %v", err)
	}
	defer second.stop()
	if !second.shared {
		t.Fatal("second service did not find the console serving port 9464")
	}
	if second.url == "http://localhost:9464/metrics" {
		t.Fatalf("second service took port 9464: %s", second.url)
	}
	if err := second.check(ctx); err != nil {
		t.Fatalf("second check: %v", err)
	}
}

func TestTelemetryServiceTakesOverPortWhenConsoleStops(t *testing.T) {
	ctx := context.Background()
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	first := &telemetryService{logs: slog.DiscardHandler, port: port}
	if _, err := first.start(ctx); err != nil {
		t.Fatalf("first start: %v", err)
	}
	second := &telemetryService{logs: slog.DiscardHandler, port: port}
	if _, err := second.start(ctx); err != nil {
		t.Fatalf("second start: %v", err)
	}
	defer second.stop()
	if !second.shared {
		t.Fatal("second service did not find the first")
	}

	first.stop()
	if err := second.check(ctx); err == nil {
		t.Fatal("check passed after the first service stopped")
	}
	if _, shared, err := second.current(ctx); err != nil || shared {
		t.Fatalf("current = shared %v, %v; want it to take the port", shared, err)
	}
	if err := second.check(ctx); err == nil {
		t.Fatal("check passed before start reported the new URL")
	}
	want := fmt.Sprintf("http://localhost:%d/metrics", port)
	if url, err := second.start(ctx); err != nil || url != want {
		t.Fatalf("start = %q, %v; want %q", url, err, want)
	}
	if err := second.check(ctx); err != nil {
		t.Fatalf("check after takeover: %v", err)
	}
}
