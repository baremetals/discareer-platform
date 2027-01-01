# Mini-Plan 010B: `discareer-platform` Delivery Pipeline v2 — Persistent Shared Ledger, Autonomous Resume & Pilot Hardening

- **Status:** `DONE`
- **Date:** `2027-01-01`
- **Branch:** `feat/pr-ci-pipeline-v2-ledger` (base: `dev`)
- **Blast Radius:** `MEDIUM` *(Upgrades repo-local `.agents/skills/pr-ci-loop/` orchestration script, adds local gitignored `artifacts/runs/` ledger + checkpoint state, updates `.gitignore` and `.gitleaks.toml`, updates `AGENTS.md`, and logs `INC-015` in `artifacts/INCIDENT_LOG.md`; zero Go/K8s/Terraform runtime changes)*
- **Target Scope:**
  - `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py`
  - `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/SKILL.md`
  - `/Users/baremetals/Desktop/learn/discareer-platform/.gitignore` *(add `artifacts/runs/` + remove accidental duplicate block L58–L97)*
  - `/Users/baremetals/Desktop/learn/discareer-platform/.gitleaks.toml` *(add `^artifacts/runs/` allowlist to prevent `gitleaks --no-git` self-poisoning)*
  - `/Users/baremetals/Desktop/learn/discareer-platform/AGENTS.md`
  - `/Users/baremetals/Desktop/learn/discareer-platform/artifacts/INCIDENT_LOG.md` (`INC-015`)
- **Triggering Pilot Evidence (`task-41153` on `assessment-service`):**
  1. `agent('Executor Agent') was never awaited` crashed exit in `mode="plan_only"` because all 4 stateful agents were eagerly instantiated upfront.
  2. Real observed token telemetry for Turn 1 Planner (`pro`) + Turn 1 Appraiser (`pro`): `445,299` input + `87,350` output + **`6,377,039` `cache_read_tokens`** = **`6,909,688` total tokens** — immediately tripping the `4,000,000` default cap before Planner Revision 1 could run.
  3. Appraisal markdown was persisted only *after* the planning loop exited, so Turn 1's finished appraisal was lost on `BudgetExceeded`.
  4. **Missing Shared Memory / Run Ledger:** No chronological ledger existed on disk tracking who did what, what mistakes were caught, and what the next agent must carry forward — making human auditing and mid-run autonomous resume impossible.

---

## 1. Core Architectural Upgrade: Shared Memory & Autonomous Loop

### 1.1 Collision-Proof Run Slug & Persistent Shared Run Ledger (`artifacts/runs/`)

#### Run Slug Derivation & Resume Identity Verification (Zero Cross-PR Collisions)
- **Never derive `<slug>` from bare `target_service`** (which collides across multi-PR services like `011A` + `011B` that both share `target_service="assessment-service"`).
- Derive `RUN_SLUG` deterministically as:
  1. Explicit `run_slug` arg if provided (`slugify(run_slug)`), else
  2. `plan_path` stem combined with `branch_name` leaf (`<plan_stem>--<branch_leaf>`, e.g. `011-assessment-service--assessment-service-core` vs. `011-assessment-service--assessment-ai-enrichment`) when `plan_path` is set, else
  3. `slugify(branch_name)` if `branch_name` was explicitly provided, else
  4. `slugify(task)` (never bare `target_service`).
- **Strict Resume Identity Check:** On `resume=true`, validate that the loaded `state.json` matches the current run's `branch_name`, `plan_path` (when non-empty), and `task_hash` (SHA-256 prefix of normalized `task`). If any identity field mismatches, **fail fast** with an actionable error instructing the caller to pass `resume=false` or use a distinct `branch_name`/`run_slug` — never silently load another PR's checkpoint!

#### Two Orchestrator-Owned Local Files (`artifacts/runs/`, gitignored)
1. **Human-Readable Audit Ledger (`artifacts/runs/<slug>-ledger.md`):**
   - Maintained exclusively by Python (`discareer_pipeline.py`) after **every single agent turn** (zero concurrent write races!).
   - **Secret Scrubbing Before Persistence:** Every excerpt/error/summary written to `artifacts/runs/*` passes through `scrub_ledger_text()` (redacting `Bearer <token>`, `ghp_/gho_/github_pat_*`, `sk_*`, `AIza*`, `xkeysib-*`, DSN credentials `://user:pass@`, and `-----BEGIN ... PRIVATE KEY-----` blocks).
   - Top summary block (rewritten cleanly on every turn):
     - `Run Slug`, `Task`, `Mode`, `Branch` → `Base Branch`, `Plan Path`, `Last Completed Step`, `Overall Status`, `Latest Verdict`, `PR URL / #`
     - **`This Run Tokens`:** `input` / `output` / `cache_read` / `total` (from live `tokens_used(scope)`)
     - **`Cumulative Tokens (All Runs):`** `prior_runs_tokens + current_run_tokens` so token totals never reset to `0` across resumed runs!
   - **Chronological Handoff Entries (append-only timeline):**
     - Records `UTC Timestamp`, `Step`, `Agent Role`, `Attempt #`, `Model Tier`, `Conversation ID` (binding `v = agent(...)` before `await v` in `run_fresh_verifier()` so single-use Verifier conversation IDs are captured too, falling back to `"n/a"` if `None`), `Outcome / Verdict`, `What Was Done`, `Mistakes / Findings / Failures Recorded`, and `Handoff Contract for Next Agent`.
   - **Active Open Issues Section:** Always displays currently unresolved appraisal findings, verifier errors, or CI failures so any human or agent opening the file sees current state immediately.

2. **Machine-Readable Checkpoint State (`artifacts/runs/<slug>-state.json`):**
   - Atomically written (`tmp` + `os.replace`) by Python after **every single agent turn**.
   - Stores **compact metadata only** (never full `plan_markdown` or `appraisal_markdown` bodies in `history[]` — full documents live in `artifacts/plans/` and `artifacts/appraisals/`).
   - **Finite `last_completed_step` Enum (Unambiguous Mid-Loop Resume):**
     ```text
     init
     planner_done                  # Planner wrote/revised plan; Appraiser has NOT run yet for this attempt
     appraiser_rejected            # Appraiser returned BLOCK_FIX_REQUIRED; next step is Planner Revision k+1
     plan_approved                 # Pre-build appraisal approved; next step is Executor (or done in plan_only)
     executor_done                 # Executor finished edits; next step is Fresh Verifier
     verifier_failed               # Verifier failed Tier A/B; next step is Executor fix (0 pro tokens)
     verifier_passed               # Verifier green; next step is Read-Only parallel() Dual Sign-Off
     dual_signoff_rejected         # Planner and/or Appraiser rejected; next step is Executor fix
     stage1_verified               # Dual Sign-Off approved on verified green diff (uncommitted)
     stage2_precommit_verified     # Stage 2 Verifier green; ready for GitHub Agent
     ci_failed                     # GitHub Actions failed on real error; next step is CI Fix Planner
     ci_fix_planner_done           # CI Fix Planner done; next step is CI Fix Appraiser
     ci_fix_appraiser_rejected     # CI Fix Appraiser rejected; next step is CI Fix Planner retry
     ci_fix_plan_approved          # CI Fix Plan approved; next step is CI Fix Executor
     ci_fix_executor_done          # CI Fix Executor done; next step is CI Fix Verifier
     ci_fix_verifier_failed        # CI Fix Verifier failed; next step is CI Fix Executor
     ci_fix_verifier_passed        # CI Fix Verifier green; next step is CI Fix Dual Sign-Off
     ci_fix_dual_signoff_rejected  # CI Fix Dual Sign-Off rejected; next step is CI Fix Executor
     ci_fix_ready_to_push          # CI Fix Dual Sign-Off approved; next step is GitHub Agent push & re-watch
     ready_for_review              # All workflows passed & PR promoted to Ready for Review (terminal)
     transient_infra_flake         # External infra flake (e.g. OCI OIDC); Draft PR preserved (terminal)
     no_checks_triggered           # No Actions registered; Draft PR preserved (terminal)
     aborted                       # Safety/branch/secret/auth abort (terminal)
     ```
   - Schema fields:
     - `schema_version` (`1`), `slug`, `task`, `task_hash`, `base_branch`, `branch_name`, `target_service`, `plan_path`, `pre_appraisal_path`, `post_appraisal_path`
     - `last_completed_step` (enum above), `plan_approved` (bool), `plan_attempt` (int), `review_attempt` (int), `stage1_verified` (bool), `ci_attempt` (int)
     - `last_plan_meta` (compact: `plan_path`, `title`, `blast_radius`, `files_to_modify`, `master_spec_updates`, `incident_log_entry` — no full markdown copy)
     - `last_plan_appraisal_meta` (compact: `approved`, `verdict`, `summary`, `scorecard`, `blocking_issues`, `findings` — no full `appraisal_markdown` copy)
     - `last_verification_meta` (compact: `passed`, `tier_reached`, `summary`, `failed_checks`, scrubbed `bounded_failure_summary` capped `<= 3000` chars)
     - `last_dual_review_meta` (compact planner + appraiser verdicts/findings/required_fixes — no full `appraisal_markdown` copy)
     - `pr_number`, `pr_url`, `head_sha`, `last_ci_meta` (compact `ci_status`, `failed_jobs`, `workflow_files_checked`, `root_cause`, scrubbed `failure_report_markdown` capped `<= 3000` chars)
     - `prior_runs_tokens` (`{input_tokens, output_tokens, cache_read_tokens, total_tokens}`) — updated atomically when a run finishes or catches `BudgetExceeded` so resumed runs accumulate accurately!
     - `history[]` — compact turn records (`timestamp`, `step`, `role`, `attempt`, `model`, `conversation_id`, `outcome`, `summary <= 300 chars`, `issues <= 500 chars`, `handoff <= 300 chars`).

### 1.2 True Agent-to-Agent Memory Passing, Bounded Digest & Explicit `skip_planning` Precedence
- **Bounded Handoff Digest (`recent_handoff_digest(max_entries=4, max_chars=4000, max_entry_chars=800)`):**
  - Every agent prompt receives the read-only path `artifacts/runs/<slug>-ledger.md` PLUS the scrubbed, hard-capped `<= 4,000`-char digest (`<= 800` chars/entry) of the last 4 turns and active open issues — protecting context windows while guaranteeing full memory continuity across fresh Verifiers and resumed runs.
- **Exact Mid-Loop Checkpoint Resume (`resume=true` default):**
  - `last_completed_step == "planner_done"` → resumes directly at **Appraiser** for `plan_attempt` (never redoing Planner Turn `k`!).
  - `last_completed_step == "appraiser_rejected"` → resumes directly at **Planner Revision `plan_attempt + 1`** with persisted `last_plan_appraisal_meta` findings!
  - `last_completed_step == "executor_done"` → resumes directly at **Fresh Verifier** for `review_attempt`!
  - `last_completed_step == "verifier_passed"` → resumes directly at **Read-Only `parallel()` Dual Sign-Off**!
  - `last_completed_step in {"verifier_failed", "dual_signoff_rejected"}` → resumes directly at **Executor Fix `review_attempt + 1`** with persisted failure/review feedback!
  - `last_completed_step == "stage1_verified"` → in `stage2`/`full`, proceeds straight to Stage 2 Pre-Commit Verifier → Draft PR → Multi-Workflow CI Watch.
  - `last_completed_step == "ci_failed"` (and `ci_fix_*` sub-steps) → resumes the exact CI fix sub-step on the existing `pr_number` / `branch_name`!
- **Explicit `skip_planning` Precedence:**
  - When `skip_planning=true` (and `plan_path` exists on disk), the pipeline **ALWAYS** honors the user's explicit override to skip Plan ↔ Appraise — even if `resume=true` loads an existing ledger whose `plan_approved` was `false` — while keeping ledger continuity (`history[]`, `prior_runs_tokens`, and open handoff notes remain intact!).
- Passing `resume=false` archives any prior `artifacts/runs/<slug>-ledger.md` and `<slug>-state.json` to `artifacts/runs/<slug>-<YYYYMMDDTHHMMSSZ>.bak.{md,json}` and starts fresh.

### 1.3 Autonomous End-to-End Iteration & Anti-Runaway Guardrails
- Once the user kicks off a pipeline run (`plan_only`, `stage1`, `stage2`, or `full`), the agents iterate **autonomously from agent to agent** until the mode's completion condition is reached (no human babysitting inside the loop).
- **Bounded Parent-Agent Auto-Resume & Iron Rule #4 Isolation (in `SKILL.md`):**
  1. **Max 2 Consecutive Auto-Resumes:** If a `run_workflow` call stops with `budget_exceeded` or a transient runtime interruption *after making forward progress* (`last_completed_step` advanced), the parent agent may automatically resume from checkpoint **at most 2 consecutive times** per user request without asking the user.
  2. **Zero-Progress Circuit Breaker:** If **two consecutive runs** stop at the **exact same `last_completed_step`** with no forward progress (or exhaust `max_plan_attempts` / `max_review_attempts` / `max_ci_attempts`), the parent agent MUST halt immediately and report the exact ledger path + blocker (preventing runaway `75M+` token loops).
  3. **Strict Iron Rule #4 Branch Isolation:** If a bug is discovered in the pipeline meta-code itself (`.agents/skills/pr-ci-loop/`) while running an active service feature branch (e.g., `feat/assessment-service-core`), the parent agent MUST **NEVER** silently mix pipeline script edits into the service feature branch — stop cleanly so pipeline fixes land in their own dedicated branch/PR!
  4. **Never Auto-Merge & Mode Boundary:** Pipeline NEVER calls `gh pr merge` (always stops at Ready for Review), and parent agent never switches from `plan_only`/`stage1` to `stage2`/`full` without explicit user commit/PR intent.

### 1.4 Pilot Step 1 Teething Fixes (Back-Propagated as `INC-015`)
1. **Lazy Stateful Agent Instantiation (`get_planner()`, `get_appraiser()`, `get_executor()`, `get_github_agent()`):**
   - Create each `agent(...)` handle ONLY on first call inside `run_discareer_pipeline()`. Eliminates `workflow execution failed: agent(...) was never awaited` on `plan_only`, `stage1`, `stage2`, or early budget exits!
2. **Calibrated `with_budget` Limits for `cache_read_tokens`:**
   - Default `max_tokens`: **`25_000_000`** (calibrated from observed `6.91M` total tokens per Planner+Appraiser turn where `cache_read_tokens` is ~92% of `total_tokens`).
   - Default `max_agents`: **`18`** (4 lazy stateful agents + up to 14 fresh Verifier passes; configurable `4..30`).
   - Default `max_seconds`: **`5400`** (90 minutes — accommodates full Plan → Build → Testcontainers → Dual Review → 20m CI Watch + CI fix cycle).
3. **Immediate Per-Turn Persistence:**
   - Persist `artifacts/appraisals/NNN-<slug>-appraisal.md` **inside** the Plan ↔ Appraise loop right after every Appraiser turn.
   - Persist `artifacts/runs/<slug>-ledger.md` and atomic `artifacts/runs/<slug>-state.json` after **every** turn of every agent AND inside `except BudgetExceeded:` (recording `prior_runs_tokens` delta cleanly).
4. **Preventing `gitleaks --no-git` Self-Poisoning on `artifacts/runs/`:**
   - Because `gitleaks 8.30.1 --no-git` treats the workspace as a plain directory and ignores `.gitignore`, any Verifier/CI excerpt quoting a dummy `Bearer` header or test key inside `artifacts/runs/*` would permanently deadlock Tier A #4 (`gitleaks --no-git`).
   - **Dual Defense:**
     1. `scrub_ledger_text()` redacts secret-like patterns in Python before writing anything into `artifacts/runs/*`.
     2. Add an explicit `[[allowlists]]` entry for `paths = ['''^artifacts/runs/''']` in `.gitleaks.toml` (safe because `artifacts/runs/` is doubly blocked from Git via `.gitignore` + `FORBIDDEN_STAGING_PATTERNS` in `discareer_pipeline.py`!).
5. **Incident Back-Propagation (`INC-015`):**
   - Document all Pilot Step 1 catches (eager unused agent crash, `cache_read_tokens` budget underestimation, post-loop-only persistence, and `gitleaks --no-git` ignoring `.gitignore` on local ledgers) in `artifacts/INCIDENT_LOG.md`.

---

## 2. Exact Updated Contracts

### 2.1 New / Updated `Args` in `discareer_pipeline.py`
*(All existing Mini-Plan 010 args remain backward-compatible.)*

| Arg | Type | Default | Change |
| :--- | :--- | :--- | :--- |
| `resume` | `bool` | `true` | **NEW** — Resumes cleanly from `artifacts/runs/<slug>-state.json` + `<slug>-ledger.md` when present (after verifying `branch_name` + `plan_path` + `task_hash`). Set `false` to archive old ledger and start fresh. |
| `run_slug` | `string` | `""` | **NEW optional override** — Explicit ledger slug under `artifacts/runs/`. Defaults to `<plan_stem>--<branch_leaf>` (or `branch_name` slug → `slugify(task)`; never bare `target_service`). |
| `max_tokens` | `int` | `25000000` | **UPDATED** from `4000000` based on real `cache_read_tokens` telemetry (`6.91M` per Plan+Appraise turn). |
| `max_seconds` | `int` | `5400` | **UPDATED** from `3600` to cover full autonomous end-to-end + multi-workflow CI watch cycles. |
| `max_agents` | `int` | `18` | **NEW optional override** (default `18`, validated `4 <= max_agents <= 30`) passed to `with_budget`. |

### 2.2 File Write Ownership (Preserving Zero Races)

| Path | Sole Owner | Notes |
| :--- | :--- | :--- |
| `artifacts/runs/<slug>-ledger.md` | **Python Orchestrator** | Gitignored, `.gitleaks.toml`-allowlisted, scrubbed, updated atomically after EVERY turn. Read-only for all agents & human. |
| `artifacts/runs/<slug>-state.json` | **Python Orchestrator** | Gitignored, compact metadata + `prior_runs_tokens`, atomic checkpoint (`tmp` + `os.replace`) after EVERY turn. |
| `artifacts/appraisals/NNN-<slug>-*.md` | **Python Orchestrator** | Persisted immediately after EVERY Appraiser turn (pre-build & post-build). |
| `artifacts/plans/NNN-<slug>.md` | **Planner Agent** | Sole writer during planning/re-planning; read-only during Dual Sign-Off. |
| Tracked repo files (`services/`, `packages/`, `platform/`, `.github/`, `Makefile`, `scripts/`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`) | **Executor Agent** | Sole writer; never runs `git commit`/`push`/`gh`. |
| Git / GitHub (`branch`, `add`, `commit`, `push`, `gh pr`) | **GitHub Agent** | Explicit path staging (`git status --porcelain -uall`); `artifacts/runs/` gitignored + hard-excluded from staging. |

---

## 3. File-by-File Implementation Plan

1. `/Users/baremetals/Desktop/learn/discareer-platform/.gitignore` *(EDIT)* — Add `artifacts/runs/` and remove the accidental duplicate block at L58–L97.
2. `/Users/baremetals/Desktop/learn/discareer-platform/.gitleaks.toml` *(EDIT)* — Add `[[allowlists]]` entry for `paths = ['''^artifacts/runs/''']` (with rationale comment noting `.gitignore` + `FORBIDDEN_STAGING_PATTERNS` double protection).
3. `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/scripts/discareer_pipeline.py` *(EDIT)* — Implement:
   - Collision-proof `derive_run_slug()` (`run_slug` → `<plan_stem>--<branch_leaf>` → `slugify(branch_name)` → `slugify(task)`, never bare `target_service`) + resume identity validation (`branch_name`, `plan_path`, `task_hash`).
   - `scrub_ledger_text()` secret redactor + `RunLedger` class with finite `last_completed_step` enum, compact `state.json` (no markdown body bloat), `prior_runs_tokens` cumulative tracking, atomic `tmp + os.replace` writes, archive on `resume=false`, and `recent_handoff_digest(max_entries=4, max_chars=4000, max_entry_chars=800)`.
   - Lazy agent factory getters (`get_planner`, `get_appraiser`, `get_executor`, `get_github_agent`) + `v = agent(...)` binding in `run_fresh_verifier()` to capture Verifier `conversation_id`.
   - Exact mid-loop checkpoint resume across all finite steps + explicit `skip_planning=true` precedence preserving ledger continuity.
   - Immediate per-turn appraisal + ledger + checkpoint persistence (including on `BudgetExceeded`).
   - Updated budget defaults (`max_tokens=25_000_000`, `max_seconds=5400`, `max_agents=18`).
   - `FORBIDDEN_STAGING_PATTERNS` blocking `artifacts/runs/` alongside secrets.
4. `/Users/baremetals/Desktop/learn/discareer-platform/.agents/skills/pr-ci-loop/SKILL.md` *(EDIT)* — Document Shared Memory / Run Ledger (`artifacts/runs/`), collision-proof run slugs, `resume=true`, `skip_planning` precedence, calibrated budgets, and bounded Autonomous Iteration & Anti-Runaway Guardrails (max 2 consecutive resumes, zero-progress circuit breaker, Iron Rule #4 branch isolation, never auto-merge).
5. `/Users/baremetals/Desktop/learn/discareer-platform/AGENTS.md` *(EDIT)* — Add 2 concise lines under **Automated Pilot Workflow** noting `artifacts/runs/<slug>-ledger.md`, autonomous checkpoint resume, and anti-runaway guardrails.
6. `/Users/baremetals/Desktop/learn/discareer-platform/artifacts/INCIDENT_LOG.md` *(EDIT)* — Append **`INC-015`** documenting all Pilot Step 1 catches and permanent guardrails.

---

## 4. Verification Plan (Before Committing `010B`)

- [ ] **Top-level `await` AST syntax & string interpolation check** on `discareer_pipeline.py`.
- [ ] **Deterministic Python Unit Suite (zero tokens spent):**
  - Verify `derive_run_slug()` produces distinct slugs for `011A` (`feat/assessment-service-core`) vs `011B` (`feat/assessment-ai-enrichment`) even with the same `plan_path` and `target_service`, and never falls back to bare `target_service`.
  - Verify resume identity mismatch (`branch_name`, `plan_path`, `task_hash`) raises `ValueError` fast.
  - Verify `RunLedger` atomic writes (`<slug>-ledger.md` + compact `<slug>-state.json`), `scrub_ledger_text()` redacting `Bearer ...`/`ghp_...`/`AIza...`/DSN passwords, `recent_handoff_digest()` strictly `<= 4000` chars (`<= 800` chars/entry), `prior_runs_tokens` accumulation across 2 simulated runs, path-traversal rejection, and `resume=false` archiving.
  - Verify finite `last_completed_step` transitions (`planner_done` → Appraiser, `appraiser_rejected` → Planner Revision `k+1`, `executor_done` → Verifier, `verifier_passed` → Dual Sign-Off, `skip_planning=true` precedence).
  - Verify lazy agent instantiation creates ZERO unused handles in `plan_only` / `stage1` / `stage2` paths and `run_fresh_verifier()` captures `v.conversation_id`.
  - Verify `artifacts/runs/...` is blocked from staging by `is_forbidden_secret_path()` / `FORBIDDEN_STAGING_PATTERNS`, ignored by `git status --porcelain -uall` via `.gitignore`, AND empirically passes `gitleaks detect --source . --redact --no-git` with a dummy test file inside `artifacts/runs/` (deleted after test)!
- [ ] **Repo Gate:** `./scripts/check-hexagonal.sh` + BOTH `gitleaks` scans (`git` + `--no-git`) → `0` leaks.
- [ ] **Live Autonomous Pilot Re-Run on `assessment-service` (After `010B` Appraisal + Approval + Commit):**
  - Run `discareer_pipeline.py` autonomously on `assessment-service` and verify `artifacts/runs/011-assessment-service--assessment-service-core-ledger.md` tracks every turn, zero `was never awaited` errors, zero premature `BudgetExceeded`, and immediate per-turn appraisal persistence.
