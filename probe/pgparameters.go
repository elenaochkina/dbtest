package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// PGParameter is one row of pg_settings: the value in the parameter's base
// unit and whether it waits for a restart.
type PGParameter struct {
	Value          string `json:"value"`
	PendingRestart bool   `json:"pending_restart"`
}

// PGParameters is what the probe prints in pgparameters mode.
type PGParameters struct {
	Parameters map[string]PGParameter `json:"pgparameters"`
}

// QueryPGParameters connects once and reads the named parameters from pg_settings.
// It fails if a name is not a Postgres parameter.
func QueryPGParameters(ctx context.Context, dsn string, names []string) (PGParameters, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return PGParameters{}, fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(context.Background())

	rows, err := conn.Query(ctx, "SELECT name, setting, pending_restart FROM pg_settings WHERE name = ANY($1)", names)
	if err != nil {
		return PGParameters{}, fmt.Errorf("read pg_settings: %w", err)
	}
	parameters := PGParameters{Parameters: make(map[string]PGParameter, len(names))}
	for rows.Next() {
		var name string
		var parameter PGParameter
		if err := rows.Scan(&name, &parameter.Value, &parameter.PendingRestart); err != nil {
			return PGParameters{}, fmt.Errorf("read pg_settings: %w", err)
		}
		parameters.Parameters[name] = parameter
	}
	if err := rows.Err(); err != nil {
		return PGParameters{}, fmt.Errorf("read pg_settings: %w", err)
	}
	var missing []string
	for _, name := range names {
		if _, ok := parameters.Parameters[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return PGParameters{}, fmt.Errorf("not Postgres parameters: %s", strings.Join(missing, ", "))
	}
	return parameters, nil
}

// ParsePGParameters reads the parameters out of a container's output: the last
// line that parses as PGParameters.
func ParsePGParameters(out []byte) (PGParameters, error) {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var parameters PGParameters
		if err := json.Unmarshal([]byte(line), &parameters); err == nil && parameters.Parameters != nil {
			return parameters, nil
		}
	}
	return PGParameters{}, fmt.Errorf("no pg parameters in %d lines of output", len(lines))
}
