FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/proto/gen/go ./packages/proto/gen/go
COPY packages/observability ./packages/observability
COPY packages/events ./packages/events
COPY packages/aiclient ./packages/aiclient
COPY packages/cms ./packages/cms
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/core-api/go.mod services/core-api/go.sum ./services/core-api/

WORKDIR /workspace/services/core-api
RUN go mod download

COPY services/core-api/cmd ./cmd
COPY services/core-api/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/core-api ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/core-api /core-api
USER nonroot:nonroot
EXPOSE 8000 50051
ENTRYPOINT ["/core-api"]