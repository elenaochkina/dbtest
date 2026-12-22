package provider

import (
	"strconv"
	"time"
)

// PGParameters sets Postgres server parameters when a database is created.
// A zero field keeps the service's default.
type PGParameters struct {
	SharedBuffersMiB            int
	EffectiveCacheSizeMiB       int
	WorkMemKiB                  int
	MaintenanceWorkMemMiB       int
	MaxConnections              int
	MaxWALSizeMiB               int
	CheckpointTimeout           time.Duration
	WALCompression              string // off, pglz, lz4 or zstd
	RandomPageCost              float64
	SynchronousCommit           string // on, off, local, remote_write or remote_apply
	AutovacuumVacuumCostLimit   int
	AutovacuumVacuumScaleFactor float64
}

// Settings returns the set parameters by their Postgres names, each value in
// the parameter's base unit with no unit suffix: 8 kB pages for shared_buffers
// and effective_cache_size, kB for work_mem and maintenance_work_mem, MB for
// max_wal_size, seconds for checkpoint_timeout.
func (p PGParameters) Settings() map[string]string {
	settings := map[string]string{}
	setInt := func(name string, value int) {
		if value != 0 {
			settings[name] = strconv.Itoa(value)
		}
	}
	setFloat := func(name string, value float64) {
		if value != 0 {
			settings[name] = strconv.FormatFloat(value, 'g', -1, 64)
		}
	}
	setString := func(name, value string) {
		if value != "" {
			settings[name] = value
		}
	}
	setInt("shared_buffers", p.SharedBuffersMiB*128)
	setInt("effective_cache_size", p.EffectiveCacheSizeMiB*128)
	setInt("work_mem", p.WorkMemKiB)
	setInt("maintenance_work_mem", p.MaintenanceWorkMemMiB*1024)
	setInt("max_connections", p.MaxConnections)
	setInt("max_wal_size", p.MaxWALSizeMiB)
	setInt("checkpoint_timeout", int(p.CheckpointTimeout/time.Second))
	setString("wal_compression", p.WALCompression)
	setFloat("random_page_cost", p.RandomPageCost)
	setString("synchronous_commit", p.SynchronousCommit)
	setInt("autovacuum_vacuum_cost_limit", p.AutovacuumVacuumCostLimit)
	setFloat("autovacuum_vacuum_scale_factor", p.AutovacuumVacuumScaleFactor)
	return settings
}
