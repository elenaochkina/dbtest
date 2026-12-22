package provider

import (
	"encoding/json"
	"maps"
	"testing"
	"time"
)

func TestSettingsUseBaseUnits(t *testing.T) {
	got := PGParameters{
		SharedBuffersMiB:            16384,
		EffectiveCacheSizeMiB:       49152,
		WorkMemKiB:                  65536,
		MaintenanceWorkMemMiB:       2048,
		MaxConnections:              600,
		MaxWALSizeMiB:               8192,
		CheckpointTimeout:           15 * time.Minute,
		WALCompression:              "lz4",
		RandomPageCost:              1.1,
		SynchronousCommit:           "on",
		AutovacuumVacuumCostLimit:   2000,
		AutovacuumVacuumScaleFactor: 0.05,
	}.Settings()
	want := map[string]string{
		"shared_buffers":                 "2097152",
		"effective_cache_size":           "6291456",
		"work_mem":                       "65536",
		"maintenance_work_mem":           "2097152",
		"max_connections":                "600",
		"max_wal_size":                   "8192",
		"checkpoint_timeout":             "900",
		"wal_compression":                "lz4",
		"random_page_cost":               "1.1",
		"synchronous_commit":             "on",
		"autovacuum_vacuum_cost_limit":   "2000",
		"autovacuum_vacuum_scale_factor": "0.05",
	}
	if !maps.Equal(got, want) {
		t.Errorf("Settings() = %v, want %v", got, want)
	}
}

func TestSettingsLeaveOutZeroFields(t *testing.T) {
	if got := (PGParameters{}).Settings(); len(got) != 0 {
		t.Errorf("zero parameters: %v, want none", got)
	}
	got := PGParameters{MaxWALSizeMiB: 4096}.Settings()
	if want := map[string]string{"max_wal_size": "4096"}; !maps.Equal(got, want) {
		t.Errorf("Settings() = %v, want %v", got, want)
	}
}

func TestProvisionRequestDecodesWithAndWithoutParameters(t *testing.T) {
	var without ProvisionRequest
	if err := json.Unmarshal([]byte(`{"VCPU": 8, "MemoryMiB": 65536}`), &without); err != nil {
		t.Fatal(err)
	}
	if len(without.Parameters.Settings()) != 0 {
		t.Errorf("request without Parameters: %v, want none", without.Parameters.Settings())
	}

	var with ProvisionRequest
	if err := json.Unmarshal([]byte(`{"VCPU": 8, "Parameters": {"MaxWALSizeMiB": 4096}}`), &with); err != nil {
		t.Fatal(err)
	}
	if with.Parameters.MaxWALSizeMiB != 4096 {
		t.Errorf("Parameters = %+v, want MaxWALSizeMiB 4096", with.Parameters)
	}
}
