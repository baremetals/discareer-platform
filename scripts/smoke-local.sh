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

echo "=== 2. Checking worker-service /readyz & Envoy JWT protection ==="
kubectl --context "$KCTX" port-forward -n discareer deploy/worker-service 18002:8002 >/tmp/smoke-worker-pf.log 2>&1 &
PIDS+=("$!")
sleep 2
curl -fsS http://localhost:18002/readyz && echo ""
NOTIF_401=$(curl -s -o /dev/null -w "%{http_code}" "$GATEWAY_URL/api/notifications")
if [ "$NOTIF_401" != "401" ]; then
  echo "Expected HTTP 401 without JWT on /api/notifications, got $NOTIF_401" >&2
  exit 1
fi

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
  NOTIF_CODE=$(curl -s -o /tmp/smoke-notif.json -w "%{http_code}" -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/notifications")
  if [ "$NOTIF_CODE" = "200" ]; then
    jq '{statusCode, message, count: (.data | length)}' /tmp/smoke-notif.json
  elif [ "$NOTIF_CODE" = "503" ]; then
    echo "worker-service /api/notifications returned 503 (degraded: worker-service-firebase-admin-json not provisioned yet)"
  else
    echo "Unexpected HTTP $NOTIF_CODE from /api/notifications" >&2
    cat /tmp/smoke-notif.json >&2
    exit 1
  fi
  rm -f /tmp/smoke-notif.json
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

echo "=== 5. Checking telemetry-service POST /api/client-logs via Envoy Gateway ($GATEWAY_URL) ==="
TELEMETRY_OK=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$GATEWAY_URL/api/client-logs" \
  -H "Content-Type: application/json" \
  -d '{"level":"warning","platform":"web","errorType":"SmokeCheck","message":"Local kind telemetry smoke test"}')
if [ "$TELEMETRY_OK" != "202" ]; then
  echo "Expected HTTP 202 from /api/client-logs, got $TELEMETRY_OK" >&2
  exit 1
fi
BIG_CTX=$(printf '{"level":"error","platform":"web","message":"oversize","context":{"blob":"%s"}}' "$(head -c 2100 < /dev/zero | tr '\0' 'x')")
TELEMETRY_422=$(curl -s -o /dev/null -w "%{http_code}" -X POST "$GATEWAY_URL/api/client-logs" \
  -H "Content-Type: application/json" \
  -d "$BIG_CTX")
if [ "$TELEMETRY_422" != "422" ]; then
  echo "Expected HTTP 422 for >2KB context on /api/client-logs, got $TELEMETRY_422" >&2
  exit 1
fi
echo "telemetry-service smoke checks PASSED (202 accepted, 422 rejected >2KB context)."

echo "=== 6. Checking content-service public routes, optional-JWT anti-spoofing, and /api/bookmarks auth ==="
curl -fsS "$GATEWAY_URL/api/resources/explore/career-paths?page=1&limit=2" | jq '{statusCode, total: .data.total}'
curl -fsS "$GATEWAY_URL/api/resources/explore/job-roles?page=1&limit=2" | jq '{statusCode, totalItems: .data.meta.totalItems}'
curl -fsS "$GATEWAY_URL/api/resources/explore/tags?page=1&limit=2" | jq '{statusCode, total: .data.meta.pagination.total}'
ART_ANON=$(curl -fsS "$GATEWAY_URL/api/resources/explore/articles?page=1&limit=1")
echo "$ART_ANON" | jq '{statusCode, total: .data.meta.pagination.total, firstBookmarked: (.data.data[0].isBookmarked // false)}'
ART_SPOOF=$(curl -fsS -H "X-User-Firebase-UID: spoofed-victim-uid" "$GATEWAY_URL/api/resources/explore/articles?page=1&limit=1")
if echo "$ART_SPOOF" | jq -e '.data.data | any(.isBookmarked == true)' >/dev/null 2>&1; then
  echo "ERROR: spoofed X-User-Firebase-UID without Bearer token leaked isBookmarked=true" >&2
  exit 1
fi
INVALID_JWT="invalid.jwt.token"
ART_BAD_JWT=$(curl -s -o /dev/null -w "%{http_code}" -H "X-User-Firebase-UID: spoofed" -H "Authorization: Bearer $INVALID_JWT" "$GATEWAY_URL/api/resources/explore/articles?page=1&limit=1")
if [ "$ART_BAD_JWT" != "401" ]; then
  echo "Expected HTTP 401 for invalid Bearer on /api/resources/explore/articles, got $ART_BAD_JWT" >&2
  exit 1
fi
BM_401=$(curl -s -o /dev/null -w "%{http_code}" "$GATEWAY_URL/api/bookmarks/articles")
if [ "$BM_401" != "401" ]; then
  echo "Expected HTTP 401 without JWT on /api/bookmarks/articles, got $BM_401" >&2
  exit 1
fi
if [ -n "${TOKEN:-}" ]; then
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/resources/explore/articles?page=1&limit=2" | jq '{statusCode, pagination: .data.meta.pagination}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/bookmarks/articles" | jq '{statusCode, totalItems: .data.meta.totalItems}'
fi
echo "content-service smoke checks PASSED."

echo "=== 7. Checking assessment-service public questions, JWT protection & Exact route precedence ==="
curl -fsS "$GATEWAY_URL/api/assessment/questions" | jq '{statusCode, message, count: (.data | length)}'
for route_spec in \
  "POST /api/assessment/submit" \
  "GET /api/assessment/latest-assessment" \
  "GET /api/users/me/career-paths" \
  "GET /api/users/me/all-career-paths"; do
  METHOD="${route_spec%% *}"
  ROUTE_PATH="${route_spec#* }"
  ASSESS_401=$(curl -s -o /dev/null -w "%{http_code}" -X "$METHOD" "$GATEWAY_URL$ROUTE_PATH")
  if [ "$ASSESS_401" != "401" ]; then
    echo "Expected HTTP 401 without JWT on $METHOD $ROUTE_PATH, got $ASSESS_401" >&2
    exit 1
  fi
done
ASSESS_BAD_JWT=$(curl -s -o /dev/null -w "%{http_code}" -H "Authorization: Bearer $INVALID_JWT" "$GATEWAY_URL/api/assessment/latest-assessment")
if [ "$ASSESS_BAD_JWT" != "401" ]; then
  echo "Expected HTTP 401 with invalid Bearer on /api/assessment/latest-assessment, got $ASSESS_BAD_JWT" >&2
  exit 1
fi
if [ -n "${TOKEN:-}" ]; then
  # Verify Exact route precedence does not disrupt core-api's /api/users/me
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/users/me" | jq '.data | {id, email}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/assessment/latest-assessment" | jq '{statusCode, message}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/users/me/career-paths" | jq '{statusCode, message}'
  curl -fsS -H "Authorization: Bearer $TOKEN" "$GATEWAY_URL/api/users/me/all-career-paths" | jq '{statusCode, message}'
  if [ "${SMOKE_SUBMIT_ASSESSMENT:-false}" = "true" ]; then
    curl -fsS -X POST "$GATEWAY_URL/api/assessment/submit" \
      -H "Authorization: Bearer $TOKEN" \
      -H "Content-Type: application/json" \
      -d '{"selectedInterests":["Technology"],"selectedCareerPaths":["accountancy"],"responses":[{"questionId":"q1_outage_triage","selectedOptionKey":"opt_1a"}]}' \
      | jq '{statusCode, sessionId: .data.sessionId, status: .data.status, resultCount: (.data.results | length)}'
  fi
fi
echo "assessment-service smoke checks PASSED."

echo "All local kind smoke checks PASSED."
