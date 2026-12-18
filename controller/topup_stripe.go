package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/checkout/session"
	"github.com/stripe/stripe-go/v81/webhook"
	"github.com/thanhpk/randstr"
)

var stripeAdaptor = &StripeAdaptor{}

// StripePayRequest represents a payment request for Stripe checkout.
type StripePayRequest struct {
	// Amount is the quantity of units to purchase.
	Amount int64 `json:"amount"`
	// PaymentMethod specifies the payment method (e.g., "stripe").
	PaymentMethod string `json:"payment_method"`
	// SuccessURL is the optional custom URL to redirect after successful payment.
	// If empty, defaults to the server's console log page.
	SuccessURL string `json:"success_url,omitempty"`
	// CancelURL is the optional custom URL to redirect when payment is canceled.
	// If empty, defaults to the server's console topup page.
	CancelURL string `json:"cancel_url,omitempty"`
}

type StripeAdaptor struct {
}

func (*StripeAdaptor) RequestAmount(c *gin.Context, req *StripePayRequest) {
	if req.Amount < getStripeMinTopup() {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": getStripeMinTopup()}))
		return
	}
	if req.Amount > 10000 {
		paymentError(c, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": 10000}))
		return
	}
	id := c.GetInt("id")
	group, err := model.GetUserGroup(id, true)
	if err != nil {
		paymentError(c, common.NewMessage("Failed to get the user group"))
		return
	}
	if rejectInvalidCreditedQuota(c, id, getStripeCreditedQuota(req.Amount, group)) {
		return
	}
	payMoney := getStripePayMoney(float64(req.Amount), group)
	if payMoney <= 0.01 {
		paymentError(c, common.NewMessage("Payment amount is too low"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": strconv.FormatFloat(payMoney, 'f', 2, 64)})
}

func (*StripeAdaptor) RequestPay(c *gin.Context, req *StripePayRequest) {
	if !requirePaymentCompliance(c) {
		return
	}
	if !isStripeTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	if req.PaymentMethod != model.PaymentMethodStripe {
		paymentError(c, common.NewMessage("Unsupported payment channel"))
		return
	}
	minTopup := max(getStripeMinTopup(), 1)
	if req.Amount < minTopup {
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minTopup}), gin.H{"data": 10})
		return
	}
	if req.Amount > 10000 {
		common.ApiErrorStatus(c, http.StatusOK, common.NewMessage("Top-up amount cannot exceed {{max}}", map[string]any{"max": 10000}), gin.H{"data": 10})
		return
	}

	if req.SuccessURL != "" && common.ValidateRedirectURL(req.SuccessURL) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment success redirect URL is not in the trusted domain list"), gin.H{"data": ""})
		return
	}

	if req.CancelURL != "" && common.ValidateRedirectURL(req.CancelURL) != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Payment cancel redirect URL is not in the trusted domain list"), gin.H{"data": ""})
		return
	}

	id := c.GetInt("id")
	user, err := model.GetUserById(id, false)
	if err != nil || user == nil {
		paymentError(c, common.NewMessage("User does not exist"))
		return
	}
	// 预设档位折扣只降低实付金额，发放的积分仍按 req.Amount 与分组充值倍率计算。
	chargedMoney := getStripePayMoney(float64(req.Amount), user.Group)
	creditedQuota, err := validateCreditedQuota(getStripeCreditedQuota(req.Amount, user.Group))
	if err == nil {
		err = model.ValidateTopUpQuotaCapacity(id, creditedQuota)
	}
	if err != nil {
		paymentError(c, err)
		return
	}

	reference := fmt.Sprintf("new-api-ref-%d-%d-%s", user.Id, time.Now().UnixMilli(), randstr.String(4))
	referenceId := "ref_" + common.Sha1([]byte(reference))

	checkoutSession, err := genStripeLink(referenceId, user.StripeCustomer, user.Email, stripeChargeUnits(chargedMoney), req.SuccessURL, req.CancelURL)
	// Test→Live switch leaves a test-mode customer id on the user; live keys reject it.
	// Clear the stale binding and retry once without a customer so Checkout can create a live one.
	if err != nil && user.StripeCustomer != "" && strings.Contains(err.Error(), "No such customer") {
		logger.LogWarn(c.Request.Context(), fmt.Sprintf("Stripe customer 无效，清除后重试 user_id=%d customer=%s error=%q", id, user.StripeCustomer, err.Error()))
		_ = model.DB.Model(&model.User{}).Where("id = ?", id).Update("stripe_customer", "").Error
		user.StripeCustomer = ""
		checkoutSession, err = genStripeLink(referenceId, "", user.Email, stripeChargeUnits(chargedMoney), req.SuccessURL, req.CancelURL)
	}
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Stripe failed to create Checkout Session user_id=%d trade_no=%s amount=%d error=%q", id, referenceId, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	storedAmount := req.Amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens && common.QuotaPerUnit > 0 {
		storedAmount = decimal.NewFromInt(req.Amount).Div(decimal.NewFromFloat(common.QuotaPerUnit)).IntPart()
	}
	expectedMinor := checkoutSession.AmountSubtotal
	if expectedMinor <= 0 {
		expectedMinor = checkoutSession.AmountTotal
	}
	topUp := &model.TopUp{
		UserId:              id,
		Amount:              storedAmount,
		Money:               chargedMoney,
		CreditedQuota:       int64(creditedQuota),
		ExpectedAmountMinor: expectedMinor,
		ExpectedCurrency:    strings.ToUpper(string(checkoutSession.Currency)),
		ExpectedMode:        stripeModeString(checkoutSession.Livemode),
		ProviderSessionId:   checkoutSession.ID,
		TradeNo:             referenceId,
		PaymentMethod:       model.PaymentMethodStripe,
		PaymentProvider:     model.PaymentProviderStripe,
		CreateTime:          time.Now().Unix(),
		Status:              common.TopUpStatusPending,
	}
	err = topUp.Insert()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Stripe failed to create top-up order user_id=%d trade_no=%s amount=%d error=%q", id, referenceId, req.Amount, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	logger.LogInfo(c.Request.Context(), common.LogText("Stripe top-up order created user_id=%d trade_no=%s amount=%d money=%.2f", id, referenceId, req.Amount, chargedMoney))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"pay_link": checkoutSession.URL,
		},
	})
}

func RequestStripeAmount(c *gin.Context) {
	var req StripePayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	stripeAdaptor.RequestAmount(c, &req)
}

func RequestStripePay(c *gin.Context) {
	var req StripePayRequest
	err := c.ShouldBindJSON(&req)
	if err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	stripeAdaptor.RequestPay(c, &req)
}

func StripeWebhook(c *gin.Context) {
	ctx := c.Request.Context()
	if !isStripeWebhookEnabled() {
		logger.LogWarn(ctx, common.LogText("Stripe webhook rejected reason=webhook_disabled path=%q client_ip=%s", c.Request.RequestURI, c.ClientIP()))
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	payload, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe webhook failed to read request body path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}

	signature := c.GetHeader("Stripe-Signature")
	logger.LogInfo(ctx, common.LogText("Stripe webhook received request path=%q client_ip=%s has_signature=%t body_bytes=%d", c.Request.RequestURI, c.ClientIP(), signature != "", len(payload)))
	event, err := webhook.ConstructEventWithOptions(payload, signature, setting.StripeWebhookSecret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})

	if err != nil {
		logger.LogWarn(ctx, common.LogText("Stripe webhook signature verification failed path=%q client_ip=%s error=%q", c.Request.RequestURI, c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	callerIp := c.ClientIP()
	logger.LogInfo(ctx, common.LogText("Stripe webhook signature verified event_type=%s client_ip=%s path=%q", string(event.Type), callerIp, c.Request.RequestURI))
	var handleErr error
	switch event.Type {
	case stripe.EventTypeCheckoutSessionCompleted:
		handleErr = sessionCompleted(ctx, event, callerIp)
	case stripe.EventTypeCheckoutSessionExpired:
		handleErr = sessionExpired(ctx, event)
	case stripe.EventTypeCheckoutSessionAsyncPaymentSucceeded:
		handleErr = sessionAsyncPaymentSucceeded(ctx, event, callerIp)
	case stripe.EventTypeCheckoutSessionAsyncPaymentFailed:
		handleErr = sessionAsyncPaymentFailed(ctx, event, callerIp)
	default:
		logger.LogInfo(ctx, common.LogText("Stripe webhook ignored event event_type=%s client_ip=%s", string(event.Type), callerIp))
	}
	if handleErr != nil {
		c.AbortWithStatus(http.StatusInternalServerError)
		return
	}

	c.Status(http.StatusOK)
}

func sessionCompleted(ctx context.Context, event stripe.Event, callerIp string) error {
	customerId := event.GetObjectValue("customer")
	referenceId := event.GetObjectValue("client_reference_id")
	status := event.GetObjectValue("status")
	if "complete" != status {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.completed has unexpected status, ignored trade_no=%s status=%s client_ip=%s", referenceId, status, callerIp))
		return nil
	}

	paymentStatus := event.GetObjectValue("payment_status")
	if paymentStatus != "paid" {
		logger.LogInfo(ctx, common.LogText("Stripe Checkout payment not completed, waiting for async result trade_no=%s payment_status=%s client_ip=%s", referenceId, paymentStatus, callerIp))
		return nil
	}

	return fulfillOrder(ctx, event, referenceId, customerId, callerIp)
}

// sessionAsyncPaymentSucceeded handles delayed payment methods (bank transfer, SEPA, etc.)
// that confirm payment after the checkout session completes.
func sessionAsyncPaymentSucceeded(ctx context.Context, event stripe.Event, callerIp string) error {
	customerId := event.GetObjectValue("customer")
	referenceId := event.GetObjectValue("client_reference_id")
	logger.LogInfo(ctx, common.LogText("Stripe async payment succeeded trade_no=%s client_ip=%s", referenceId, callerIp))

	return fulfillOrder(ctx, event, referenceId, customerId, callerIp)
}

// sessionAsyncPaymentFailed marks orders as failed when delayed payment methods
// ultimately fail (e.g. bank transfer not received, SEPA rejected).
func sessionAsyncPaymentFailed(ctx context.Context, event stripe.Event, callerIp string) error {
	referenceId := event.GetObjectValue("client_reference_id")
	logger.LogWarn(ctx, common.LogText("Stripe async payment failed trade_no=%s client_ip=%s", referenceId, callerIp))

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed event missing order number client_ip=%s", callerIp))
		return nil
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)

	err := model.UpdatePendingSubscriptionOrderStatus(referenceId, model.PaymentProviderStripe, common.TopUpStatusFailed)
	if errors.Is(err, model.ErrSubscriptionOrderNotFound) {
		err = model.UpdatePendingTopUpStatus(referenceId, model.PaymentProviderStripe, common.TopUpStatusFailed)
	}
	switch {
	case err == nil:
		logger.LogInfo(ctx, common.LogText("Stripe order marked as failed trade_no=%s client_ip=%s", referenceId, callerIp))
		return nil
	case errors.Is(err, model.ErrSubscriptionOrderStatusInvalid), errors.Is(err, model.ErrTopUpStatusInvalid):
		logger.LogInfo(ctx, common.LogText("Stripe async payment failed but order not pending, ignored trade_no=%s client_ip=%s", referenceId, callerIp))
		return nil
	case errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpNotFound):
		logger.LogWarn(ctx, common.LogText("Stripe async payment failed for unmatched order trade_no=%s client_ip=%s error=%q", referenceId, callerIp, err.Error()))
		return nil
	default:
		logger.LogError(ctx, common.LogText("Stripe failed to record async payment failure trade_no=%s client_ip=%s error=%q", referenceId, callerIp, err.Error()))
		return err
	}
}

// fulfillOrder is the shared logic for crediting quota after payment is confirmed.
func fulfillOrder(ctx context.Context, event stripe.Event, referenceId string, customerId string, callerIp string) error {
	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe order completion missing order number client_ip=%s", callerIp))
		return nil
	}

	LockOrder(referenceId)
	defer UnlockOrder(referenceId)

	var (
		sessionID     string
		checkoutMode  string
		currency      string
		totalMinor    int64
		hasTotal      bool
		subtotalMinor int64
		hasSubtotal   bool
	)
	if event.Data != nil && len(event.Data.Raw) > 0 {
		var session struct {
			ID             string `json:"id"`
			Mode           string `json:"mode"`
			Currency       string `json:"currency"`
			AmountTotal    *int64 `json:"amount_total"`
			AmountSubtotal *int64 `json:"amount_subtotal"`
		}
		if err := common.Unmarshal(event.Data.Raw, &session); err != nil {
			logger.LogError(ctx, common.LogText("Stripe webhook failed to decode checkout session trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
			return nil
		}
		sessionID = strings.TrimSpace(session.ID)
		checkoutMode = strings.TrimSpace(session.Mode)
		currency = strings.ToUpper(strings.TrimSpace(session.Currency))
		if session.AmountTotal != nil && *session.AmountTotal >= 0 {
			totalMinor = *session.AmountTotal
			hasTotal = true
		}
		if session.AmountSubtotal != nil && *session.AmountSubtotal >= 0 {
			subtotalMinor = *session.AmountSubtotal
			hasSubtotal = true
		}
	} else {
		sessionID = strings.TrimSpace(event.GetObjectValue("id"))
		checkoutMode = strings.TrimSpace(event.GetObjectValue("mode"))
		currency = strings.ToUpper(strings.TrimSpace(event.GetObjectValue("currency")))
	}
	verifiedMinor, hasVerifiedAmount := totalMinor, hasTotal
	if setting.StripePromotionCodesEnabled && hasSubtotal {
		verifiedMinor = subtotalMinor
		hasVerifiedAmount = true
	}
	verification := &model.PaymentVerification{
		AmountMinor: verifiedMinor,
		HasAmount:   hasVerifiedAmount,
		Currency:    currency,
		Mode:        stripeModeString(event.Livemode),
		SessionId:   sessionID,
	}

	payload := map[string]any{
		"customer":   customerId,
		"session_id": sessionID,
		"mode":       checkoutMode,
		"currency":   currency,
		"event_type": string(event.Type),
	}
	if hasTotal {
		payload["amount_total"] = totalMinor
	}
	if checkoutMode == "" || checkoutMode == string(stripe.CheckoutSessionModeSubscription) {
		if err := model.CompleteSubscriptionOrderVerified(referenceId, common.GetJsonString(payload), model.PaymentProviderStripe, "", verification); err == nil {
			logger.LogInfo(ctx, common.LogText("Stripe subscription order processed trade_no=%s event_type=%s client_ip=%s", referenceId, string(event.Type), callerIp))
			return nil
		} else if !errors.Is(err, model.ErrSubscriptionOrderNotFound) {
			logger.LogError(ctx, common.LogText("Stripe subscription order processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
			if errors.Is(err, model.ErrPaymentMethodMismatch) ||
				errors.Is(err, model.ErrSubscriptionOrderStatusInvalid) ||
				errors.Is(err, model.ErrPaymentVerificationFailed) {
				return nil
			}
			return err
		}
		if checkoutMode == string(stripe.CheckoutSessionModeSubscription) {
			logger.LogWarn(ctx, common.LogText("Stripe subscription checkout has no matching subscription order trade_no=%s session_id=%s client_ip=%s", referenceId, sessionID, callerIp))
			return nil
		}
	}

	if checkoutMode != "" && checkoutMode != string(stripe.CheckoutSessionModePayment) {
		logger.LogWarn(ctx, common.LogText("Stripe top-up ignored unexpected checkout mode trade_no=%s mode=%s client_ip=%s", referenceId, checkoutMode, callerIp))
		return nil
	}

	err := model.Recharge(referenceId, customerId, callerIp, model.TopUpAnalyticsPayment{
		Currency:     currency,
		Amount:       stripeCheckoutMajorAmount(float64(totalMinor), currency),
		Verification: verification,
	})
	if err != nil {
		logger.LogError(ctx, common.LogText("Stripe top-up processing failed trade_no=%s event_type=%s client_ip=%s error=%q", referenceId, string(event.Type), callerIp, err.Error()))
		if errors.Is(err, model.ErrTopUpNotFound) ||
			errors.Is(err, model.ErrPaymentMethodMismatch) ||
			errors.Is(err, model.ErrTopUpStatusInvalid) ||
			errors.Is(err, model.ErrInvalidTopUpQuota) ||
			errors.Is(err, model.ErrTopUpQuotaLimitExceeded) ||
			errors.Is(err, model.ErrPaymentVerificationFailed) {
			return nil
		}
		return err
	}

	logger.LogInfo(ctx, common.LogText("Stripe top-up succeeded trade_no=%s amount_total=%.2f currency=%s event_type=%s client_ip=%s", referenceId, stripeCheckoutMajorAmount(float64(totalMinor), currency), currency, string(event.Type), callerIp))
	return nil
}

func stripeModeString(livemode bool) string {
	if livemode {
		return "live"
	}
	return "test"
}

func stripeCheckoutMajorAmount(minor float64, currency string) float64 {
	if currency == "" {
		return 0
	}
	// Stripe's zero-decimal charge currencies exclude ISK and UGX, which use
	// two decimal places in the API for backward compatibility.
	switch currency {
	case "BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "VND", "VUV", "XAF", "XOF", "XPF":
		return minor
	default:
		return minor / 100
	}
}

func sessionExpired(ctx context.Context, event stripe.Event) error {
	referenceId := event.GetObjectValue("client_reference_id")
	status := event.GetObjectValue("status")
	if "expired" != status {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.expired has unexpected status, ignored trade_no=%s status=%s", referenceId, status))
		return nil
	}

	if len(referenceId) == 0 {
		logger.LogWarn(ctx, common.LogText("Stripe checkout.expired missing order number"))
		return nil
	}

	// Subscription order expiration
	LockOrder(referenceId)
	defer UnlockOrder(referenceId)
	if err := model.ExpireSubscriptionOrder(referenceId, model.PaymentProviderStripe); err == nil {
		logger.LogInfo(ctx, common.LogText("Stripe subscription order expired trade_no=%s", referenceId))
		return nil
	} else if !errors.Is(err, model.ErrSubscriptionOrderNotFound) {
		logger.LogError(ctx, common.LogText("Stripe subscription order expiry processing failed trade_no=%s error=%q", referenceId, err.Error()))
		if errors.Is(err, model.ErrPaymentMethodMismatch) {
			return nil
		}
		return err
	}

	err := model.UpdatePendingTopUpStatus(referenceId, model.PaymentProviderStripe, common.TopUpStatusExpired)
	switch {
	case err == nil:
		logger.LogInfo(ctx, common.LogText("Stripe top-up order expired trade_no=%s", referenceId))
		return nil
	case errors.Is(err, model.ErrTopUpNotFound):
		logger.LogWarn(ctx, common.LogText("Stripe top-up order not found, cannot mark as expired trade_no=%s", referenceId))
		return nil
	case errors.Is(err, model.ErrPaymentMethodMismatch), errors.Is(err, model.ErrTopUpStatusInvalid):
		logger.LogInfo(ctx, common.LogText("Stripe top-up order expiry ignored trade_no=%s error=%q", referenceId, err.Error()))
		return nil
	default:
		logger.LogError(ctx, common.LogText("Stripe top-up order expiry processing failed trade_no=%s error=%q", referenceId, err.Error()))
		return err
	}
}

// genStripeLink generates a Stripe Checkout session URL for payment.
// It creates a new checkout session with the specified parameters and returns the payment URL.
//
// Parameters:
//   - referenceId: unique reference identifier for the transaction
//   - customerId: existing Stripe customer ID (empty string if new customer)
//   - email: customer email address for new customer creation
//   - amount: quantity of units to purchase
//   - successURL: custom URL to redirect after successful payment (empty for default)
//   - cancelURL: custom URL to redirect when payment is canceled (empty for default)
//
// Returns the checkout session URL or an error if the session creation fails.
func genStripeLink(referenceId string, customerId string, email string, amount int64, successURL string, cancelURL string) (*stripe.CheckoutSession, error) {
	if !strings.HasPrefix(setting.StripeApiSecret, "sk_") && !strings.HasPrefix(setting.StripeApiSecret, "rk_") {
		return nil, errors.New("invalid Stripe API key")
	}

	stripe.Key = setting.StripeApiSecret

	// Use custom URLs if provided, otherwise use defaults
	if successURL == "" {
		successURL = paymentReturnPath("/usage-logs")
	}
	if cancelURL == "" {
		cancelURL = paymentReturnPath("/wallet")
	}

	params := &stripe.CheckoutSessionParams{
		ClientReferenceID: stripe.String(referenceId),
		SuccessURL:        stripe.String(successURL),
		CancelURL:         stripe.String(cancelURL),
		LineItems: []*stripe.CheckoutSessionLineItemParams{
			{
				Price:    stripe.String(setting.StripePriceId),
				Quantity: stripe.Int64(amount),
			},
		},
		Mode:                stripe.String(string(stripe.CheckoutSessionModePayment)),
		AllowPromotionCodes: stripe.Bool(setting.StripePromotionCodesEnabled),
	}

	if "" == customerId {
		if "" != email {
			params.CustomerEmail = stripe.String(email)
		}

		params.CustomerCreation = stripe.String(string(stripe.CheckoutSessionCustomerCreationAlways))
	} else {
		params.Customer = stripe.String(customerId)
	}

	result, err := session.New(params)
	if err != nil {
		return nil, err
	}

	return result, nil
}

// stripeChargeUnits converts the payable money into the number of configured
// Stripe price units to charge. Preset discounts live in the money amount, so
// the checkout quantity has to be derived from it rather than from the requested
// credit amount; otherwise the session charges list price while the wallet
// shows the discounted one.
func stripeChargeUnits(payMoney float64) int64 {
	unitPrice := setting.StripeUnitPrice
	if unitPrice <= 0 {
		unitPrice = 1
	}
	units := int64(math.Round(payMoney / unitPrice))
	if units < 1 {
		units = 1
	}
	return units
}

func getStripeCreditedQuota(amount int64, group string) decimal.Decimal {
	topUpGroupRatio := common.GetTopupGroupRatio(group)
	if topUpGroupRatio == 0 {
		topUpGroupRatio = 1
	}
	base := decimal.NewFromInt(amount)
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		return base.Mul(decimal.NewFromFloat(topUpGroupRatio))
	}
	return base.
		Mul(decimal.NewFromFloat(topUpGroupRatio)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit))
}

func getStripePayMoney(amount float64, group string) float64 {
	originalAmount := amount
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		amount = amount / common.QuotaPerUnit
	}
	// Using float64 for monetary calculations is acceptable here due to the small amounts involved
	topupGroupRatio := common.GetTopupGroupRatio(group)
	if topupGroupRatio == 0 {
		topupGroupRatio = 1
	}
	// apply optional preset discount by the original request amount (if configured), default 1.0
	discount := 1.0
	if ds, ok := operation_setting.GetPaymentSetting().AmountDiscount[int(originalAmount)]; ok {
		if ds > 0 {
			discount = ds
		}
	}
	payMoney := amount * setting.StripeUnitPrice * topupGroupRatio * discount
	return payMoney
}

func getStripeMinTopup() int64 {
	minTopup := setting.StripeMinTopUp
	if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens {
		minTopup = minTopup * int(common.QuotaPerUnit)
	}
	return int64(minTopup)
}
