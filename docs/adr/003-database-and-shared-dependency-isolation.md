# ADR 003: Database Ownership & Shared Dependency Isolation

- **Status:** Accepted
- **Date:** 2026-12-26

## Context

Each microservice must own its bounded context without cross-service SQL joins, while keeping cloud infrastructure costs at £0 during initial development by reusing existing managed PostgreSQL and Upstash Redis instances.

## Decision

1. **Managed Databases Outside Kubernetes:**
   - Production databases run on cloud managed services rather than in-cluster Pods (delegating failover, backups, and PITR to the cloud provider).
2. **Logical Ownership Today, Physical Isolation Ready:**
   - Each service receives its own dedicated Vault secret (`core-api-database-url`, `billing-service-database-url`) so moving to separate logical DBs/users or separate RDS/OCI instances requires zero code or Kubernetes YAML changes.
   - No cross-service SQL joins or foreign keys: `billing-service` resolves user identity exclusively via gRPC (`UserService.GetUserByFirebaseId`).
3. **Shared Redis Namespace Isolation:**
   - All Redis keys use mandatory service prefixes (`core:otp:login:<email>`, `billing:*`, `ai:*`) with a strict single-writer rule per prefix, ready for per-service Redis ACL enforcement.
