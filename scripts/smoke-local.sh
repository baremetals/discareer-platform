#!/usr/bin/env bash
set -euo pipefail

# Deterministic live smoke test against local kind cluster (discareer-local).
# Strict env hygiene: zero hardcoded credentials or personal emails.
# Usage:
#   DEV_SMOKE_EMAIL="you@example.com" RABBITMQ_URL="amqp://user:pass@localhost:5672/" ./scripts/smoke-local.sh [--skip-ai]

SKIP_AI="false"
for arg in "$@"; do
  case "$arg" in
    --skip-ai) SKIP_AI="true" ;;
    *) echo "Unknown flag: $arg" >&2; exit 1 ;;
  esac
done

KCTX="${KUBE_CONTEXT:-kind-discareer-local}"
GATEWAY_URL="${GATEWAY_URL:-http://localhost:8080}"
PIDS=()

cleanup() {
  for pid in "${PIDS[@]:-}"; do
    kill "$pid" 2>/dev/null || true
  done
}
trap cleanup EXIT

echo "=== 1. Checking local kind cluster ($KCTX) ==="
kubectl --context "$KCTX" get pods -n discareer

echo "=== 2. Checking worker-service /readyz ==="
kubectl --context "$KCTX" port-forward -n discareer deploy/worker-service 18002:8002 >/tmp/smoke-worker-pf.log 2>&1 &
PIDS+=("$!")
sleep 2
curl -fsS http://localhost:18002/readyz && echo ""

if [ -n "${DEV_SMOKE_EMAIL:-}" ]; then
  echo "=== 3. Checking core-api + billing-service via Envoy Gateway ($GATEWAY_URL) ==="
  TOKEN=$(jq -n --arg email "$DEV_SMOKE_EMAIL" '{email: $email}' | curl -fsS -X POST "$GATEWAY_URL/api/identity/auth/dev-token" \
    -H "Content-Type: application/json" \
    --data-binary @- | jq -r '.token // .data.token // empty')
  if [ -z "$TOKEN" ]; then
    echo "Failed to mint dev token for DEV_SMOKE_EMAIL" >&2
    exit 1
  fi
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/users/me" | jq '.data | {id, email, subscriptionStatus, profileId}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/users/me/details/completion-status" | jq '.data | {progress, taskCount: (.tasks | length)}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/profile/master" | jq '.data | {id, email, isProfileComplete}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/users/me/autofill-profile" | jq '.data | {email, hasUkRightToWork, requiresSponsorship, cvCount: (.cvVersions | length)}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/subscription/subscription-status" | jq '.data | {isPro, subscriptionStatus, trialEligible, provider}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/subscription/subscription-history" | jq '{statusCode, count: (.data | length)}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/subscription/invoices" | jq '{statusCode, message, count: (.data | length)}'
else
  echo "=== 3. Skipping Envoy JWT check (export DEV_SMOKE_EMAIL to enable) ==="
fi

if [ "$SKIP_AI" = "false" ]; then
  echo "=== 4. Checking ai-gateway /readyz + cmd/smoke ==="
  kubectl --context "$KCTX" port-forward -n discareer svc/ai-gateway 18003:8003 >/tmp/smoke-aigw-http-pf.log 2>&1 &
  PIDS+=("$!")
  kubectl --context "$KCTX" port-forward -n discareer svc/ai-gateway-grpc 15052:50052 >/tmp/smoke-aigw-grpc-pf.log 2>&1 &
  PIDS+=("$!")
  sleep 2
  curl -fsS http://localhost:18003/readyz && echo ""

  if [ -n "${RABBITMQ_URL:-}" ]; then
    kubectl --context "$KCTX" port-forward -n messaging svc/rabbitmq "${RABBITMQ_LOCAL_PORT:-5672}:5672" >/tmp/smoke-rmq-pf.log 2>&1 &
    PIDS+=("$!")
    sleep 2
    (cd services/ai-gateway && go run ./cmd/smoke --mode all --addr localhost:15052)
  else
    echo "RABBITMQ_URL not set; running ai-gateway sync smoke only (--mode sync)"
    (cd services/ai-gateway && go run ./cmd/smoke --mode sync --addr localhost:15052)
  fi
else
  echo "=== 4. Skipping ai-gateway smoke (--skip-ai) ==="
fi

echo "All local kind smoke checks PASSED."
