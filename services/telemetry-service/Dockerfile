FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/observability ./packages/observability
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/telemetry-service/go.mod services/telemetry-service/go.sum ./services/telemetry-service/

WORKDIR /workspace/services/telemetry-service
RUN go mod download

COPY services/telemetry-service/cmd ./cmd
COPY services/telemetry-service/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/telemetry-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/telemetry-service /telemetry-service
USER nonroot:nonroot
EXPOSE 8004
ENTRYPOINT ["/telemetry-service"]
