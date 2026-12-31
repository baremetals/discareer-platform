package memory

import (
	"context"
	"sync"

	"discareer.co.uk/telemetry-service/internal/domain"
)

type Sink struct {
	mu      sync.Mutex
	Entries []domain.ScrubbedLog
}

func NewSink() *Sink {
	return &Sink{}
}

func (s *Sink) Emit(_ context.Context, entry domain.ScrubbedLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Entries = append(s.Entries, entry)
}

type MetricEvent struct {
	Level    string
	Platform string
}

type Metrics struct {
	mu     sync.Mutex
	Events []MetricEvent
}

func NewMetrics() *Metrics {
	return &Metrics{}
}

func (m *Metrics) RecordClientLog(_ context.Context, level, platform string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Events = append(m.Events, MetricEvent{Level: level, Platform: platform})
}
