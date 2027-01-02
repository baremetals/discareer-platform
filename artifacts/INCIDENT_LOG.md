# `discareer-platform` — Incident & Back-Propagation Log

> **Canonical Path in Target Repo:** `~/Desktop/projects/disca/discareer-platform/artifacts/INCIDENT_LOG.md`  
> **Iron Rule #7 (Always Back-Propagate):** Every failure, misconfiguration, or appraisal catch MUST be recorded here **and** converted into a permanent guardrail (test, hook, validator, or rule) so no future agent repeats it.

---

## Entry Template (Copy for Every New Incident)

```markdown
### INC-NNN — <Short Title> (YYYY-MM-DD)
- **Feature / Area:** `<service or platform layer>`
- **Blast Radius:** `LOW | MEDIUM | HIGH`
- **Symptom:** What failed (exact error / observed behavior).
- **Root Cause:** Why it actually happened.
- **Fix Applied:** Exact change that resolved it.
- **Back-Propagated Guardrail:** What automated check, test, validation, or rule now prevents recurrence.
```

---

## Seeded Historical Incidents (Phases 0 – 4B)

### INC-001 — Envoy Gateway `Connection reset by peer` on `kind` NodePort (2026-12-24)

- **Feature / Area:** `platform/k8s/gateway/local-gateway.yaml`
- **Blast Radius:** `MEDIUM`
- **Symptom:** `curl http://localhost:8080/...` returned `Connection reset by peer`.
- **Root Cause:** (1) `EnvoyProxy` patch declared port `443` while `Gateway` only exposed listener `80`; (2) Envoy defaulted to `externalTrafficPolicy: Local`, dropping packets landing on `control-plane` when the Envoy pod ran on `worker2`.
- **Fix Applied:** Matched `EnvoyProxy` service ports strictly to `Gateway` listeners and set `externalTrafficPolicy: Cluster`.
- **Back-Propagated Guardrail:** Locked in `platform/k8s/gateway/local-gateway.yaml` and validated by `kubeconform`.

### INC-002 — Distroless `CreateContainerConfigError` with `runAsNonRoot: true` (2026-12-25)

- **Feature / Area:** All Go service K8s `Deployment`s
- **Blast Radius:** `MEDIUM`
- **Symptom:** Pods stuck in `CreateContainerConfigError` on rollout.
- **Root Cause:** `distroless/static-debian12:nonroot` specifies string `USER nonroot:nonroot`; Kubernetes `runAsNonRoot: true` requires a numeric UID/GID (`65532`) to verify non-root statically.
- **Fix Applied:** Set explicit numeric `runAsUser: 65532` and `runAsGroup: 65532` in pod and container `securityContext`.
- **Back-Propagated Guardrail:** Codified in `AGENTS.md` Rule #5 and enforced by Checkov (`CKV_K8S_29`) in `security.yml`.

### INC-003 — `ProviderLogin` Account Takeover & Missing IDOR / OTP Replay Guards (2026-12-26)

- **Feature / Area:** `services/core-api` auth & user handlers
- **Blast Radius:** `HIGH`
- **Symptom:** Appraisal caught that `/provider` trusted client-supplied email/provider fields, `/api/users/{id}` lacked ownership enforcement, and OTP redemption risked concurrent replay.
- **Root Cause:** Initial walking skeleton skipped cryptographic claim verification and atomic Redis checks.
- **Fix Applied:** Verified Firebase JWT claims (`VerifiedIdentity{UID, Email, EmailVerified, Provider}`) and blocked overwriting an existing `FirebaseID`; added `401`/`403` IDOR checks + `/api/users/me`; implemented atomic Redis Lua `VerifyAndConsumeOTP` with 5-attempt lockout.
- **Back-Propagated Guardrail:** Added `TestVerifyLoginOTP_ConcurrentReplayOnlySucceedsOnce` (10 goroutines under `-race`), `TestVerifyLoginOTP_LockoutAfterMaxAttempts`, and `TestUserHandler_IDORProtectionAndMe`. Mandatory security checklist in `artifacts/appraisals/_TEMPLATE.md`.

### INC-004 — Supply-Chain & CVE Issues (`trivy-action@0.30.0` removed, `golang.org/x/net` CVEs) (2026-12-26)

- **Feature / Area:** `.github/workflows/` & Go modules
- **Blast Radius:** `HIGH`
- **Symptom:** `aquasecurity/trivy-action@0.30.0` not found (removed after CVE-2026-33634); Trivy flagged 2 HIGH CVEs in `golang.org/x/net@v0.60.0`.
- **Fix Applied:** Upgraded action to `aquasecurity/trivy-action@v0.36.0` and upgraded `golang.org/x/net@v0.64.0` across all modules.
- **Back-Propagated Guardrail:** Trivy `exit-code: "1"` (`CRITICAL,HIGH`, `ignore-unfixed: true`) enforced in `_go-service.yml`, `cd-images.yml`, and `make scan`.

### INC-005 — OTel Probe Flooding, Expired Shutdown Context & Hardcoded `WithInsecure()` (2026-12-26)

- **Feature / Area:** `packages/observability/` & `cmd/server/main.go`
- **Blast Radius:** `MEDIUM`
- **Symptom:** Appraisal caught `/livez`/`/readyz` polluting Tempo/Prometheus, `shutdownOtel` reusing an already-expired shutdown context, and hardcoded plaintext OTLP breaking prod TLS.
- **Fix Applied:** Added `otelhttp.WithFilter` dropping `/livez`/`/readyz`, route-normalized span names, `statusRecorder.Unwrap()`, `OTEL_EXPORTER_OTLP_INSECURE=true` env gate, and fresh `3s` background context for `shutdownOtel`.
- **Back-Propagated Guardrail:** Added `packages/observability/http_middleware_test.go` running in `make test` and `_go-package.yml`.

### INC-006 — OCI Default Security List Left TCP 22 (SSH) Open & Always Free Limits (2026-12-27)

- **Feature / Area:** `platform/terraform/`
- **Blast Radius:** `HIGH`
- **Symptom:** (1) OCI subnets automatically attached the VCN Default Security List allowing `0.0.0.0/0 -> TCP 22` (additive with NSGs); (2) Always Free blocks second KMS Vault, blocks OCIR (`403-FREE_TIER_NOT_SUPPORTED`), caps un-upgraded London `A1.Flex` to 2 OCPU / 12 GB, and London Free Tier A1 capacity was exhausted across AD-1/2/3.
- **Fix Applied:** Added `oci_core_default_security_list.lockdown` (empty ingress), brownfield `existing_vault_id` data source, `enable_ocir = false` (using free GHCR), `prevent_destroy = true` on state bucket, and `ENABLE_K3S_NODE = false` (staying on local `kind` until post-parity).
- **Back-Propagated Guardrail:** Terraform `validation` cost guardrails, `oci_core_default_security_list` in `modules/network`, and Checkov Terraform scan in `terraform.yml`.

### INC-007 — OCI OIDC Token Exchange (`sub` Immutable IDs, `service_user`, `fingerprint`) (2026-12-27)

- **Feature / Area:** `platform/terraform/bootstrap/github_oidc.tf` & `.github/actions/oci-oidc-auth/`
- **Blast Radius:** `HIGH`
- **Symptom:** OCI rejected GitHub OIDC JWT with `unauthorized_client` (due to literal placeholder in `terraform.tfvars`, quoted `rule` string, immutable GitHub IDs `@34895032`/`@1506353967` in `sub`, missing `client_claim_name = "aud"`, and standard user instead of `service_user = true`), followed by `did not find a proper configuration for keyFingerprint`.
- **Fix Applied:** Provisioned true `oci_identity_domains_user` (`service_user = true`), exact unquoted `sub` rule + `client_claim_name = "aud"`, and computed ephemeral RSA MD5 `fingerprint` into `[GITHUB_OIDC]` profile.
- **Back-Propagated Guardrail:** Encapsulated into reusable `.github/actions/oci-oidc-auth/action.yml` with safe non-secret `{iss, sub, aud}` diagnostics on failure.

### INC-008 — `gofmt` Drift & Workflow Anti-Patterns Caught in Pre-Refactor Appraisal (2026-12-27)

- **Feature / Area:** `.github/workflows/` & Go formatting
- **Blast Radius:** `LOW`
- **Symptom:** Copy-pasted Go files failed `gofmt` in CI; appraisal caught `buf breaking` HTTPS clone, `fetch-depth: 2` breaking multi-commit `dorny/paths-filter`, and `terraform-${{ github.ref_name }}` causing PR/push state-lock races.
- **Fix Applied:** Ran `gofmt -w packages/ services/`; switched `buf breaking` to local `.git` ref, `fetch-depth: 0`, and `terraform-${{ github.base_ref || github.ref_name }}`.
- **Back-Propagated Guardrail:** Enforced in `001-github-workflows-refactor` (`ci.yml`, `cd-images.yml`, `terraform.yml`, `security.yml`).

### INC-009 — Docker BuildKit `ARG TARGETARCH=arm64` Caused `exec format error` on GKE `amd64` Nodes (2026-12-29)

- **Feature / Area:** `services/*/Dockerfile` & `.github/workflows/cd-images.yml`
- **Blast Radius:** `MEDIUM`
- **Symptom:** Multi-arch GHCR images deployed to GKE (`linux/amd64`) crashed with `exec /core-api: exec format error`.
- **Root Cause:** Declaring a default value (`ARG TARGETARCH=arm64`) on BuildKit's built-in automatic `TARGETARCH` overrides `--platform linux/amd64`, compiling an `arm64` Go binary inside the `linux/amd64` image.
- **Fix Applied:** Removed default values (`ARG TARGETOS` / `ARG TARGETARCH`) across all Dockerfiles and pushed multi-arch `linux/amd64,linux/arm64` manifests in `cd-images.yml`.
- **Back-Propagated Guardrail:** Never assign a default value to `ARG TARGETOS` or `ARG TARGETARCH` in any Dockerfile; always scan `linux/amd64` locally then push `linux/amd64,linux/arm64`.

### INC-010 — `pgx/v5` Prepared Statement Collision (`SQLSTATE 42P05`) Behind Transaction Pooler (2026-12-29)

- **Feature / Area:** `services/{core-api,billing-service}/internal/adapters/postgres/`
- **Blast Radius:** `HIGH`
- **Symptom:** Live GKE login failed with `500 Internal Server Error` and `ERROR: prepared statement "stmtcache_..." already exists (SQLSTATE 42P05)`.
- **Root Cause:** `pgxpool.New` defaults to `QueryExecModeCacheStatement`, whose named prepared statements collide across backend connections on PgBouncer / Supabase / Neon transaction-mode poolers.
- **Fix Applied:** Switched `NewUserRepo` and `NewSubscriptionRepo` to `pgxpool.ParseConfig` + `cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol` + `pgxpool.NewWithConfig`.
- **Back-Propagated Guardrail:** Every future Go service using `pgxpool` MUST set `DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol`.

### INC-011 — Gemini 2.5 Model Deprecation & `ThinkingBudget: 0` `400 InvalidArgument` on Gemini 3.5 (2026-12-30)

- **Feature / Area:** `services/ai-gateway` (`deploy/base/configmap.yaml`, `cmd/server/main.go`)
- **Blast Radius:** `LOW`
- **Symptom:** Live `kind` smoke test hit `404 model not found` on `gemini-2.5-flash` (deprecated for new users in favor of `gemini-3.5-flash-lite`/`gemini-3.5-flash`), and then hit `400 Request contains an invalid argument` on `MODEL_TIER_FAST` (`gemini-3.5-flash-lite`).
- **Root Cause:** (1) Initial ConfigMap defaulted to older `gemini-2.5-*` model names; (2) `cmd/server/main.go` hardcoded Gemini 2.5's `ThinkingBudget: 0` on `MODEL_TIER_FAST`, which Gemini 3.5 models reject with HTTP 400.
- **Fix Applied:** Switched `ai-gateway-config` ConfigMap and defaults to `gemini-3.5-flash-lite` (`FAST`) and `gemini-3.5-flash` (`BALANCED`/`REASONING`), and omitted `ThinkingBudget` unless explicitly configured.
- **Back-Propagated Guardrail:** Always verify live `cmd/smoke` against real Gemini API on `kind` (Iron Rule #6), keep all model names in ConfigMap (`ai-gateway-config`) for 1-change rollouts, and never hardcode model-generation-specific `ThinkingBudget` values in `main.go`.

### INC-012 — Gemini 3.5 Streaming Empty-Text `Part` Caused `required oneof field 'data'` 400 on Tool Replay (2026-12-30)
- **Feature / Area:** `services/ai-gateway/internal/adapters/gemini/stream.go`
- **Blast Radius:** `MEDIUM`
- **Symptom:** Live `kind` `StreamChat` smoke test received a valid `check_uk_sponsor` tool call from Gemini 3.5, but the second turn failed with `400 GenerateContentRequest.contents[1].parts[1].data: required oneof field 'data' must have one initialized field`.
- **Root Cause:** Gemini 3.5 emits empty-text finish/signature `genai.Part`s during streaming; replaying a `genai.Part` with `Text == ""` and `FunctionCall == nil` omits the required `data` oneof field in JSON.
- **Fix Applied:** Filtered empty parts during stream ingestion and updated `toGenAIContents` to never emit an empty-data `genai.Part`, carrying any standalone `ThoughtSignature` onto the associated `FunctionCall` part.
- **Back-Propagated Guardrail:** Added `TestToGenAIContents_NeverEmitsEmptyDataPartAndPreservesSignature` in `internal/adapters/gemini/client_test.go` (running under `go test -race`).

### INC-013 — Kustomize RFC 6902 `op: add` on `/env` Silently Replaced Base `env` Variables (2026-12-30)

- **Feature / Area:** `services/core-api/deploy/overlays/{local,cloud-lab}/kustomization.yaml`
- **Blast Radius:** `HIGH`
- **Symptom:** Adding `AI_GATEWAY_ADDR` to `base/deployment.yaml` passed `kubeconform`, yet `kubectl kustomize` rendered zero `AI_GATEWAY_ADDR` entries in both `local` and `cloud-lab` overlays (and `parse-cv-file` lost `FIREBASE_STORAGE_BUCKET`).
- **Root Cause:** Under RFC 6902 JSON Patch, `op: add` targeting an existing array path (`/spec/template/spec/containers/0/env`) replaces the entire array rather than merging by `name`.
- **Fix Applied:** Converted `core-api` overlay `Deployment` patches to Strategic Merge Patches (which merge `env` entries cleanly by `name`) and moved dev-specific `FIREBASE_STORAGE_BUCKET` out of `base/` into overlays.
- **Back-Propagated Guardrail:** Never use RFC 6902 JSON Patch `op: add` on `/spec/template/spec/containers/0/env` in Kustomize overlays — always use Strategic Merge Patches for `env` additions and verify rendered env vars with `kubectl kustomize <overlay> | grep <ENV_NAME>`.

### INC-014 — `make scan` Missed Unstaged Working-Tree Gitleaks Findings (`curl-auth-header`) (2027-01-01)

- **Feature / Area:** `Makefile` (`scan` target) & `scripts/smoke-local.sh`
- **Blast Radius:** `MEDIUM`
- **Symptom:** Post-build appraisal caught `gitleaks detect --source . --redact --no-git` flagging `-H "Authorization: Bearer invalid.jwt.token"` in unstaged `scripts/smoke-local.sh` (`RuleID: curl-auth-header`), which `make scan` had passed cleanly.
- **Root Cause:** `gitleaks detect --source .` without `--no-git` scans committed Git history only and ignores unstaged/untracked working-tree files, letting issues slip past local `make scan` until `lefthook` or CI runs.
- **Fix Applied:** Replaced the inline dummy Bearer literal in `scripts/smoke-local.sh` with a shell variable (`INVALID_JWT`) and added `gitleaks detect --source . --redact --no-git --verbose` alongside the git-history scan in `Makefile`'s `scan` target.
- **Back-Propagated Guardrail:** `make scan` now always runs both Git-history AND `--no-git` working-tree Gitleaks scans so pre-commit / CI secret-rule violations are caught deterministically before appraisal or commit.

### INC-015 — Pilot Pipeline Step 1 Eager-Agent Crash, `cache_read_tokens` Budget Cutoff & Missing Shared Run Ledger (2027-01-01)

- **Feature / Area:** `.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py`, `.gitignore`, `.gitleaks.toml`
- **Blast Radius:** `MEDIUM`
- **Symptom:** Running the first `mode="plan_only"` pilot on `assessment-service` (`task-41153`) failed on exit with `workflow execution failed: agent('Executor Agent') was never awaited`, hit `BudgetExceeded` (`4,000,000` tokens) right after Appraiser Turn 1 (`6,909,688` total tokens, 92.3% `cache_read_tokens`), and lost Turn 1's finished appraisal markdown before persisting to disk. Additionally, no persistent local run ledger existed to pass turn-by-turn memory between agents or resume mid-loop, and `gitleaks --no-git` ignores `.gitignore` (risking self-poisoning on local ledger excerpts).
- **Root Cause:** (1) All 4 stateful `agent(...)` handles were eagerly created at startup even when unused by `plan_only`; (2) `max_tokens=4_000_000` underestimated `cache_read_tokens` (~15x fresh tokens across multi-turn codebase audits); (3) appraisal markdown was persisted only after the Plan ↔ Appraise loop exited; (4) no atomic per-turn checkpoint/ledger existed under `artifacts/runs/`.
- **Fix Applied:** Upgraded `discareer_pipeline.py` (Mini-Plan `010B`) with lazy stateful agent factories (`get_planner`/`get_appraiser`/`get_executor`/`get_github_agent`), calibrated defaults (`max_tokens=25_000_000`, `max_seconds=5400`, `max_agents=18`), immediate per-turn appraisal + `RunLedger` persistence (`artifacts/runs/<slug>-ledger.md` + atomic `<slug>-state.json` with a 23-state finite `last_completed_step` enum and cumulative `prior_runs_tokens`), collision-proof run slugs (`<plan_stem>--<branch_leaf>`), secret scrubbing + `.gitleaks.toml` `^artifacts/runs/` allowlist, `.gitignore` + `FORBIDDEN_STAGING_PATTERNS` double exclusion, and bounded anti-runaway auto-resume guardrails.
- **Back-Propagated Guardrail:** Never eagerly instantiate unused `run_workflow` `agent(...)` handles; always persist appraisals and checkpoints after every single turn; always size `with_budget(max_tokens=...)` for `total_tokens` including `cache_read_tokens`; always scrub and allowlist local gitignored `artifacts/runs/` ledgers against `gitleaks --no-git`.

### INC-016 — Unattended `run_workflow` Outer-Python `GH_TOKEN` False-Abort & Docker-Socket Verifier Retry Loop (2027-01-02)

- **Feature / Area:** `.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py` & `.agents/skills/pr-ci-loop/SKILL.md`
- **Blast Radius:** `LOW`
- **Symptom:** During the first autonomous `mode="full"` pilot on `services/assessment-service` (PR `011A`, PR #13): (1) Phase 0 `subprocess.run([GH_BIN, "auth", "status"])` aborted `mode="full"` even though the GitHub plugin was authenticated as `baremetals`; (2) Verifier Tier B looped Executor 2 extra turns on zero code defects because unattended `run_workflow` cannot prompt for `BypassSandbox` on `/var/run/docker.sock` for live Testcontainers; and (3) sandboxed CMS unit tests initially failed on `httptest.NewServer` loopback sockets.
- **Root Cause:** (1) Antigravity injects `GH_TOKEN`/`ANTIGRAVITY_PLUGIN_SHIM_DIR` into agent `run_command` tool calls, not into `run_workflow`'s outer Python host process; (2) unattended `run_workflow` times out after 60s on `BypassSandbox` prompts for `/var/run/docker.sock`; (3) unit tests bound `127.0.0.1` instead of using socket-free `httptest.NewRecorder` `RoundTripper`.
- **Fix Applied:** Upgraded pipeline to `v2.1` (Mini-Plan `010C`): delegated `gh auth status` verification to GitHub Agent's Step 0 `run_command` (only aborting in Phase 0 if `GH_TOKEN`/`ANTIGRAVITY_PLUGIN_SHIM_DIR` is actually set and invalid, while recording Phase 0 aborts in `RunLedger`), added `DEFERRED_TO_CI` classification on Tier 2 integration tests after fast-fail sandboxed probe + `go vet -tags=integration ./...` + `go test -tags=integration -run '^$' ./...` compile proof (relying on GitHub Actions `CI` for live Testcontainers on Draft PRs), codified socket-free `httptest.NewRecorder` `RoundTripper` in Planner/Executor prompts, added optional `pr_scope` (`migration` | `feature`) PR sizing guidance, and synced repo paths to `/Users/baremetals/Desktop/projects/disca/discareer-platform`.
- **Back-Propagated Guardrail:** Never hard-abort `run_workflow` Phase 0 on missing outer-Python `GH_TOKEN`; verify GitHub auth inside GitHub Agent's `run_command`; always test `//go:build integration` sandboxed first and classify Docker-socket blocks as `DEFERRED_TO_CI` after vet+compile proof; always prefer socket-free `RoundTripper` unit tests.
