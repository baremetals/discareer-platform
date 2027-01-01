FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/proto/gen/go ./packages/proto/gen/go
COPY packages/observability ./packages/observability
COPY packages/cms ./packages/cms
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/content-service/go.mod services/content-service/go.sum ./services/content-service/

WORKDIR /workspace/services/content-service
RUN go mod download

COPY services/content-service/cmd ./cmd
COPY services/content-service/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/content-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/content-service /content-service
USER nonroot:nonroot
EXPOSE 8005
ENTRYPOINT ["/content-service"]
