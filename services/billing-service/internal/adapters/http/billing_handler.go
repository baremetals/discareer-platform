package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"discareer.co.uk/billing-service/internal/application"
	"discareer.co.uk/billing-service/internal/domain"
)

const (
	crudRouteTimeout   = 10 * time.Second
	stripeRouteTimeout = 15 * time.Second
	maxRequestBodySize = 1 << 20 // 1 MiB
)

type customResponse struct {
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message"`
	Data       any    `json:"data"`
}

type subscriptionStatusDataDTO struct {
	IsPro              bool    `json:"isPro"`
	SubscriptionStatus string  `json:"subscriptionStatus"`
	TrialEligible      bool    `json:"trialEligible"`
	ExpiresAt          *string `json:"expiresAt"`
	Provider           *string `json:"provider"`
	IsTrial            bool    `json:"isTrial"`
}

type subscriptionHistoryItemDTO struct {
	ProductID   *string `json:"productId"`
	PurchasedAt *string `json:"purchasedAt"`
	ExpiresAt   *string `json:"expiresAt"`
	CancelledAt *string `json:"cancelledAt"`
	IsTrial     bool    `json:"isTrial"`
	Provider    string  `json:"provider"`
	LastEvent   *string `json:"lastEvent"`
}

type accessCheckDataDTO struct {
	HasAccess bool `json:"hasAccess"`
}

type sessionURLDataDTO struct {
	URL string `json:"url"`
}

type invoiceItemDTO struct {
	ID            string `json:"id"`
	Plan          string `json:"plan"`
	Date          string `json:"date"`
	Amount        string `json:"amount"`
	Status        string `json:"status"`
	PDFURL        string `json:"pdfUrl"`
	InvoiceNumber string `json:"invoiceNumber"`
	Subtotal      string `json:"subtotal"`
	Tax           string `json:"tax"`
	Total         string `json:"total"`
	PaymentMethod string `json:"paymentMethod,omitempty"`
	Description   string `json:"description,omitempty"`
}

type createCheckoutRequest struct {
	PriceID string `json:"priceId"`
}

type BillingHandler struct {
	svc *application.BillingService
}

func NewBillingHandler(svc *application.BillingService) *BillingHandler {
	return &BillingHandler{svc: svc}
}

func (h *BillingHandler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/subscription/subscription-status", withRouteTimeout(crudRouteTimeout, h.getSubscriptionStatus))
	mux.HandleFunc("GET /api/subscription/subscription-history", withRouteTimeout(crudRouteTimeout, h.getSubscriptionHistory))
	mux.HandleFunc("GET /api/subscription/check-access/{feature_name}", withRouteTimeout(crudRouteTimeout, h.checkAccess))
	mux.HandleFunc("POST /api/subscription/create-checkout-session", withRouteTimeout(stripeRouteTimeout, h.createCheckoutSession))
	mux.HandleFunc("POST /api/subscription/create-portal-session", withRouteTimeout(stripeRouteTimeout, h.createPortalSession))
	mux.HandleFunc("GET /api/subscription/invoices", withRouteTimeout(stripeRouteTimeout, h.getInvoices))
}

func withRouteTimeout(d time.Duration, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next(w, r.WithContext(ctx))
	}
}

func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func requireFirebaseUID(w http.ResponseWriter, r *http.Request) (string, bool) {
	uid := strings.TrimSpace(r.Header.Get("X-User-Firebase-UID"))
	if uid == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"detail": "unauthorized"})
		return "", false
	}
	return uid, true
}

func (h *BillingHandler) getSubscriptionStatus(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireFirebaseUID(w, r)
	if !ok {
		return
	}

	view, err := h.svc.GetSubscriptionStatus(r.Context(), uid)
	if err != nil {
		writeBillingError(w, err)
		return
	}

	writeCustomResponse(w, http.StatusOK, "Subscription status retrieved successfully", subscriptionStatusDataDTO{
		IsPro:              view.IsPro,
		SubscriptionStatus: view.SubscriptionStatus,
		TrialEligible:      view.TrialEligible,
		ExpiresAt:          formatTimePtr(view.ExpiresAt),
		Provider:           view.Provider,
		IsTrial:            view.IsTrial,
	})
}

func (h *BillingHandler) getSubscriptionHistory(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireFirebaseUID(w, r)
	if !ok {
		return
	}

	items, err := h.svc.GetSubscriptionHistory(r.Context(), uid)
	if err != nil {
		writeBillingError(w, err)
		return
	}

	out := make([]subscriptionHistoryItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, subscriptionHistoryItemDTO{
			ProductID:   it.ProductID,
			PurchasedAt: formatTimePtr(it.PurchasedAt),
			ExpiresAt:   formatTimePtr(it.ExpiresAt),
			CancelledAt: formatTimePtr(it.CancelledAt),
			IsTrial:     it.IsTrial,
			Provider:    it.Provider,
			LastEvent:   it.LastEvent,
		})
	}

	writeCustomResponse(w, http.StatusOK, "Subscription history retrieved successfully", out)
}

func (h *BillingHandler) checkAccess(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireFirebaseUID(w, r)
	if !ok {
		return
	}

	featureName := strings.TrimSpace(r.PathValue("feature_name"))
	hasAccess, err := h.svc.CheckAccess(r.Context(), uid, featureName)
	if err != nil {
		writeBillingError(w, err)
		return
	}

	writeCustomResponse(w, http.StatusOK, "Success", accessCheckDataDTO{HasAccess: hasAccess})
}

func (h *BillingHandler) createCheckoutSession(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireFirebaseUID(w, r)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	var req createCheckoutRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"detail": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "invalid request body"})
		return
	}
	if strings.TrimSpace(req.PriceID) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": "priceId is required"})
		return
	}

	sessionURL, err := h.svc.CreateCheckoutSession(r.Context(), uid, req.PriceID)
	if err != nil {
		writeBillingError(w, err)
		return
	}

	writeCustomResponse(w, http.StatusCreated, "Success", sessionURLDataDTO{URL: sessionURL})
}

func (h *BillingHandler) createPortalSession(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireFirebaseUID(w, r)
	if !ok {
		return
	}

	portalURL, err := h.svc.CreatePortalSession(r.Context(), uid)
	if err != nil {
		writeBillingError(w, err)
		return
	}

	writeCustomResponse(w, http.StatusOK, "Success", sessionURLDataDTO{URL: portalURL})
}

func (h *BillingHandler) getInvoices(w http.ResponseWriter, r *http.Request) {
	uid, ok := requireFirebaseUID(w, r)
	if !ok {
		return
	}

	res, err := h.svc.GetInvoices(r.Context(), uid)
	if err != nil {
		writeBillingError(w, err)
		return
	}

	out := make([]invoiceItemDTO, 0, len(res.Items))
	for _, inv := range res.Items {
		out = append(out, invoiceItemDTO{
			ID:            inv.ID,
			Plan:          inv.Plan,
			Date:          inv.Date,
			Amount:        inv.Amount,
			Status:        inv.Status,
			PDFURL:        inv.PDFURL,
			InvoiceNumber: inv.InvoiceNumber,
			Subtotal:      inv.Subtotal,
			Tax:           inv.Tax,
			Total:         inv.Total,
			PaymentMethod: inv.PaymentMethod,
			Description:   inv.Description,
		})
	}

	writeCustomResponse(w, http.StatusOK, res.Message, out)
}

func writeBillingError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "user not found"})
	case errors.Is(err, domain.ErrFeatureNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"detail": "feature not found"})
	case errors.Is(err, domain.ErrInvalidInput):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"detail": "invalid input"})
	case errors.Is(err, domain.ErrNoBillingAccount):
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "No billing account found"})
	case errors.Is(err, domain.ErrStripeBadRequest):
		writeJSON(w, http.StatusBadRequest, map[string]string{"detail": "Unable to process billing request. Please check your payment details and try again."})
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		slog.Error("billing upstream service unavailable", "err", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"detail": "upstream service unavailable"})
	default:
		slog.Error("billing handler internal error", "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "internal server error"})
	}
}

func writeCustomResponse(w http.ResponseWriter, code int, message string, data any) {
	writeJSON(w, code, customResponse{
		StatusCode: code,
		Message:    message,
		Data:       data,
	})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}
