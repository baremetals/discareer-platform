package events

import (
	"encoding/json"
	"testing"
)

func TestAIJobEvents_EnvelopeRoundTripAndRoutingKeys(t *testing.T) {
	if got := AIJobCompletedRoutingKey("assessment-service"); got != "ai.job.completed.assessment-service" {
		t.Fatalf("unexpected completed routing key: %s", got)
	}
	if got := AIJobFailedRoutingKey("videos-service"); got != "ai.job.failed.videos-service" {
		t.Fatalf("unexpected failed routing key: %s", got)
	}

	req := AIJobRequestedPayload{
		JobID:         "job-123",
		CallerService: "assessment-service",
		TaskName:      "score2_eval",
		CorrelationID: "session-42",
		UserID:        "uid-9",
		ModelTier:     "reasoning",
		Mode:          "structured",
		UserPrompt:    "Evaluate candidate roles",
		JSONSchema:    `{"type":"object"}`,
		Attempt:       1,
	}
	env, err := NewEnvelope(EventAIJobRequested, "req-1", req)
	if err != nil {
		t.Fatalf("NewEnvelope failed: %v", err)
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var decoded Envelope
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal envelope failed: %v", err)
	}
	var out AIJobRequestedPayload
	if err := json.Unmarshal(decoded.Payload, &out); err != nil {
		t.Fatalf("unmarshal payload failed: %v", err)
	}
	if out.JobID != "job-123" || out.CallerService != "assessment-service" || out.Attempt != 1 {
		t.Fatalf("unexpected round-tripped payload: %+v", out)
	}
}
