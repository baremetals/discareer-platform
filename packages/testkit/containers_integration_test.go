//go:build integration

package testkit

import (
	"strings"
	"testing"
)

func TestStartContainers_Smoke(t *testing.T) {
	t.Run("postgres with schema", func(t *testing.T) {
		url := StartPostgres(t, `CREATE TABLE smoke_check (id SERIAL PRIMARY KEY, name TEXT NOT NULL);`)
		if !strings.HasPrefix(url, "postgresql://") {
			t.Fatalf("unexpected postgres url: %s", url)
		}
	})

	t.Run("redis", func(t *testing.T) {
		url := StartRedis(t)
		if !strings.HasPrefix(url, "redis://") {
			t.Fatalf("unexpected redis url: %s", url)
		}
	})

	t.Run("rabbitmq", func(t *testing.T) {
		url := StartRabbitMQ(t)
		if !strings.HasPrefix(url, "amqp://") {
			t.Fatalf("unexpected rabbitmq url: %s", url)
		}
	})
}
