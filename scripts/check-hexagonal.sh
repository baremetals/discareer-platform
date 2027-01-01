#!/usr/bin/env bash
set -euo pipefail

# AST-accurate Hexagonal boundary check using `go list` on production .Imports only
# (leaves *_test.go free to import internal/adapters/memory fakes).
# Usage: ./scripts/check-hexagonal.sh [services/<svc> ...]

FORBIDDEN_REGEX='^(net/http|google\.golang\.org/grpc|github\.com/jackc/pgx|github\.com/redis/go-redis|github\.com/rabbitmq/amqp091-go|firebase\.google\.com/go|cloud\.google\.com/go/firestore|cloud\.google\.com/go/storage|google\.golang\.org/genai|github\.com/stripe/stripe-go|github\.com/testcontainers/testcontainers-go|discareer\.co\.uk/testkit|discareer\.co\.uk/cms)(/|$)|/internal/adapters(/|$)'

if [ "$#" -gt 0 ]; then
  TARGETS=("$@")
else
  TARGETS=()
  for dir in services/*; do
    [ -f "$dir/go.mod" ] && TARGETS+=("$dir")
  done
fi

VIOLATIONS=0
for svc in "${TARGETS[@]}"; do
  [ -f "$svc/go.mod" ] || continue
  echo "Checking Hexagonal boundaries in $svc..."
  (
    cd "$svc"
    PKGS=()
    for layer in internal/domain internal/ports internal/application; do
      if [ -d "$layer" ]; then
        PKGS+=("./$layer/...")
      fi
    done
    [ "${#PKGS[@]}" -eq 0 ] && exit 0

    while IFS= read -r line; do
      [ -z "$line" ] && continue
      pkg="${line%% *}"
      imports="${line#* }"
      [ "$imports" = "$pkg" ] && continue
      for imp in $imports; do
        if [[ "$imp" =~ $FORBIDDEN_REGEX ]]; then
          echo "HEXAGONAL VIOLATION: $pkg imports forbidden package $imp" >&2
          exit 1
        fi
      done
    done < <(go list -f '{{.ImportPath}} {{join .Imports " "}}' "${PKGS[@]}")
  ) || VIOLATIONS=1
done

if [ "$VIOLATIONS" -ne 0 ]; then
  echo "Hexagonal boundary check FAILED." >&2
  exit 1
fi
echo "Hexagonal boundary check PASSED."
