FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/cms ./packages/cms
COPY packages/events ./packages/events
COPY packages/observability ./packages/observability
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/worker-service/go.mod services/worker-service/go.sum ./services/worker-service/

WORKDIR /workspace/services/worker-service
RUN go mod download

COPY services/worker-service/cmd ./cmd
COPY services/worker-service/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/worker-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/worker-service /worker-service
USER nonroot:nonroot
EXPOSE 8002
ENTRYPOINT ["/worker-service"]