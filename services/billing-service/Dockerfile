FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/proto/gen/go ./packages/proto/gen/go
COPY packages/observability ./packages/observability
COPY packages/cms ./packages/cms
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/billing-service/go.mod services/billing-service/go.sum ./services/billing-service/

WORKDIR /workspace/services/billing-service
RUN go mod download

COPY services/billing-service/cmd ./cmd
COPY services/billing-service/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/billing-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/billing-service /billing-service
USER nonroot:nonroot
EXPOSE 8001 50053
ENTRYPOINT ["/billing-service"]