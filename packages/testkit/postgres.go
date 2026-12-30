//go:build integration

package testkit

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	postgresImage = "mirror.gcr.io/library/postgres:16-alpine"
	postgresUser  = "discareer"
	postgresPass  = "discareer_test"
	postgresDB    = "discareer_test"
)

// StartPostgres starts an ephemeral pinned Postgres 16 container, applies optional schemaSQL
// via in-container psql (keeping testkit free of DB drivers), and returns the connection URL.
func StartPostgres(t *testing.T, schemaSQL ...string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        postgresImage,
			ExposedPorts: []string{"5432/tcp"},
			Env: map[string]string{
				"POSTGRES_USER":     postgresUser,
				"POSTGRES_PASSWORD": postgresPass,
				"POSTGRES_DB":       postgresDB,
			},
			WaitingFor: wait.ForAll(
				wait.ForLog("database system is ready to accept connections").WithOccurrence(2),
				wait.ForListeningPort("5432/tcp"),
			).WithDeadline(90 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}

	t.Cleanup(func() {
		termCtx, termCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer termCancel()
		if err := ctr.Terminate(termCtx); err != nil {
			t.Logf("terminate postgres container: %v", err)
		}
	})

	for idx, sqlStmt := range schemaSQL {
		if sqlStmt == "" {
			continue
		}
		code, reader, execErr := ctr.Exec(ctx, []string{
			"psql", "-v", "ON_ERROR_STOP=1",
			"-U", postgresUser,
			"-d", postgresDB,
			"-c", sqlStmt,
		})
		out := ""
		if reader != nil {
			b, _ := io.ReadAll(reader)
			out = string(b)
		}
		if execErr != nil || code != 0 {
			t.Fatalf("apply postgres schema[%d] (exit=%d, err=%v): %s", idx, code, execErr, out)
		}
	}

	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("postgres host: %v", err)
	}
	port, err := ctr.MappedPort(ctx, "5432/tcp")
	if err != nil {
		t.Fatalf("postgres port: %v", err)
	}
	return fmt.Sprintf("postgresql://%s:%s@%s:%s/%s?sslmode=disable", postgresUser, postgresPass, host, port.Port(), postgresDB)
}
