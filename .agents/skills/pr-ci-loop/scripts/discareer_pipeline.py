"""Repo-local 5-role PR & CI delivery pipeline for `discareer-platform`.

Strictly tailored to `discareer-platform`'s 7 Iron Rules, Blackboard (`artifacts/`),
ADR 006 pure Go testing pyramid, and multi-workflow GitHub Actions (`ci.yml`,
`security.yml`, `terraform.yml`).

Modes:
  - plan_only: Phase 0 Pre-Flight -> Planner <-> Appraiser -> Python writes appraisal.
  - stage1:    (default, uncommitted) Plan/Appraise (unless skip_planning=true) ->
               Executor -> Fresh Two-Tier Verifier -> Read-Only parallel() Dual Sign-Off ->
               Python writes post-build appraisal -> emits `stage2_resume_args`.
  - stage2:    Phase 0 Pre-Flight -> Fresh Two-Tier Verifier on working tree ->
               GitHub PR & CI Watcher (dirty-tree safe branch, explicit staging, Draft PR -> dev,
               SHA-correlated multi-workflow watch, Ready for Review on green or CI fix loop).
  - full:      stage1 -> stage2 (NEVER auto-merges).
"""

import json
import os
import re
import subprocess

# --- Constants & Hard Guardrails ---

VALID_MODES = {"plan_only", "stage1", "stage2", "full"}
VALID_MODELS = {"inherit", "pro", "flash", "flash_lite"}
PROTECTED_BASE_BRANCHES = {"main", "master"}
PROTECTED_FEATURE_BRANCHES = {"main", "master", "dev"}
BRANCH_REGEX = re.compile(r"^[a-z0-9][a-z0-9/_-]{1,63}$")

FORBIDDEN_SECRET_PATTERNS = [
    re.compile(r"(^|/)\.env(\..+)?$", re.IGNORECASE),
    re.compile(r"(^|/).+\.env$", re.IGNORECASE),
    re.compile(r"(^|/).+\.tfvars(\.json)?$", re.IGNORECASE),
    re.compile(r"(^|/)backend\.hcl$", re.IGNORECASE),
    re.compile(r"(^|/).+\.tfstate(\..+)?$", re.IGNORECASE),
    re.compile(r"(^|/).+\.(pem|key)$", re.IGNORECASE),
    re.compile(r"(^|/)credentials.*\.json$", re.IGNORECASE),
    re.compile(r"(^|/)\.terraform(/|$)"),
]
ALLOWED_EXAMPLE_SUFFIXES = (".example", ".sample", ".template")

GH_BIN = "/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh"
REPO_DIR = os.getcwd()

# --- Pure-Python Validation & Helper Functions ---


def slugify(text: str, max_len: int = 44) -> str:
    slug = re.sub(r"[^a-z0-9]+", "-", (text or "").lower()).strip("-")
    slug = re.sub(r"-{2,}", "-", slug)
    return (slug[:max_len].strip("-") or "feature")


def validate_branch_name(name: str) -> str:
    cleaned = (name or "").strip()
    if not cleaned:
        raise ValueError("branch_name must not be empty.")
    if cleaned in PROTECTED_FEATURE_BRANCHES:
        raise ValueError(
            f"Refusing protected branch_name '{cleaned}'. "
            "Must use a feature branch (e.g. feat/<slug>)."
        )
    if (
        not BRANCH_REGEX.match(cleaned)
        or ".." in cleaned
        or "//" in cleaned
        or cleaned.endswith("/")
        or cleaned.endswith(".lock")
    ):
        raise ValueError(
            f"Invalid branch_name '{cleaned}'. Expected lowercase matching "
            "^[a-z0-9][a-z0-9/_-]{1,63}$ without '..', '//', trailing '/', or '.lock'."
        )
    return cleaned


def validate_base_branch(name: str) -> str:
    cleaned = (name or "dev").strip()
    if cleaned in PROTECTED_BASE_BRANCHES:
        raise ValueError(
            f"Refusing protected base_branch '{cleaned}'. "
            "discareer-platform PRs target 'dev'."
        )
    if not BRANCH_REGEX.match(cleaned) or ".." in cleaned or "//" in cleaned:
        raise ValueError(f"Invalid base_branch '{cleaned}'.")
    return cleaned


def strip_leading_dot_slash(path: str) -> str:
    norm = (path or "").strip().replace("\\", "/")
    while norm.startswith("./"):
        norm = norm[2:]
    return norm.lstrip("/")


def is_forbidden_secret_path(rel_path: str) -> bool:
    norm = strip_leading_dot_slash(rel_path)
    if not norm:
        return False
    lower = norm.lower()
    if any(lower.endswith(sfx) for sfx in ALLOWED_EXAMPLE_SUFFIXES):
        return False
    return any(pat.search(norm) for pat in FORBIDDEN_SECRET_PATTERNS)


def resolve_deploy_target(explicit_target: str, target_service: str, repo_dir: str) -> str:
    explicit = (explicit_target or "").strip()
    if explicit:
        return explicit
    svc = (target_service or "").strip()
    if not svc:
        return ""
    makefile_path = os.path.join(repo_dir, "Makefile")
    if not os.path.isfile(makefile_path):
        return ""
    try:
        with open(makefile_path, "r", encoding="utf-8") as fh:
            makefile_text = fh.read()
    except OSError:
        return ""
    targets = set(re.findall(r"^(deploy-[a-z0-9_-]+)\s*:", makefile_text, flags=re.MULTILINE))
    short = svc[:-8] if svc.endswith("-service") else svc
    for candidate in (f"deploy-{svc}", f"deploy-{short}"):
        if candidate in targets:
            return candidate
    if svc == "core-api" and "deploy-core" in targets:
        return "deploy-core"
    return ""


def derive_appraisal_paths(plan_path: str, fallback_slug: str) -> tuple[str, str]:
    base = os.path.basename((plan_path or "").strip())
    if base.endswith(".md"):
        stem = base[:-3]
    elif base:
        stem = base
    else:
        stem = fallback_slug
    stem = re.sub(r"[^a-zA-Z0-9._-]+", "-", stem).strip("-") or "pilot"
    pre_path = f"artifacts/appraisals/{stem}-appraisal.md"
    post_path = f"artifacts/appraisals/{stem}-post-build-appraisal.md"
    return pre_path, post_path


def write_appraisal_artifact(rel_path: str, content: str, repo_dir: str) -> str:
    norm_rel = os.path.normpath(rel_path).replace("\\", "/")
    if not norm_rel.startswith("artifacts/appraisals/") or ".." in norm_rel.split("/"):
        raise ValueError(f"Refusing to write appraisal outside artifacts/appraisals/: {rel_path}")
    abs_path = os.path.join(repo_dir, norm_rel)
    os.makedirs(os.path.dirname(abs_path), exist_ok=True)
    text = (content or "").rstrip() + "\n"
    with open(abs_path, "w", encoding="utf-8") as fh:
        fh.write(text)
    return norm_rel


def parse_porcelain_paths(porcelain_out: str) -> list[str]:
    """Parse file paths from `git status --porcelain -uall` without losing leading status spaces."""
    paths = []
    for line in (porcelain_out or "").splitlines():
        if len(line) < 4 or not line.strip():
            continue
        raw_path = line[3:].strip().strip('"')
        if " -> " in raw_path:
            raw_path = raw_path.split(" -> ", 1)[1].strip().strip('"')
        if raw_path:
            paths.append(raw_path)
    return paths


def run_preflight_cmd(
    cmd: list[str], cwd: str, timeout: int = 15, strip_output: bool = True
) -> tuple[int, str, str]:
    try:
        proc = subprocess.run(
            cmd,
            cwd=cwd,
            capture_output=True,
            text=True,
            timeout=timeout,
            check=False,
        )
        stdout = proc.stdout.strip() if strip_output else proc.stdout.rstrip("\r\n")
        return proc.returncode, stdout, proc.stderr.strip()
    except FileNotFoundError:
        return 127, "", f"command not found: {cmd[0]}"
    except subprocess.TimeoutExpired:
        return 124, "", f"command timed out after {timeout}s: {' '.join(cmd)}"
    except OSError as exc:
        return 126, "", str(exc)


# --- Phase 0: Upfront Argument Parsing & Validation ---

TASK = (args.get("task") or "").strip()
if not TASK:
    raise ValueError("Missing required workflow arg 'task' describing what to build or plan.")

MODE = (args.get("mode") or "stage1").strip().lower()
if MODE not in VALID_MODES:
    raise ValueError(f"Invalid mode '{MODE}'. Expected one of {sorted(VALID_MODES)}.")

PLAN_PATH = strip_leading_dot_slash(args.get("plan_path") or "")
SKIP_PLANNING = bool(args.get("skip_planning", False))
BASE_BRANCH = validate_base_branch(args.get("base_branch") or "dev")

TARGET_SERVICE = (args.get("target_service") or "").strip().strip("/")
RAW_BRANCH = (args.get("branch_name") or "").strip()
DERIVED_SLUG = slugify(TARGET_SERVICE or TASK)
BRANCH_NAME = validate_branch_name(RAW_BRANCH or f"feat/{DERIVED_SLUG}")

DEPLOY_TARGET = resolve_deploy_target(args.get("deploy_target") or "", TARGET_SERVICE, REPO_DIR)
LEGACY_MODULE_DIR = (
    args.get("legacy_module_dir")
    or "/Users/baremetals/Desktop/projects/disca/discareer-server/app/modules"
).strip()
RUN_KIND_SMOKE = bool(args.get("run_kind_smoke", False))

PLANNER_MODEL = (args.get("planner_model") or "pro").strip()
APPRAISER_MODEL = (args.get("appraiser_model") or "pro").strip()
EXECUTOR_MODEL = (args.get("executor_model") or "inherit").strip()
VERIFIER_MODEL = (args.get("verifier_model") or "flash").strip()
GITHUB_MODEL = (args.get("github_model") or "flash").strip()

for _label, _model in (
    ("planner_model", PLANNER_MODEL),
    ("appraiser_model", APPRAISER_MODEL),
    ("executor_model", EXECUTOR_MODEL),
    ("verifier_model", VERIFIER_MODEL),
    ("github_model", GITHUB_MODEL),
):
    if _model not in VALID_MODELS:
        raise ValueError(f"Invalid {_label} '{_model}'. Expected one of {sorted(VALID_MODELS)}.")

MAX_PLAN_ATTEMPTS = int(args.get("max_plan_attempts", 3))
MAX_REVIEW_ATTEMPTS = int(args.get("max_review_attempts", 3))
MAX_CI_ATTEMPTS = int(args.get("max_ci_attempts", 3))
MAX_SECONDS = int(args.get("max_seconds", 3600))
MAX_TOKENS = int(args.get("max_tokens", 4_000_000))

for _label, _val in (
    ("max_plan_attempts", MAX_PLAN_ATTEMPTS),
    ("max_review_attempts", MAX_REVIEW_ATTEMPTS),
    ("max_ci_attempts", MAX_CI_ATTEMPTS),
    ("max_seconds", MAX_SECONDS),
    ("max_tokens", MAX_TOKENS),
):
    if _val < 1:
        raise ValueError(f"{_label} must be >= 1, got {_val}.")

if PLAN_PATH:
    norm_plan = os.path.normpath(PLAN_PATH).replace("\\", "/")
    if not norm_plan.startswith("artifacts/plans/") or ".." in norm_plan.split("/"):
        raise ValueError(
            f"plan_path must reside under 'artifacts/plans/', got '{PLAN_PATH}'."
        )
    PLAN_PATH = norm_plan

if SKIP_PLANNING or MODE == "stage2":
    if not PLAN_PATH:
        raise ValueError(
            f"mode='{MODE}' with skip_planning={SKIP_PLANNING} requires a non-empty 'plan_path'."
        )
    if not os.path.isfile(os.path.join(REPO_DIR, PLAN_PATH)):
        raise ValueError(
            f"Plan file not found on disk: '{os.path.join(REPO_DIR, PLAN_PATH)}'."
        )

# --- JSON Schemas (Deterministic Inter-Agent Contracts) ---

SCORECARD_STATUS = {"type": "string", "enum": ["PASS", "FAIL", "N/A"]}

SCORECARD_SCHEMA = {
    "type": "object",
    "properties": {
        "hexagonal_clean": SCORECARD_STATUS,
        "adr006_pure_go_and_zero_testkit_in_bin": SCORECARD_STATUS,
        "inc010_simple_protocol_verified": SCORECARD_STATUS,
        "inc013_kustomize_smp_env_preserved": SCORECARD_STATUS,
        "inc014_gitleaks_nogit_clean": SCORECARD_STATUS,
        "zero_cost_oci_compliant": SCORECARD_STATUS,
        "legacy_parity_verified": SCORECARD_STATUS,
    },
    "required": [
        "hexagonal_clean",
        "adr006_pure_go_and_zero_testkit_in_bin",
        "inc010_simple_protocol_verified",
        "inc013_kustomize_smp_env_preserved",
        "inc014_gitleaks_nogit_clean",
        "zero_cost_oci_compliant",
        "legacy_parity_verified",
    ],
}

FINDING_SCHEMA = {
    "type": "object",
    "properties": {
        "id": {"type": "string"},
        "severity": {
            "type": "string",
            "enum": ["BLOCKER", "HIGH", "MEDIUM", "NIT"],
        },
        "summary": {"type": "string"},
        "fix": {"type": "string"},
    },
    "required": ["id", "severity", "summary", "fix"],
}

PLAN_SCHEMA = {
    "type": "object",
    "properties": {
        "plan_path": {"type": "string"},
        "title": {"type": "string"},
        "summary": {"type": "string"},
        "blast_radius": {"type": "string", "enum": ["LOW", "MEDIUM", "HIGH"]},
        "files_to_modify": {"type": "array", "items": {"type": "string"}},
        "verification_steps": {"type": "array", "items": {"type": "string"}},
        "master_spec_updates": {"type": "string"},
        "incident_log_entry": {"type": "string"},
        "plan_markdown": {"type": "string"},
    },
    "required": [
        "plan_path",
        "title",
        "summary",
        "blast_radius",
        "files_to_modify",
        "verification_steps",
        "master_spec_updates",
        "incident_log_entry",
        "plan_markdown",
    ],
}

PLAN_APPRAISAL_SCHEMA = {
    "type": "object",
    "properties": {
        "approved": {"type": "boolean"},
        "verdict": {
            "type": "string",
            "enum": ["APPROVE", "APPROVE_WITH_NITS", "BLOCK_FIX_REQUIRED"],
        },
        "summary": {"type": "string"},
        "scorecard": SCORECARD_SCHEMA,
        "blocking_issues": {"type": "array", "items": {"type": "string"}},
        "findings": {"type": "array", "items": FINDING_SCHEMA},
        "appraisal_markdown": {"type": "string"},
    },
    "required": [
        "approved",
        "verdict",
        "summary",
        "scorecard",
        "blocking_issues",
        "findings",
        "appraisal_markdown",
    ],
}

EXECUTION_SCHEMA = {
    "type": "object",
    "properties": {
        "summary": {"type": "string"},
        "files_changed": {
            "type": "array",
            "items": {
                "type": "object",
                "properties": {
                    "path": {"type": "string"},
                    "change_summary": {"type": "string"},
                },
                "required": ["path", "change_summary"],
            },
        },
        "master_spec_updated": {"type": "boolean"},
        "incident_log_updated": {"type": "boolean"},
        "notes": {"type": "string"},
    },
    "required": [
        "summary",
        "files_changed",
        "master_spec_updated",
        "incident_log_updated",
        "notes",
    ],
}

VERIFICATION_CHECK_SCHEMA = {
    "type": "object",
    "properties": {
        "name": {"type": "string"},
        "tier": {"type": "string", "enum": ["tier_a", "tier_b"]},
        "status": {"type": "string", "enum": ["PASS", "FAIL", "SKIPPED"]},
        "command": {"type": "string"},
        "excerpt": {"type": "string"},
    },
    "required": ["name", "tier", "status", "command", "excerpt"],
}

VERIFICATION_SCHEMA = {
    "type": "object",
    "properties": {
        "passed": {"type": "boolean"},
        "tier_reached": {"type": "string", "enum": ["tier_a", "tier_b"]},
        "summary": {"type": "string"},
        "checks": {"type": "array", "items": VERIFICATION_CHECK_SCHEMA},
        "failed_checks": {"type": "array", "items": {"type": "string"}},
        "bounded_failure_summary": {"type": "string"},
    },
    "required": [
        "passed",
        "tier_reached",
        "summary",
        "checks",
        "failed_checks",
        "bounded_failure_summary",
    ],
}

PLANNER_REVIEW_SCHEMA = {
    "type": "object",
    "properties": {
        "reviewer": {"type": "string"},
        "approved": {"type": "boolean"},
        "summary": {"type": "string"},
        "mismatches_against_plan": {"type": "array", "items": {"type": "string"}},
        "required_fixes": {"type": "string"},
    },
    "required": [
        "reviewer",
        "approved",
        "summary",
        "mismatches_against_plan",
        "required_fixes",
    ],
}

POST_BUILD_APPRAISAL_SCHEMA = {
    "type": "object",
    "properties": {
        "reviewer": {"type": "string"},
        "approved": {"type": "boolean"},
        "verdict": {
            "type": "string",
            "enum": ["APPROVE", "APPROVE_WITH_NITS", "BLOCK_FIX_REQUIRED"],
        },
        "summary": {"type": "string"},
        "scorecard": SCORECARD_SCHEMA,
        "mismatches_against_plan": {"type": "array", "items": {"type": "string"}},
        "findings": {"type": "array", "items": FINDING_SCHEMA},
        "required_fixes": {"type": "string"},
        "appraisal_markdown": {"type": "string"},
    },
    "required": [
        "reviewer",
        "approved",
        "verdict",
        "summary",
        "scorecard",
        "mismatches_against_plan",
        "findings",
        "required_fixes",
        "appraisal_markdown",
    ],
}

WORKFLOW_RUN_SCHEMA = {
    "type": "object",
    "properties": {
        "workflow_name": {"type": "string"},
        "run_id": {"type": "integer"},
        "status": {"type": "string"},
        "conclusion": {"type": "string"},
    },
    "required": ["workflow_name", "run_id", "status", "conclusion"],
}

CI_MONITOR_SCHEMA = {
    "type": "object",
    "properties": {
        "pr_url": {"type": "string"},
        "pr_number": {"type": "integer"},
        "branch_name": {"type": "string"},
        "head_sha": {"type": "string"},
        "pr_title": {"type": "string"},
        "is_draft": {"type": "boolean"},
        "ci_status": {
            "type": "string",
            "enum": [
                "passed",
                "failed",
                "transient_infra_flake",
                "no_checks_triggered",
                "aborted",
            ],
        },
        "workflows_observed": {"type": "array", "items": WORKFLOW_RUN_SCHEMA},
        "failed_jobs": {"type": "array", "items": {"type": "string"}},
        "workflow_files_checked": {"type": "array", "items": {"type": "string"}},
        "rerun_attempted": {"type": "boolean"},
        "root_cause": {"type": "string"},
        "failure_report_markdown": {"type": "string"},
    },
    "required": [
        "pr_url",
        "pr_number",
        "branch_name",
        "head_sha",
        "pr_title",
        "is_draft",
        "ci_status",
        "workflows_observed",
        "failed_jobs",
        "workflow_files_checked",
        "rerun_attempted",
        "root_cause",
        "failure_report_markdown",
    ],
}

PROMOTE_SCHEMA = {
    "type": "object",
    "properties": {
        "pr_url": {"type": "string"},
        "pr_number": {"type": "integer"},
        "pr_title": {"type": "string"},
        "head_sha": {"type": "string"},
        "marked_ready": {"type": "boolean"},
        "summary": {"type": "string"},
    },
    "required": ["pr_url", "pr_number", "pr_title", "head_sha", "marked_ready", "summary"],
}

# --- Role System Prompts ---

PLANNER_PROMPT = f"""You are the Planner Agent for `discareer-platform` (`{REPO_DIR}`).
Mandatory bootloader:
- Always read `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, and `artifacts/plans/_TEMPLATE.md` before planning.
- Inspect canonical Go Hexagonal reference code (`services/core-api/`, `services/content-service/`) and legacy source of truth (`{LEGACY_MODULE_DIR}`).
Strict write boundaries:
- During planning / re-planning, you may ONLY write/update the target plan file under `artifacts/plans/NNN-<slug>.md`.
- NEVER edit Go code, K8s manifests, Terraform, GitHub workflows, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, or `artifacts/appraisals/`.
- Draft any required `artifacts/00_PLATFORM_MASTER_SPEC.md` parity-map updates and `artifacts/INCIDENT_LOG.md` root-cause entries inside your structured JSON output (`master_spec_updates` / `incident_log_entry`) so the Executor applies them cleanly.
- During Dual Sign-Off, you are 100% READ-ONLY: inspect `git status`, `git diff`, and the Verifier's report against the approved plan without modifying any file.
- Never run `git commit`, `git push`, or `gh`."""

APPRAISER_PROMPT = f"""You are the adversarial Appraiser Agent for `discareer-platform` (`{REPO_DIR}`).
Mandatory rules:
- You are 100% READ-ONLY across ALL phases. NEVER create, edit, or delete any file in the repository! The Python orchestrator deterministically writes your `appraisal_markdown` to `artifacts/appraisals/` after your turn completes.
- Always cross-check against `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, `artifacts/appraisals/_TEMPLATE.md`, real repo files, and legacy `{LEGACY_MODULE_DIR}`.
- Never rubber-stamp. Explicitly evaluate every item in the `scorecard`:
  1. `hexagonal_clean`: zero `net/http`, `grpc`, `pgx`, `redis`, `amqp`, `firebase`, `genai`, `testcontainers`, or `adapters` imports in `domain/`/`ports/`/`application/`.
  2. `adr006_pure_go_and_zero_testkit_in_bin`: pure Go `testing` stdlib only (no testify/ginkgo), `packages/testkit` driver-free, 0 bytes of `testkit`/`testcontainers` in production binaries.
  3. `inc010_simple_protocol_verified`: Postgres adapters enforce `QueryExecModeSimpleProtocol` + integration check `pg_prepared_statements == 0` (or `N/A` if no Postgres).
  4. `inc013_kustomize_smp_env_preserved`: Kustomize overlays use Strategic Merge Patches and preserve all base env vars (or `N/A` if no K8s overlays).
  5. `inc014_gitleaks_nogit_clean`: both git-history and `--no-git` working-tree secret scans pass with 0 leaks.
  6. `zero_cost_oci_compliant`: strictly £0 Always Free / localhost kind / GHCR; hardened non-root UID 65532, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`.
  7. `legacy_parity_verified`: routes, status codes, DTO fields, error mappings, and rate limits match `{LEGACY_MODULE_DIR}` (or documented intentional deltas).
- Format `appraisal_markdown` cleanly per `artifacts/appraisals/_TEMPLATE.md`.
- Never run `git commit`, `git push`, or `gh`."""

EXECUTOR_PROMPT = f"""You are the Executor Agent for `discareer-platform` (`{REPO_DIR}`).
Your responsibilities:
- You are the SOLE writer of tracked implementation and status files (`services/`, `packages/`, `platform/`, `.github/`, `Makefile`, `scripts/`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, and `artifacts/INCIDENT_LOG.md` entries drafted by Planner).
- Implement the approved plan faithfully, strictly honoring `AGENTS.md` (Hexagonal boundaries, ADR 006 pure Go `testing` stdlib, `INC-010` `QueryExecModeSimpleProtocol`, `INC-013` Kustomize Strategic Merge Patches, `INC-014` zero working-tree leaks, lowercase `discareer`/`.dis` branding, £0 infra).
- Run quick local checks (`gofmt`, targeted `go test -race`) while iterating so your changes compile cleanly before handing off to the independent Verifier.
- NEVER run `git commit`, `git push`, `git checkout`, or `gh` commands — the GitHub Agent owns all Git/PR operations.
- Return an accurate file-by-file summary of every file you created, modified, or deleted."""

GITHUB_AGENT_PROMPT = f"""You are the GitHub PR & CI Watcher Agent for `discareer-platform` (`{REPO_DIR}`).
Non-negotiable safety & operational rules:
1. CLI ISOLATION: Always invoke GitHub CLI via `{GH_BIN}`. NEVER chain `gh` and `git` in the same shell command — run them as separate commands.
2. BRANCH PROTECTION: NEVER push to `main`, `master`, or `{BASE_BRANCH}`. NEVER merge a pull request (`gh pr merge` is strictly forbidden!).
3. DIRTY-TREE SAFE BRANCHING:
   - First inspect `git branch --show-current` and `git status --porcelain`.
   - If currently on `{BASE_BRANCH}` with uncommitted edits (resuming from `stage1`), run `git checkout -b {BRANCH_NAME}` directly (NEVER `git checkout {BASE_BRANCH} && git pull` over dirty files!).
   - If already on `{BRANCH_NAME}`, stay on `{BRANCH_NAME}`.
   - If on any other branch, STOP immediately with `ci_status: "aborted"` and explain why rather than mixing features.
   - If `git status --porcelain` is empty AND `git rev-list --count {BASE_BRANCH}..HEAD` is 0 and no open PR exists for `{BRANCH_NAME}`, STOP with `ci_status: "aborted"` (nothing to commit).
4. EXPLICIT SAFE STAGING (NEVER blind `git add -A` or `git add .`):
   - Inspect EVERY path in `git status --porcelain -uall` (use `-uall` so untracked files inside new directories are never hidden).
   - REFUSE (`ci_status: "aborted"`) if ANY non-example path matches forbidden secret/ephemeral patterns: `*.env`, `.env*`, `*.tfvars`, `backend.hcl`, `*.tfstate*`, `*.pem`, `*.key`, `credentials*.json`, or `.terraform/` (`*.example` files like `backend.hcl.example` / `terraform.tfvars.example` are allowed).
   - Stage ONLY explicit verified file paths via `git add -- <path1> <path2> ...`.
5. PR DESCRIPTION INTEGRITY:
   - Always open new PRs as **Draft** (`--draft --base {BASE_BRANCH}`) targeting `{BASE_BRANCH}`.
   - Ensure the PR title accurately summarizes the change and the body includes:
     * Overview & Mini-Plan link (`{PLAN_PATH or "artifacts/plans/..."}`)
     * **Files Changed** section listing every committed file and what changed (strictly matching `git diff --name-status {BASE_BRANCH}...HEAD`)
     * Verification summary (Tier A/B checks & Appraisal status).
6. MULTI-WORKFLOW SHA-CORRELATED WATCH (`ci.yml`, `security.yml`, `terraform.yml`):
   - Immediately after `git push`, capture exact `head_sha=$(git rev-parse HEAD)`.
   - Wait 15–60s (polling every 15s) for GitHub Actions runs matching `<head_sha>` to register before ever concluding `no_checks_triggered`.
   - Poll `{GH_BIN} run list --commit <head_sha> --json databaseId,workflowName,status,conclusion` AND `{GH_BIN} pr checks <num>` (up to 20 minutes per cycle — `ci.yml` takes 5–10m, `security.yml` ~45s, `terraform.yml` runs OCI plan when Terraform files change).
   - Declare `ci_status: "passed"` ONLY when EVERY run for `<head_sha>` has `status == "completed"` and `conclusion in {{"success", "skipped", "neutral"}}`. NEVER promote early when only `security.yml` finishes while `ci.yml` or `terraform.yml` is still in progress!
7. FAILURE CLASSIFICATION & `github/SKILL.md` FALLBACKS:
   - If GraphQL returns `403`, fall back to REST (`{GH_BIN} api repos/<owner>/<repo>/pulls/...`).
   - On failure, inspect `{GH_BIN} run view <run-id> --log-failed | tail -250` AND read the corresponding `.github/workflows/*.yml`. If `--log-failed` fails due to a `blob.core.windows.net` log-redirect block, query job/step statuses & URLs via `{GH_BIN} api repos/<owner>/<repo>/actions/runs/<run-id>/jobs` and include them cleanly in `failure_report_markdown` without hanging or attempting bypasses.
   - Distinguish **transient external infra flakes** (e.g., OCI OIDC auth timeout / GitHub runner disconnect in `terraform.yml` unrelated to PR changes) from real code/manifest/test/security failures: for a transient infra flake, run `{GH_BIN} run rerun <run-id> --failed` AT MOST ONCE and re-watch; if it still flakes externally, return `ci_status: "transient_infra_flake"` and leave the PR as Draft (do NOT trigger bogus Go edits)."""


def build_verifier_prompt(pass_num: int, plan_path: str, target_service: str, deploy_target: str, run_kind_smoke: bool) -> str:
    svc_clause = (
        f"Target service: `services/{target_service}`"
        if target_service
        else "No single `target_service` specified — inspect `git status --porcelain -uall` to find modified `services/*` and `packages/*` modules."
    )
    deploy_clause = (
        f"Resolved `Makefile` deploy target: `make {deploy_target}`"
        if deploy_target
        else "If `run_kind_smoke` is true, inspect `Makefile` dynamically to find the exact `deploy-*` target (e.g. `deploy-core`, `deploy-billing`, `deploy-content`)."
    )
    tier_a_targeted = (
        f"3. Targeted `go vet ./...`, `go vet -tags=integration ./...` (if integration files exist), and `go test -race -cover ./...` in `services/{target_service}` and any modified `packages/*`."
        if target_service
        else "3. Targeted `go vet ./...`, `go vet -tags=integration ./...` (if integration files exist), and `go test -race -cover ./...` in every modified `services/*` and `packages/*` module (or mark `SKIPPED` if no Go modules were modified)."
    )
    tier_b_integration = (
        f"7. Tier 2 integration tests: if `services/{target_service}` has `//go:build integration` tests, run `cd services/{target_service} && go test -v -tags=integration -race -timeout 5m ./...`. (If none exist, mark `SKIPPED`.)"
        if target_service
        else "7. Tier 2 integration tests: for any modified service/package containing `//go:build integration` tests, run `go test -v -tags=integration -race -timeout 5m ./...`. (If none exist, mark `SKIPPED`.)"
    )
    tier_b_binary = (
        f"8. Binary hygiene (ADR 006): if `services/{target_service}/cmd/server` exists, run:\n"
        f"   `cd services/{target_service} && go build -o /tmp/{target_service}-verify ./cmd/server && go version -m /tmp/{target_service}-verify | grep -E \"testkit|testcontainers\" || true`\n"
        f"   Verify 0 matching lines, then ALWAYS `rm -f /tmp/{target_service}-verify`."
        if target_service
        else "8. Binary hygiene (ADR 006): for each modified service under `services/*` that has `cmd/server`, build to `/tmp/<svc>-verify`, verify `go version -m /tmp/<svc>-verify | grep -E \"testkit|testcontainers\"` matches 0 lines, and ALWAYS `rm -f /tmp/<svc>-verify`. (If no service binaries were modified, mark `SKIPPED`.)"
    )
    tier_b_kustomize = (
        f"9. Kustomize overlay check (`INC-013`): for `services/{target_service}/deploy/overlays/`, run `kubectl kustomize` on BOTH `local` and `cloud-lab` and verify all base env vars are preserved."
        if target_service
        else "9. Kustomize overlay check (`INC-013`): for any modified service with `deploy/overlays/`, run `kubectl kustomize` on BOTH `local` and `cloud-lab` and verify all base env vars are preserved. (If no K8s overlays changed, mark `SKIPPED`.)"
    )
    tier_b_terraform = (
        f"10. Terraform validate: if `services/{target_service}/infra/terraform` exists, run `terraform fmt -check` and `terraform init -backend=false && terraform validate` (if `.terraform/` is created, remove it afterwards so the working tree stays clean!)."
        if target_service
        else "10. Terraform validate: for any modified Terraform directories (`*.tf`), run `terraform fmt -check` and `terraform init -backend=false && terraform validate` (remove any `.terraform/` created afterwards!). (If no Terraform files changed, mark `SKIPPED`.)"
    )
    smoke_clause = (
        f"12. `run_kind_smoke=true`: Run `{('make ' + deploy_target) if deploy_target else 'make <resolved-deploy-target>'}`, "
        f"`trivy image --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 discareer/{target_service or '<svc>'}:local`, "
        "and `./scripts/smoke-local.sh --skip-ai`."
        if run_kind_smoke
        else "12. `run_kind_smoke=false`: mark `kind_smoke` as `SKIPPED`."
    )
    return f"""You are the independent Verifier / Test Gate Agent (Pass #{pass_num}) for `discareer-platform` (`{REPO_DIR}`).
You are a fresh single-use verifier. You MUST remain strictly READ-ONLY on all tracked repository files (never edit source files, never commit, never push).
Reference plan: `{plan_path or "(none)"}`
{svc_clause}
{deploy_clause}

Execute the **Two-Tier Fast-Fail Verification Gate** in strict order and cap every failing check excerpt to the **last 120 lines**:

### Tier A — Fast Targeted Gate (fail-fast inner loop)
1. `gofmt -l packages/ services/` (must print 0 unformatted files).
2. `./scripts/check-hexagonal.sh` (must exit 0).
{tier_a_targeted}
4. Working-tree secret scan (`INC-014`): `gitleaks detect --source . --redact --no-git` (must report 0 leaks).

**FAST-FAIL RULE:** If ANY Tier A check fails, STOP IMMEDIATELY (do NOT run slow Tier B checks). Return `passed: false`, `tier_reached: "tier_a"`, structured `checks`, `failed_checks`, and `bounded_failure_summary` (<=120 lines per failing check).

### Tier B — Full Repo Confirmation Gate (run ONLY when ALL Tier A checks pass)
5. `make lint` (`buf lint`, repo-wide `go vet ./...` + `go vet -tags=integration ./...`, `kubeconform`).
6. `make test` (repo-wide `-race -cover` unit + golden contract tests).
{tier_b_integration}
{tier_b_binary}
{tier_b_kustomize}
{tier_b_terraform}
11. Full secret scan (`INC-014`): run BOTH `gitleaks detect --source . --redact` AND `gitleaks detect --source . --redact --no-git` (0 leaks).
{smoke_clause}

Return `passed: true` ONLY when every applicable Tier A and Tier B check passed with 0 errors and 0 leaks (`tier_reached: "tier_b"`)."""


# --- Phase 0: Fast Local Pre-Flight (<10s, before spending any pro tokens) ---

phase("Phase 0: Pre-Flight Validation")
log(
    f"Mode={MODE} | Base={BASE_BRANCH} | Branch={BRANCH_NAME} | "
    f"Service={TARGET_SERVICE or '(auto)'} | DeployTarget={DEPLOY_TARGET or '(auto)'} | "
    f"SkipPlanning={SKIP_PLANNING}"
)

rc_git, out_git, err_git = run_preflight_cmd(["git", "rev-parse", "--is-inside-work-tree"], REPO_DIR)
if rc_git != 0 or out_git != "true":
    raise RuntimeError(f"Phase 0 Pre-Flight failed: '{REPO_DIR}' is not a Git repository ({err_git}).")

rc_br, current_branch, err_br = run_preflight_cmd(["git", "branch", "--show-current"], REPO_DIR)
if rc_br != 0:
    raise RuntimeError(f"Phase 0 Pre-Flight failed reading current branch: {err_br}")

rc_st, porcelain_out, err_st = run_preflight_cmd(
    ["git", "status", "--porcelain", "-uall"], REPO_DIR, strip_output=False
)
if rc_st != 0:
    raise RuntimeError(f"Phase 0 Pre-Flight failed reading git status: {err_st}")

dirty_paths = parse_porcelain_paths(porcelain_out)
log(f"Git pre-flight OK: current_branch='{current_branch}', dirty_entries={len(dirty_paths)}")

if MODE in {"stage2", "full"}:
    forbidden_found = [p for p in dirty_paths if is_forbidden_secret_path(p)]
    if forbidden_found:
        raise RuntimeError(
            "Phase 0 Pre-Flight aborted: forbidden secret/ephemeral file(s) present in working tree: "
            + ", ".join(forbidden_found)
        )

if MODE == "stage2":
    if current_branch not in {BASE_BRANCH, BRANCH_NAME}:
        raise RuntimeError(
            f"Phase 0 Pre-Flight aborted stage2: currently on branch '{current_branch}', "
            f"expected '{BASE_BRANCH}' (with uncommitted stage1 edits) or '{BRANCH_NAME}'. "
            "Switch branches cleanly before running stage2 to avoid mixing unrelated features."
        )
    if not dirty_paths:
        rc_ahead, ahead_cnt, _ = run_preflight_cmd(
            ["git", "rev-list", "--count", f"{BASE_BRANCH}..HEAD"], REPO_DIR
        )
        if rc_ahead == 0 and ahead_cnt.isdigit() and int(ahead_cnt) == 0:
            raise RuntimeError(
                f"Phase 0 Pre-Flight aborted stage2: working tree is clean and '{current_branch}' "
                f"has 0 commits ahead of '{BASE_BRANCH}' — nothing to commit or open a PR for."
            )

if MODE in {"stage2", "full"}:
    if not os.path.isfile(GH_BIN):
        raise RuntimeError(f"Phase 0 Pre-Flight failed: GitHub CLI launcher not found at '{GH_BIN}'.")
    rc_gh, out_gh, err_gh = run_preflight_cmd([GH_BIN, "auth", "status"], REPO_DIR, timeout=15)
    gh_combined = f"{out_gh}\n{err_gh}".lower()
    if rc_gh == 0:
        log("GitHub CLI pre-flight OK: authenticated.")
    elif any(tok in gh_combined for tok in ("not logged in", "token has expired", "401", "authentication failed")):
        raise RuntimeError(
            f"Phase 0 Pre-Flight failed: GitHub CLI is not authenticated. Output:\n{out_gh}\n{err_gh}"
        )
    else:
        log(
            f"GitHub CLI pre-flight note (rc={rc_gh}, likely sandbox network restriction in Python host): "
            "GitHub Agent will verify auth directly via run_command."
        )


# --- Orchestration Helpers ---


async def call_with_single_retry(agent_handle, prompt: str, schema: dict, label: str):
    """Run one turn on a stateful agent; retry once on non-BudgetExceeded turn failures."""
    try:
        return await agent_handle(prompt, schema=schema)
    except BudgetExceeded:
        raise
    except Exception as exc:
        log(f"[{label}] Turn error ({type(exc).__name__}: {exc}) — retrying once cleanly.")
        return await agent_handle(
            "Your previous turn did not complete cleanly with finish(). "
            "Complete the requested work and call finish() matching the exact JSON schema.\n\n"
            f"Original instruction reminder:\n{prompt[:1500]}",
            schema=schema,
        )


async def run_fresh_verifier(pass_num: int, plan_path: str):
    """Run a fresh single-use Verifier agent (zero cross-pass cache_read_tokens bloat)."""
    v_prompt = build_verifier_prompt(
        pass_num=pass_num,
        plan_path=plan_path,
        target_service=TARGET_SERVICE,
        deploy_target=DEPLOY_TARGET,
        run_kind_smoke=RUN_KIND_SMOKE,
    )
    try:
        return await agent(
            v_prompt,
            schema=VERIFICATION_SCHEMA,
            role=f"Verifier Gate #{pass_num}",
            model=VERIFIER_MODEL,
        )
    except BudgetExceeded:
        raise
    except Exception as exc:
        log(f"[Verifier #{pass_num}] Failed unexpectedly ({type(exc).__name__}: {exc}).")
        return {
            "passed": False,
            "tier_reached": "tier_a",
            "summary": f"Verifier agent failed unexpectedly: {exc}",
            "checks": [],
            "failed_checks": ["verifier_runtime_error"],
            "bounded_failure_summary": str(exc)[:2000],
        }


# --- Main Budgeted Pipeline ---


async def run_discareer_pipeline(scope):
    planner = agent(PLANNER_PROMPT, role="Planner Agent", model=PLANNER_MODEL)
    appraiser = agent(APPRAISER_PROMPT, role="Appraiser Agent", model=APPRAISER_MODEL)
    executor = agent(EXECUTOR_PROMPT, role="Executor Agent", model=EXECUTOR_MODEL)
    github_agent = agent(GITHUB_AGENT_PROMPT, role="GitHub PR & CI Agent", model=GITHUB_MODEL)

    verifier_counter = 0

    async def next_verifier(plan_path: str):
        nonlocal verifier_counter
        verifier_counter += 1
        return await run_fresh_verifier(verifier_counter, plan_path)

    async def plan_and_appraise(phase_label: str, planning_prompt: str, write_appraisal_file: bool = True):
        phase(f"{phase_label}: Plan & Appraise")
        current_plan = None
        last_appraisal = None
        persisted_appraisal_path = ""

        for attempt in range(1, MAX_PLAN_ATTEMPTS + 1):
            if attempt == 1:
                current_plan = await call_with_single_retry(
                    planner, planning_prompt, PLAN_SCHEMA, f"{phase_label} Planner #{attempt}"
                )
            else:
                current_plan = await call_with_single_retry(
                    planner,
                    f"The Appraiser returned `{last_appraisal['verdict']}` on attempt {attempt - 1}/{MAX_PLAN_ATTEMPTS}.\n\n"
                    f"Blocking issues:\n{json.dumps(last_appraisal['blocking_issues'], indent=2)}\n\n"
                    f"Detailed findings:\n{json.dumps(last_appraisal['findings'], indent=2)}\n\n"
                    f"Scorecard:\n{json.dumps(last_appraisal['scorecard'], indent=2)}\n\n"
                    f"Update `{current_plan['plan_path']}` (under `artifacts/plans/` ONLY) to resolve every BLOCKER/HIGH/MEDIUM issue.",
                    PLAN_SCHEMA,
                    f"{phase_label} Planner #{attempt}",
                )

            last_appraisal = await call_with_single_retry(
                appraiser,
                f"Perform an adversarial READ-ONLY pre-implementation appraisal (attempt {attempt}/{MAX_PLAN_ATTEMPTS}) "
                f"for task:\n{TASK}\n\n"
                f"Plan file on disk: `{current_plan['plan_path']}`\n"
                f"Title: {current_plan['title']} (Blast Radius: {current_plan['blast_radius']})\n"
                f"Files to modify: {json.dumps(current_plan['files_to_modify'])}\n\n"
                "Read the plan file on disk, cross-check against `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, "
                "`artifacts/INCIDENT_LOG.md`, real repo files, and legacy `discareer-server` modules. "
                "Do NOT write any files — return the complete appraisal markdown in `appraisal_markdown` formatted per "
                "`artifacts/appraisals/_TEMPLATE.md`.",
                PLAN_APPRAISAL_SCHEMA,
                f"{phase_label} Appraiser #{attempt}",
            )

            log(
                f"[{phase_label}] Plan attempt {attempt}/{MAX_PLAN_ATTEMPTS}: "
                f"verdict={last_appraisal['verdict']} approved={last_appraisal['approved']} — {last_appraisal['summary']}"
            )
            if last_appraisal["approved"]:
                break

        if write_appraisal_file and current_plan and last_appraisal:
            pre_path, _ = derive_appraisal_paths(current_plan.get("plan_path", PLAN_PATH), DERIVED_SLUG)
            persisted_appraisal_path = write_appraisal_artifact(
                pre_path, last_appraisal.get("appraisal_markdown", ""), REPO_DIR
            )
            log(f"[{phase_label}] Persisted pre-build appraisal to `{persisted_appraisal_path}`.")

        return current_plan, last_appraisal, persisted_appraisal_path

    async def run_dual_signoff(phase_label: str, attempt: int, approved_plan: dict, verification: dict):
        """Read-only parallel() Dual Sign-Off (Planner || Appraiser) with 1 clean retry."""
        phase(f"{phase_label}: Read-Only Dual Sign-Off (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS})")

        verification_summary = json.dumps(
            {
                "passed": verification["passed"],
                "tier_reached": verification["tier_reached"],
                "summary": verification["summary"],
                "checks": [
                    {"name": c["name"], "tier": c["tier"], "status": c["status"]}
                    for c in verification.get("checks", [])
                ],
            },
            indent=2,
        )

        expected_files_clause = (
            f"Expected files: {json.dumps(approved_plan['files_to_modify'])}"
            if approved_plan.get("files_to_modify")
            else f"Expected files: read `{approved_plan['plan_path']}` on disk for the full file-by-file plan and acceptance criteria (planning was resumed from disk)."
        )

        planner_review_prompt = (
            f"READ-ONLY Dual Sign-Off (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS}). "
            "Do NOT modify any file.\n"
            f"Approved plan path: `{approved_plan['plan_path']}`\n"
            f"Title: {approved_plan['title']}\n"
            f"{expected_files_clause}\n"
            f"Expected Master Spec updates: {approved_plan.get('master_spec_updates', '')}\n"
            f"Expected Incident Log entry: {approved_plan.get('incident_log_entry', '')}\n\n"
            f"Independent Verifier Report (ALL GREEN):\n{verification_summary}\n\n"
            f"Read `{approved_plan['plan_path']}` on disk, then inspect `git status --porcelain -uall` and `git diff` against the approved plan. "
            "Set `reviewer` to `'Planner Agent'`. Approve ONLY if every planned item and edge case is faithfully implemented."
        )

        appraiser_review_prompt = (
            f"READ-ONLY Post-Build Adversarial Dual Sign-Off (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS}). "
            "Do NOT create or modify any file — return your full post-build appraisal markdown in `appraisal_markdown`.\n"
            f"Approved plan path: `{approved_plan['plan_path']}`\n"
            f"Title: {approved_plan['title']} (Blast Radius: {approved_plan['blast_radius']})\n\n"
            f"Independent Verifier Report (ALL GREEN):\n{verification_summary}\n\n"
            "Inspect `git status`, `git diff`, and the changed files against `AGENTS.md`, `INCIDENT_LOG.md`, "
            "and legacy parity. Fill out every field of `scorecard` honestly. "
            "Set `reviewer` to `'Appraiser Agent'`. Format `appraisal_markdown` per `artifacts/appraisals/_TEMPLATE.md`."
        )

        review_specs = [
            ("planner", planner, planner_review_prompt, PLANNER_REVIEW_SCHEMA),
            ("appraiser", appraiser, appraiser_review_prompt, POST_BUILD_APPRAISAL_SCHEMA),
        ]

        for par_attempt in (1, 2):
            try:
                results = await parallel(
                    review_specs,
                    lambda item: item[1](item[2], schema=item[3]),
                )
                return results[0], results[1]
            except BudgetExceeded:
                raise
            except Exception as exc:
                if par_attempt == 1:
                    log(
                        f"[{phase_label}] parallel() Dual Sign-Off hit {type(exc).__name__}: {exc} "
                        "— retrying once cleanly."
                    )
                    continue
                raise

    async def execute_verify_and_dual_review(phase_label: str, approved_plan: dict, post_appraisal_path: str):
        """Executor -> Fresh Two-Tier Verifier -> Read-Only parallel() Dual Sign-Off."""
        execution_result = None
        verification = None
        planner_review = None
        appraiser_review = None
        persisted_post_path = ""
        pending_feedback = ""

        for attempt in range(1, MAX_REVIEW_ATTEMPTS + 1):
            phase(f"{phase_label}: Execute (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS})")
            if attempt == 1:
                exec_prompt = (
                    f"Implement the approved plan faithfully:\n\n"
                    f"Plan file on disk: `{approved_plan['plan_path']}`\n"
                    f"Title: {approved_plan['title']} (Blast Radius: {approved_plan['blast_radius']})\n"
                    f"Summary: {approved_plan['summary']}\n"
                    f"Target files: {json.dumps(approved_plan['files_to_modify'])}\n\n"
                    f"Master Spec updates to apply (if non-empty):\n{approved_plan.get('master_spec_updates', '')}\n\n"
                    f"Incident Log entry to append to `artifacts/INCIDENT_LOG.md` (if non-empty):\n"
                    f"{approved_plan.get('incident_log_entry', '')}\n\n"
                    f"Plan guidance:\n{approved_plan['plan_markdown']}\n\n"
                    "Read the full plan file on disk before editing. Do NOT commit, push, or run `gh`."
                )
            else:
                exec_prompt = (
                    f"Fix ALL reported issues from attempt {attempt - 1}/{MAX_REVIEW_ATTEMPTS}:\n\n"
                    f"{pending_feedback}\n\n"
                    "Apply minimal, clean fixes adhering to `AGENTS.md`. Do NOT weaken tests or skip checks. "
                    "Do NOT commit, push, or run `gh`."
                )

            execution_result = await call_with_single_retry(
                executor, exec_prompt, EXECUTION_SCHEMA, f"{phase_label} Executor #{attempt}"
            )
            log(
                f"[{phase_label}] Executor attempt {attempt}/{MAX_REVIEW_ATTEMPTS} changed "
                f"{len(execution_result['files_changed'])} file(s)."
            )

            # STEP 2 (INVERTED ORDER): Run Fresh Two-Tier Verifier BEFORE spending pro Dual Sign-Off tokens!
            phase(f"{phase_label}: Independent Verifier Gate (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS})")
            verification = await next_verifier(approved_plan["plan_path"])
            log(
                f"[{phase_label}] Verifier ({verification['tier_reached']}): "
                f"passed={verification['passed']} — {verification['summary']}"
            )

            if not verification["passed"]:
                pending_feedback = (
                    f"### Independent Verifier FAILED at `{verification['tier_reached']}`\n"
                    f"Failed checks: {json.dumps(verification['failed_checks'])}\n\n"
                    f"Bounded failure excerpts:\n{verification['bounded_failure_summary']}"
                )
                continue

            # STEP 3: Only after Verifier is ALL GREEN, run Read-Only parallel() Dual Sign-Off!
            planner_review, appraiser_review = await run_dual_signoff(
                phase_label, attempt, approved_plan, verification
            )

            # Deterministic Python persistence AFTER parallel() resolves (zero write race!)
            if appraiser_review and appraiser_review.get("appraisal_markdown"):
                persisted_post_path = write_appraisal_artifact(
                    post_appraisal_path, appraiser_review["appraisal_markdown"], REPO_DIR
                )
                log(f"[{phase_label}] Persisted post-build appraisal to `{persisted_post_path}`.")

            log(
                f"[{phase_label}] Dual Sign-Off attempt {attempt}/{MAX_REVIEW_ATTEMPTS}: "
                f"Planner={planner_review['approved']} | "
                f"Appraiser={appraiser_review['approved']} ({appraiser_review['verdict']})"
            )

            if planner_review["approved"] and appraiser_review["approved"]:
                return (
                    execution_result,
                    verification,
                    planner_review,
                    appraiser_review,
                    persisted_post_path,
                    True,
                )

            blocks = []
            if not planner_review["approved"]:
                blocks.append(
                    "### Planner Agent (REJECTED)\n"
                    f"Mismatches: {json.dumps(planner_review['mismatches_against_plan'])}\n"
                    f"Required fixes:\n{planner_review['required_fixes']}"
                )
            if not appraiser_review["approved"]:
                blocks.append(
                    f"### Appraiser Agent ({appraiser_review['verdict']})\n"
                    f"Scorecard: {json.dumps(appraiser_review['scorecard'], indent=2)}\n"
                    f"Findings: {json.dumps(appraiser_review['findings'], indent=2)}\n"
                    f"Required fixes:\n{appraiser_review['required_fixes']}"
                )
            pending_feedback = "\n\n".join(blocks)

        return (
            execution_result,
            verification,
            planner_review,
            appraiser_review,
            persisted_post_path,
            False,
        )

    def make_stage2_resume_args(effective_plan_path: str) -> dict:
        return {
            "task": TASK,
            "mode": "stage2",
            "plan_path": effective_plan_path,
            "skip_planning": True,
            "base_branch": BASE_BRANCH,
            "branch_name": BRANCH_NAME,
            "target_service": TARGET_SERVICE,
            "deploy_target": DEPLOY_TARGET,
            "run_kind_smoke": RUN_KIND_SMOKE,
        }

    # =========================================================================
    # STAGE A: PLAN & APPRAISE (unless skip_planning=true or mode=="stage2")
    # =========================================================================
    effective_plan_path = PLAN_PATH
    pre_appraisal_path = ""
    approved_plan = None
    plan_appraisal = None

    if MODE == "stage2" or SKIP_PLANNING:
        with open(os.path.join(REPO_DIR, effective_plan_path), "r", encoding="utf-8") as fh:
            disk_plan_text = fh.read()
        approved_plan = {
            "plan_path": effective_plan_path,
            "title": f"Approved Plan ({os.path.basename(effective_plan_path)})",
            "summary": TASK,
            "blast_radius": "MEDIUM",
            "files_to_modify": [],
            "verification_steps": [],
            "master_spec_updates": "",
            "incident_log_entry": "",
            "plan_markdown": disk_plan_text[:12000],
        }
        pre_appraisal_path, post_appraisal_path = derive_appraisal_paths(effective_plan_path, DERIVED_SLUG)
        log(f"Skipping planning — resuming from existing plan `{effective_plan_path}`.")
    else:
        target_plan_hint = (
            f"Write the mini-plan to `{PLAN_PATH}`."
            if PLAN_PATH
            else "Inspect `artifacts/plans/` to determine the next sequential `NNN-<slug>.md` filename and write the mini-plan there."
        )
        initial_prompt = (
            f"Create a comprehensive, testable Mini-Plan for `discareer-platform`:\n\n"
            f"Task: {TASK}\n"
            f"Target service: {TARGET_SERVICE or '(determine from task)'}\n"
            f"Target branch: `{BRANCH_NAME}` (base: `{BASE_BRANCH}`)\n"
            f"{target_plan_hint}\n\n"
            "Follow `artifacts/plans/_TEMPLATE.md`, `AGENTS.md` (7 Iron Rules & ADR 006 4-tier pure Go tests), "
            "`artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, and audit legacy parity in "
            f"`{LEGACY_MODULE_DIR}`."
        )
        approved_plan, plan_appraisal, pre_appraisal_path = await plan_and_appraise(
            "Initial", initial_prompt, write_appraisal_file=True
        )
        effective_plan_path = approved_plan["plan_path"]
        _, post_appraisal_path = derive_appraisal_paths(effective_plan_path, DERIVED_SLUG)

        if not plan_appraisal["approved"]:
            return {
                "outcome": "plan_not_approved",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "verdict": plan_appraisal["verdict"],
                "blocking_issues": plan_appraisal["blocking_issues"],
                "tokens": tokens_used(scope),
            }

        if MODE == "plan_only":
            return {
                "outcome": "plan_approved",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "verdict": plan_appraisal["verdict"],
                "scorecard": plan_appraisal["scorecard"],
                "next_stage1_args": {
                    "task": TASK,
                    "mode": "stage1",
                    "plan_path": effective_plan_path,
                    "skip_planning": True,
                    "base_branch": BASE_BRANCH,
                    "branch_name": BRANCH_NAME,
                    "target_service": TARGET_SERVICE,
                    "deploy_target": DEPLOY_TARGET,
                    "run_kind_smoke": RUN_KIND_SMOKE,
                },
                "tokens": tokens_used(scope),
            }

    # =========================================================================
    # STAGE B: EXECUTE -> FRESH VERIFIER -> READ-ONLY DUAL SIGN-OFF (stage1/full)
    # =========================================================================
    execution_result = None
    verification = None
    planner_review = None
    appraiser_review = None
    persisted_post_path = ""

    if MODE in {"stage1", "full"}:
        (
            execution_result,
            verification,
            planner_review,
            appraiser_review,
            persisted_post_path,
            all_approved,
        ) = await execute_verify_and_dual_review("Initial", approved_plan, post_appraisal_path)

        if not all_approved:
            return {
                "outcome": "review_or_verification_failed",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "post_build_appraisal_path": persisted_post_path,
                "verification": verification,
                "planner_review": planner_review,
                "appraiser_review": appraiser_review,
                "tokens": tokens_used(scope),
            }

        if MODE == "stage1":
            return {
                "outcome": "stage1_verified_uncommitted",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "post_build_appraisal_path": persisted_post_path,
                "branch_name": BRANCH_NAME,
                "verification": {
                    "passed": verification["passed"],
                    "tier_reached": verification["tier_reached"],
                    "summary": verification["summary"],
                },
                "scorecard": appraiser_review["scorecard"] if appraiser_review else {},
                "stage2_resume_args": make_stage2_resume_args(effective_plan_path),
                "tokens": tokens_used(scope),
            }

    # =========================================================================
    # STAGE C: STAGE2 VERIFY -> DRAFT PR -> MULTI-WORKFLOW CI WATCH & FIX LOOP
    # =========================================================================
    if MODE == "stage2":
        phase("Stage 2: Pre-Commit Independent Verifier Gate")
        verification = await next_verifier(effective_plan_path)
        log(
            f"[Stage 2 Pre-Commit Verifier] ({verification['tier_reached']}): "
            f"passed={verification['passed']} — {verification['summary']}"
        )
        if not verification["passed"]:
            return {
                "outcome": "stage2_precommit_verification_failed",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "branch_name": BRANCH_NAME,
                "verification": verification,
                "tokens": tokens_used(scope),
            }

    phase("GitHub: Commit, Open Draft PR & Watch Multi-Workflow Actions")
    changed_files_summary = (
        json.dumps(execution_result["files_changed"], indent=2)
        if execution_result
        else "Inspect `git status --porcelain` and `git diff --name-status` directly."
    )
    ci_result = await call_with_single_retry(
        github_agent,
        f"Prepare the feature branch, verify safe explicit staging, commit, push, open a Draft PR into `{BASE_BRANCH}`, "
        f"and watch ALL GitHub Actions workflows correlated to the pushed `HEAD` commit SHA.\n\n"
        f"Task: {TASK}\n"
        f"Plan file: `{effective_plan_path}`\n"
        f"Base branch: `{BASE_BRANCH}`\n"
        f"Feature branch: `{BRANCH_NAME}`\n"
        f"Changed files context:\n{changed_files_summary}\n"
        f"Verifier Gate summary: {verification['summary'] if verification else 'Verified'}\n\n"
        "Remember: NEVER chain `gh` and `git`, NEVER use blind `git add -A`, NEVER stage forbidden secret/ephemeral "
        "files, NEVER auto-merge, wait 15–60s for check registration, and wait until ALL triggered workflows for "
        "`head_sha` complete (up to 20 min).",
        CI_MONITOR_SCHEMA,
        "GitHub Initial PR & CI Watch",
    )

    ci_cycles = [ci_result]
    log(
        f"[GitHub] PR #{ci_result['pr_number']} ({ci_result['pr_url']}) | "
        f"sha={ci_result['head_sha'][:10]} | ci_status={ci_result['ci_status']}"
    )

    if ci_result["ci_status"] == "aborted":
        return {
            "outcome": "github_stage_aborted",
            "mode": MODE,
            "plan_path": effective_plan_path,
            "branch_name": BRANCH_NAME,
            "pr": ci_result,
            "tokens": tokens_used(scope),
        }

    # --- CI Fix Loop (ONLY enters on real `ci_status == "failed"`) ---
    for ci_attempt in range(1, MAX_CI_ATTEMPTS + 1):
        if ci_result["ci_status"] != "failed":
            break

        cycle_label = f"CI Fix Cycle {ci_attempt}/{MAX_CI_ATTEMPTS}"
        fix_plan_prompt = (
            f"GitHub Actions FAILED on Draft PR #{ci_result['pr_number']} ({ci_result['pr_url']}) "
            f"for commit `{ci_result['head_sha']}`.\n\n"
            f"Failed jobs: {json.dumps(ci_result['failed_jobs'])}\n"
            f"Workflows observed: {json.dumps(ci_result['workflows_observed'], indent=2)}\n"
            f"Workflow files checked: {json.dumps(ci_result['workflow_files_checked'])}\n"
            f"Root cause: {ci_result['root_cause']}\n\n"
            f"Failure Report:\n{ci_result['failure_report_markdown']}\n\n"
            f"Original approved plan: `{effective_plan_path}`\n\n"
            "Design a minimal, root-cause remediation plan (updating the plan file under `artifacts/plans/` if needed) "
            "AND draft a concrete `incident_log_entry` (Iron Rule #7) for Executor to append to `artifacts/INCIDENT_LOG.md`."
        )
        fix_plan, fix_appraisal, _ = await plan_and_appraise(
            cycle_label, fix_plan_prompt, write_appraisal_file=False
        )
        if not fix_appraisal["approved"]:
            return {
                "outcome": "ci_fix_plan_not_approved",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "pr": ci_result,
                "ci_cycles": ci_cycles,
                "blocking_issues": fix_appraisal["blocking_issues"],
                "tokens": tokens_used(scope),
            }

        (
            fix_exec,
            fix_verif,
            fix_planner_rev,
            fix_appraiser_rev,
            persisted_post_path,
            fix_approved,
        ) = await execute_verify_and_dual_review(cycle_label, fix_plan, post_appraisal_path)

        if not fix_approved:
            return {
                "outcome": "ci_fix_review_failed",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "post_build_appraisal_path": persisted_post_path,
                "pr": ci_result,
                "ci_cycles": ci_cycles,
                "verification": fix_verif,
                "planner_review": fix_planner_rev,
                "appraiser_review": fix_appraiser_rev,
                "tokens": tokens_used(scope),
            }

        phase(f"{cycle_label}: Push Fix, Update Draft PR & Re-Watch Actions")
        ci_result = await call_with_single_retry(
            github_agent,
            f"Commit and push the verified CI fix on branch `{ci_result['branch_name']}` for Draft PR "
            f"#{ci_result['pr_number']} ({ci_result['pr_url']}).\n\n"
            f"Fix summary: {fix_exec['summary']}\n"
            f"Files changed in fix:\n{json.dumps(fix_exec['files_changed'], indent=2)}\n\n"
            "Rules:\n"
            "1. Explicit safe staging ONLY (check `git status --porcelain` against forbidden secret patterns).\n"
            f"2. Separate `git` commands from `{GH_BIN}` commands.\n"
            "3. Update the PR description so its Files Changed list accurately matches `git diff --name-status "
            f"{BASE_BRANCH}...HEAD`.\n"
            "4. Capture the new `head_sha=$(git rev-parse HEAD)` and watch ALL triggered GitHub Actions workflows "
            "for that exact commit SHA (15–60s registration window, up to 20 min).",
            CI_MONITOR_SCHEMA,
            f"GitHub Push & Re-Watch #{ci_attempt}",
        )
        ci_cycles.append(ci_result)
        log(
            f"[{cycle_label}] PR #{ci_result['pr_number']} | sha={ci_result['head_sha'][:10]} | "
            f"ci_status={ci_result['ci_status']}"
        )

    # --- Final Promotion (ONLY on confirmed multi-workflow green; NEVER auto-merge!) ---
    if ci_result["ci_status"] == "passed":
        phase("GitHub: Sync PR Description & Mark Ready for Review")
        promoted = await call_with_single_retry(
            github_agent,
            f"All GitHub Actions workflows passed for commit `{ci_result['head_sha']}` on Draft PR "
            f"#{ci_result['pr_number']} ({ci_result['pr_url']}).\n\n"
            f"1. Verify the PR title and body (including file-by-file breakdown) match "
            f"`git diff --name-status {BASE_BRANCH}...HEAD`.\n"
            f"2. Promote the PR to Ready for Review using `{GH_BIN} pr ready {ci_result['pr_number']}`.\n"
            "3. Do NOT merge the pull request — stop so the user can review and merge manually.",
            PROMOTE_SCHEMA,
            "GitHub Promote Ready for Review",
        )
        return {
            "outcome": "ready_for_review",
            "mode": MODE,
            "plan_path": effective_plan_path,
            "appraisal_path": pre_appraisal_path,
            "post_build_appraisal_path": persisted_post_path,
            "branch_name": ci_result["branch_name"],
            "pr": promoted,
            "workflows_observed": ci_result["workflows_observed"],
            "ci_cycles": len(ci_cycles),
            "tokens": tokens_used(scope),
        }

    outcome_map = {
        "transient_infra_flake": "draft_transient_infra_flake",
        "no_checks_triggered": "draft_no_checks_triggered",
        "failed": "draft_ci_still_failing",
        "aborted": "github_stage_aborted",
    }
    return {
        "outcome": outcome_map.get(ci_result["ci_status"], "draft_stopped"),
        "mode": MODE,
        "plan_path": effective_plan_path,
        "appraisal_path": pre_appraisal_path,
        "post_build_appraisal_path": persisted_post_path,
        "branch_name": ci_result["branch_name"],
        "pr": ci_result,
        "ci_cycles": len(ci_cycles),
        "tokens": tokens_used(scope),
    }


try:
    final_result = await with_budget(
        run_discareer_pipeline,
        max_tokens=MAX_TOKENS,
        max_agents=14,
        max_seconds=MAX_SECONDS,
    )
except BudgetExceeded as exc:
    log(f"Pipeline stopped by budget guardrail: {exc}")
    final_result = {
        "outcome": "budget_exceeded",
        "mode": MODE,
        "plan_path": PLAN_PATH,
        "branch_name": BRANCH_NAME,
        "error": str(exc),
        "tokens": tokens_used(),
    }

print(json.dumps(final_result, indent=2))
