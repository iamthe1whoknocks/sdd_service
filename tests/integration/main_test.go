//go:build integration

// Package integration contains self-contained integration tests. They exercise
// the real HTTP pipeline (echo router + handlers + middleware), the real RAG
// engine and the real PostgreSQL+pgvector storage, while replacing only the
// expensive, non-deterministic Ollama service with an in-process HTTP stub.
//
// The PostgreSQL container is started automatically via testcontainers and torn
// down when tests exit (even on SIGINT). No manual setup needed.
//
// Run:
//
//	go test -tags integration -race -count=1 ./tests/integration/
package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
)

// testPool is the shared connection pool created once in TestMain.
var testPool *pgxpool.Pool

// migrationsDir points at the repository migrations directory. Tests run with
// the package directory as their working directory, so migrations live two
// levels up.
const migrationsDir = "../../migrations"

func TestMain(m *testing.M) {
	ctx := context.Background()

	// Start a PostgreSQL+pgvector container via testcontainers.
	// The container is automatically removed when the process exits.
	dbName := "vulnrag"
	userName := "vulnrag"
	password := "vulnrag"

	pg, err := postgres.Run(ctx,
		"pgvector/pgvector:pg16",
		postgres.WithDatabase(dbName),
		postgres.WithUsername(userName),
		postgres.WithPassword(password),
		// BasicWaitStrategies waits for "database system is ready to accept
		// connections" twice (postgres restarts once after initdb) and for the
		// host port to be served. Without it testcontainers marks the container
		// ready as soon as the port is mapped and the first connect fails with
		// "unexpected EOF".
		postgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration: start postgres: %v\n", err)
		os.Exit(1)
	}

	// Clean up container on exit (even on Ctrl+C).
	defer func() { _ = pg.Terminate(ctx) }()

	// sslmode=disable matches docker-compose.yml: the container serves plain
	// TCP, and pgx otherwise attempts a TLS handshake that the server refuses.
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration: get dsn: %v\n", err)
		os.Exit(1)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration: connect to postgres: %v\n", err)
		os.Exit(1)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = pool.Ping(pingCtx)
	cancel()
	if err != nil {
		fmt.Fprintf(os.Stderr, "integration: database not reachable: %v\n", err)
		os.Exit(1)
	}

	testPool = pool

	// Start from a clean schema so the up migrations are always exercised from
	// scratch. The pgvector extension is left in place: migration 0001 recreates
	// it idempotently with CREATE EXTENSION IF NOT EXISTS.
	if _, err := pool.Exec(ctx, "DROP TABLE IF EXISTS embeddings, chunks, documents CASCADE"); err != nil {
		fmt.Fprintf(os.Stderr, "integration: reset schema: %v\n", err)
		os.Exit(1)
	}
	if err := applyUpMigrations(ctx, pool); err != nil {
		fmt.Fprintf(os.Stderr, "integration: apply migrations: %v\n", err)
		os.Exit(1)
	}

	code := m.Run()
	pool.Close()
	os.Exit(code)
}

// applyUpMigrations applies every migrations/*.up.sql file in ascending version
// order.
func applyUpMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := migrationFiles(".up.sql")
	if err != nil {
		return err
	}
	return execMigrationFiles(ctx, pool, files)
}

// applyDownMigrations rolls back every migrations/*.down.sql file, newest first.
func applyDownMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := migrationFiles(".down.sql")
	if err != nil {
		return err
	}
	for i, j := 0, len(files)-1; i < j; i, j = i+1, j-1 {
		files[i], files[j] = files[j], files[i]
	}
	return execMigrationFiles(ctx, pool, files)
}

// execMigrationFiles runs each file as a single Exec. The migration files use
// plain SQL, and pgx sends a no-argument Exec through the simple query protocol,
// which supports multiple statements per call.
func execMigrationFiles(ctx context.Context, pool *pgxpool.Pool, files []string) error {
	for _, f := range files {
		sqlBytes, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			return fmt.Errorf("apply %s: %w", f, err)
		}
	}
	return nil
}

// migrationFiles returns migration paths ending with suffix, sorted so the
// numeric version prefix defines the order.
func migrationFiles(suffix string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(migrationsDir, "*"+suffix))
	if err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("no migrations matching %q in %s", "*"+suffix, migrationsDir)
	}
	sort.Strings(matches)
	return matches, nil
}
