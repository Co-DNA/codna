// Package db carries the SQL migrations as embedded files so a CoDNA binary can
// migrate its own database. Production deployments — a Kubernetes Job, a
// systemd unit on a VM, a container entrypoint — need no separate migration
// tool and no copy of the migration files on disk.
package db

import "embed"

//go:embed migrations/*.sql
var Migrations embed.FS

// MigrationsDir is the path within Migrations that goose should walk.
const MigrationsDir = "migrations"
