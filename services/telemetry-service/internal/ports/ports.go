package ports

import (
	"context"

	"discareer.co.uk/telemetry-service/internal/domain"
)

type LogSink interface {
	Emit(ctx context.Context, entry domain.ScrubbedLog)
}

type MetricsRecorder interface {
	RecordClientLog(ctx context.Context, level, platform string)
}
