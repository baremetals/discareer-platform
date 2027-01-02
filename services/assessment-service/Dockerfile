FROM --platform=$BUILDPLATFORM golang:alpine AS builder
ARG TARGETOS
ARG TARGETARCH
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/proto/gen/go ./packages/proto/gen/go
COPY packages/observability ./packages/observability
COPY packages/events ./packages/events
COPY packages/cms ./packages/cms
COPY packages/testkit/go.mod packages/testkit/go.sum ./packages/testkit/
COPY services/assessment-service/go.mod services/assessment-service/go.sum ./services/assessment-service/

WORKDIR /workspace/services/assessment-service
RUN go mod download

COPY services/assessment-service/cmd ./cmd
COPY services/assessment-service/internal ./internal
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags="-s -w" -o /out/assessment-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/assessment-service /assessment-service
USER nonroot:nonroot
EXPOSE 8006
ENTRYPOINT ["/assessment-service"]
