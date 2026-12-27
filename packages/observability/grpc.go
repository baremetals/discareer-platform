package observability

import (
	"context"
	"log/slog"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func GRPCServerOptions(serviceName string) []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.UnaryInterceptor(func(
			ctx context.Context,
			req any,
			info *grpc.UnaryServerInfo,
			handler grpc.UnaryHandler,
		) (any, error) {
			start := time.Now()
			reqID := ""
			if md, ok := metadata.FromIncomingContext(ctx); ok {
				if vals := md.Get("x-request-id"); len(vals) > 0 {
					reqID = vals[0]
				}
			}
			span := trace.SpanFromContext(ctx)
			if reqID != "" {
				span.SetAttributes(attribute.String("request.id", reqID))
				ctx = context.WithValue(ctx, requestIDKey, reqID)
			}

			resp, err := handler(ctx, req)

			slog.Info("grpc server call",
				"service", serviceName,
				"method", info.FullMethod,
				"code", status.Code(err).String(),
				"duration_ms", float64(time.Since(start).Microseconds())/1000.0,
				"request_id", reqID,
				"trace_id", span.SpanContext().TraceID().String(),
			)
			return resp, err
		}),
	}
}

func GRPCDialOptions() []grpc.DialOption {
	return []grpc.DialOption{
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithUnaryInterceptor(func(
			ctx context.Context,
			method string,
			req, reply any,
			cc *grpc.ClientConn,
			invoker grpc.UnaryInvoker,
			opts ...grpc.CallOption,
		) error {
			if reqID := RequestIDFromContext(ctx); reqID != "" {
				ctx = metadata.AppendToOutgoingContext(ctx, "x-request-id", reqID)
			}
			return invoker(ctx, method, req, reply, cc, opts...)
		}),
	}
}
