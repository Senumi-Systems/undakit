package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/senumi-systems/undakit-engine/internal/doctype"
	"github.com/senumi-systems/undakit-engine/internal/orm"
	"github.com/senumi-systems/undakit-engine/internal/payment"
)

// Public checkout is deliberately an opt-in projection of a stored View
// action. It never accepts payment values or destinations from the browser.
type publicCheckoutRequest struct {
	Route       string `json:"route"`
	ComponentID string `json:"component_id"`
	ActionID    string `json:"action_id"`
	SourceID    string `json:"source_id"`
}

type publicCheckoutStatusRequest struct {
	Capability string `json:"capability"`
}

type publicCheckoutConfig struct {
	Enabled            bool
	SourceDocType      string
	AmountField        string
	ContactField       string
	Provider           string
	Currency           string
	PaymentMethodID    string
	PaymentMethodField string
	PurposeField       string
}

func publicCheckoutAction(reg *doctype.Registry, route, componentID, actionID string) (*doctype.ViewComponent, *doctype.ViewAction, publicCheckoutConfig, error) {
	if reg == nil || route == "" || componentID == "" || actionID == "" {
		return nil, nil, publicCheckoutConfig{}, errors.New("checkout is not available")
	}
	if !strings.HasPrefix(route, "/") {
		route = "/" + route
	}
	view := reg.Views.GetByRoute(route)
	if view == nil || view.PublicAccess == nil || !view.PublicAccess.Enabled || !view.PublicAccess.AllowMutations {
		return nil, nil, publicCheckoutConfig{}, errors.New("checkout is not available")
	}
	for i := range view.Components {
		component := &view.Components[i]
		if component.ID != componentID || !view.PublicAccess.AllowsComponent(componentID) {
			continue
		}
		for j := range component.Actions {
			action := &component.Actions[j]
			if action.ID != actionID || action.Type != "create_transaction" {
				continue
			}
			config, err := parsePublicCheckoutConfig(action.Config["public_checkout"])
			if err != nil || !config.Enabled || config.SourceDocType == "" || component.SourceDocType != config.SourceDocType || config.AmountField == "" || config.ContactField == "" || config.Provider == "" {
				return nil, nil, publicCheckoutConfig{}, errors.New("checkout is not available")
			}
			methodCount := 0
			if config.PaymentMethodID != "" {
				methodCount++
			}
			if config.PaymentMethodField != "" {
				methodCount++
			}
			if methodCount > 1 || ((config.Provider == "daraja" || config.Provider == "cashfin") && methodCount != 1) {
				return nil, nil, publicCheckoutConfig{}, errors.New("checkout is not available")
			}
			return component, action, config, nil
		}
	}
	return nil, nil, publicCheckoutConfig{}, errors.New("checkout is not available")
}

func parsePublicCheckoutConfig(raw any) (publicCheckoutConfig, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return publicCheckoutConfig{}, errors.New("missing public checkout config")
	}
	str := func(key string) string {
		value, exists := m[key]
		if !exists || value == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(value))
	}
	if m["enabled"] != true {
		return publicCheckoutConfig{}, errors.New("public checkout is not enabled")
	}
	return publicCheckoutConfig{
		Enabled: true, SourceDocType: str("source_doctype"), AmountField: str("amount_field"),
		ContactField: str("contact_field"), Provider: str("provider"), Currency: str("currency"),
		PaymentMethodID: str("payment_method_id"), PaymentMethodField: str("payment_method_field"),
		PurposeField: str("purpose_field"),
	}, nil
}

func (h *Handler) HandlePublicCheckoutStart(c *gin.Context) {
	var req publicCheckoutRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.SourceID) == "" {
		badRequestError(c, "payment.invalid", "Invalid checkout request", nil)
		return
	}
	component, action, config, err := publicCheckoutAction(h.siteRegistry(c), req.Route, req.ComponentID, req.ActionID)
	if err != nil {
		writeError(c, http.StatusNotFound, "checkout.not_available", "Checkout is not available", nil)
		return
	}
	dt := h.siteRegistry(c).Get(config.SourceDocType)
	if dt == nil || dt.ModuleOwnerID != "" || dt.PublicAccess == nil || !dt.PublicAccess.Enabled {
		writeError(c, http.StatusNotFound, "checkout.not_available", "Checkout is not available", nil)
		return
	}
	doc, err := h.siteTx(c).GetDoc(dt, strings.TrimSpace(req.SourceID), "")
	if err != nil {
		if errors.Is(err, orm.ErrNotFound) {
			writeError(c, http.StatusNotFound, "checkout.not_available", "Checkout is not available", nil)
		} else {
			internalError(c, "load public checkout source", err)
		}
		return
	}
	amountValue := doc.Get(config.AmountField)
	amount, err := decimal.NewFromString(strings.TrimSpace(fmt.Sprint(amountValue)))
	contact := strings.TrimSpace(fmt.Sprint(doc.Get(config.ContactField)))
	if err != nil || !amount.IsPositive() || contact == "" {
		badRequestError(c, "payment.source_invalid", "The checkout source is not ready for payment", nil)
		return
	}
	methodID := config.PaymentMethodID
	if config.PaymentMethodField != "" {
		methodID = strings.TrimSpace(fmt.Sprint(doc.Get(config.PaymentMethodField)))
	}
	if methodID == "<nil>" {
		methodID = ""
	}
	if ((config.Provider == "daraja" || config.Provider == "cashfin") && methodID == "") || contact == "<nil>" {
		badRequestError(c, "payment.source_invalid", "The checkout source is not ready for payment", nil)
		return
	}
	purpose := ""
	if config.PurposeField != "" {
		purpose = strings.TrimSpace(fmt.Sprint(doc.Get(config.PurposeField)))
	}
	if purpose == "<nil>" {
		purpose = ""
	}
	svc := h.paymentService(c)
	if svc == nil {
		notFoundError(c, "payment.not_configured", "Payments are not configured", nil)
		return
	}
	if _, ok := svc.Providers.Get(config.Provider); !ok {
		writeError(c, http.StatusServiceUnavailable, "payment.provider_unavailable", "The configured payment provider is unavailable", nil)
		return
	}
	input := payment.RequestInput{
		Provider: config.Provider, Amount: amount, Currency: config.Currency, Contact: contact,
		SourceDoctype: config.SourceDocType, SourceID: doc.Name, PaymentMethodID: methodID,
		BusinessName: strings.TrimSpace(h.resolveTenantExperience(c).Branding.AppName), Purpose: purpose,
		IdempotencyKey: publicCheckoutIdempotencyKey(c.GetString("site_name"), req.Route, component.ID, action.ID, config.SourceDocType, doc.Name),
	}
	store, ok := svc.Store.(*payment.SQLStore)
	if !ok {
		writeError(c, http.StatusServiceUnavailable, "payment.status_unavailable", "Public payment status is unavailable", nil)
		return
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		internalError(c, "create public checkout capability", err)
		return
	}
	token := hex.EncodeToString(tokenBytes)
	tokenHash := sha256.Sum256([]byte(token))
	if err := store.BindPublicStatusCapability(c.Request.Context(), c.GetString("site_name"), hex.EncodeToString(tokenHash[:]), input.IdempotencyKey); err != nil {
		internalError(c, "persist public checkout capability", err)
		return
	}
	if config.Provider == "daraja" || config.Provider == "cashfin" {
		method, methodErr := h.receivingMethod(c, methodID)
		if methodErr != nil {
			badRequestError(c, "payment.method_invalid", "The configured payment method is unavailable", nil)
			return
		}
		if config.Currency != "" && !strings.EqualFold(config.Currency, method.Currency) {
			badRequestError(c, "payment.currency_mismatch", "The configured payment currency does not match the receiving method", nil)
			return
		}
		input.DestinationType, input.DestinationNumber, input.AccountReference = method.DestinationType, method.DestinationNumber, method.AccountReference
		input.Currency = method.Currency
	}
	intent, err := svc.Request(c.Request.Context(), c.GetString("site_name"), "public-view", input)
	if err != nil {
		paymentError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"capability": token, "state": intent.State}})
}

func (h *Handler) HandlePublicCheckoutStatus(c *gin.Context) {
	var req publicCheckoutStatusRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<10)
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Capability) != 64 {
		writeError(c, http.StatusNotFound, "payment.not_found", "Payment status is not available", nil)
		return
	}
	svc := h.paymentService(c)
	if svc == nil {
		writeError(c, http.StatusNotFound, "payment.not_found", "Payment status is not available", nil)
		return
	}
	store, ok := svc.Store.(*payment.SQLStore)
	if !ok {
		writeError(c, http.StatusNotFound, "payment.not_found", "Payment status is not available", nil)
		return
	}
	tokenHash := sha256.Sum256([]byte(req.Capability))
	idemKey, err := store.PublicIdempotencyKeyByStatusCapability(c.Request.Context(), c.GetString("site_name"), hex.EncodeToString(tokenHash[:]))
	if err != nil {
		writeError(c, http.StatusNotFound, "payment.not_found", "Payment status is not available", nil)
		return
	}
	intent, err := svc.Store.GetByKey(c.Request.Context(), c.GetString("site_name"), idemKey)
	if err != nil {
		writeError(c, http.StatusNotFound, "payment.not_found", "Payment status is not available", nil)
		return
	}
	if intent.State == payment.StateSubmitting || intent.State == payment.StatePending || intent.State == payment.StateUnknown {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		refreshed, reconcileErr := svc.Reconcile(ctx, c.GetString("site_name"), intent)
		cancel()
		if reconcileErr != nil {
			slog.Warn("public checkout payment reconciliation failed", "site", c.GetString("site_name"), "intent_id", intent.ID, "error", reconcileErr)
		} else {
			intent = refreshed
			if err := h.acceptPaymentWorkflowOutcome(c, intent); err != nil {
				internalError(c, "public checkout workflow signal failed", err)
				return
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"state": intent.State}})
}

func publicCheckoutIdempotencyKey(site, route, component, action, sourceType, sourceID string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{site, route, component, action, sourceType, sourceID}, "\x00")))
	return "public-checkout:" + hex.EncodeToString(sum[:])
}
