# ADR 002: Edge JWT Authentication & External Secrets Management

- **Status:** Accepted
- **Date:** 2026-12-26

## Context

Downstream microservices should not duplicate Firebase Admin SDK credentials or JWT validation logic, and no application secrets may be committed to Git or piped manually via `.env` scripts.

## Decision

1. **Envoy Gateway (Kubernetes Gateway API):**
   - Protected routes (`core-api-route`, `billing-service-route`) enforce Firebase JWT verification at the edge via `SecurityPolicy` (`remoteJWKS` against Google's public JWK set), injecting trusted `X-User-Firebase-UID` and `X-User-Email` headers and rejecting invalid/missing tokens with `401` before traffic reaches pods.
   - Public auth routes (`core-api-auth-route`) are split onto a separate unauthenticated `HTTPRoute` with a stricter brute-force `BackendTrafficPolicy` (`10 req/min`), while protected API routes enforce `60 req/min` and `10s` timeouts.
   - Only `core-api` holds Firebase Admin SDK credentials (to mint tokens on passwordless OTP verification).
2. **Secrets via External Secrets Operator (ESO) + OCI Vault:**
   - All application secrets live in Oracle Cloud Vault (`Always Free` standard vault) and sync into Kubernetes `Secret`s automatically via `ExternalSecret` manifests (refreshing every `1h`).
   - Local `kind` uses one isolated `Secret Zero` bootstrap credential in namespace `external-secrets`; cloud deployments switch `ClusterSecretStore` to keyless `InstancePrincipal` / IRSA / Workload Identity with zero changes to service manifests.
3. **Zero-Trust Container Hardening:**
   - All service pods run with `runAsNonRoot: true` (`UID/GID 65532`), `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, and `capabilities.drop: [ALL]`.
