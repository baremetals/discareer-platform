# Mini-Plan 010C: `discareer-platform` Delivery Pipeline v2.1 — Pilot `011A` Polish & Workspace Path Sync

- **Status:** `DONE`
- **Date:** `2027-01-02`
- **Branch:** `feat/pr-ci-pipeline-v2-1-polish` (base: `dev`)
- **Blast Radius:** `LOW` *(Tiny 5-file polish to `.agents/skills/pr-ci-loop/` + workspace path sync + `INC-016` back-propagation; zero Go/K8s/Terraform/CI runtime changes)*
- **Target Scope:**
  - `/Users/baremetals/Desktop/projects/disca/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py`
  - `/Users/baremetals/Desktop/projects/disca/discareer-platform/.agents/skills/pr-ci-loop/SKILL.md`
  - `/Users/baremetals/Desktop/projects/disca/discareer-platform/artifacts/00_PLATFORM_MASTER_SPEC.md` *(canonical repo path header line only)*
  - `/Users/baremetals/Desktop/projects/disca/discareer-platform/artifacts/INCIDENT_LOG.md` *(canonical repo path header line + `INC-016`)*
- **Triggering Evidence (Pilot `011A` — PR #13 merged into `dev` at `f9d44f6`):**
  1. `discareer-platform` was moved inside the active workspace (`/Users/baremetals/Desktop/projects/disca/discareer-platform`), removing sandbox write denials on local git/file operations; `SKILL.md` and Blackboard headers still reference the old `~/Desktop/learn/discareer-platform` path.
  2. Phase 0 `subprocess.run([GH_BIN, "auth", "status"])` inside `run_workflow`'s outer Python host false-aborted `mode="full"` because Antigravity injects `GH_TOKEN`/`ANTIGRAVITY_PLUGIN_SHIM_DIR` into agent `run_command` tool calls rather than the outer Python process.
  3. Verifier Tier B wasted Turns 8–10 looping Executor with zero code defects because unattended `run_workflow` cannot prompt for `BypassSandbox` on `/var/run/docker.sock` for live Testcontainers (while GitHub Actions `CI` runs full live Testcontainers on every Draft PR).
  4. Turn 6 caught a sandbox loopback failure on `httptest.NewServer` in CMS unit tests, which Executor fixed cleanly via socket-free `httptest.NewRecorder` `RoundTripper`; codifying this prevents Turn 1 loopback failures across all future services.
  5. Adding an optional `pr_scope` (`"migration"` | `"feature"`) sizing gate enables strict small-PR discipline (`<= 15` files / `<= 800` net LOC) for incremental features without artificially blocking new Go Hexagonal service scaffolds.

---

## 1. Surgical Changes

### 1.1 Workspace Path Sync (`/Users/baremetals/Desktop/projects/disca/discareer-platform`)
- Update hardcoded `/Users/baremetals/Desktop/learn/discareer-platform` paths in `.agents/skills/pr-ci-loop/SKILL.md` (`Cwd`, `ScriptPath`) and canonical path headers in `artifacts/00_PLATFORM_MASTER_SPEC.md` and `artifacts/INCIDENT_LOG.md` to `/Users/baremetals/Desktop/projects/disca/discareer-platform`.
- Note: `discareer_pipeline.py` already uses `REPO_DIR = os.getcwd()` dynamically — zero hardcoded repo path in the script.

### 1.2 Delegate `gh auth status` to GitHub Agent's `run_command` (`INC-016`)
- In `discareer_pipeline.py` Phase 0 (`MODE in {"stage2", "full"}`):
  - Keep `os.path.isfile(GH_BIN)` check.
  - Only treat `gh auth status` failure as a hard Phase 0 abort if `GH_TOKEN` or `ANTIGRAVITY_PLUGIN_SHIM_DIR` IS present in `os.environ` (meaning an actual expired/invalid token was provided!).
  - When neither env var is in the outer Python host AND `gh auth status` returns non-zero (e.g., `"not logged in"` because plugin tokens are only injected into agent `run_command` calls), log an informational note and let the **GitHub Agent** run `{GH_BIN} auth status` as its very first `run_command` step (aborting cleanly with `ci_status: "aborted"` if truly unauthenticated inside `run_command`).
  - Explicitly add Step 0 (`{GH_BIN} auth status`) to `GITHUB_AGENT_PROMPT`.

### 1.3 Docker-Socket Sandbox Classification (`DEFERRED_TO_CI`) in Verifier
- Extend `VERIFICATION_CHECK_SCHEMA` check `status` enum to `["PASS", "FAIL", "SKIPPED", "DEFERRED_TO_CI"]`.
- Update `build_verifier_prompt()` Check #7 (Tier 2 integration tests):
  - Attempt `go test -count=1 -v -tags=integration -race -timeout 5m ./...` inside the target/modified service(s).
  - If tests fail due to **any Go compilation error, race condition, or assertion failure**, return `status: "FAIL"` and `passed: false` (normal fix loop back to Executor).
  - If tests fail **strictly** due to unavailable Docker daemon / sandbox socket block (`rootless Docker not found`, `/var/run/docker.sock: operation not permitted`, or 60s `BypassSandbox` prompt timeout) with **zero code/compilation errors**:
    1. Run `go vet -tags=integration ./...` AND `go test -tags=integration -run '^$' ./...` (compile-only verification of all `//go:build integration` packages without leaving `.test` binaries behind!).
    2. If compile + vet pass cleanly, mark `integration_tests` as `status: "DEFERRED_TO_CI"` (noting GitHub Actions `CI` executes full live Testcontainers on the Draft PR) and allow `passed: true` when all other Tier A & Tier B checks pass!
- Note in Dual Sign-Off prompts that `DEFERRED_TO_CI` on `integration_tests` is acceptable locally **only** when `go vet -tags=integration ./...` + compile check passed and GitHub Actions `CI` will execute live Testcontainers on the PR.

### 1.4 Socket-Free Unit Tests & Optional `pr_scope` Sizing Gate
- **Planner & Executor Prompts:** Standardize using socket-free `httptest.NewRecorder` + custom `http.RoundTripper` (instead of `httptest.NewServer` binding `127.0.0.1`) for unit tests in HTTP/CMS clients so sandboxed Tier 1 tests always pass on Turn 1.
- **New Optional Arg `pr_scope` (`"migration"` | `"feature"`, default `"migration"`):**
  - Validated upfront in Python (`VALID_PR_SCOPES = {"migration", "feature"}`).
  - Passed into Planner and Appraiser prompts:
    - `"migration"`: Full new Go Hexagonal microservice scaffold (~40–55 files acceptable when split cleanly into focused PRs like `011A`/`011B`).
    - `"feature"`: Incremental feature/enrichment/bugfix PR — Planner & Appraiser enforce a tight small-PR budget (**target `<= 15–20` files / `<= 800` net LOC**, splitting larger work into stacked PRs).
  - Included in `stage2_resume_args` and `next_stage1_args`.

### 1.5 Back-Propagate `INC-016`
- Append **`INC-016`** to `artifacts/INCIDENT_LOG.md` documenting Pilot `011A`'s two unattended runtime findings (outer-Python `GH_TOKEN` absence & Docker-socket sandbox loop) and their `v2.1` guardrails.

---

## 2. Verification Plan (Before Committing `010C`)

- [ ] **AST top-level `await` syntax + zero uninterpolated placeholders check** on `discareer_pipeline.py`.
- [ ] **Deterministic Python unit tests (zero tokens spent):**
  - Verify `VERIFICATION_CHECK_SCHEMA` accepts `"DEFERRED_TO_CI"`.
  - Verify `pr_scope` validation accepts `"migration"` / `"feature"` and rejects invalid values.
  - Verify `build_verifier_prompt()` includes the `DEFERRED_TO_CI` + `go test -tags=integration -run '^$' ./...` compile-only fallback rule.
  - Verify Phase 0 `gh auth status` helper logic does NOT false-abort when `GH_TOKEN` and `ANTIGRAVITY_PLUGIN_SHIM_DIR` are absent from `os.environ`, while still aborting when `GH_TOKEN` IS set and invalid (`401` / `token has expired`).
  - Verify zero remaining `Desktop/learn/discareer-platform` references in `.agents/`, `00_PLATFORM_MASTER_SPEC.md`, and `INCIDENT_LOG.md`.
- [ ] **Repo Gate:** `./scripts/check-hexagonal.sh` + BOTH `gitleaks` scans (`git` + `--no-git`) → `0` leaks.
- [ ] **Next Run Immediately After `010C` Merges:** Run **`mode="full"`** with `pr_scope="feature"` on **PR `011B` (`feat/assessment-ai-enrichment`)** to prove 100% hands-free Stage 1 → Stage 2 GitHub Agent → Multi-Workflow Actions Watch → Ready for Review!
