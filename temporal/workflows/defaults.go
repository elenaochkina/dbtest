package workflows

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
)

//go:embed defaults/*.json
var defaultFiles embed.FS

// DefaultRecoveryConfig returns defaults/recovery.json, the recovery input on local Docker.
func DefaultRecoveryConfig() RecoveryWorkflowConfig {
	return readDefaults[RecoveryWorkflowConfig]("recovery.json")
}

// DefaultPgbenchConfig returns defaults/pgbench.json, the pgbench input on local Docker.
func DefaultPgbenchConfig() PgbenchWorkflowConfig {
	return readDefaults[PgbenchWorkflowConfig]("pgbench.json")
}

// DefaultHammerDBConfig returns defaults/hammerdb.json, the hammerdb input on local Docker.
func DefaultHammerDBConfig() HammerDBWorkflowConfig {
	return readDefaults[HammerDBWorkflowConfig]("hammerdb.json")
}

// DefaultPeakThroughputConfig returns defaults/peakfinder.json, the peak throughput input on local Docker.
func DefaultPeakThroughputConfig() PeakThroughputWorkflowConfig {
	return readDefaults[PeakThroughputWorkflowConfig]("peakfinder.json")
}

// readDefaults decodes an embedded defaults file into C. It panics if the
// file does not decode or has a field C does not have.
func readDefaults[C any](file string) C {
	data, err := defaultFiles.ReadFile("defaults/" + file)
	if err != nil {
		panic(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var cfg C
	if err := decoder.Decode(&cfg); err != nil {
		panic(fmt.Sprintf("defaults/%s: %v", file, err))
	}
	return cfg
}
