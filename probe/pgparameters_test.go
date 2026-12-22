package probe

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestParsePGParametersFindsTheParametersLineAmongLogs(t *testing.T) {
	out := strings.Join([]string{
		`time=2026-12-21T10:00:00Z level=INFO msg="read pg parameters"`,
		`{"pgparameters":{"max_wal_size":{"value":"4096","pending_restart":false},"shared_buffers":{"value":"131072","pending_restart":true}}}`,
		`time=2026-12-21T10:00:01Z level=INFO msg=exit`,
	}, "\n")
	parameters, err := ParsePGParameters([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if got := parameters.Parameters["max_wal_size"]; got != (PGParameter{Value: "4096"}) {
		t.Errorf("max_wal_size = %+v, want 4096 with no restart pending", got)
	}
	if got := parameters.Parameters["shared_buffers"]; got != (PGParameter{Value: "131072", PendingRestart: true}) {
		t.Errorf("shared_buffers = %+v, want 131072 with a restart pending", got)
	}
}

func TestParsePGParametersRejectsOutputWithoutParameters(t *testing.T) {
	if _, err := ParsePGParameters([]byte("level=ERROR msg=connect\n{\"error\":\"refused\"}")); err == nil {
		t.Fatal("ParsePGParameters returned no error for output without parameters")
	}
}

// TestQueryPGParametersOnPostgres reads parameters from the database at DSN.
func TestQueryPGParametersOnPostgres(t *testing.T) {
	dsn := os.Getenv("DSN")
	if dsn == "" {
		t.Skip("DSN not set")
	}
	parameters, err := QueryPGParameters(context.Background(), dsn, []string{"max_connections", "shared_buffers"})
	if err != nil {
		t.Fatal(err)
	}
	if len(parameters.Parameters) != 2 || parameters.Parameters["max_connections"].Value == "" {
		t.Errorf("parameters = %+v, want max_connections and shared_buffers", parameters.Parameters)
	}
	if _, err := QueryPGParameters(context.Background(), dsn, []string{"shared_bufers"}); err == nil || !strings.Contains(err.Error(), "shared_bufers") {
		t.Errorf("err = %v, want it to name shared_bufers", err)
	}
}
