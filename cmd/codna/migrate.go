package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Co-DNA/codna/db"
	"github.com/Co-DNA/codna/internal/config"
)

// migrate runs schema migrations from the copy embedded in this binary. Keeping
// them in-binary means a production rollout — a Kubernetes Job, a systemd
// ExecStartPre, a container entrypoint — never has to ship migration files or
// install goose, and can never run a version of the schema that disagrees with
// the code.
func migrate(ctx context.Context, args []string) error {
	action := "up"
	if len(args) > 0 {
		action, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("migrate "+action, flag.ContinueOnError)
	if err := parseAll(flags, args); err != nil || flags.NArg() != 0 {
		return errUsage
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	sqlDB, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer sqlDB.Close()

	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}

	goose.SetBaseFS(db.Migrations)
	goose.SetTableName("goose_db_version")
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}

	switch action {
	case "up":
		return goose.UpContext(ctx, sqlDB, db.MigrationsDir)
	case "down":
		return goose.DownContext(ctx, sqlDB, db.MigrationsDir)
	case "status":
		return goose.StatusContext(ctx, sqlDB, db.MigrationsDir)
	case "version":
		return goose.VersionContext(ctx, sqlDB, db.MigrationsDir)
	default:
		return fmt.Errorf("unknown migrate action %q (up, down, status, version)", action)
	}
}
