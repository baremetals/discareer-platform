"""Repo-local 5-role PR & CI delivery pipeline (v2) for `discareer-platform`.

Strictly tailored to `discareer-platform`'s 7 Iron Rules, Blackboard (`artifacts/`),
ADR 006 pure Go testing pyramid, and multi-workflow GitHub Actions (`ci.yml`,
`security.yml`, `terraform.yml`).

v2 Architecture (Mini-Plan 010B / INC-015):
  - Persistent local gitignored Run Ledger (`artifacts/runs/<slug>-ledger.md`) +
    atomic checkpoint state (`artifacts/runs/<slug>-state.json`) updated after EVERY turn.
  - Collision-proof run slugs (`<plan_stem>--<branch_leaf>`, never bare `target_service`),
    strict resume identity verification, and a 23-state finite `last_completed_step` enum.
  - Lazy stateful agent instantiation (zero `agent(...) was never awaited` exit errors).
  - Secret scrubbing in Python + `.gitleaks.toml` allowlist + `.gitignore` + staging block.
  - Calibrated `cache_read_tokens` defaults (`max_tokens=25_000_000`, `max_seconds=5400`,
    `max_agents=18`) with cumulative `prior_runs_tokens` tracking across resumed runs.
"""

from datetime import datetime, timezone
import hashlib
import json
import os
import re
import subprocess

# --- Constants & Hard Guardrails ---

VALID_MODES = {"plan_only", "stage1", "stage2", "full"}
VALID_PR_SCOPES = {"migration", "feature"}
VALID_MODELS = {"inherit", "pro", "flash", "flash_lite"}
PROTECTED_BASE_BRANCHES = {"main", "master"}
PROTECTED_FEATURE_BRANCHES = {"main", "master", "dev"}
BRANCH_REGEX = re.compile(r"^[a-z0-9][a-z0-9/_-]{1,63}$")

VALID_STEPS = {
    "init",
    "planner_done",
    "appraiser_rejected",
    "plan_approved",
    "executor_done",
    "verifier_failed",
    "verifier_passed",
    "dual_signoff_rejected",
    "stage1_verified",
    "stage2_precommit_verified",
    "ci_passed",
    "ci_failed",
    "ci_fix_planner_done",
    "ci_fix_appraiser_rejected",
    "ci_fix_plan_approved",
    "ci_fix_executor_done",
    "ci_fix_verifier_failed",
    "ci_fix_verifier_passed",
    "ci_fix_dual_signoff_rejected",
    "ci_fix_ready_to_push",
    "ready_for_review",
    "transient_infra_flake",
    "no_checks_triggered",
    "aborted",
}

FORBIDDEN_STAGING_PATTERNS = [
    re.compile(r"(^|/)\.env(\..+)?$", re.IGNORECASE),
    re.compile(r"(^|/).+\.env$", re.IGNORECASE),
    re.compile(r"(^|/).+\.tfvars(\.json)?$", re.IGNORECASE),
    re.compile(r"(^|/)backend\.hcl$", re.IGNORECASE),
    re.compile(r"(^|/).+\.tfstate(\..+)?$", re.IGNORECASE),
    re.compile(r"(^|/).+\.(pem|key)$", re.IGNORECASE),
    re.compile(r"(^|/)credentials.*\.json$", re.IGNORECASE),
    re.compile(r"(^|/)\.terraform(/|$)"),
    re.compile(r"(^|/)artifacts/runs(/|$)", re.IGNORECASE),
]
# Backwards-compatible alias for callers/tests inspecting the constant name
FORBIDDEN_SECRET_PATTERNS = FORBIDDEN_STAGING_PATTERNS
ALLOWED_EXAMPLE_SUFFIXES = (".example", ".sample", ".template")

LEDGER_SCRUB_RULES = [
    (
        re.compile(
            r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY-----"
        ),
        "[REDACTED_PRIVATE_KEY]",
    ),
    (
        re.compile(r"(Authorization\s*:\s*Bearer\s+)[^\s\"'`]+", re.IGNORECASE),
        r"\1[REDACTED]",
    ),
    (
        re.compile(r"\bBearer\s+[A-Za-z0-9._~+/=-]{8,}", re.IGNORECASE),
        "Bearer [REDACTED]",
    ),
    (
        re.compile(r"\b(?:ghp_|gho_|ghu_|ghs_|ghr_|github_pat_)[A-Za-z0-9_]{10,}\b"),
        "[REDACTED_GH_TOKEN]",
    ),
    (
        re.compile(r"\b(?:sk_live_|sk_test_|rk_live_|rk_test_|whsec_)[A-Za-z0-9_]{8,}\b"),
        "[REDACTED_STRIPE_KEY]",
    ),
    (
        re.compile(r"\bAIza[0-9A-Za-z_-]{20,}\b"),
        "[REDACTED_GOOGLE_KEY]",
    ),
    (
        re.compile(r"\bxkeysib-[A-Za-z0-9-]{16,}\b"),
        "[REDACTED_BREVO_KEY]",
    ),
    (
        re.compile(r"([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@]+:)([^/\s@]+)(@)"),
        r"\1[REDACTED]\3",
    ),
]

GH_BIN = "/Users/baremetals/.gemini/config/plugins/github/skills/github/scripts/gh"
REPO_DIR = os.getcwd()

# --- Pure-Python Validation, Scrubbing & Helper Functions ---


def utc_now_iso() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def slugify(text: str, max_len: int = 44) -> str:
    slug = re.sub(r"[^a-z0-9]+", "-", (text or "").lower()).strip("-")
    slug = re.sub(r"-{2,}", "-", slug)
    return slug[:max_len].strip("-") or "feature"


def compute_task_hash(task: str) -> str:
    normalized = " ".join((task or "").split())
    return hashlib.sha256(normalized.encode("utf-8")).hexdigest()[:16]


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
    return any(pat.search(norm) for pat in FORBIDDEN_STAGING_PATTERNS)


def scrub_ledger_text(text: str) -> str:
    cleaned = str(text or "")
    for pat, repl in LEDGER_SCRUB_RULES:
        cleaned = pat.sub(repl, cleaned)
    return cleaned


def truncate_text(text: str, max_chars: int) -> str:
    s = (text or "").strip()
    if len(s) <= max_chars:
        return s
    return s[: max(0, max_chars - 15)].rstrip() + " ...[truncated]"


def derive_run_slug(
    explicit_run_slug: str,
    plan_path: str,
    branch_name: str,
    explicit_branch_name: str,
    task: str,
) -> str:
    """Derive a collision-proof ledger slug (NEVER bare `target_service`).

    Priority:
      1. Explicit `run_slug` arg
      2. `<plan_stem>--<branch_leaf>` when `plan_path` is set (isolates 011A vs 011B!)
      3. `slugify(explicit_branch_name)` when branch was explicitly provided
      4. `slugify(task)`
    """
    if (explicit_run_slug or "").strip():
        return slugify(explicit_run_slug, max_len=80)
    cleaned_plan = strip_leading_dot_slash(plan_path)
    if cleaned_plan:
        plan_stem = slugify(os.path.splitext(os.path.basename(cleaned_plan))[0], max_len=48)
        branch_leaf = slugify((branch_name or "").split("/")[-1], max_len=40)
        if branch_leaf and branch_leaf != plan_stem:
            return f"{plan_stem}--{branch_leaf}"
        return plan_stem
    if (explicit_branch_name or "").strip():
        return slugify(explicit_branch_name, max_len=64)
    return slugify(task, max_len=64)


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


def atomic_write_text(abs_path: str, content: str) -> None:
    os.makedirs(os.path.dirname(abs_path), exist_ok=True)
    tmp_path = f"{abs_path}.tmp.{os.getpid()}"
    with open(tmp_path, "w", encoding="utf-8") as fh:
        fh.write(content)
    os.replace(tmp_path, abs_path)


def write_appraisal_artifact(rel_path: str, content: str, repo_dir: str) -> str:
    norm_rel = os.path.normpath(rel_path).replace("\\", "/")
    if not norm_rel.startswith("artifacts/appraisals/") or ".." in norm_rel.split("/"):
        raise ValueError(f"Refusing to write appraisal outside artifacts/appraisals/: {rel_path}")
    abs_path = os.path.join(repo_dir, norm_rel)
    atomic_write_text(abs_path, (content or "").rstrip() + "\n")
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


def should_abort_preflight_gh_auth(
    rc_gh: int, out_gh: str, err_gh: str, env_dict: dict | None = None
) -> bool:
    """Return True only if outer-Python env explicitly supplied GH auth and it is invalid.

    INC-016: Antigravity injects `GH_TOKEN`/`ANTIGRAVITY_PLUGIN_SHIM_DIR` into agent
    `run_command` tool calls, NOT into `run_workflow`'s outer Python process. When neither
    variable is present in the outer Python env, let GitHub Agent verify auth via Step 0
    `run_command` instead of false-aborting Phase 0.
    """
    if rc_gh == 0:
        return False
    env = os.environ if env_dict is None else env_dict
    has_injected_env = bool(env.get("GH_TOKEN") or env.get("ANTIGRAVITY_PLUGIN_SHIM_DIR"))
    if not has_injected_env:
        return False
    combined = f"{out_gh}\n{err_gh}".lower()
    return any(
        tok in combined
        for tok in ("not logged in", "token has expired", "401", "authentication failed")
    )


def empty_tokens_dict() -> dict:
    return {
        "input_tokens": 0,
        "output_tokens": 0,
        "cache_read_tokens": 0,
        "total_tokens": 0,
    }


def add_tokens(a: dict, b: dict) -> dict:
    a = a or {}
    b = b or {}
    return {
        "input_tokens": int(a.get("input_tokens", 0)) + int(b.get("input_tokens", 0)),
        "output_tokens": int(a.get("output_tokens", 0)) + int(b.get("output_tokens", 0)),
        "cache_read_tokens": int(a.get("cache_read_tokens", 0)) + int(b.get("cache_read_tokens", 0)),
        "total_tokens": int(a.get("total_tokens", 0)) + int(b.get("total_tokens", 0)),
    }


class RunLedger:
    """Orchestrator-owned shared memory ledger & atomic checkpoint under `artifacts/runs/`."""

    def __init__(
        self,
        repo_dir: str,
        slug: str,
        task: str,
        mode: str,
        base_branch: str,
        branch_name: str,
        target_service: str,
        plan_path: str,
        resume: bool = True,
    ):
        safe_slug = re.sub(r"[^a-zA-Z0-9._-]+", "-", (slug or "").strip()).strip("-")
        if not safe_slug or ".." in safe_slug:
            raise ValueError(f"Invalid ledger slug: '{slug}'")
        self.repo_dir = repo_dir
        self.slug = safe_slug
        self.mode = mode
        self.ledger_rel = f"artifacts/runs/{safe_slug}-ledger.md"
        self.state_rel = f"artifacts/runs/{safe_slug}-state.json"
        self._assert_safe_runs_path(self.ledger_rel)
        self._assert_safe_runs_path(self.state_rel)
        self.ledger_abs = os.path.join(repo_dir, self.ledger_rel)
        self.state_abs = os.path.join(repo_dir, self.state_rel)
        self._tokens_finalized = False
        self.resumed = False

        task_hash = compute_task_hash(task)

        if not resume:
            self._archive_existing()
            self.state = self._new_state(
                task, task_hash, mode, base_branch, branch_name, target_service, plan_path
            )
        elif os.path.isfile(self.state_abs):
            with open(self.state_abs, "r", encoding="utf-8") as fh:
                loaded = json.load(fh)
            self._verify_resume_identity(loaded, branch_name, plan_path, task_hash)
            self.state = loaded
            self.state["mode"] = mode
            self.state["updated_at"] = utc_now_iso()
            self.resumed = True
        else:
            self.state = self._new_state(
                task, task_hash, mode, base_branch, branch_name, target_service, plan_path
            )

        self.save()

    @staticmethod
    def _assert_safe_runs_path(rel_path: str) -> None:
        norm = os.path.normpath(rel_path).replace("\\", "/")
        if not norm.startswith("artifacts/runs/") or ".." in norm.split("/"):
            raise ValueError(f"Refusing path outside artifacts/runs/: '{rel_path}'")

    def _archive_existing(self) -> None:
        ts = datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%SZ")
        for abs_p, ext in ((self.state_abs, "json"), (self.ledger_abs, "md")):
            if os.path.isfile(abs_p):
                bak = os.path.join(
                    self.repo_dir, f"artifacts/runs/{self.slug}-{ts}.bak.{ext}"
                )
                os.replace(abs_p, bak)

    def _new_state(
        self,
        task: str,
        task_hash: str,
        mode: str,
        base_branch: str,
        branch_name: str,
        target_service: str,
        plan_path: str,
    ) -> dict:
        pre_p, post_p = derive_appraisal_paths(plan_path, self.slug)
        now = utc_now_iso()
        return {
            "schema_version": 1,
            "slug": self.slug,
            "created_at": now,
            "updated_at": now,
            "task": scrub_ledger_text(task),
            "task_hash": task_hash,
            "mode": mode,
            "base_branch": base_branch,
            "branch_name": branch_name,
            "target_service": target_service,
            "plan_path": plan_path,
            "pre_appraisal_path": pre_p if plan_path else "",
            "post_appraisal_path": post_p if plan_path else "",
            "last_completed_step": "init",
            "status": "in_progress",
            "latest_verdict": "",
            "plan_approved": False,
            "plan_attempt": 0,
            "last_plan_meta": {},
            "last_plan_appraisal_meta": {},
            "review_attempt": 0,
            "stage1_verified": False,
            "last_verification_meta": {},
            "last_dual_review_meta": {},
            "pr_number": None,
            "pr_url": "",
            "head_sha": "",
            "ci_attempt": 0,
            "last_ci_meta": {},
            "ci_fix_plan_attempt": 0,
            "ci_fix_review_attempt": 0,
            "ci_fix_plan_meta": {},
            "ci_fix_appraisal_meta": {},
            "ci_fix_verification_meta": {},
            "ci_fix_dual_review_meta": {},
            "open_issues": [],
            "prior_runs_tokens": empty_tokens_dict(),
            "history": [],
        }

    def _verify_resume_identity(
        self, loaded: dict, branch_name: str, plan_path: str, task_hash: str
    ) -> None:
        mismatches = []
        if loaded.get("branch_name") != branch_name:
            mismatches.append(
                f"branch_name (saved='{loaded.get('branch_name')}' vs current='{branch_name}')"
            )
        saved_plan = loaded.get("plan_path") or ""
        if plan_path and saved_plan and saved_plan != plan_path:
            mismatches.append(
                f"plan_path (saved='{saved_plan}' vs current='{plan_path}')"
            )
        if loaded.get("task_hash") and loaded.get("task_hash") != task_hash:
            mismatches.append(
                f"task_hash (saved='{loaded.get('task_hash')}' vs current='{task_hash}')"
            )
        if mismatches:
            raise ValueError(
                f"Resume identity mismatch for ledger '{self.state_rel}': "
                + "; ".join(mismatches)
                + ". Pass resume=false to archive the prior ledger or supply a distinct branch_name/run_slug."
            )

    def set_open_issues(self, issues: list[str]) -> None:
        cleaned = [truncate_text(scrub_ledger_text(i), 400) for i in (issues or []) if str(i).strip()]
        self.state["open_issues"] = cleaned[:15]

    def record_turn(
        self,
        step: str,
        role: str,
        attempt: int,
        model: str,
        conversation_id: str,
        outcome: str,
        summary: str,
        issues: str = "",
        handoff: str = "",
        files_touched: list[str] | None = None,
        current_tokens: dict | None = None,
    ) -> None:
        if step not in VALID_STEPS:
            raise ValueError(f"Invalid ledger step '{step}'.")
        entry = {
            "timestamp": utc_now_iso(),
            "step": step,
            "role": role,
            "attempt": int(attempt),
            "model": model,
            "conversation_id": str(conversation_id or "n/a"),
            "outcome": scrub_ledger_text(outcome),
            "summary": truncate_text(scrub_ledger_text(summary), 300),
            "issues": truncate_text(scrub_ledger_text(issues), 500),
            "handoff": truncate_text(scrub_ledger_text(handoff), 300),
            "files_touched": [str(f) for f in (files_touched or [])[:25]],
        }
        self.state["history"].append(entry)
        self.state["last_completed_step"] = step
        self.state["updated_at"] = entry["timestamp"]
        self.save(current_tokens=current_tokens)

    def finalize_run_tokens(self, current_tokens: dict | None, status: str | None = None) -> dict:
        cur = current_tokens or empty_tokens_dict()
        if not self._tokens_finalized:
            self.state["prior_runs_tokens"] = add_tokens(self.state.get("prior_runs_tokens"), cur)
            self._tokens_finalized = True
        if status:
            self.state["status"] = status
        self.state["updated_at"] = utc_now_iso()
        self.save(current_tokens=empty_tokens_dict())
        return dict(self.state["prior_runs_tokens"])

    def save(self, current_tokens: dict | None = None) -> None:
        atomic_write_text(self.state_abs, json.dumps(self.state, indent=2) + "\n")
        atomic_write_text(self.ledger_abs, self.render_markdown(current_tokens=current_tokens))

    def render_markdown(self, current_tokens: dict | None = None) -> str:
        s = self.state
        cur = empty_tokens_dict() if self._tokens_finalized else (current_tokens or empty_tokens_dict())
        cum = add_tokens(s.get("prior_runs_tokens"), cur)
        lines = [
            f"# Run Ledger: `{s['slug']}`",
            "",
            f"- **Status:** `{s.get('status', 'in_progress')}` | **Last Completed Step:** `{s.get('last_completed_step', 'init')}`",
            f"- **Mode:** `{s.get('mode', '')}` | **Branch:** `{s.get('branch_name', '')}` → `{s.get('base_branch', '')}`",
            f"- **Plan:** `{s.get('plan_path') or '(pending)'}` | **Pre-Appraisal:** `{s.get('pre_appraisal_path') or '(pending)'}` | **Post-Appraisal:** `{s.get('post_appraisal_path') or '(pending)'}`",
            f"- **PR:** `{s.get('pr_url') or '(none)'}` (`#{s.get('pr_number') or '-'}` | `sha={str(s.get('head_sha') or '')[:10]}`)",
            f"- **Latest Verdict:** `{s.get('latest_verdict') or '(pending)'}` | **Updated:** `{s.get('updated_at', '')}`",
            f"- **This Run Tokens:** `in={cur['input_tokens']:,}` · `out={cur['output_tokens']:,}` · `cache={cur['cache_read_tokens']:,}` · **`total={cur['total_tokens']:,}`**",
            f"- **Cumulative Tokens (All Runs):** `in={cum['input_tokens']:,}` · `out={cum['output_tokens']:,}` · `cache={cum['cache_read_tokens']:,}` · **`total={cum['total_tokens']:,}`**",
            "",
            "## Task",
            "",
            s.get("task", ""),
            "",
            "## Active Open Issues",
            "",
        ]
        open_issues = s.get("open_issues") or []
        if open_issues:
            for item in open_issues:
                lines.append(f"- {item}")
        else:
            lines.append("- *(None)*")

        lines.extend(["", "## Chronological Agent Handoff Log", ""])
        history = s.get("history") or []
        if not history:
            lines.append("*(No agent turns recorded yet.)*")
        else:
            for idx, h in enumerate(history, 1):
                lines.extend(
                    [
                        f"### Turn {idx}: `{h['role']}` — `{h['step']}` (Attempt {h['attempt']})",
                        f"- **Time:** `{h['timestamp']}` | **Model:** `{h['model']}` | **Conversation ID:** `{h['conversation_id']}` | **Outcome:** `{h['outcome']}`",
                        f"- **Summary:** {h['summary']}",
                    ]
                )
                if h.get("files_touched"):
                    lines.append(f"- **Files:** {', '.join(f'`{f}`' for f in h['files_touched'])}")
                if h.get("issues"):
                    lines.append(f"- **Mistakes / Findings Recorded:** {h['issues']}")
                if h.get("handoff"):
                    lines.append(f"- **Handoff for Next Agent:** {h['handoff']}")
                lines.append("")
        return "\n".join(lines).rstrip() + "\n"

    def recent_handoff_digest(
        self, max_entries: int = 4, max_chars: int = 4000, max_entry_chars: int = 800
    ) -> str:
        """Compact, scrubbed handoff digest injected into every agent prompt (<= 4,000 chars)."""
        s = self.state
        parts = [
            f"Shared Run Ledger (read-only): `{self.ledger_rel}`",
            f"Last completed step: `{s.get('last_completed_step', 'init')}` | "
            f"Plan approved: `{s.get('plan_approved', False)}` | "
            f"Stage 1 verified: `{s.get('stage1_verified', False)}`",
        ]
        open_issues = s.get("open_issues") or []
        if open_issues:
            parts.append("Open issues:\n" + "\n".join(f"- {truncate_text(i, 240)}" for i in open_issues[:6]))
        recent = (s.get("history") or [])[-max_entries:]
        if recent:
            entry_blocks = []
            for h in recent:
                block = (
                    f"[{h['timestamp']}] {h['role']} ({h['step']}, attempt {h['attempt']}, outcome={h['outcome']}): "
                    f"{h['summary']}"
                )
                if h.get("issues"):
                    block += f" | Issues: {h['issues']}"
                if h.get("handoff"):
                    block += f" | Next: {h['handoff']}"
                entry_blocks.append(truncate_text(scrub_ledger_text(block), max_entry_chars))
            parts.append("Recent handoffs:\n" + "\n".join(f"- {b}" for b in entry_blocks))
        digest = scrub_ledger_text("\n".join(parts))
        return truncate_text(digest, max_chars)


# --- Phase 0: Upfront Argument Parsing & Validation ---

TASK = (args.get("task") or "").strip()
if not TASK:
    raise ValueError("Missing required workflow arg 'task' describing what to build or plan.")

MODE = (args.get("mode") or "stage1").strip().lower()
if MODE not in VALID_MODES:
    raise ValueError(f"Invalid mode '{MODE}'. Expected one of {sorted(VALID_MODES)}.")

PR_SCOPE = (args.get("pr_scope") or "migration").strip().lower()
if PR_SCOPE not in VALID_PR_SCOPES:
    raise ValueError(f"Invalid pr_scope '{PR_SCOPE}'. Expected one of {sorted(VALID_PR_SCOPES)}.")

PR_SCOPE_GUIDANCE = (
    "PR Scope = `feature` (small-PR discipline): keep this PR tightly scoped — target <= 15–20 files and "
    "<= 800 net LOC; split any larger scope into stacked PRs."
    if PR_SCOPE == "feature"
    else "PR Scope = `migration`: new Go Hexagonal microservice scaffold (~40–55 files acceptable when cleanly "
    "sliced into focused PRs like 011A/011B)."
)

PLAN_PATH = strip_leading_dot_slash(args.get("plan_path") or "")
SKIP_PLANNING = bool(args.get("skip_planning", False))
RESUME = bool(args.get("resume", True))
BASE_BRANCH = validate_base_branch(args.get("base_branch") or "dev")

TARGET_SERVICE = (args.get("target_service") or "").strip().strip("/")
RAW_BRANCH = (args.get("branch_name") or "").strip()
BRANCH_NAME = validate_branch_name(RAW_BRANCH or f"feat/{slugify(TARGET_SERVICE or TASK)}")

RUN_SLUG = derive_run_slug(
    explicit_run_slug=args.get("run_slug") or "",
    plan_path=PLAN_PATH,
    branch_name=BRANCH_NAME,
    explicit_branch_name=RAW_BRANCH,
    task=TASK,
)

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
MAX_AGENTS = int(args.get("max_agents", 18))
MAX_SECONDS = int(args.get("max_seconds", 5400))
MAX_TOKENS = int(args.get("max_tokens", 25_000_000))

for _label, _val in (
    ("max_plan_attempts", MAX_PLAN_ATTEMPTS),
    ("max_review_attempts", MAX_REVIEW_ATTEMPTS),
    ("max_ci_attempts", MAX_CI_ATTEMPTS),
    ("max_seconds", MAX_SECONDS),
    ("max_tokens", MAX_TOKENS),
):
    if _val < 1:
        raise ValueError(f"{_label} must be >= 1, got {_val}.")
if MAX_AGENTS < 4 or MAX_AGENTS > 30:
    raise ValueError(f"max_agents must be between 4 and 30, got {MAX_AGENTS}.")

if PLAN_PATH:
    norm_plan = os.path.normpath(PLAN_PATH).replace("\\", "/")
    if not norm_plan.startswith("artifacts/plans/") or ".." in norm_plan.split("/"):
        raise ValueError(f"plan_path must reside under 'artifacts/plans/', got '{PLAN_PATH}'.")
    PLAN_PATH = norm_plan

if SKIP_PLANNING or MODE == "stage2":
    if not PLAN_PATH:
        raise ValueError(
            f"mode='{MODE}' with skip_planning={SKIP_PLANNING} requires a non-empty 'plan_path'."
        )
    if not os.path.isfile(os.path.join(REPO_DIR, PLAN_PATH)):
        raise ValueError(f"Plan file not found on disk: '{os.path.join(REPO_DIR, PLAN_PATH)}'.")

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
        "severity": {"type": "string", "enum": ["BLOCKER", "HIGH", "MEDIUM", "NIT"]},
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
        "status": {"type": "string", "enum": ["PASS", "FAIL", "SKIPPED", "DEFERRED_TO_CI"]},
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
- Respect the Shared Run Ledger path provided in every prompt (read-only for you; Python owns all writes to `artifacts/runs/`).
- Standardize Tier 1 HTTP/CMS client unit tests on socket-free `httptest.NewRecorder` + custom `http.RoundTripper` (never `httptest.NewServer` binding `127.0.0.1`) so sandboxed unit tests pass cleanly on Turn 1.
- {PR_SCOPE_GUIDANCE}
Strict write boundaries:
- During planning / re-planning, you may ONLY write/update the target plan file under `artifacts/plans/NNN-<slug>.md`.
- NEVER edit Go code, K8s manifests, Terraform, GitHub workflows, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, `artifacts/appraisals/`, or `artifacts/runs/`.
- Draft any required `artifacts/00_PLATFORM_MASTER_SPEC.md` parity-map updates and `artifacts/INCIDENT_LOG.md` root-cause entries inside your structured JSON output (`master_spec_updates` / `incident_log_entry`) so the Executor applies them cleanly.
- During Dual Sign-Off, you are 100% READ-ONLY: inspect `git status --porcelain -uall`, `git diff`, and the Verifier's report against the approved plan without modifying any file.
- Never run `git commit`, `git push`, or `gh`."""

APPRAISER_PROMPT = f"""You are the adversarial Appraiser Agent for `discareer-platform` (`{REPO_DIR}`).
Mandatory rules:
- You are 100% READ-ONLY across ALL phases. NEVER create, edit, or delete any file in the repository! The Python orchestrator deterministically writes your `appraisal_markdown` to `artifacts/appraisals/` and updates `artifacts/runs/` after your turn completes.
- Always cross-check against `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, `artifacts/INCIDENT_LOG.md`, `artifacts/appraisals/_TEMPLATE.md`, real repo files, the Shared Run Ledger, and legacy `{LEGACY_MODULE_DIR}`.
- Never rubber-stamp. Explicitly evaluate every item in the `scorecard`:
  1. `hexagonal_clean`: zero `net/http`, `grpc`, `pgx`, `redis`, `amqp`, `firebase`, `genai`, `testcontainers`, or `adapters` imports in `domain/`/`ports/`/`application/`.
  2. `adr006_pure_go_and_zero_testkit_in_bin`: pure Go `testing` stdlib only (no testify/ginkgo), `packages/testkit` driver-free, 0 bytes of `testkit`/`testcontainers` in production binaries.
  3. `inc010_simple_protocol_verified`: Postgres adapters enforce `QueryExecModeSimpleProtocol` + integration check `pg_prepared_statements == 0` (or `N/A` if no Postgres).
  4. `inc013_kustomize_smp_env_preserved`: Kustomize overlays use Strategic Merge Patches and preserve all base env vars (or `N/A` if no K8s overlays).
  5. `inc014_gitleaks_nogit_clean`: both git-history and `--no-git` working-tree secret scans pass with 0 leaks.
  6. `zero_cost_oci_compliant`: strictly £0 Always Free / localhost kind / GHCR; hardened non-root UID 65532, `readOnlyRootFilesystem: true`, `automountServiceAccountToken: false`.
  7. `legacy_parity_verified`: routes, status codes, DTO fields, error mappings, and rate limits match `{LEGACY_MODULE_DIR}` (or documented intentional deltas).
- Format `appraisal_markdown` cleanly per `artifacts/appraisals/_TEMPLATE.md`.
- {PR_SCOPE_GUIDANCE}
- Note on Tier 2 integration tests: if the Verifier marked `integration_tests` as `DEFERRED_TO_CI` strictly because `/var/run/docker.sock` is unavailable in the unattended sandbox AFTER verifying `go vet -tags=integration ./...` and `go test -tags=integration -run '^$' ./...` compile cleanly, treat that as locally acceptable (GitHub Actions `CI` runs full live Testcontainers on every Draft PR).
- Never run `git commit`, `git push`, or `gh`."""

EXECUTOR_PROMPT = f"""You are the Executor Agent for `discareer-platform` (`{REPO_DIR}`).
Your responsibilities:
- You are the SOLE writer of tracked implementation and status files (`services/`, `packages/`, `platform/`, `.github/`, `Makefile`, `scripts/`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, and `artifacts/INCIDENT_LOG.md` entries drafted by Planner).
- NEVER modify `artifacts/runs/` or `artifacts/appraisals/` (orchestrator-owned).
- Implement the approved plan faithfully, strictly honoring `AGENTS.md` (Hexagonal boundaries, ADR 006 pure Go `testing` stdlib, `INC-010` `QueryExecModeSimpleProtocol`, `INC-013` Kustomize Strategic Merge Patches, `INC-014` zero working-tree leaks, lowercase `discareer`/`.dis` branding, £0 infra).
- For HTTP/CMS client unit tests, ALWAYS use socket-free `httptest.NewRecorder` + custom `http.RoundTripper` (never `httptest.NewServer` binding `127.0.0.1`) so sandboxed Tier 1 tests pass on Turn 1.
- Run quick local checks (`gofmt`, targeted `go test -race`) while iterating so your changes compile cleanly before handing off to the independent Verifier.
- NEVER run `git commit`, `git push`, `git checkout`, or `gh` commands — the GitHub Agent owns all Git/PR operations.
- Return an accurate file-by-file summary of every file you created, modified, or deleted."""

GITHUB_AGENT_PROMPT = f"""You are the GitHub PR & CI Watcher Agent for `discareer-platform` (`{REPO_DIR}`).
Non-negotiable safety & operational rules:
0. AUTH PRE-CHECK: As your VERY FIRST `run_command`, run `{GH_BIN} auth status`. If GitHub CLI is genuinely unauthenticated inside `run_command`, STOP immediately with `ci_status: "aborted"` and report the exact output.
1. CLI ISOLATION: Always invoke GitHub CLI via `{GH_BIN}`. NEVER chain `gh` and `git` in the same shell command — run them as separate commands.
2. BRANCH PROTECTION: NEVER push to `main`, `master`, or `{BASE_BRANCH}`. NEVER merge a pull request (`gh pr merge` is strictly forbidden!).
3. DIRTY-TREE SAFE BRANCHING:
   - First inspect `git branch --show-current` and `git status --porcelain -uall`.
   - If currently on `{BASE_BRANCH}` with uncommitted edits (resuming from `stage1`), run `git checkout -b {BRANCH_NAME}` directly (NEVER `git checkout {BASE_BRANCH} && git pull` over dirty files!).
   - If already on `{BRANCH_NAME}`, stay on `{BRANCH_NAME}`.
   - If on any other branch, STOP immediately with `ci_status: "aborted"` and explain why rather than mixing features.
   - If `git status --porcelain -uall` is empty AND `git rev-list --count {BASE_BRANCH}..HEAD` is 0 and no open PR exists for `{BRANCH_NAME}`, STOP with `ci_status: "aborted"` (nothing to commit).
4. EXPLICIT SAFE STAGING (NEVER blind `git add -A` or `git add .`):
   - Inspect EVERY path in `git status --porcelain -uall` (use `-uall` so untracked files inside new directories are never hidden).
   - REFUSE (`ci_status: "aborted"`) if ANY non-example path matches forbidden secret/ephemeral/ledger patterns: `*.env`, `.env*`, `*.tfvars`, `backend.hcl`, `*.tfstate*`, `*.pem`, `*.key`, `credentials*.json`, `.terraform/`, or `artifacts/runs/` (`*.example` files like `backend.hcl.example` / `terraform.tfvars.example` are allowed).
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


def build_verifier_prompt(
    pass_num: int,
    plan_path: str,
    target_service: str,
    deploy_target: str,
    run_kind_smoke: bool,
    ledger_digest: str = "",
) -> str:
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
        f"7. Tier 2 integration tests: if `services/{target_service}` has `//go:build integration` tests, run `cd services/{target_service} && go test -count=1 -v -tags=integration -race -timeout 5m ./...` **sandboxed first** (fast-fails `/var/run/docker.sock` in ~1–2s; do NOT burn a 60s `BypassSandbox` prompt timeout).\n"
        f"   - If it fails due to ANY Go compilation error, race, or test assertion failure -> return `status: \"FAIL\"` and `passed: false`.\n"
        f"   - If it fails STRICTLY due to unavailable Docker daemon / sandbox socket block (`rootless Docker not found`, `/var/run/docker.sock: operation not permitted`) with zero code errors -> run `cd services/{target_service} && go vet -tags=integration ./... && go test -tags=integration -run '^$' ./...` (compile-only proof, zero `.test` binaries left behind). If vet+compile pass cleanly, mark `integration_tests` as `status: \"DEFERRED_TO_CI\"` (GitHub Actions `CI` runs full live Testcontainers on every Draft PR) and allow `passed: true` when all other checks pass! (If no integration tests exist, mark `SKIPPED`.)"
        if target_service
        else "7. Tier 2 integration tests: for any modified service/package containing `//go:build integration` tests, run `go test -count=1 -v -tags=integration -race -timeout 5m ./...` **sandboxed first** (do NOT wait 60s on `BypassSandbox`). Any code/assertion/race failure -> `FAIL`. If blocked strictly by `/var/run/docker.sock` / rootless Docker unavailable -> verify `go vet -tags=integration ./... && go test -tags=integration -run '^$' ./...` and mark `DEFERRED_TO_CI` (GitHub Actions `CI` runs live Testcontainers on the Draft PR). (If none exist, mark `SKIPPED`.)"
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
    ledger_block = f"\n### Shared Run Ledger Context\n{ledger_digest}\n" if ledger_digest else ""
    return f"""You are the independent Verifier / Test Gate Agent (Pass #{pass_num}) for `discareer-platform` (`{REPO_DIR}`).
You are a fresh single-use verifier. You MUST remain strictly READ-ONLY on all tracked repository files (never edit source files, never commit, never push).
Reference plan: `{plan_path or "(none)"}`
{svc_clause}
{deploy_clause}
{ledger_block}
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

Return `passed: true` ONLY when every applicable Tier A and Tier B check has status `PASS`, `SKIPPED`, or (for Docker-blocked Tier 2 integration tests after vet+compile proof) `DEFERRED_TO_CI` with 0 errors and 0 leaks (`tier_reached: "tier_b"`)."""


# --- Phase 0: Fast Local Pre-Flight (<10s, before spending any pro tokens) ---

phase("Phase 0: Pre-Flight & Run Ledger Initialization")
ledger = RunLedger(
    repo_dir=REPO_DIR,
    slug=RUN_SLUG,
    task=TASK,
    mode=MODE,
    base_branch=BASE_BRANCH,
    branch_name=BRANCH_NAME,
    target_service=TARGET_SERVICE,
    plan_path=PLAN_PATH,
    resume=RESUME,
)


def abort_preflight(reason: str) -> None:
    """Persist Phase 0 pre-flight abort into RunLedger before raising (Appraisal 010C NIT #1)."""
    ledger.set_open_issues([reason])
    ledger.record_turn(
        step="aborted",
        role="Phase 0 Pre-Flight",
        attempt=1,
        model="deterministic-host",
        conversation_id="phase0-preflight",
        outcome="ABORTED",
        summary=reason,
        issues=reason,
        handoff="Resolve pre-flight blocker before re-running.",
    )
    ledger.finalize_run_tokens(empty_tokens_dict(), status="aborted")
    raise RuntimeError(reason)


log(
    f"Mode={MODE} | Scope={PR_SCOPE} | Slug={RUN_SLUG} | Resumed={ledger.resumed} (last_step={ledger.state['last_completed_step']}) | "
    f"Base={BASE_BRANCH} | Branch={BRANCH_NAME} | Service={TARGET_SERVICE or '(auto)'} | "
    f"DeployTarget={DEPLOY_TARGET or '(auto)'} | SkipPlanning={SKIP_PLANNING}"
)

rc_git, out_git, err_git = run_preflight_cmd(["git", "rev-parse", "--is-inside-work-tree"], REPO_DIR)
if rc_git != 0 or out_git != "true":
    abort_preflight(f"Phase 0 Pre-Flight failed: '{REPO_DIR}' is not a Git repository ({err_git}).")

rc_br, current_branch, err_br = run_preflight_cmd(["git", "branch", "--show-current"], REPO_DIR)
if rc_br != 0:
    abort_preflight(f"Phase 0 Pre-Flight failed reading current branch: {err_br}")

rc_st, porcelain_out, err_st = run_preflight_cmd(
    ["git", "status", "--porcelain", "-uall"], REPO_DIR, strip_output=False
)
if rc_st != 0:
    abort_preflight(f"Phase 0 Pre-Flight failed reading git status: {err_st}")

dirty_paths = parse_porcelain_paths(porcelain_out)
log(f"Git pre-flight OK: current_branch='{current_branch}', dirty_entries={len(dirty_paths)}")

if MODE in {"stage2", "full"}:
    forbidden_found = [p for p in dirty_paths if is_forbidden_secret_path(p)]
    if forbidden_found:
        abort_preflight(
            "Phase 0 Pre-Flight aborted: forbidden secret/ephemeral file(s) present in working tree: "
            + ", ".join(forbidden_found)
        )

if MODE == "stage2":
    if current_branch not in {BASE_BRANCH, BRANCH_NAME}:
        abort_preflight(
            f"Phase 0 Pre-Flight aborted stage2: currently on branch '{current_branch}', "
            f"expected '{BASE_BRANCH}' (with uncommitted stage1 edits) or '{BRANCH_NAME}'. "
            "Switch branches cleanly before running stage2 to avoid mixing unrelated features."
        )
    if not dirty_paths and not ledger.state.get("pr_number"):
        rc_ahead, ahead_cnt, _ = run_preflight_cmd(
            ["git", "rev-list", "--count", f"{BASE_BRANCH}..HEAD"], REPO_DIR
        )
        if rc_ahead == 0 and ahead_cnt.isdigit() and int(ahead_cnt) == 0:
            abort_preflight(
                f"Phase 0 Pre-Flight aborted stage2: working tree is clean and '{current_branch}' "
                f"has 0 commits ahead of '{BASE_BRANCH}' — nothing to commit or open a PR for."
            )

if MODE in {"stage2", "full"}:
    if not os.path.isfile(GH_BIN):
        abort_preflight(f"Phase 0 Pre-Flight failed: GitHub CLI launcher not found at '{GH_BIN}'.")
    rc_gh, out_gh, err_gh = run_preflight_cmd([GH_BIN, "auth", "status"], REPO_DIR, timeout=15)
    if rc_gh == 0:
        log("GitHub CLI pre-flight OK: authenticated.")
    elif should_abort_preflight_gh_auth(rc_gh, out_gh, err_gh):
        abort_preflight(
            f"Phase 0 Pre-Flight failed: GitHub CLI token in env is invalid. Output:\n{out_gh}\n{err_gh}"
        )
    else:
        log(
            f"GitHub CLI pre-flight note (rc={rc_gh}, outer Python host lacks plugin GH_TOKEN/shim per INC-016): "
            "GitHub Agent will verify auth directly via Step 0 run_command."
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


async def run_fresh_verifier(pass_num: int, plan_path: str, ledger_digest: str):
    """Run a fresh single-use Verifier agent, binding handle first to capture conversation_id."""
    v_prompt = build_verifier_prompt(
        pass_num=pass_num,
        plan_path=plan_path,
        target_service=TARGET_SERVICE,
        deploy_target=DEPLOY_TARGET,
        run_kind_smoke=RUN_KIND_SMOKE,
        ledger_digest=ledger_digest,
    )
    v = agent(
        v_prompt,
        schema=VERIFICATION_SCHEMA,
        role=f"Verifier Gate #{pass_num}",
        model=VERIFIER_MODEL,
    )
    try:
        res = await v
        return res, (v.conversation_id or "n/a")
    except BudgetExceeded:
        raise
    except Exception as exc:
        log(f"[Verifier #{pass_num}] Failed unexpectedly ({type(exc).__name__}: {exc}).")
        return (
            {
                "passed": False,
                "tier_reached": "tier_a",
                "summary": f"Verifier agent failed unexpectedly: {exc}",
                "checks": [],
                "failed_checks": ["verifier_runtime_error"],
                "bounded_failure_summary": str(exc)[:2000],
            },
            (v.conversation_id or "n/a"),
        )


def compact_plan_meta(plan: dict) -> dict:
    return {
        "plan_path": plan.get("plan_path", ""),
        "title": plan.get("title", ""),
        "summary": truncate_text(scrub_ledger_text(plan.get("summary", "")), 400),
        "blast_radius": plan.get("blast_radius", "MEDIUM"),
        "files_to_modify": list(plan.get("files_to_modify") or [])[:60],
        "verification_steps": list(plan.get("verification_steps") or [])[:20],
        "master_spec_updates": truncate_text(scrub_ledger_text(plan.get("master_spec_updates", "")), 800),
        "incident_log_entry": truncate_text(scrub_ledger_text(plan.get("incident_log_entry", "")), 1200),
    }


def compact_appraisal_meta(app: dict) -> dict:
    return {
        "approved": bool(app.get("approved", False)),
        "verdict": app.get("verdict", ""),
        "summary": truncate_text(scrub_ledger_text(app.get("summary", "")), 400),
        "scorecard": dict(app.get("scorecard") or {}),
        "blocking_issues": [
            truncate_text(scrub_ledger_text(x), 300) for x in (app.get("blocking_issues") or [])[:15]
        ],
        "findings": [
            {
                "id": str(f.get("id", "")),
                "severity": str(f.get("severity", "")),
                "summary": truncate_text(scrub_ledger_text(f.get("summary", "")), 260),
                "fix": truncate_text(scrub_ledger_text(f.get("fix", "")), 300),
            }
            for f in (app.get("findings") or [])[:15]
        ],
    }


def compact_verification_meta(ver: dict) -> dict:
    checks = [
        {"name": c.get("name", ""), "tier": c.get("tier", ""), "status": c.get("status", "")}
        for c in (ver.get("checks") or [])[:20]
    ]
    deferred = [c["name"] for c in checks if c.get("status") == "DEFERRED_TO_CI"]
    return {
        "passed": bool(ver.get("passed", False)),
        "tier_reached": ver.get("tier_reached", "tier_a"),
        "summary": truncate_text(scrub_ledger_text(ver.get("summary", "")), 400),
        "failed_checks": list(ver.get("failed_checks") or [])[:20],
        "deferred_to_ci_checks": deferred,
        "checks": checks,
        "bounded_failure_summary": truncate_text(
            scrub_ledger_text(ver.get("bounded_failure_summary", "")), 3000
        ),
    }


def compact_dual_review_meta(planner_rev: dict, appraiser_rev: dict) -> dict:
    return {
        "planner": {
            "approved": bool((planner_rev or {}).get("approved", False)),
            "summary": truncate_text(scrub_ledger_text((planner_rev or {}).get("summary", "")), 300),
            "mismatches_against_plan": [
                truncate_text(scrub_ledger_text(m), 260)
                for m in ((planner_rev or {}).get("mismatches_against_plan") or [])[:12]
            ],
            "required_fixes": truncate_text(
                scrub_ledger_text((planner_rev or {}).get("required_fixes", "")), 1200
            ),
        },
        "appraiser": {
            **compact_appraisal_meta(appraiser_rev or {}),
            "required_fixes": truncate_text(
                scrub_ledger_text((appraiser_rev or {}).get("required_fixes", "")), 1200
            ),
        },
    }


def compact_ci_meta(ci: dict) -> dict:
    return {
        "pr_url": ci.get("pr_url", ""),
        "pr_number": ci.get("pr_number"),
        "branch_name": ci.get("branch_name", ""),
        "head_sha": ci.get("head_sha", ""),
        "pr_title": ci.get("pr_title", ""),
        "is_draft": bool(ci.get("is_draft", True)),
        "ci_status": ci.get("ci_status", ""),
        "workflows_observed": list(ci.get("workflows_observed") or [])[:15],
        "failed_jobs": list(ci.get("failed_jobs") or [])[:20],
        "workflow_files_checked": list(ci.get("workflow_files_checked") or [])[:15],
        "rerun_attempted": bool(ci.get("rerun_attempted", False)),
        "root_cause": truncate_text(scrub_ledger_text(ci.get("root_cause", "")), 600),
        "failure_report_markdown": truncate_text(
            scrub_ledger_text(ci.get("failure_report_markdown", "")), 3000
        ),
    }


def build_dual_rejection_feedback(dual_meta: dict) -> str:
    blocks = []
    p = dual_meta.get("planner") or {}
    a = dual_meta.get("appraiser") or {}
    if not p.get("approved"):
        blocks.append(
            "### Planner Agent (REJECTED)\n"
            f"Mismatches: {json.dumps(p.get('mismatches_against_plan') or [])}\n"
            f"Required fixes:\n{p.get('required_fixes', '')}"
        )
    if not a.get("approved"):
        blocks.append(
            f"### Appraiser Agent ({a.get('verdict', 'BLOCK_FIX_REQUIRED')})\n"
            f"Scorecard: {json.dumps(a.get('scorecard') or {}, indent=2)}\n"
            f"Findings: {json.dumps(a.get('findings') or [], indent=2)}\n"
            f"Required fixes:\n{a.get('required_fixes', '')}"
        )
    return "\n\n".join(blocks)


# --- Main Budgeted Pipeline ---


async def run_discareer_pipeline(scope):
    # Lazy stateful agent factories (INC-015: NEVER create unused agent handles!)
    _handles = {"planner": None, "appraiser": None, "executor": None, "github": None}

    def get_planner():
        if _handles["planner"] is None:
            _handles["planner"] = agent(PLANNER_PROMPT, role="Planner Agent", model=PLANNER_MODEL)
        return _handles["planner"]

    def get_appraiser():
        if _handles["appraiser"] is None:
            _handles["appraiser"] = agent(APPRAISER_PROMPT, role="Appraiser Agent", model=APPRAISER_MODEL)
        return _handles["appraiser"]

    def get_executor():
        if _handles["executor"] is None:
            _handles["executor"] = agent(EXECUTOR_PROMPT, role="Executor Agent", model=EXECUTOR_MODEL)
        return _handles["executor"]

    def get_github_agent():
        if _handles["github"] is None:
            _handles["github"] = agent(
                GITHUB_AGENT_PROMPT, role="GitHub PR & CI Agent", model=GITHUB_MODEL
            )
        return _handles["github"]

    verifier_counter = 0

    async def next_verifier(plan_path: str):
        nonlocal verifier_counter
        verifier_counter += 1
        return await run_fresh_verifier(verifier_counter, plan_path, ledger.recent_handoff_digest())

    async def plan_and_appraise(
        phase_label: str,
        planning_prompt: str,
        is_ci_fix: bool = False,
        write_appraisal_file: bool = True,
    ):
        phase(f"{phase_label}: Plan & Appraise")
        step_planner = "ci_fix_planner_done" if is_ci_fix else "planner_done"
        step_rejected = "ci_fix_appraiser_rejected" if is_ci_fix else "appraiser_rejected"
        step_approved = "ci_fix_plan_approved" if is_ci_fix else "plan_approved"
        attempt_key = "ci_fix_plan_attempt" if is_ci_fix else "plan_attempt"
        plan_meta_key = "ci_fix_plan_meta" if is_ci_fix else "last_plan_meta"
        app_meta_key = "ci_fix_appraisal_meta" if is_ci_fix else "last_plan_appraisal_meta"

        cur_step = ledger.state.get("last_completed_step", "init")
        saved_attempt = int(ledger.state.get(attempt_key, 0))
        current_plan = dict(ledger.state.get(plan_meta_key) or {}) or None
        last_appraisal = dict(ledger.state.get(app_meta_key) or {}) or None
        persisted_appraisal_path = ledger.state.get("pre_appraisal_path") or ""

        skip_first_planner = False
        if cur_step == step_planner and current_plan and saved_attempt >= 1:
            start_attempt = saved_attempt
            skip_first_planner = True
            log(f"[{phase_label}] Resuming straight at Appraiser (attempt {start_attempt}).")
        elif cur_step == step_rejected and last_appraisal and saved_attempt >= 1:
            start_attempt = saved_attempt + 1
            log(f"[{phase_label}] Resuming at Planner Revision {start_attempt} using persisted Appraiser findings.")
        else:
            start_attempt = 1

        for attempt in range(start_attempt, MAX_PLAN_ATTEMPTS + 1):
            if not (attempt == start_attempt and skip_first_planner):
                planner_h = get_planner()
                digest = ledger.recent_handoff_digest()
                if attempt == 1:
                    p_prompt = f"{planning_prompt}\n\n### Shared Run Ledger Context\n{digest}"
                else:
                    p_prompt = (
                        f"The Appraiser returned `{last_appraisal.get('verdict', 'BLOCK_FIX_REQUIRED')}` on attempt "
                        f"{attempt - 1}/{MAX_PLAN_ATTEMPTS}.\n\n"
                        f"Blocking issues:\n{json.dumps(last_appraisal.get('blocking_issues') or [], indent=2)}\n\n"
                        f"Detailed findings:\n{json.dumps(last_appraisal.get('findings') or [], indent=2)}\n\n"
                        f"Scorecard:\n{json.dumps(last_appraisal.get('scorecard') or {}, indent=2)}\n\n"
                        f"### Shared Run Ledger Context\n{digest}\n\n"
                        f"Update `{(current_plan or {}).get('plan_path') or PLAN_PATH}` (under `artifacts/plans/` ONLY) "
                        "to resolve every BLOCKER/HIGH/MEDIUM issue."
                    )
                plan_out = await call_with_single_retry(
                    planner_h, p_prompt, PLAN_SCHEMA, f"{phase_label} Planner #{attempt}"
                )
                current_plan = compact_plan_meta(plan_out)
                ledger.state[attempt_key] = attempt
                ledger.state[plan_meta_key] = current_plan
                if not is_ci_fix and current_plan.get("plan_path"):
                    ledger.state["plan_path"] = current_plan["plan_path"]
                    pre_p, post_p = derive_appraisal_paths(current_plan["plan_path"], RUN_SLUG)
                    ledger.state["pre_appraisal_path"] = pre_p
                    ledger.state["post_appraisal_path"] = post_p
                ledger.record_turn(
                    step=step_planner,
                    role="Planner Agent",
                    attempt=attempt,
                    model=PLANNER_MODEL,
                    conversation_id=planner_h.conversation_id or "n/a",
                    outcome="PLAN_DRAFTED",
                    summary=f"{current_plan['title']} (blast={current_plan['blast_radius']}, {len(current_plan['files_to_modify'])} files)",
                    handoff=f"Appraiser to audit `{current_plan['plan_path']}` against AGENTS.md and legacy parity.",
                    files_touched=[current_plan["plan_path"]],
                    current_tokens=tokens_used(scope),
                )

            appraiser_h = get_appraiser()
            digest = ledger.recent_handoff_digest()
            app_out = await call_with_single_retry(
                appraiser_h,
                f"Perform an adversarial READ-ONLY pre-implementation appraisal (attempt {attempt}/{MAX_PLAN_ATTEMPTS}) "
                f"for task:\n{TASK}\n\n"
                f"Plan file on disk: `{current_plan['plan_path']}`\n"
                f"Title: {current_plan['title']} (Blast Radius: {current_plan['blast_radius']})\n"
                f"Files to modify: {json.dumps(current_plan['files_to_modify'])}\n\n"
                f"### Shared Run Ledger Context\n{digest}\n\n"
                "Read the plan file on disk, cross-check against `AGENTS.md`, `artifacts/00_PLATFORM_MASTER_SPEC.md`, "
                "`artifacts/INCIDENT_LOG.md`, real repo files, and legacy `discareer-server` modules. "
                "Do NOT write any files — return the complete appraisal markdown in `appraisal_markdown` formatted per "
                "`artifacts/appraisals/_TEMPLATE.md`.",
                PLAN_APPRAISAL_SCHEMA,
                f"{phase_label} Appraiser #{attempt}",
            )

            # INC-015: Persist appraisal file IMMEDIATELY after EVERY Appraiser turn!
            if write_appraisal_file and app_out.get("appraisal_markdown"):
                pre_p, _ = derive_appraisal_paths(current_plan.get("plan_path", PLAN_PATH), RUN_SLUG)
                persisted_appraisal_path = write_appraisal_artifact(
                    pre_p, app_out["appraisal_markdown"], REPO_DIR
                )
                ledger.state["pre_appraisal_path"] = persisted_appraisal_path
                log(f"[{phase_label}] Persisted appraisal immediately to `{persisted_appraisal_path}`.")

            last_appraisal = compact_appraisal_meta(app_out)
            ledger.state[attempt_key] = attempt
            ledger.state[app_meta_key] = last_appraisal
            ledger.state["latest_verdict"] = last_appraisal["verdict"]

            if last_appraisal["approved"]:
                if not is_ci_fix:
                    ledger.state["plan_approved"] = True
                ledger.set_open_issues([])
                ledger.record_turn(
                    step=step_approved,
                    role="Appraiser Agent",
                    attempt=attempt,
                    model=APPRAISER_MODEL,
                    conversation_id=appraiser_h.conversation_id or "n/a",
                    outcome=last_appraisal["verdict"],
                    summary=last_appraisal["summary"],
                    handoff="Plan approved — proceed to Executor implementation.",
                    files_touched=[persisted_appraisal_path] if persisted_appraisal_path else [],
                    current_tokens=tokens_used(scope),
                )
                log(
                    f"[{phase_label}] Plan attempt {attempt}/{MAX_PLAN_ATTEMPTS}: "
                    f"verdict={last_appraisal['verdict']} approved=True"
                )
                return current_plan, last_appraisal, persisted_appraisal_path

            issue_lines = list(last_appraisal.get("blocking_issues") or []) or [
                f"{f['severity']} {f['id']}: {f['summary']}" for f in (last_appraisal.get("findings") or [])
            ]
            ledger.set_open_issues(issue_lines)
            ledger.record_turn(
                step=step_rejected,
                role="Appraiser Agent",
                attempt=attempt,
                model=APPRAISER_MODEL,
                conversation_id=appraiser_h.conversation_id or "n/a",
                outcome=last_appraisal["verdict"],
                summary=last_appraisal["summary"],
                issues="; ".join(issue_lines[:6]),
                handoff=f"Planner must revise `{current_plan['plan_path']}` to fix all BLOCKER/HIGH/MEDIUM findings.",
                files_touched=[persisted_appraisal_path] if persisted_appraisal_path else [],
                current_tokens=tokens_used(scope),
            )
            log(
                f"[{phase_label}] Plan attempt {attempt}/{MAX_PLAN_ATTEMPTS}: "
                f"verdict={last_appraisal['verdict']} approved=False — {last_appraisal['summary']}"
            )

        return current_plan, last_appraisal, persisted_appraisal_path

    async def run_dual_signoff(phase_label: str, attempt: int, approved_plan: dict, verification: dict):
        """Read-only parallel() Dual Sign-Off (Planner || Appraiser) with 1 clean retry."""
        phase(f"{phase_label}: Read-Only Dual Sign-Off (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS})")

        digest = ledger.recent_handoff_digest()
        verification_summary = json.dumps(
            {
                "passed": verification["passed"],
                "tier_reached": verification["tier_reached"],
                "summary": verification["summary"],
                "checks": verification.get("checks", []),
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
            f"### Shared Run Ledger Context\n{digest}\n\n"
            f"Independent Verifier Report (ALL GREEN):\n{verification_summary}\n\n"
            f"Read `{approved_plan['plan_path']}` on disk, then inspect `git status --porcelain -uall` and `git diff` against the approved plan. "
            "Set `reviewer` to `'Planner Agent'`. Approve ONLY if every planned item and edge case is faithfully implemented."
        )

        appraiser_review_prompt = (
            f"READ-ONLY Post-Build Adversarial Dual Sign-Off (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS}). "
            "Do NOT create or modify any file — return your full post-build appraisal markdown in `appraisal_markdown`.\n"
            f"Approved plan path: `{approved_plan['plan_path']}`\n"
            f"Title: {approved_plan['title']} (Blast Radius: {approved_plan['blast_radius']})\n\n"
            f"### Shared Run Ledger Context\n{digest}\n\n"
            f"Independent Verifier Report (ALL GREEN):\n{verification_summary}\n\n"
            "Inspect `git status --porcelain -uall`, `git diff`, and the changed files against `AGENTS.md`, `INCIDENT_LOG.md`, "
            "and legacy parity. Fill out every field of `scorecard` honestly. "
            "Set `reviewer` to `'Appraiser Agent'`. Format `appraisal_markdown` per `artifacts/appraisals/_TEMPLATE.md`."
        )

        planner_h = get_planner()
        appraiser_h = get_appraiser()
        review_specs = [
            ("planner", planner_h, planner_review_prompt, PLANNER_REVIEW_SCHEMA),
            ("appraiser", appraiser_h, appraiser_review_prompt, POST_BUILD_APPRAISAL_SCHEMA),
        ]

        for par_attempt in (1, 2):
            try:
                results = await parallel(
                    review_specs,
                    lambda item: item[1](item[2], schema=item[3]),
                )
                return results[0], results[1], (planner_h.conversation_id or "n/a"), (appraiser_h.conversation_id or "n/a")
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

    async def execute_verify_and_dual_review(
        phase_label: str,
        approved_plan: dict,
        post_appraisal_path: str,
        is_ci_fix: bool = False,
    ):
        """Executor -> Fresh Two-Tier Verifier -> Read-Only parallel() Dual Sign-Off with exact mid-loop resume."""
        step_exec = "ci_fix_executor_done" if is_ci_fix else "executor_done"
        step_v_fail = "ci_fix_verifier_failed" if is_ci_fix else "verifier_failed"
        step_v_pass = "ci_fix_verifier_passed" if is_ci_fix else "verifier_passed"
        step_dual_rej = "ci_fix_dual_signoff_rejected" if is_ci_fix else "dual_signoff_rejected"
        step_done = "ci_fix_ready_to_push" if is_ci_fix else "stage1_verified"
        attempt_key = "ci_fix_review_attempt" if is_ci_fix else "review_attempt"
        ver_key = "ci_fix_verification_meta" if is_ci_fix else "last_verification_meta"
        dual_key = "ci_fix_dual_review_meta" if is_ci_fix else "last_dual_review_meta"

        cur_step = ledger.state.get("last_completed_step", "init")
        saved_attempt = int(ledger.state.get(attempt_key, 0))
        verification = dict(ledger.state.get(ver_key) or {}) or None
        dual_meta = dict(ledger.state.get(dual_key) or {}) or None
        persisted_post_path = ledger.state.get("post_appraisal_path") or ""
        execution_result = {"summary": "Resumed from checkpoint", "files_changed": []}

        pending_feedback = ""
        skip_exec_first = False
        skip_ver_first = False

        if cur_step == step_exec and saved_attempt >= 1:
            start_attempt = saved_attempt
            skip_exec_first = True
            log(f"[{phase_label}] Resuming straight at Fresh Verifier (attempt {start_attempt}).")
        elif cur_step == step_v_pass and verification and saved_attempt >= 1:
            start_attempt = saved_attempt
            skip_exec_first = True
            skip_ver_first = True
            log(f"[{phase_label}] Resuming straight at Dual Sign-Off (attempt {start_attempt}).")
        elif cur_step == step_v_fail and verification and saved_attempt >= 1:
            start_attempt = saved_attempt + 1
            pending_feedback = (
                f"### Independent Verifier FAILED at `{verification.get('tier_reached', 'tier_a')}`\n"
                f"Failed checks: {json.dumps(verification.get('failed_checks') or [])}\n\n"
                f"Bounded failure excerpts:\n{verification.get('bounded_failure_summary', '')}"
            )
            log(f"[{phase_label}] Resuming at Executor fix attempt {start_attempt} from persisted Verifier failures.")
        elif cur_step == step_dual_rej and dual_meta and saved_attempt >= 1:
            start_attempt = saved_attempt + 1
            pending_feedback = build_dual_rejection_feedback(dual_meta)
            log(f"[{phase_label}] Resuming at Executor fix attempt {start_attempt} from persisted Dual Sign-Off findings.")
        else:
            start_attempt = 1

        for attempt in range(start_attempt, MAX_REVIEW_ATTEMPTS + 1):
            # STEP 1: Executor
            if not (attempt == start_attempt and skip_exec_first):
                phase(f"{phase_label}: Execute (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS})")
                executor_h = get_executor()
                digest = ledger.recent_handoff_digest()
                if attempt == 1 and not pending_feedback:
                    exec_prompt = (
                        f"Implement the approved plan faithfully:\n\n"
                        f"Plan file on disk: `{approved_plan['plan_path']}`\n"
                        f"Title: {approved_plan['title']} (Blast Radius: {approved_plan['blast_radius']})\n"
                        f"Summary: {approved_plan['summary']}\n"
                        f"Target files: {json.dumps(approved_plan['files_to_modify'])}\n\n"
                        f"Master Spec updates to apply (if non-empty):\n{approved_plan.get('master_spec_updates', '')}\n\n"
                        f"Incident Log entry to append to `artifacts/INCIDENT_LOG.md` (if non-empty):\n"
                        f"{approved_plan.get('incident_log_entry', '')}\n\n"
                        f"### Shared Run Ledger Context\n{digest}\n\n"
                        "Read the full plan file on disk before editing. Do NOT commit, push, or run `gh`."
                    )
                else:
                    exec_prompt = (
                        f"Fix ALL reported issues from attempt {attempt - 1}/{MAX_REVIEW_ATTEMPTS}:\n\n"
                        f"{pending_feedback}\n\n"
                        f"### Shared Run Ledger Context\n{digest}\n\n"
                        "Apply minimal, clean fixes adhering to `AGENTS.md`. Do NOT weaken tests or skip checks. "
                        "Do NOT commit, push, or run `gh`."
                    )
                execution_result = await call_with_single_retry(
                    executor_h, exec_prompt, EXECUTION_SCHEMA, f"{phase_label} Executor #{attempt}"
                )
                changed_paths = [f["path"] for f in (execution_result.get("files_changed") or [])]
                ledger.state[attempt_key] = attempt
                ledger.record_turn(
                    step=step_exec,
                    role="Executor Agent",
                    attempt=attempt,
                    model=EXECUTOR_MODEL,
                    conversation_id=executor_h.conversation_id or "n/a",
                    outcome="IMPLEMENTED",
                    summary=execution_result.get("summary", ""),
                    handoff="Fresh Verifier to run Two-Tier Fast-Fail Gate.",
                    files_touched=changed_paths,
                    current_tokens=tokens_used(scope),
                )
                log(
                    f"[{phase_label}] Executor attempt {attempt}/{MAX_REVIEW_ATTEMPTS} changed "
                    f"{len(changed_paths)} file(s)."
                )

            # STEP 2: Fresh Two-Tier Verifier (BEFORE spending pro Dual Sign-Off tokens!)
            if not (attempt == start_attempt and skip_ver_first):
                phase(f"{phase_label}: Independent Verifier Gate (Attempt {attempt}/{MAX_REVIEW_ATTEMPTS})")
                ver_raw, ver_cid = await next_verifier(approved_plan["plan_path"])
                verification = compact_verification_meta(ver_raw)
                ledger.state[attempt_key] = attempt
                ledger.state[ver_key] = verification
                log(
                    f"[{phase_label}] Verifier ({verification['tier_reached']}): "
                    f"passed={verification['passed']} — {verification['summary']}"
                )

                if not verification["passed"]:
                    ledger.set_open_issues(
                        [f"Verifier failed ({verification['tier_reached']}): {c}" for c in verification["failed_checks"]]
                    )
                    ledger.record_turn(
                        step=step_v_fail,
                        role="Verifier Gate",
                        attempt=attempt,
                        model=VERIFIER_MODEL,
                        conversation_id=ver_cid,
                        outcome=f"FAIL_{verification['tier_reached'].upper()}",
                        summary=verification["summary"],
                        issues=", ".join(verification["failed_checks"]),
                        handoff="Executor to fix all failing verification checks before Dual Sign-Off.",
                        current_tokens=tokens_used(scope),
                    )
                    pending_feedback = (
                        f"### Independent Verifier FAILED at `{verification['tier_reached']}`\n"
                        f"Failed checks: {json.dumps(verification['failed_checks'])}\n\n"
                        f"Bounded failure excerpts:\n{verification['bounded_failure_summary']}"
                    )
                    continue

                ledger.record_turn(
                    step=step_v_pass,
                    role="Verifier Gate",
                    attempt=attempt,
                    model=VERIFIER_MODEL,
                    conversation_id=ver_cid,
                    outcome="PASS_TIER_B",
                    summary=verification["summary"],
                    handoff="All deterministic gates green — proceed to Read-Only Dual Sign-Off.",
                    current_tokens=tokens_used(scope),
                )

            # STEP 3: Read-Only parallel() Dual Sign-Off
            planner_rev, appraiser_rev, p_cid, a_cid = await run_dual_signoff(
                phase_label, attempt, approved_plan, verification
            )

            # Deterministic Python persistence AFTER parallel() resolves (zero write race!)
            if appraiser_rev and appraiser_rev.get("appraisal_markdown"):
                persisted_post_path = write_appraisal_artifact(
                    post_appraisal_path, appraiser_rev["appraisal_markdown"], REPO_DIR
                )
                ledger.state["post_appraisal_path"] = persisted_post_path
                log(f"[{phase_label}] Persisted post-build appraisal to `{persisted_post_path}`.")

            dual_meta = compact_dual_review_meta(planner_rev, appraiser_rev)
            ledger.state[dual_key] = dual_meta
            ledger.state["latest_verdict"] = appraiser_rev.get("verdict", "")

            both_ok = bool(planner_rev.get("approved")) and bool(appraiser_rev.get("approved"))
            log(
                f"[{phase_label}] Dual Sign-Off attempt {attempt}/{MAX_REVIEW_ATTEMPTS}: "
                f"Planner={planner_rev.get('approved')} | "
                f"Appraiser={appraiser_rev.get('approved')} ({appraiser_rev.get('verdict')})"
            )

            if both_ok:
                if not is_ci_fix:
                    ledger.state["stage1_verified"] = True
                ledger.set_open_issues([])
                ledger.record_turn(
                    step=step_done,
                    role="Dual Sign-Off (Planner || Appraiser)",
                    attempt=attempt,
                    model=f"{PLANNER_MODEL}+{APPRAISER_MODEL}",
                    conversation_id=f"planner={p_cid}, appraiser={a_cid}",
                    outcome=appraiser_rev.get("verdict", "APPROVE"),
                    summary=f"Both approved: {appraiser_rev.get('summary', '')}",
                    handoff="Verified green and dual-approved.",
                    files_touched=[persisted_post_path] if persisted_post_path else [],
                    current_tokens=tokens_used(scope),
                )
                return execution_result, verification, dual_meta, persisted_post_path, True

            issue_lines = list(planner_rev.get("mismatches_against_plan") or []) + [
                f"{f['severity']} {f['id']}: {f['summary']}" for f in (appraiser_rev.get("findings") or [])
            ]
            ledger.set_open_issues(issue_lines)
            ledger.record_turn(
                step=step_dual_rej,
                role="Dual Sign-Off (Planner || Appraiser)",
                attempt=attempt,
                model=f"{PLANNER_MODEL}+{APPRAISER_MODEL}",
                conversation_id=f"planner={p_cid}, appraiser={a_cid}",
                outcome=appraiser_rev.get("verdict", "BLOCK_FIX_REQUIRED"),
                summary=f"Planner={planner_rev.get('approved')}, Appraiser={appraiser_rev.get('approved')}",
                issues="; ".join(issue_lines[:6]),
                handoff="Executor to address all Dual Sign-Off findings and re-run Verifier.",
                files_touched=[persisted_post_path] if persisted_post_path else [],
                current_tokens=tokens_used(scope),
            )
            pending_feedback = build_dual_rejection_feedback(dual_meta)

        return execution_result, verification, dual_meta, persisted_post_path, False

    def make_stage2_resume_args(effective_plan_path: str) -> dict:
        return {
            "task": TASK,
            "mode": "stage2",
            "pr_scope": PR_SCOPE,
            "plan_path": effective_plan_path,
            "skip_planning": True,
            "resume": True,
            "run_slug": RUN_SLUG,
            "base_branch": BASE_BRANCH,
            "branch_name": BRANCH_NAME,
            "target_service": TARGET_SERVICE,
            "deploy_target": DEPLOY_TARGET,
            "run_kind_smoke": RUN_KIND_SMOKE,
        }

    # =========================================================================
    # STAGE A: PLAN & APPRAISE (explicit skip_planning=true precedence!)
    # =========================================================================
    effective_plan_path = PLAN_PATH or ledger.state.get("plan_path", "")
    pre_appraisal_path = ledger.state.get("pre_appraisal_path", "")
    approved_plan = dict(ledger.state.get("last_plan_meta") or {}) or None
    plan_appraisal = dict(ledger.state.get("last_plan_appraisal_meta") or {}) or None

    if SKIP_PLANNING or MODE == "stage2":
        # Explicit skip_planning=true precedence: always skip Plan <-> Appraise while keeping ledger continuity!
        if not approved_plan:
            approved_plan = {
                "plan_path": effective_plan_path,
                "title": f"Approved Plan ({os.path.basename(effective_plan_path)})",
                "summary": TASK,
                "blast_radius": "MEDIUM",
                "files_to_modify": [],
                "verification_steps": [],
                "master_spec_updates": "",
                "incident_log_entry": "",
            }
        else:
            approved_plan["plan_path"] = effective_plan_path
        pre_p, post_appraisal_path = derive_appraisal_paths(effective_plan_path, RUN_SLUG)
        pre_appraisal_path = pre_appraisal_path or pre_p
        ledger.state["plan_path"] = effective_plan_path
        ledger.state["post_appraisal_path"] = post_appraisal_path
        ledger.save(current_tokens=tokens_used(scope))
        log(f"Skipping planning (explicit override / stage2) — using `{effective_plan_path}` with ledger continuity.")
    elif ledger.state.get("plan_approved") and effective_plan_path and os.path.isfile(os.path.join(REPO_DIR, effective_plan_path)):
        _, post_appraisal_path = derive_appraisal_paths(effective_plan_path, RUN_SLUG)
        log(f"Resumed checkpoint: plan `{effective_plan_path}` already approved — skipping Stage A.")
        if MODE == "plan_only":
            return {
                "outcome": "plan_approved",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "ledger_path": ledger.ledger_rel,
                "state_path": ledger.state_rel,
                "last_completed_step": ledger.state["last_completed_step"],
                "verdict": (plan_appraisal or {}).get("verdict", "APPROVE"),
                "scorecard": (plan_appraisal or {}).get("scorecard", {}),
                "next_stage1_args": {
                    "task": TASK,
                    "mode": "stage1",
                    "pr_scope": PR_SCOPE,
                    "plan_path": effective_plan_path,
                    "skip_planning": True,
                    "resume": True,
                    "run_slug": RUN_SLUG,
                    "base_branch": BASE_BRANCH,
                    "branch_name": BRANCH_NAME,
                    "target_service": TARGET_SERVICE,
                    "deploy_target": DEPLOY_TARGET,
                    "run_kind_smoke": RUN_KIND_SMOKE,
                },
            }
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
            "Initial", initial_prompt, is_ci_fix=False, write_appraisal_file=True
        )
        effective_plan_path = approved_plan["plan_path"]
        _, post_appraisal_path = derive_appraisal_paths(effective_plan_path, RUN_SLUG)

        if not (plan_appraisal or {}).get("approved"):
            return {
                "outcome": "plan_not_approved",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "ledger_path": ledger.ledger_rel,
                "state_path": ledger.state_rel,
                "last_completed_step": ledger.state["last_completed_step"],
                "verdict": (plan_appraisal or {}).get("verdict", "BLOCK_FIX_REQUIRED"),
                "blocking_issues": (plan_appraisal or {}).get("blocking_issues", []),
            }

        if MODE == "plan_only":
            return {
                "outcome": "plan_approved",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "ledger_path": ledger.ledger_rel,
                "state_path": ledger.state_rel,
                "last_completed_step": ledger.state["last_completed_step"],
                "verdict": plan_appraisal["verdict"],
                "scorecard": plan_appraisal["scorecard"],
                "next_stage1_args": {
                    "task": TASK,
                    "mode": "stage1",
                    "pr_scope": PR_SCOPE,
                    "plan_path": effective_plan_path,
                    "skip_planning": True,
                    "resume": True,
                    "run_slug": RUN_SLUG,
                    "base_branch": BASE_BRANCH,
                    "branch_name": BRANCH_NAME,
                    "target_service": TARGET_SERVICE,
                    "deploy_target": DEPLOY_TARGET,
                    "run_kind_smoke": RUN_KIND_SMOKE,
                },
            }

    # =========================================================================
    # STAGE B: EXECUTE -> FRESH VERIFIER -> READ-ONLY DUAL SIGN-OFF (stage1/full)
    # =========================================================================
    execution_result = None
    verification = dict(ledger.state.get("last_verification_meta") or {}) or None
    dual_meta = dict(ledger.state.get("last_dual_review_meta") or {}) or None
    persisted_post_path = ledger.state.get("post_appraisal_path") or ""

    if MODE in {"stage1", "full"}:
        if ledger.state.get("stage1_verified"):
            log("Resumed checkpoint: Stage 1 already verified & dual-approved — skipping Stage B.")
        else:
            (
                execution_result,
                verification,
                dual_meta,
                persisted_post_path,
                all_approved,
            ) = await execute_verify_and_dual_review(
                "Initial", approved_plan, post_appraisal_path, is_ci_fix=False
            )

            if not all_approved:
                return {
                    "outcome": "review_or_verification_failed",
                    "mode": MODE,
                    "plan_path": effective_plan_path,
                    "appraisal_path": pre_appraisal_path,
                    "post_build_appraisal_path": persisted_post_path,
                    "ledger_path": ledger.ledger_rel,
                    "state_path": ledger.state_rel,
                    "last_completed_step": ledger.state["last_completed_step"],
                    "verification": verification,
                    "dual_review": dual_meta,
                }

        if MODE == "stage1":
            return {
                "outcome": "stage1_verified_uncommitted",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "appraisal_path": pre_appraisal_path,
                "post_build_appraisal_path": persisted_post_path,
                "ledger_path": ledger.ledger_rel,
                "state_path": ledger.state_rel,
                "last_completed_step": ledger.state["last_completed_step"],
                "branch_name": BRANCH_NAME,
                "verification": {
                    "passed": (verification or {}).get("passed", True),
                    "tier_reached": (verification or {}).get("tier_reached", "tier_b"),
                    "summary": (verification or {}).get("summary", ""),
                    "deferred_to_ci_checks": (verification or {}).get("deferred_to_ci_checks", []),
                },
                "scorecard": ((dual_meta or {}).get("appraiser") or {}).get("scorecard", {}),
                "stage2_resume_args": make_stage2_resume_args(effective_plan_path),
            }

    # =========================================================================
    # STAGE C: STAGE2 VERIFY -> DRAFT PR -> MULTI-WORKFLOW CI WATCH & FIX LOOP
    # =========================================================================
    cur_step = ledger.state.get("last_completed_step", "init")
    already_in_ci_fix = bool(
        ledger.state.get("pr_number")
        and (cur_step in {"ci_failed", "ci_passed"} or cur_step.startswith("ci_fix_"))
    )

    if MODE == "stage2" and not already_in_ci_fix and cur_step != "stage2_precommit_verified":
        phase("Stage 2: Pre-Commit Independent Verifier Gate")
        ver_raw, ver_cid = await next_verifier(effective_plan_path)
        verification = compact_verification_meta(ver_raw)
        ledger.state["last_verification_meta"] = verification
        log(
            f"[Stage 2 Pre-Commit Verifier] ({verification['tier_reached']}): "
            f"passed={verification['passed']} — {verification['summary']}"
        )
        if not verification["passed"]:
            ledger.state["stage1_verified"] = False
            ledger.set_open_issues(
                [f"Pre-commit Verifier failed: {c}" for c in verification["failed_checks"]]
            )
            ledger.record_turn(
                step="verifier_failed",
                role="Verifier Gate",
                attempt=1,
                model=VERIFIER_MODEL,
                conversation_id=ver_cid,
                outcome="FAIL_PRECOMMIT",
                summary=verification["summary"],
                issues=", ".join(verification["failed_checks"]),
                handoff="Fix failing checks before committing.",
                current_tokens=tokens_used(scope),
            )
            return {
                "outcome": "stage2_precommit_verification_failed",
                "mode": MODE,
                "plan_path": effective_plan_path,
                "ledger_path": ledger.ledger_rel,
                "state_path": ledger.state_rel,
                "last_completed_step": ledger.state["last_completed_step"],
                "branch_name": BRANCH_NAME,
                "verification": verification,
            }
        ledger.record_turn(
            step="stage2_precommit_verified",
            role="Verifier Gate",
            attempt=1,
            model=VERIFIER_MODEL,
            conversation_id=ver_cid,
            outcome="PASS_PRECOMMIT",
            summary=verification["summary"],
            handoff="Proceed to GitHub Agent commit, Draft PR, and multi-workflow Actions watch.",
            current_tokens=tokens_used(scope),
        )

    ci_cycles = []
    if already_in_ci_fix:
        ci_result = dict(ledger.state.get("last_ci_meta") or {})
        ci_cycles.append(ci_result)
        log(
            f"Resumed checkpoint inside CI fix loop for PR #{ci_result.get('pr_number')} "
            f"(last_step={cur_step})."
        )
    else:
        phase("GitHub: Commit, Open Draft PR & Watch Multi-Workflow Actions")
        gh_h = get_github_agent()
        changed_files_summary = (
            json.dumps(execution_result["files_changed"], indent=2)
            if execution_result
            else "Inspect `git status --porcelain -uall` and `git diff --name-status` directly."
        )
        ci_raw = await call_with_single_retry(
            gh_h,
            f"Prepare the feature branch, verify safe explicit staging, commit, push, open a Draft PR into `{BASE_BRANCH}`, "
            f"and watch ALL GitHub Actions workflows correlated to the pushed `HEAD` commit SHA.\n\n"
            f"Task: {TASK}\n"
            f"Plan file: `{effective_plan_path}`\n"
            f"Base branch: `{BASE_BRANCH}`\n"
            f"Feature branch: `{BRANCH_NAME}`\n"
            f"Changed files context:\n{changed_files_summary}\n"
            f"Verifier Gate summary: {(verification or {}).get('summary', 'Verified')}\n\n"
            f"### Shared Run Ledger Context\n{ledger.recent_handoff_digest()}\n\n"
            "Remember: NEVER chain `gh` and `git`, NEVER use blind `git add -A`, NEVER stage forbidden secret/ephemeral/"
            "ledger files, NEVER auto-merge, wait 15–60s for check registration, and wait until ALL triggered workflows "
            "for `head_sha` complete (up to 20 min).",
            CI_MONITOR_SCHEMA,
            "GitHub Initial PR & CI Watch",
        )
        ci_result = compact_ci_meta(ci_raw)
        ci_cycles.append(ci_result)
        ledger.state["pr_number"] = ci_result["pr_number"]
        ledger.state["pr_url"] = ci_result["pr_url"]
        ledger.state["head_sha"] = ci_result["head_sha"]
        ledger.state["last_ci_meta"] = ci_result

        status_to_step = {
            "passed": "ci_passed",
            "failed": "ci_failed",
            "transient_infra_flake": "transient_infra_flake",
            "no_checks_triggered": "no_checks_triggered",
            "aborted": "aborted",
        }
        if ci_result["ci_status"] == "failed":
            ledger.set_open_issues(
                [f"CI failed job: {j}" for j in ci_result["failed_jobs"]] or [ci_result["root_cause"]]
            )
        ledger.record_turn(
            step=status_to_step.get(ci_result["ci_status"], "aborted"),
            role="GitHub PR & CI Agent",
            attempt=1,
            model=GITHUB_MODEL,
            conversation_id=gh_h.conversation_id or "n/a",
            outcome=ci_result["ci_status"].upper(),
            summary=f"PR #{ci_result['pr_number']} sha={str(ci_result['head_sha'])[:10]} status={ci_result['ci_status']}",
            issues=ci_result["root_cause"] if ci_result["ci_status"] != "passed" else "",
            handoff=(
                "Promote Draft PR to Ready for Review."
                if ci_result["ci_status"] == "passed"
                else "Planner to diagnose CI failure and draft minimal fix + INCIDENT_LOG.md entry."
                if ci_result["ci_status"] == "failed"
                else "Stopped cleanly for human inspection."
            ),
            current_tokens=tokens_used(scope),
        )
        log(
            f"[GitHub] PR #{ci_result['pr_number']} ({ci_result['pr_url']}) | "
            f"sha={str(ci_result['head_sha'])[:10]} | ci_status={ci_result['ci_status']}"
        )

    if ci_result.get("ci_status") == "aborted":
        return {
            "outcome": "github_stage_aborted",
            "mode": MODE,
            "plan_path": effective_plan_path,
            "ledger_path": ledger.ledger_rel,
            "state_path": ledger.state_rel,
            "last_completed_step": ledger.state["last_completed_step"],
            "branch_name": BRANCH_NAME,
            "pr": ci_result,
        }

    # --- CI Fix Loop (ONLY enters on real `ci_status == "failed"`) ---
    start_ci_attempt = max(1, int(ledger.state.get("ci_attempt", 0)) or 1)
    for ci_attempt in range(start_ci_attempt, MAX_CI_ATTEMPTS + 1):
        if ci_result.get("ci_status") != "failed":
            break

        ledger.state["ci_attempt"] = ci_attempt
        cycle_label = f"CI Fix Cycle {ci_attempt}/{MAX_CI_ATTEMPTS}"
        cur_step = ledger.state.get("last_completed_step", "")

        # Sub-step 1: CI Fix Plan & Appraise (skip if already approved in checkpoint!)
        if cur_step in {
            "ci_fix_plan_approved",
            "ci_fix_executor_done",
            "ci_fix_verifier_failed",
            "ci_fix_verifier_passed",
            "ci_fix_dual_signoff_rejected",
            "ci_fix_ready_to_push",
        } and ledger.state.get("ci_fix_plan_meta"):
            fix_plan = dict(ledger.state["ci_fix_plan_meta"])
            fix_appraisal = {"approved": True}
        else:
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
                cycle_label, fix_plan_prompt, is_ci_fix=True, write_appraisal_file=False
            )
            if not (fix_appraisal or {}).get("approved"):
                return {
                    "outcome": "ci_fix_plan_not_approved",
                    "mode": MODE,
                    "plan_path": effective_plan_path,
                    "ledger_path": ledger.ledger_rel,
                    "state_path": ledger.state_rel,
                    "last_completed_step": ledger.state["last_completed_step"],
                    "pr": ci_result,
                    "ci_cycles": ci_cycles,
                    "blocking_issues": (fix_appraisal or {}).get("blocking_issues", []),
                }

        # Sub-step 2: Execute -> Verifier -> Dual Sign-Off (skip if already ready to push!)
        cur_step = ledger.state.get("last_completed_step", "")
        if cur_step == "ci_fix_ready_to_push":
            fix_exec = {"summary": "Resumed verified CI fix ready to push", "files_changed": []}
        else:
            (
                fix_exec,
                fix_verif,
                fix_dual,
                persisted_post_path,
                fix_approved,
            ) = await execute_verify_and_dual_review(
                cycle_label, fix_plan, post_appraisal_path, is_ci_fix=True
            )
            if not fix_approved:
                return {
                    "outcome": "ci_fix_review_failed",
                    "mode": MODE,
                    "plan_path": effective_plan_path,
                    "post_build_appraisal_path": persisted_post_path,
                    "ledger_path": ledger.ledger_rel,
                    "state_path": ledger.state_rel,
                    "last_completed_step": ledger.state["last_completed_step"],
                    "pr": ci_result,
                    "ci_cycles": ci_cycles,
                    "verification": fix_verif,
                    "dual_review": fix_dual,
                }

        # Sub-step 3: Push Fix & Re-Watch Actions
        phase(f"{cycle_label}: Push Fix, Update Draft PR & Re-Watch Actions")
        gh_h = get_github_agent()
        ci_raw = await call_with_single_retry(
            gh_h,
            f"Commit and push the verified CI fix on branch `{ci_result['branch_name']}` for Draft PR "
            f"#{ci_result['pr_number']} ({ci_result['pr_url']}).\n\n"
            f"Fix summary: {fix_exec['summary']}\n"
            f"Files changed in fix:\n{json.dumps(fix_exec['files_changed'], indent=2)}\n\n"
            f"### Shared Run Ledger Context\n{ledger.recent_handoff_digest()}\n\n"
            "Rules:\n"
            "1. Explicit safe staging ONLY (check `git status --porcelain -uall` against forbidden secret/ledger patterns).\n"
            f"2. Separate `git` commands from `{GH_BIN}` commands.\n"
            "3. Update the PR description so its Files Changed list accurately matches `git diff --name-status "
            f"{BASE_BRANCH}...HEAD`.\n"
            "4. Capture the new `head_sha=$(git rev-parse HEAD)` and watch ALL triggered GitHub Actions workflows "
            "for that exact commit SHA (15–60s registration window, up to 20 min).",
            CI_MONITOR_SCHEMA,
            f"GitHub Push & Re-Watch #{ci_attempt}",
        )
        ci_result = compact_ci_meta(ci_raw)
        ci_cycles.append(ci_result)
        ledger.state["head_sha"] = ci_result["head_sha"]
        ledger.state["last_ci_meta"] = ci_result
        # Reset per-cycle CI fix counters for any subsequent cycle
        ledger.state["ci_fix_plan_attempt"] = 0
        ledger.state["ci_fix_review_attempt"] = 0
        ledger.state["ci_fix_plan_meta"] = {}
        ledger.state["ci_fix_appraisal_meta"] = {}
        ledger.state["ci_fix_verification_meta"] = {}
        ledger.state["ci_fix_dual_review_meta"] = {}

        next_step = {
            "passed": "ci_passed",
            "failed": "ci_failed",
            "transient_infra_flake": "transient_infra_flake",
            "no_checks_triggered": "no_checks_triggered",
            "aborted": "aborted",
        }.get(ci_result["ci_status"], "aborted")
        if ci_result["ci_status"] == "failed":
            ledger.state["ci_attempt"] = ci_attempt + 1
            ledger.set_open_issues(
                [f"CI failed job: {j}" for j in ci_result["failed_jobs"]] or [ci_result["root_cause"]]
            )
        else:
            ledger.set_open_issues([])
        ledger.record_turn(
            step=next_step,
            role="GitHub PR & CI Agent",
            attempt=ci_attempt + 1,
            model=GITHUB_MODEL,
            conversation_id=gh_h.conversation_id or "n/a",
            outcome=ci_result["ci_status"].upper(),
            summary=f"PR #{ci_result['pr_number']} sha={str(ci_result['head_sha'])[:10]} status={ci_result['ci_status']}",
            issues=ci_result["root_cause"] if ci_result["ci_status"] != "passed" else "",
            current_tokens=tokens_used(scope),
        )
        log(
            f"[{cycle_label}] PR #{ci_result['pr_number']} | sha={str(ci_result['head_sha'])[:10]} | "
            f"ci_status={ci_result['ci_status']}"
        )

    # --- Final Promotion (ONLY on confirmed multi-workflow green; NEVER auto-merge!) ---
    if ci_result.get("ci_status") == "passed":
        phase("GitHub: Sync PR Description & Mark Ready for Review")
        gh_h = get_github_agent()
        promoted = await call_with_single_retry(
            gh_h,
            f"All GitHub Actions workflows passed for commit `{ci_result['head_sha']}` on Draft PR "
            f"#{ci_result['pr_number']} ({ci_result['pr_url']}).\n\n"
            f"1. Verify the PR title and body (including file-by-file breakdown) match "
            f"`git diff --name-status {BASE_BRANCH}...HEAD`.\n"
            f"2. Promote the PR to Ready for Review using `{GH_BIN} pr ready {ci_result['pr_number']}`.\n"
            "3. Do NOT merge the pull request — stop so the user can review and merge manually.",
            PROMOTE_SCHEMA,
            "GitHub Promote Ready for Review",
        )
        ledger.set_open_issues([])
        ledger.record_turn(
            step="ready_for_review",
            role="GitHub PR & CI Agent",
            attempt=len(ci_cycles),
            model=GITHUB_MODEL,
            conversation_id=gh_h.conversation_id or "n/a",
            outcome="READY_FOR_REVIEW",
            summary=promoted.get("summary", "Marked Ready for Review"),
            handoff="Manual human review & merge.",
            current_tokens=tokens_used(scope),
        )
        return {
            "outcome": "ready_for_review",
            "mode": MODE,
            "plan_path": effective_plan_path,
            "appraisal_path": pre_appraisal_path,
            "post_build_appraisal_path": persisted_post_path,
            "ledger_path": ledger.ledger_rel,
            "state_path": ledger.state_rel,
            "last_completed_step": ledger.state["last_completed_step"],
            "branch_name": ci_result["branch_name"],
            "pr": promoted,
            "workflows_observed": ci_result["workflows_observed"],
            "ci_cycles": len(ci_cycles),
        }

    outcome_map = {
        "transient_infra_flake": "draft_transient_infra_flake",
        "no_checks_triggered": "draft_no_checks_triggered",
        "failed": "draft_ci_still_failing",
        "aborted": "github_stage_aborted",
    }
    return {
        "outcome": outcome_map.get(ci_result.get("ci_status", ""), "draft_stopped"),
        "mode": MODE,
        "plan_path": effective_plan_path,
        "appraisal_path": pre_appraisal_path,
        "post_build_appraisal_path": persisted_post_path,
        "ledger_path": ledger.ledger_rel,
        "state_path": ledger.state_rel,
        "last_completed_step": ledger.state["last_completed_step"],
        "branch_name": ci_result.get("branch_name", BRANCH_NAME),
        "pr": ci_result,
        "ci_cycles": len(ci_cycles),
    }


try:
    final_result = await with_budget(
        run_discareer_pipeline,
        max_tokens=MAX_TOKENS,
        max_agents=MAX_AGENTS,
        max_seconds=MAX_SECONDS,
    )
    run_tok = tokens_used()
    cum_tok = ledger.finalize_run_tokens(run_tok, status=final_result.get("outcome", "completed"))
    final_result["this_run_tokens"] = run_tok
    final_result["cumulative_tokens"] = cum_tok
except BudgetExceeded as exc:
    log(f"Pipeline stopped by budget guardrail: {exc}")
    run_tok = tokens_used()
    cum_tok = ledger.finalize_run_tokens(run_tok, status="budget_exceeded")
    final_result = {
        "outcome": "budget_exceeded",
        "mode": MODE,
        "plan_path": ledger.state.get("plan_path") or PLAN_PATH,
        "appraisal_path": ledger.state.get("pre_appraisal_path") or "",
        "post_build_appraisal_path": ledger.state.get("post_appraisal_path") or "",
        "ledger_path": ledger.ledger_rel,
        "state_path": ledger.state_rel,
        "last_completed_step": ledger.state.get("last_completed_step", "init"),
        "branch_name": BRANCH_NAME,
        "error": str(exc),
        "this_run_tokens": run_tok,
        "cumulative_tokens": cum_tok,
    }
except Exception:
    ledger.finalize_run_tokens(tokens_used(), status="error")
    raise

print(json.dumps(final_result, indent=2))
