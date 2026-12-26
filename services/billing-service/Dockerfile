FROM golang:alpine AS builder
ENV GOTOOLCHAIN=auto
WORKDIR /workspace

COPY packages/proto/gen/go ./packages/proto/gen/go
COPY services/billing-service ./services/billing-service

WORKDIR /workspace/services/billing-service
RUN go mod download && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/billing-service ./cmd/server

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /out/billing-service /billing-service
USER nonroot:nonroot
EXPOSE 8001
ENTRYPOINT ["/billing-service"]