package stripeadapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	stripe "github.com/stripe/stripe-go/v82"

	"discareer.co.uk/billing-service/internal/domain"
)

type Config struct {
	SecretKey        string
	MonthlyProductID string
	AnnualProductID  string
	APIBaseURL       string       // optional override for httptest.Server unit tests
	HTTPClient       *http.Client // optional override for tests
}

type Client struct {
	sc               *stripe.Client
	configured       bool
	monthlyProductID string
	annualProductID  string
}

func NewClient(cfg Config) *Client {
	key := strings.TrimSpace(cfg.SecretKey)
	c := &Client{
		configured:       key != "",
		monthlyProductID: strings.TrimSpace(cfg.MonthlyProductID),
		annualProductID:  strings.TrimSpace(cfg.AnnualProductID),
	}
	if !c.configured {
		return c
	}

	var opts []stripe.ClientOption
	if cfg.APIBaseURL != "" || cfg.HTTPClient != nil {
		bcfg := &stripe.BackendConfig{}
		if cfg.APIBaseURL != "" {
			bcfg.URL = stripe.String(cfg.APIBaseURL)
		}
		if cfg.HTTPClient != nil {
			bcfg.HTTPClient = cfg.HTTPClient
		}
		// Disable automatic retries in unit test / bounded-timeout contexts when custom client provided
		bcfg.MaxNetworkRetries = stripe.Int64(0)
		opts = append(opts, stripe.WithBackends(stripe.NewBackendsWithConfig(bcfg)))
	}
	c.sc = stripe.NewClient(key, opts...)
	return c
}

func (c *Client) IsConfigured() bool {
	return c != nil && c.configured && c.sc != nil
}

func (c *Client) GetOrCreateCustomer(ctx context.Context, user *domain.UserRef) (string, bool, error) {
	if !c.IsConfigured() {
		return "", false, fmt.Errorf("%w: stripe not configured", domain.ErrUpstreamUnavailable)
	}

	if existingID := strings.TrimSpace(user.StripeCustomerID); existingID != "" {
		cust, err := c.sc.V1Customers.Retrieve(ctx, existingID, nil)
		if err == nil && cust != nil && !cust.Deleted {
			return cust.ID, false, nil
		}
		if err != nil {
			var stripeErr *stripe.Error
			if errors.As(err, &stripeErr) && (stripeErr.HTTPStatusCode == http.StatusNotFound ||
				stripeErr.Code == stripe.ErrorCodeResourceMissing ||
				stripeErr.Type == stripe.ErrorTypeInvalidRequest) {
				slog.Warn("existing stripe customer missing/invalid; creating new customer", "customer_id", existingID, "code", stripeErr.Code)
			} else {
				return "", false, classifyStripeError("retrieve customer", err)
			}
		} else {
			slog.Warn("existing stripe customer is deleted; creating new customer", "customer_id", existingID)
		}
	}

	params := &stripe.CustomerCreateParams{
		Email: stripe.String(user.Email),
		Name:  stripe.String(user.FullName()),
		Metadata: map[string]string{
			"user_id": user.FirebaseID,
		},
	}
	cust, err := c.sc.V1Customers.Create(ctx, params)
	if err != nil {
		return "", false, classifyStripeError("create customer", err)
	}
	return cust.ID, true, nil
}

func (c *Client) CreateCheckoutSession(ctx context.Context, customerID, firebaseID, priceID, successURL, cancelURL string) (string, error) {
	if !c.IsConfigured() {
		return "", fmt.Errorf("%w: stripe not configured", domain.ErrUpstreamUnavailable)
	}

	params := &stripe.CheckoutSessionCreateParams{
		Customer:           stripe.String(customerID),
		PaymentMethodTypes: []*string{stripe.String("card")},
		LineItems: []*stripe.CheckoutSessionCreateLineItemParams{
			{
				Price:    stripe.String(priceID),
				Quantity: stripe.Int64(1),
			},
		},
		Mode:              stripe.String(string(stripe.CheckoutSessionModeSubscription)),
		SuccessURL:        stripe.String(successURL),
		CancelURL:         stripe.String(cancelURL),
		ClientReferenceID: stripe.String(firebaseID),
		Metadata: map[string]string{
			"user_id": firebaseID,
		},
	}

	sess, err := c.sc.V1CheckoutSessions.Create(ctx, params)
	if err != nil {
		return "", classifyStripeError("create checkout session", err)
	}
	return sess.URL, nil
}

func (c *Client) CreatePortalSession(ctx context.Context, customerID, returnURL string) (string, error) {
	if !c.IsConfigured() {
		return "", fmt.Errorf("%w: stripe not configured", domain.ErrUpstreamUnavailable)
	}

	params := &stripe.BillingPortalSessionCreateParams{
		Customer:  stripe.String(customerID),
		ReturnURL: stripe.String(returnURL),
	}

	sess, err := c.sc.V1BillingPortalSessions.Create(ctx, params)
	if err != nil {
		return "", classifyStripeError("create portal session", err)
	}
	return sess.URL, nil
}

func (c *Client) ListPaidInvoices(ctx context.Context, customerID, planName string, limit int64) ([]domain.InvoiceItem, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("%w: stripe not configured", domain.ErrUpstreamUnavailable)
	}
	if limit <= 0 {
		limit = 5
	}

	params := &stripe.InvoiceListParams{
		Customer: stripe.String(customerID),
		Status:   stripe.String(string(stripe.InvoiceStatusPaid)),
	}
	params.Limit = stripe.Int64(limit)
	params.Single = true

	items := make([]domain.InvoiceItem, 0, limit)
	for inv, err := range c.sc.V1Invoices.List(ctx, params) {
		if err != nil {
			return nil, classifyStripeError("list paid invoices", err)
		}
		if inv == nil {
			continue
		}

		currency := string(inv.Currency)
		statusStr := string(inv.Status)
		if statusStr == "" {
			statusStr = "paid"
		}
		statusTitle := strings.ToUpper(statusStr[:1]) + strings.ToLower(statusStr[1:])

		invNum := inv.Number
		if invNum == "" {
			invNum = inv.ID
		}

		var paymentMethod string
		if inv.DefaultPaymentMethod != nil && strings.TrimSpace(inv.DefaultPaymentMethod.ID) != "" {
			paymentMethod = strings.TrimSpace(inv.DefaultPaymentMethod.ID)
		}

		var taxMinor int64
		if inv.SubtotalExcludingTax > 0 && inv.Subtotal >= inv.SubtotalExcludingTax {
			taxMinor = inv.Subtotal - inv.SubtotalExcludingTax
		}

		items = append(items, domain.InvoiceItem{
			ID:            inv.ID,
			Plan:          planName,
			Description:   c.invoiceDescription(inv),
			Date:          time.Unix(inv.Created, 0).UTC().Format("January 02, 2006"),
			Amount:        domain.FormatCurrency(inv.AmountPaid, currency),
			Status:        statusTitle,
			PDFURL:        inv.HostedInvoiceURL,
			InvoiceNumber: invNum,
			Subtotal:      domain.FormatCurrency(inv.Subtotal, currency),
			Tax:           domain.FormatCurrency(taxMinor, currency),
			Total:         domain.FormatCurrency(inv.Total, currency),
			PaymentMethod: paymentMethod,
		})
		if int64(len(items)) >= limit {
			break
		}
	}

	return items, nil
}

func (c *Client) CancelActiveSubscriptions(ctx context.Context, customerID string) error {
	if !c.IsConfigured() {
		return fmt.Errorf("%w: stripe not configured", domain.ErrUpstreamUnavailable)
	}
	customerID = strings.TrimSpace(customerID)
	if customerID == "" {
		return nil
	}

	params := &stripe.SubscriptionListParams{
		Customer: stripe.String(customerID),
		Status:   stripe.String("all"),
	}
	for sub, err := range c.sc.V1Subscriptions.List(ctx, params) {
		if err != nil {
			return classifyStripeError("list subscriptions", err)
		}
		if sub == nil {
			continue
		}
		switch sub.Status {
		case stripe.SubscriptionStatusActive, stripe.SubscriptionStatusPastDue, stripe.SubscriptionStatusTrialing:
			if _, cErr := c.sc.V1Subscriptions.Cancel(ctx, sub.ID, nil); cErr != nil {
				return classifyStripeError("cancel subscription", cErr)
			}
		}
	}
	return nil
}

func (c *Client) invoiceDescription(inv *stripe.Invoice) string {
	if inv == nil || inv.Lines == nil || len(inv.Lines.Data) == 0 {
		return domain.MonthlyInvoiceDescription
	}
	first := inv.Lines.Data[0]
	var productID string
	if first.Pricing != nil && first.Pricing.PriceDetails != nil {
		productID = strings.TrimSpace(first.Pricing.PriceDetails.Product)
	}
	if productID != "" && c.annualProductID != "" && productID == c.annualProductID {
		return domain.YearlyInvoiceDescription
	}
	return domain.MonthlyInvoiceDescription
}

// classifyStripeError maps Stripe SDK errors into safe domain sentinels and logs full details server-side.
func classifyStripeError(op string, err error) error {
	var stripeErr *stripe.Error
	if errors.As(err, &stripeErr) {
		slog.Error("stripe API error", "op", op, "type", stripeErr.Type, "code", stripeErr.Code, "status", stripeErr.HTTPStatusCode)
		switch stripeErr.Type {
		case stripe.ErrorTypeInvalidRequest, stripe.ErrorTypeCard:
			return domain.ErrStripeBadRequest
		default:
			return domain.ErrUpstreamUnavailable
		}
	}
	slog.Error("stripe transport error", "op", op, "err", err)
	return domain.ErrUpstreamUnavailable
}
