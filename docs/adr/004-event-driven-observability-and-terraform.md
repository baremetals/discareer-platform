# ADR 004: Async Event Bus, OpenTelemetry Observability & Two-Layer OCI Terraform

- **Status:** Accepted
- **Date:** 2026-12-27

## Context

With synchronous REST/gRPC flows (`core-api` ↔ `billing-service`), edge JWT verification, and OCI Vault secret syncing established (ADRs 001–003), three production-readiness gaps remained:

1. **Tight coupling on side effects:** Sending transactional OTP, welcome, and account-restore emails synchronously inside `core-api` couples HTTP login latency and availability to third-party email provider outages.
2. **Distributed blind spots:** Requests now hop across Envoy Gateway, HTTP, gRPC, and async queues; stdout logs alone cannot correlate latency or errors end-to-end across pods.
3. **Reproducible cloud infrastructure at £0:** Cloud networking, compartment isolation, and per-service resources needed declarative IaC with strict blast-radius separation while staying 100% within Oracle Cloud's Always Free tier and completely isolated from the live `discareer-server` production VM.

## Decision

### 1. Broker-Agnostic Async Event Bus & Dedicated `worker-service`

- **Portable Event Contract (`packages/events/`):** Domain events (`auth.login_otp.requested`, `auth.user.registered`, `notifications.lifecycle_email.requested`) use a broker-agnostic `Envelope` carrying W3C trace context (`TraceCarrier`), while RabbitMQ/AMQP topology (`packages/events/amqp/topology.go`) is strictly isolated behind a port (`EVENT_BUS_PROVIDER`). Migrating from local RabbitMQ (`4.0-management-alpine`) to SQS, OCI Queue, or Pub/Sub requires only swapping the adapter.
- **Dual-Queue Isolation & DLQs:**
  - `notifications.otp` enforces a **5-minute message TTL** (matching OTP validity) routing expired/failed messages to `notifications.otp.dlq` so users never receive stale login, registration, or account-restore codes after an outage.
  - `notifications.emails` has **no short TTL** and its own `notifications.emails.dlq` so welcome and lifecycle emails survive transient provider blips.
- **Delivery & Shutdown Safety:**
  - `core-api` publishes with **AMQP Publisher Confirms**, a `2s` deadline, and lazy auto-reconnect.
  - `worker-service` consumes with `prefetchCount = 1`, hostname consumer tags, per-session cancel contexts (clean reconnect on single-channel drops), and a detached `15s` per-message context with `16s` graceful drain so Kubernetes rolling deployments never dead-letter in-flight emails.
  - Branded `discareer` HTML email templates are compiled into the distroless binary via `//go:embed` + XSS-safe `html/template` and delivered via the **Brevo REST API**, classifying non-`429` `4xx` as permanent (immediate DLQ) vs. `429`/`5xx`/network errors as retryable.

### 2. Vendor-Neutral Observability (`packages/observability/` + Grafana LGTM)

- **Unified OpenTelemetry SDK:** All Go services share `packages/observability/` to export OTLP/gRPC traces and 15s metrics to a pinned local `grafana/otel-lgtm:0.15.0` stack (Grafana, Tempo, Prometheus, Loki).
- **Production-Safe Defaults:**
  - `OTEL_EXPORTER_OTLP_INSECURE=true` is gated strictly to `overlays/local/`; production collectors use TLS by default.
  - `otelhttp.WithFilter` excludes `/livez` and `/readyz` health probes to prevent trace/metric flooding, normalizes span names by route pattern to bound cardinality, implements `statusRecorder.Unwrap()` to preserve `http.ResponseController`, and echoes/generates `X-Request-Id`.
  - Shutdown flushes OTel telemetry using a fresh `3s` background context *after* HTTP/gRPC drain so final spans are not lost to an expired shutdown context.
  - W3C `traceparent` propagates end-to-end across HTTP (`otelhttp`), gRPC (`otelgrpc`), and RabbitMQ (`events.TraceCarrier`), yielding unified async traces (`core-api` → `eventbus.publish` → `worker.consume`) in Grafana Tempo.

### 3. Two-Layer £0 Always Free Terraform on Oracle Cloud (OCI)

- **Blast-Radius & State Isolation:** State is stored remotely in a private, versioned OCI Object Storage bucket (`discareer-platform-tfstate`) using Terraform `1.10+` native S3 lockfiles (`use_lockfile = true`), split across three layers:
  - **Layer 0 (`platform/terraform/bootstrap/`):** Provisions the remote state bucket with `lifecycle { prevent_destroy = true }`.
  - **Layer 1 (`platform/terraform/environments/dev/` → `platform/dev/terraform.tfstate`):** Shared foundation — isolated `discareer-platform-dev` compartment (`enable_delete` defaults to `false`, enabled explicitly only in `dev`), 3-tier VCN (public ingress, private app, isolated data), **locked-down `oci_core_default_security_list`** with empty ingress (closing OCI's default `0.0.0.0/0 → TCP 22` SSH rule so NSGs are the sole ingress allowlist), and a brownfield read-only `data "oci_kms_vault"` reference to the tenancy's Always Free `discareer-dev-vault` (respecting OCI's 1-vault Always Free limit and blocking paid `VIRTUAL_PRIVATE` vaults via variable validation).
  - **Layer 2 (`services/{core-api,billing-service,worker-service}/infra/terraform/` → `services/<svc>/<env>/terraform.tfstate`):** Each service owns its independent state (with `key` supplied via `backend.hcl` to prevent cross-environment state collisions), its own Zero-Trust VCN NSG (`core-api`: `8000, 50051`; `billing-service`: `8001`; `worker-service`: `8002`), a private versioned artifact bucket, an optional least-privilege IAM secret-reader policy, and `enable_ocir = false` (using free GHCR on Always Free accounts; flip to `true` on PAYG).
- **CI Portability & Hygiene:** All child modules declare explicit `oracle/oci` `versions.tf`, root stacks default `oci_config_profile = null` (compatible with `~/.oci/config` locally and OCI env vars / Instance Principal in CI), `.terraform.lock.hcl` is committed while `*.tfvars`, `backend.hcl`, and `*.tfstate` remain strictly gitignored, and `ci-terraform.yml` enforces `terraform fmt -check`, `validate`, and Checkov on every PR.

## Consequences

- **Positive:** Login and registration APIs return immediately without blocking on Brevo; failed emails are safely quarantined in dedicated DLQs; every HTTP/gRPC/async request is traceable in Grafana Tempo; and cloud infrastructure is reproducible, zero-cost, and blast-radius-isolated from production.
- **Trade-offs / Operational Notes:**
  - Local `otel-lgtm` collects traces and metrics over OTLP while pod logs emit structured JSON to stdout (in cloud clusters, Grafana Alloy / Fluent Bit ships stdout to Loki).
  - `private_app` uses an isolated route table with zero internet egress to stay £0 today; when deploying real Kubernetes worker nodes to OCI later, outbound access to GHCR/Firebase/Upstash/Brevo will require either a NAT Gateway or a public subnet with strict NSGs.
  - Because `platform/terraform/bootstrap/terraform.tfstate` is local and gitignored, back it up securely outside the repo.
