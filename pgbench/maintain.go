package pgbench

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Maintain restores the workload's starting data, then runs VACUUM ANALYZE on
// the database and CHECKPOINT. For tpcb-like it empties pgbench_history; for a
// folder it runs reset.sql. It reports whether the checkpoint ran: a role
// without the right to checkpoint skips it.
func Maintain(ctx context.Context, dsn string, workload Workload) (bool, error) {
	if workload.files != nil {
		dir, err := workload.writeFiles()
		if err != nil {
			return false, err
		}
		defer os.RemoveAll(dir)
		if err := workload.psql(ctx, dsn, dir, "reset.sql"); err != nil {
			return false, fmt.Errorf("reset %s: %w", workload.Name, err)
		}
	}

	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return false, err
	}
	defer conn.Close(ctx)

	if workload.files == nil {
		if _, err := conn.Exec(ctx, "TRUNCATE pgbench_history"); err != nil {
			return false, err
		}
	}
	if _, err := conn.Exec(ctx, "VACUUM ANALYZE"); err != nil {
		return false, err
	}
	_, err = conn.Exec(ctx, "CHECKPOINT")
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42501" {
		return false, nil
	}
	return err == nil, err
}
