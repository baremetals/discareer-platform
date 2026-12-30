FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/proto/gen/go ./packages/proto/gen/go
COPY packages/events ./packages/events
COPY packages/observability ./packages/observability
COPY packages/aiclient ./packages/aiclient
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/ai-gateway/go.mod services/ai-gateway/go.sum ./services/ai-gateway/

WORKDIR /workspace/services/ai-gateway
RUN go mod download

COPY services/ai-gateway/cmd ./cmd
COPY services/ai-gateway/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/ai-gateway ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/ai-gateway /ai-gateway
USER nonroot:nonroot
EXPOSE 50052 8003
ENTRYPOINT ["/ai-gateway"]
