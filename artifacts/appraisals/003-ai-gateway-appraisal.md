Appraisal 003 (Rev 2): Centralized AI Platform (services/ai-gateway + packages/aiclient)
Target Mini-Plan: plan.md
Stage: PRE_IMPLEMENTATION (Rev 2)
Verdict: APPROVE

Every BLOCKER, HIGH, and NIT finding from Rev 1 has been resolved cleanly, and splitting into 003A (feat/ai-gateway-sync) and 003B (feat/ai-gateway-stream-async) makes both PRs tightly scoped, testable, and aligned with all 7 Iron Rules and INC-001–INC-010.

Resolution Verification
Severity	Finding	Status
BLOCKER	ExternalSecret scoped strictly to ai-gateway-gemini-api-key + ai-gateway-redis-url; RABBITMQ_URL moved to overlay env (003B)	FIXED
BLOCKER	allow-services-to-ai-gateway-grpc added to platform/k8s/security/network-policies.yaml (TCP 50052)	FIXED
BLOCKER	Proto moved to packages/proto/discareer/ai/v1/ai.proto (package discareer.ai.v1;)	FIXED
HIGH	2-phase Redis idempotency (processing → done / DEL) + non-blocking ai.jobs.retry delay queue + 1h TTL on ai.jobs	FIXED
HIGH	Hexagonal domain.ModelPart.ThoughtSignature []byte, batched ToolCallBatch/ToolResultBatch, no mid-stream retry after first TextDelta	FIXED
HIGH	64 KB schema cap, 128-entry bounded cache, schema_sanitizer.go for Gemini subset	FIXED
HIGH	lefthook.yml updated + clean split into PR 003A & PR 003B	FIXED
NIT	Structured errdetails.ErrorInfo, single-key ai:rl:rpm:global Lua math, zero hardcoded creds in cmd/smoke	FIXED
Two Small Implementation Reminders (Non-Blocking)
In 003B (ai.jobs.retry publish): Publish delayed retries to the AMQP default exchange ("") with routing key "ai.jobs.retry" (not discareer.events), and when delaying a concurrent "processing" redelivery, do not increment Attempt (only increment on an actual transient failure).
Pre-deploy & Blackboard hygiene for 003A:
Copy this approved plan to artifacts/plans/003-ai-gateway.md (and keep root plan.md untracked/removed before committing).
Ensure ai-gateway-gemini-api-key and ai-gateway-redis-url exist in OCI Vault before running make deploy-ai-gateway.

Cleared to start PR 1 (003A, branch feat/ai-gateway-sync).