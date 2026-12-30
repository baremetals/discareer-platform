package aiclient

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"discareer.co.uk/observability"
	aiv1 "discareer.co.uk/proto/discareer/ai/v1"
)

const (
	DefaultTarget       = "dns:///ai-gateway-grpc.discareer.svc.cluster.local:50052"
	DefaultUnaryTimeout = 30 * time.Second
	MaxUnaryTimeout     = 45 * time.Second
	MaxSendMsgSizeBytes = 16 * 1024 * 1024
)

type ModelTier int

const (
	TierFast ModelTier = iota + 1
	TierBalanced
	TierReasoning
)

type Priority int

const (
	PriorityInteractive Priority = iota + 1
	PriorityBackground
)

type CallerMeta struct {
	CallerService string
	TaskName      string
	UserID        string
	Priority      Priority
}

type Attachment struct {
	Data     []byte
	MIMEType string
}

type Usage struct {
	InputTokens  int32
	OutputTokens int32
	TotalTokens  int32
	LatencyMs    int64
}

type Option func(*Client)

func WithUnaryTimeout(d time.Duration) Option {
	return func(c *Client) {
		if d > 0 && d <= MaxUnaryTimeout {
			c.unaryTimeout = d
		}
	}
}

type Client struct {
	conn         *grpc.ClientConn
	rpc          aiv1.AIGatewayServiceClient
	unaryTimeout time.Duration
	ownsConn     bool
}

func New(target string, opts ...Option) (*Client, error) {
	if target == "" {
		target = DefaultTarget
	}
	dialOpts := append([]grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(`{"loadBalancingConfig": [{"round_robin":{}}]}`),
		grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(MaxSendMsgSizeBytes)),
	}, observability.GRPCDialOptions()...)

	conn, err := grpc.NewClient(target, dialOpts...)
	if err != nil {
		return nil, fmt.Errorf("create ai-gateway grpc client: %w", err)
	}
	c := NewWithConn(conn, opts...)
	c.ownsConn = true
	return c, nil
}

func NewWithConn(conn *grpc.ClientConn, opts ...Option) *Client {
	c := &Client{
		conn:         conn,
		rpc:          aiv1.NewAIGatewayServiceClient(conn),
		unaryTimeout: DefaultUnaryTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

func (c *Client) Close() error {
	if c.ownsConn && c.conn != nil {
		return c.conn.Close()
	}
	return nil
}

func (c *Client) withUnaryDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if dl, hasDeadline := ctx.Deadline(); hasDeadline {
		if time.Until(dl) <= MaxUnaryTimeout {
			return ctx, func() {}
		}
		return context.WithTimeout(ctx, MaxUnaryTimeout)
	}
	return context.WithTimeout(ctx, c.unaryTimeout)
}

func toProtoMeta(m CallerMeta) *aiv1.CallerMetadata {
	p := aiv1.Priority_PRIORITY_INTERACTIVE
	if m.Priority == PriorityBackground {
		p = aiv1.Priority_PRIORITY_BACKGROUND
	}
	return &aiv1.CallerMetadata{
		CallerService: m.CallerService,
		TaskName:      m.TaskName,
		UserId:        m.UserID,
		Priority:      p,
	}
}

func toProtoTier(t ModelTier) aiv1.ModelTier {
	switch t {
	case TierFast:
		return aiv1.ModelTier_MODEL_TIER_FAST
	case TierBalanced:
		return aiv1.ModelTier_MODEL_TIER_BALANCED
	case TierReasoning:
		return aiv1.ModelTier_MODEL_TIER_REASONING
	default:
		return aiv1.ModelTier_MODEL_TIER_BALANCED
	}
}

func toProtoAttachments(atts []Attachment) []*aiv1.Attachment {
	if len(atts) == 0 {
		return nil
	}
	out := make([]*aiv1.Attachment, 0, len(atts))
	for _, a := range atts {
		out = append(out, &aiv1.Attachment{
			Data:     a.Data,
			MimeType: a.MIMEType,
		})
	}
	return out
}

func fromProtoUsage(u *aiv1.UsageMetadata) Usage {
	if u == nil {
		return Usage{}
	}
	return Usage{
		InputTokens:  u.GetInputTokens(),
		OutputTokens: u.GetOutputTokens(),
		TotalTokens:  u.GetTotalTokens(),
		LatencyMs:    u.GetLatencyMs(),
	}
}
