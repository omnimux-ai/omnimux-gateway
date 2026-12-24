package controller

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/webhook"
	"github.com/waffo-com/waffo-go/core"
	"github.com/waffo-com/waffo-go/utils"
)

// A preset volume discount must reach the Stripe checkout: the wallet quotes the
// discounted money from getStripePayMoney, so the charged quantity has to be
// derived from the same number, otherwise the session charges list price while
// the order records the discounted one.
func TestStripeChargeUnitsFollowsPresetDiscount(t *testing.T) {
	originalUnitPrice := setting.StripeUnitPrice
	originalQuotaDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	originalDiscounts := make(map[int]float64, len(operation_setting.GetPaymentSetting().AmountDiscount))
	maps.Copy(originalDiscounts, operation_setting.GetPaymentSetting().AmountDiscount)
	originalTopupGroupRatio := common.TopupGroupRatio2JSONString()

	t.Cleanup(func() {
		setting.StripeUnitPrice = originalUnitPrice
		operation_setting.GetGeneralSetting().QuotaDisplayType = originalQuotaDisplayType
		operation_setting.GetPaymentSetting().AmountDiscount = originalDiscounts
		require.NoError(t, common.UpdateTopupGroupRatioByJSONString(originalTopupGroupRatio))
	})

	setting.StripeUnitPrice = 1
	operation_setting.GetPaymentSetting().AmountDiscount = map[int]float64{
		300:  0.95,
		1000: 0.9,
		3000: 0.85,
	}
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))

	testCases := []struct {
		name      string
		amount    int64
		wantMoney float64
		wantUnits int64
	}{
		{name: "no preset discount charges list price", amount: 50, wantMoney: 50, wantUnits: 50},
		{name: "5 percent preset discount", amount: 300, wantMoney: 285, wantUnits: 285},
		{name: "10 percent preset discount", amount: 1000, wantMoney: 900, wantUnits: 900},
		{name: "15 percent preset discount", amount: 3000, wantMoney: 2550, wantUnits: 2550},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			payMoney := getStripePayMoney(float64(tc.amount), "default")
			require.InDelta(t, tc.wantMoney, payMoney, 1e-9)
			require.Equal(t, tc.wantUnits, stripeChargeUnits(payMoney))
		})
	}
}

func TestStripeChargeUnitsScalesWithUnitPrice(t *testing.T) {
	originalUnitPrice := setting.StripeUnitPrice
	t.Cleanup(func() { setting.StripeUnitPrice = originalUnitPrice })

	testCases := []struct {
		name      string
		unitPrice float64
		payMoney  float64
		wantUnits int64
	}{
		{name: "dollar unit price", unitPrice: 1, payMoney: 285, wantUnits: 285},
		{name: "multi dollar unit price", unitPrice: 2.5, payMoney: 250, wantUnits: 100},
		{name: "invalid unit price falls back to one", unitPrice: 0, payMoney: 42, wantUnits: 42},
		{name: "never returns zero units", unitPrice: 100, payMoney: 10, wantUnits: 1},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			setting.StripeUnitPrice = tc.unitPrice
			require.Equal(t, tc.wantUnits, stripeChargeUnits(tc.payMoney))
		})
	}
}

func TestPaymentTopUpCreditedQuotaAndManualComplete(t *testing.T) {
	db := paymentOrderTestDatabase(t)
	oldQuotaPerUnit := common.QuotaPerUnit
	oldStripeUnitPrice := setting.StripeUnitPrice
	common.QuotaPerUnit = 500_000
	setting.StripeUnitPrice = 8.0
	t.Cleanup(func() {
		common.QuotaPerUnit = oldQuotaPerUnit
		setting.StripeUnitPrice = oldStripeUnitPrice
	})

	user, _ := paymentTestBuyer(t, db)
	// C-1: Stripe order with UnitPrice=8.0 (Money=80.0 for Amount=10) must credit
	// 10 * 500,000 = 5,000,000 quota, never Money * 500,000 = 40,000,000.
	stripeOrder := &model.TopUp{
		UserId:              user.Id,
		Amount:              10,
		Money:               80.0,
		CreditedQuota:       5_000_000,
		ExpectedAmountMinor: 8000,
		ExpectedCurrency:    "CNY",
		ExpectedMode:        "live",
		ProviderSessionId:   "cs_live_expected",
		TradeNo:             "stripe-unitprice-c1",
		PaymentMethod:       model.PaymentMethodStripe,
		PaymentProvider:     model.PaymentProviderStripe,
		Status:              common.TopUpStatusPending,
	}
	require.NoError(t, stripeOrder.Insert())
	require.NoError(t, model.Recharge(stripeOrder.TradeNo, "cus_c1", "127.0.0.1", model.TopUpAnalyticsPayment{
		Currency: "CNY",
		Amount:   80.0,
		Verification: &model.PaymentVerification{
			AmountMinor: 8000,
			HasAmount:   true,
			Currency:    "CNY",
			Mode:        "live",
			SessionId:   "cs_live_expected",
		},
	}))

	var updated model.User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, 5_000_000, updated.Quota)

	// Legacy Stripe order (CreditedQuota=0) with UnitPrice=8.0 completed manually
	// must also credit Amount * QuotaPerUnit, not Money * QuotaPerUnit.
	legacyStripe := &model.TopUp{
		UserId:          user.Id,
		Amount:          2,
		Money:           16.0,
		TradeNo:         "stripe-legacy-manual",
		PaymentMethod:   model.PaymentMethodStripe,
		PaymentProvider: model.PaymentProviderStripe,
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, legacyStripe.Insert())
	require.NoError(t, model.ManualCompleteTopUp(legacyStripe.TradeNo, "127.0.0.1"))

	// M-2: Creem ManualCompleteTopUp must credit Amount (already quota), never Amount * 500,000.
	creemManual := &model.TopUp{
		UserId:          user.Id,
		Amount:          500_000,
		Money:           1.0,
		TradeNo:         "creem-manual-quota",
		PaymentMethod:   model.PaymentMethodCreem,
		PaymentProvider: model.PaymentProviderCreem,
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, creemManual.Insert())
	require.NoError(t, model.ManualCompleteTopUp(creemManual.TradeNo, "127.0.0.1"))

	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, 5_000_000+1_000_000+500_000, updated.Quota)
}

func TestPaymentWebhookVerificationRejectsTamperedCallbacks(t *testing.T) {
	db := paymentOrderTestDatabase(t)
	configureStripePaymentTest(t)
	configureWaffoPaymentTest(t)
	user, plan := paymentTestBuyer(t, db)

	oldCreemKey, oldCreemProducts, oldCreemSecret, oldCreemTest := setting.CreemApiKey, setting.CreemProducts, setting.CreemWebhookSecret, setting.CreemTestMode
	oldPayAddr, oldEpayID, oldEpayKey, oldPayMethods := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey, operation_setting.PayMethods
	t.Cleanup(func() {
		setting.CreemApiKey, setting.CreemProducts, setting.CreemWebhookSecret, setting.CreemTestMode = oldCreemKey, oldCreemProducts, oldCreemSecret, oldCreemTest
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey, operation_setting.PayMethods = oldPayAddr, oldEpayID, oldEpayKey, oldPayMethods
	})

	// 1. Stripe: reject underpayment, currency mismatch, test-mode replay, wrong session, and mode confusion.
	stripeTopUp := &model.TopUp{
		UserId:              user.Id,
		Amount:              10,
		Money:               10,
		CreditedQuota:       5_000_000,
		ExpectedAmountMinor: 1000,
		ExpectedCurrency:    "USD",
		ExpectedMode:        "live",
		ProviderSessionId:   "cs_live_1",
		TradeNo:             "stripe-verify-topup",
		PaymentMethod:       model.PaymentMethodStripe,
		PaymentProvider:     model.PaymentProviderStripe,
		Status:              common.TopUpStatusPending,
	}
	require.NoError(t, stripeTopUp.Insert())

	postStripeCustom := func(livemode bool, obj gin.H) *httptest.ResponseRecorder {
		body, err := common.Marshal(gin.H{
			"id":       "evt_verify",
			"object":   "event",
			"livemode": livemode,
			"type":     stripe.EventTypeCheckoutSessionCompleted,
			"data":     gin.H{"object": obj},
		})
		require.NoError(t, err)
		sig := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: body, Secret: setting.StripeWebhookSecret}).Header
		return postPaymentTestEvent(StripeWebhook, string(body), "Stripe-Signature", sig)
	}

	tamperedStripe := []gin.H{
		{"id": "cs_live_1", "mode": "payment", "client_reference_id": stripeTopUp.TradeNo, "customer": "cus_1", "amount_total": 100, "currency": "usd", "status": "complete", "payment_status": "paid"},
		{"id": "cs_live_1", "mode": "payment", "client_reference_id": stripeTopUp.TradeNo, "customer": "cus_1", "amount_total": 1000, "currency": "jpy", "status": "complete", "payment_status": "paid"},
		{"id": "cs_live_other", "mode": "payment", "client_reference_id": stripeTopUp.TradeNo, "customer": "cus_1", "amount_total": 1000, "currency": "usd", "status": "complete", "payment_status": "paid"},
		{"id": "cs_live_1", "mode": "subscription", "client_reference_id": stripeTopUp.TradeNo, "customer": "cus_1", "amount_total": 1000, "currency": "usd", "status": "complete", "payment_status": "paid"},
	}
	for _, obj := range tamperedStripe {
		rec := postStripeCustom(true, obj)
		assert.Equal(t, http.StatusOK, rec.Code)
		status, _ := paymentTestState(t, false, stripeTopUp.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, status)
	}
	// Test-mode event against live order must also fail without triggering retries.
	recTestMode := postStripeCustom(false, gin.H{"id": "cs_live_1", "mode": "payment", "client_reference_id": stripeTopUp.TradeNo, "customer": "cus_1", "amount_total": 1000, "currency": "usd", "status": "complete", "payment_status": "paid"})
	assert.Equal(t, http.StatusOK, recTestMode.Code)
	status, _ := paymentTestState(t, false, stripeTopUp.TradeNo)
	assert.Equal(t, common.TopUpStatusPending, status)

	// 2. Creem: reject test-mode replay, wrong product, and underpayment; fail closed on empty secret.
	setting.CreemApiKey = "creem_key"
	setting.CreemProducts = `[{"productId":"prod_big","name":"Big","price":100,"currency":"USD","quota":50000000}]`
	setting.CreemWebhookSecret = "creem_wh_secret"
	setting.CreemTestMode = false
	assert.False(t, verifyCreemSignature("payload", "sig", ""), "empty secret must fail closed even in test mode")
	setting.CreemTestMode = true
	assert.False(t, verifyCreemSignature("payload", "sig", ""), "empty secret must fail closed in test mode")
	setting.CreemTestMode = false

	creemOrder := &model.TopUp{
		UserId:              user.Id,
		Amount:              50_000_000,
		Money:               100,
		CreditedQuota:       50_000_000,
		ExpectedAmountMinor: 10000,
		ExpectedCurrency:    "USD",
		ExpectedMode:        "live",
		ProviderProductId:   "prod_big",
		TradeNo:             "creem-verify-topup",
		PaymentMethod:       model.PaymentMethodCreem,
		PaymentProvider:     model.PaymentProviderCreem,
		Status:              common.TopUpStatusPending,
	}
	require.NoError(t, creemOrder.Insert())
	for _, payload := range []string{
		fmt.Sprintf(`{"id":"e1","eventType":"checkout.completed","object":{"request_id":%q,"mode":"test","product":{"id":"prod_big"},"order":{"id":"o1","status":"paid","type":"onetime","currency":"USD","amount_paid":10000}}}`, creemOrder.TradeNo),
		fmt.Sprintf(`{"id":"e2","eventType":"checkout.completed","object":{"request_id":%q,"mode":"live","product":{"id":"prod_cheap"},"order":{"id":"o2","status":"paid","type":"onetime","currency":"USD","amount_paid":10000}}}`, creemOrder.TradeNo),
		fmt.Sprintf(`{"id":"e3","eventType":"checkout.completed","object":{"request_id":%q,"mode":"live","product":{"id":"prod_big"},"order":{"id":"o3","status":"paid","type":"onetime","currency":"USD","amount_paid":100}}}`, creemOrder.TradeNo),
	} {
		rec := postPaymentTestEvent(CreemWebhook, payload, CreemSignatureHeader, generateCreemSignature(payload, setting.CreemWebhookSecret))
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		st, _ := paymentTestState(t, false, creemOrder.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, st)
	}

	// 3. Waffo: reject underpayment and currency mismatch.
	waffoOrder := &model.TopUp{
		UserId:              user.Id,
		Amount:              10,
		Money:               10,
		CreditedQuota:       5_000_000,
		ExpectedAmountMinor: 1000,
		ExpectedCurrency:    "USD",
		TradeNo:             "waffo-verify-topup",
		PaymentMethod:       model.PaymentMethodWaffo,
		PaymentProvider:     model.PaymentProviderWaffo,
		Status:              common.TopUpStatusPending,
	}
	require.NoError(t, waffoOrder.Insert())
	for _, note := range []core.PaymentNotificationResult{
		{MerchantOrderID: waffoOrder.TradeNo, OrderStatus: core.OrderStatusPaySuccess, OrderCurrency: "USD", OrderAmount: "1.00"},
		{MerchantOrderID: waffoOrder.TradeNo, OrderStatus: core.OrderStatusPaySuccess, OrderCurrency: "JPY", OrderAmount: "1000"},
	} {
		body, err := common.Marshal(core.PaymentNotification{EventType: core.EventPayment, Result: &note})
		require.NoError(t, err)
		sig, err := utils.Sign(string(body), setting.WaffoPrivateKey)
		require.NoError(t, err)
		postPaymentTestEvent(WaffoWebhook, string(body), core.HeaderSignature, sig)
		st, _ := paymentTestState(t, false, waffoOrder.TradeNo)
		assert.Equal(t, common.TopUpStatusPending, st)
	}

	// 4. Epay subscription: reject when webhook disabled and reject underpayment.
	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = "epay_secret"
	operation_setting.PayMethods = nil // disabled
	subOrder := &model.SubscriptionOrder{
		UserId:              user.Id,
		PlanId:              plan.Id,
		Money:               10,
		ExpectedAmountMinor: 1000,
		TradeNo:             "sub-epay-verify",
		PaymentMethod:       "alipay",
		PaymentProvider:     model.PaymentProviderEpay,
		Status:              common.TopUpStatusPending,
	}
	require.NoError(t, subOrder.Insert())

	buildEpayReq := func(money, pid string) *http.Request {
		sign := epay.MD5String(fmt.Sprintf("money=%s&name=sub&out_trade_no=%s&pid=%s&trade_status=%s&type=alipay", money, subOrder.TradeNo, pid, epay.StatusTradeSuccess), operation_setting.EpayKey)
		q := url.Values{"pid": {pid}, "type": {"alipay"}, "money": {money}, "name": {"sub"}, "out_trade_no": {subOrder.TradeNo}, "trade_status": {epay.StatusTradeSuccess}, "sign_type": {"MD5"}, "sign": {sign}}
		return httptest.NewRequest(http.MethodGet, "/api/subscription/epay/notify?"+q.Encode(), nil)
	}

	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = buildEpayReq("10.00", "epay_id")
	SubscriptionEpayNotify(ctx)
	assert.Equal(t, "fail", rec.Body.String())

	// Enable Epay, then send underpaid callback ("0.01" vs expected "10.00").
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	rec = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(rec)
	ctx.Request = buildEpayReq("0.01", "epay_id")
	SubscriptionEpayNotify(ctx)
	assert.Equal(t, "fail", rec.Body.String())
	st, _ := paymentTestState(t, true, subOrder.TradeNo)
	assert.Equal(t, common.TopUpStatusPending, st)
}

func TestCreemSubscriptionUsesPlanCurrencyUnderCNYDisplay(t *testing.T) {
	db := paymentOrderTestDatabase(t)
	user, _ := paymentTestBuyer(t, db)
	plan := model.SubscriptionPlan{
		Title:          "USD Plan Under CNY Display",
		PriceAmount:    29,
		Currency:       "usd",
		Enabled:        true,
		DurationUnit:   model.SubscriptionDurationMonth,
		DurationValue:  1,
		CreemProductId: "prod_sub_29",
	}
	require.NoError(t, db.Create(&plan).Error)
	model.InvalidateSubscriptionPlanCache(plan.Id)
	t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })

	oldDisplayType := operation_setting.GetGeneralSetting().QuotaDisplayType
	oldCreemKey, oldCreemProducts, oldCreemSecret, oldCreemTest := setting.CreemApiKey, setting.CreemProducts, setting.CreemWebhookSecret, setting.CreemTestMode
	t.Cleanup(func() {
		operation_setting.GetGeneralSetting().QuotaDisplayType = oldDisplayType
		setting.CreemApiKey, setting.CreemProducts, setting.CreemWebhookSecret, setting.CreemTestMode = oldCreemKey, oldCreemProducts, oldCreemSecret, oldCreemTest
	})
	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeCNY
	setting.CreemApiKey, setting.CreemWebhookSecret, setting.CreemTestMode = "fixture-api-key", "fixture-signing-key", false
	setting.CreemProducts = `[{"productId":"prod_sub_29","name":"Sub 29","price":29,"currency":"USD","quota":500000}]`

	var reference string
	http.DefaultTransport = paymentTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/v1/checkouts", req.URL.Path)
		var checkout CreemCheckoutRequest
		require.NoError(t, common.DecodeJson(req.Body, &checkout))
		reference = checkout.RequestId
		return paymentTestResponse(http.StatusOK, `{"id":"checkout_sub_29","checkout_url":"https://creem.test/checkout/sub_29"}`), nil
	})

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(fmt.Sprintf(`{"plan_id":%d}`, plan.Id)))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", user.Id)
	SubscriptionRequestCreemPay(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotEmpty(t, reference)

	order := model.GetSubscriptionOrderByTradeNo(reference)
	require.NotNil(t, order)
	assert.Equal(t, "USD", order.ExpectedCurrency)
	assert.Equal(t, int64(2900), order.ExpectedAmountMinor)

	webhookBody := fmt.Sprintf(`{"id":"evt_sub_29","eventType":"checkout.completed","object":{"request_id":%q,"mode":"live","product":{"id":"prod_sub_29"},"order":{"id":"ord_sub_29","status":"paid","type":"onetime","currency":"USD","amount_paid":2900,"mode":"live"}}}`, reference)
	whRec := postPaymentTestEvent(CreemWebhook, webhookBody, CreemSignatureHeader, generateCreemSignature(webhookBody, setting.CreemWebhookSecret))
	require.Equal(t, http.StatusOK, whRec.Code)
	st, _ := paymentTestState(t, true, reference)
	assert.Equal(t, common.TopUpStatusSuccess, st)
}

func TestStripeWebhookHandlesLargeAndZeroDecimalMinorAmounts(t *testing.T) {
	db := paymentOrderTestDatabase(t)
	configureStripePaymentTest(t)
	user, _ := paymentTestBuyer(t, db)

	for _, tc := range []struct {
		name        string
		tradeNo     string
		sessionID   string
		currency    string
		amountMinor int64
	}{
		{
			name:        "USD $10,000 (1,000,000 minor units)",
			tradeNo:     "stripe-large-usd",
			sessionID:   "cs_live_large_usd",
			currency:    "USD",
			amountMinor: 1000000,
		},
		{
			name:        "JPY 1,250,000 zero-decimal minor units",
			tradeNo:     "stripe-large-jpy",
			sessionID:   "cs_live_large_jpy",
			currency:    "JPY",
			amountMinor: 1250000,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tu := &model.TopUp{
				UserId:              user.Id,
				Amount:              10000,
				Money:               float64(tc.amountMinor) / 100,
				CreditedQuota:       500000,
				ExpectedAmountMinor: tc.amountMinor,
				ExpectedCurrency:    tc.currency,
				ExpectedMode:        "live",
				ProviderSessionId:   tc.sessionID,
				TradeNo:             tc.tradeNo,
				PaymentMethod:       model.PaymentMethodStripe,
				PaymentProvider:     model.PaymentProviderStripe,
				Status:              common.TopUpStatusPending,
			}
			require.NoError(t, tu.Insert())

			body, err := common.Marshal(gin.H{
				"id":       "evt_" + tc.tradeNo,
				"object":   "event",
				"livemode": true,
				"type":     stripe.EventTypeCheckoutSessionCompleted,
				"data": gin.H{"object": gin.H{
					"id":                  tc.sessionID,
					"mode":                "payment",
					"status":              "complete",
					"payment_status":      "paid",
					"currency":            strings.ToLower(tc.currency),
					"amount_total":        tc.amountMinor,
					"amount_subtotal":     tc.amountMinor,
					"client_reference_id": tc.tradeNo,
					"customer":            "cus_large",
				}},
			})
			require.NoError(t, err)
			sig := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: body, Secret: setting.StripeWebhookSecret}).Header
			rec := postPaymentTestEvent(StripeWebhook, string(body), "Stripe-Signature", sig)
			require.Equal(t, http.StatusOK, rec.Code)

			st, _ := paymentTestState(t, false, tc.tradeNo)
			assert.Equal(t, common.TopUpStatusSuccess, st)
		})
	}
}

func TestEpayLogRedactsSignFromQueryAndParams(t *testing.T) {
	db := paymentOrderTestDatabase(t)
	user, _ := paymentTestBuyer(t, db)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("group", "default").Error)

	oldPayAddr, oldEpayID, oldEpayKey := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey
	oldPayMethods, oldMinTopUp := operation_setting.PayMethods, operation_setting.MinTopUp
	oldServerAddr := system_setting.ServerAddress
	t.Cleanup(func() {
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey = oldPayAddr, oldEpayID, oldEpayKey
		operation_setting.PayMethods, operation_setting.MinTopUp = oldPayMethods, oldMinTopUp
		system_setting.ServerAddress = oldServerAddr
	})

	operation_setting.PayAddress = "https://pay.example.com"
	operation_setting.EpayId = "epay_id"
	operation_setting.EpayKey = "epay_secret"
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	operation_setting.MinTopUp = 1
	system_setting.ServerAddress = "https://gateway.example.com"

	var logBuf bytes.Buffer
	common.LogWriterMu.Lock()
	oldWriter, oldErrWriter := gin.DefaultWriter, gin.DefaultErrorWriter
	gin.DefaultWriter = &logBuf
	gin.DefaultErrorWriter = &logBuf
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter = oldWriter
		gin.DefaultErrorWriter = oldErrWriter
		common.LogWriterMu.Unlock()
	})

	reqRec := httptest.NewRecorder()
	reqCtx, _ := gin.CreateTestContext(reqRec)
	reqCtx.Request = httptest.NewRequest(http.MethodPost, "/api/user/topup", strings.NewReader(`{"amount":10,"payment_method":"alipay"}`))
	reqCtx.Request.Header.Set("Content-Type", "application/json")
	reqCtx.Set("id", user.Id)
	RequestEpay(reqCtx)
	require.Equal(t, http.StatusOK, reqRec.Code)

	var epayResp struct {
		Message string            `json:"message"`
		Data    map[string]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(reqRec.Body.Bytes(), &epayResp))
	require.Equal(t, "success", epayResp.Message)
	createdSign := epayResp.Data["sign"]
	tradeNo := epayResp.Data["out_trade_no"]
	require.NotEmpty(t, createdSign)
	require.NotEmpty(t, tradeNo)
	assert.Contains(t, logBuf.String(), tradeNo)
	assert.NotContains(t, logBuf.String(), createdSign)

	order := model.GetTopUpByTradeNo(tradeNo)
	require.NotNil(t, order)
	moneyStr := fmt.Sprintf("%.2f", order.Money)
	cbSign := epay.MD5String(fmt.Sprintf("money=%s&name=TUC10&out_trade_no=%s&pid=epay_id&trade_no=gw_1&trade_status=%s&type=alipay", moneyStr, tradeNo, epay.StatusTradeSuccess), operation_setting.EpayKey)
	q := url.Values{
		"money":        {moneyStr},
		"name":         {"TUC10"},
		"out_trade_no": {tradeNo},
		"pid":          {"epay_id"},
		"trade_no":     {"gw_1"},
		"trade_status": {epay.StatusTradeSuccess},
		"type":         {"alipay"},
		"sign_type":    {"MD5"},
		"sign":         {cbSign},
	}

	makeNotifyReq := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/user/epay/notify?"+q.Encode(), nil)
		r.RequestURI = r.URL.RequestURI()
		return r
	}

	logBuf.Reset()
	operation_setting.PayMethods = nil
	recDisabled := httptest.NewRecorder()
	ctxDisabled, _ := gin.CreateTestContext(recDisabled)
	ctxDisabled.Request = makeNotifyReq()
	EpayNotify(ctxDisabled)
	assert.Equal(t, "fail", recDisabled.Body.String())
	assert.Contains(t, logBuf.String(), `path="/api/user/epay/notify"`)
	assert.NotContains(t, logBuf.String(), cbSign)

	logBuf.Reset()
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	recEnabled := httptest.NewRecorder()
	ctxEnabled, _ := gin.CreateTestContext(recEnabled)
	ctxEnabled.Request = makeNotifyReq()
	EpayNotify(ctxEnabled)
	assert.Equal(t, "success", recEnabled.Body.String())
	assert.Contains(t, logBuf.String(), `path="/api/user/epay/notify"`)
	assert.NotContains(t, logBuf.String(), cbSign)
	st, _ := paymentTestState(t, false, tradeNo)
	assert.Equal(t, common.TopUpStatusSuccess, st)
}

func TestStripeCreditedQuotaUnderTokensDisplayMode(t *testing.T) {
	db := paymentOrderTestDatabase(t)
	configureStripePaymentTest(t)
	user, _ := paymentTestBuyer(t, db)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("group", "default").Error)

	origDisplay := operation_setting.GetGeneralSetting().QuotaDisplayType
	origMin := setting.StripeMinTopUp
	origUnitPrice := setting.StripeUnitPrice
	origServer := system_setting.ServerAddress
	origGroupRatio := common.TopupGroupRatio2JSONString()
	origBackend := stripe.GetBackend(stripe.APIBackend)
	t.Cleanup(func() {
		operation_setting.GetGeneralSetting().QuotaDisplayType = origDisplay
		setting.StripeMinTopUp = origMin
		setting.StripeUnitPrice = origUnitPrice
		system_setting.ServerAddress = origServer
		stripe.SetBackend(stripe.APIBackend, origBackend)
		_ = common.UpdateTopupGroupRatioByJSONString(origGroupRatio)
	})

	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeTokens
	setting.StripeMinTopUp = 0
	setting.StripeUnitPrice = 1
	system_setting.ServerAddress = "https://gateway.example.com"
	require.NoError(t, common.UpdateTopupGroupRatioByJSONString(`{"default":1}`))

	assert.True(t, decimal.NewFromInt(10000).Equal(getStripeCreditedQuota(10000, "default")))

	var capturedRef string
	mockTransport := paymentTestRoundTripper(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/v1/checkout/sessions", req.URL.Path)
		rawBody, err := req.GetBody()
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(rawBody)
		require.NoError(t, err)
		vals, err := url.ParseQuery(string(bodyBytes))
		require.NoError(t, err)
		capturedRef = vals.Get("client_reference_id")
		assert.Equal(t, "1", vals.Get("line_items[0][quantity]"))
		return paymentTestResponse(http.StatusOK, fmt.Sprintf(`{"id":"cs_tok_1","object":"checkout.session","url":"https://checkout.stripe.com/pay/cs_tok_1","currency":"usd","amount_subtotal":100,"amount_total":100,"livemode":false,"client_reference_id":%q}`, capturedRef)), nil
	})
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		HTTPClient: &http.Client{Transport: mockTransport},
	}))

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/stripe/pay", strings.NewReader(`{"amount":10000,"payment_method":"stripe"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", user.Id)
	RequestStripePay(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotEmpty(t, capturedRef)

	order := model.GetTopUpByTradeNo(capturedRef)
	require.NotNil(t, order)
	assert.Equal(t, int64(10000), order.CreditedQuota)
	assert.Equal(t, int64(0), order.Amount)
	assert.Equal(t, int64(100), order.ExpectedAmountMinor)

	whBody, err := common.Marshal(gin.H{
		"id":       "evt_tok_1",
		"object":   "event",
		"livemode": false,
		"type":     stripe.EventTypeCheckoutSessionCompleted,
		"data": gin.H{"object": gin.H{
			"id":                  "cs_tok_1",
			"mode":                "payment",
			"status":              "complete",
			"payment_status":      "paid",
			"currency":            "usd",
			"amount_total":        100,
			"amount_subtotal":     100,
			"client_reference_id": capturedRef,
			"customer":            "cus_tok_1",
		}},
	})
	require.NoError(t, err)
	sig := webhook.GenerateTestSignedPayload(&webhook.UnsignedPayload{Payload: whBody, Secret: setting.StripeWebhookSecret}).Header
	whRec := postPaymentTestEvent(StripeWebhook, string(whBody), "Stripe-Signature", sig)
	require.Equal(t, http.StatusOK, whRec.Code)

	var updatedUser model.User
	require.NoError(t, db.First(&updatedUser, user.Id).Error)
	assert.Equal(t, 10000, updatedUser.Quota)

	operation_setting.GetGeneralSetting().QuotaDisplayType = operation_setting.QuotaDisplayTypeUSD
	assert.True(t, decimal.NewFromInt(5000000).Equal(getStripeCreditedQuota(10, "default")))
}

func TestGetTopUpInfoStripeCNWallets(t *testing.T) {
	origPayment := *operation_setting.GetPaymentSetting()
	origPayMethods := operation_setting.PayMethods
	t.Cleanup(func() {
		*operation_setting.GetPaymentSetting() = origPayment
		operation_setting.PayMethods = origPayMethods
	})

	configureStripePaymentTest(t)
	operation_setting.PayMethods = nil

	testCases := []struct {
		name          string
		remoteAddr    string
		forwardedFor  string
		countryHeader string
		headerName    string
		stripeEnabled bool
		wantCNWallets bool
	}{
		{
			name:          "private IPv4 proxy with CN header enables CN wallets",
			remoteAddr:    "172.18.0.5:443",
			countryHeader: "CN",
			stripeEnabled: true,
			wantCNWallets: true,
		},
		{
			name:          "loopback IPv4 proxy with lowercase cn header enables CN wallets",
			remoteAddr:    "127.0.0.1:5000",
			headerName:    "cf-ipcountry",
			countryHeader: " cn ",
			stripeEnabled: true,
			wantCNWallets: true,
		},
		{
			name:          "loopback IPv6 proxy with CN header enables CN wallets",
			remoteAddr:    "[::1]:5000",
			countryHeader: "CN",
			stripeEnabled: true,
			wantCNWallets: true,
		},
		{
			name:          "private proxy with US header keeps default Stripe",
			remoteAddr:    "10.0.0.2:443",
			countryHeader: "US",
			stripeEnabled: true,
			wantCNWallets: false,
		},
		{
			name:          "private proxy with HK header keeps default Stripe",
			remoteAddr:    "10.0.0.2:443",
			countryHeader: "HK",
			stripeEnabled: true,
			wantCNWallets: false,
		},
		{
			name:          "private proxy without country header keeps default Stripe",
			remoteAddr:    "10.0.0.2:443",
			stripeEnabled: true,
			wantCNWallets: false,
		},
		{
			name:          "public peer spoofing CN header is rejected",
			remoteAddr:    "198.51.100.10:443",
			countryHeader: "CN",
			stripeEnabled: true,
			wantCNWallets: false,
		},
		{
			name:          "public peer spoofing X-Forwarded-For and CN header is rejected",
			remoteAddr:    "198.51.100.10:443",
			forwardedFor:  "127.0.0.1",
			countryHeader: "CN",
			stripeEnabled: true,
			wantCNWallets: false,
		},
		{
			name:          "private proxy with CN header when Stripe disabled returns false",
			remoteAddr:    "172.18.0.5:443",
			countryHeader: "CN",
			stripeEnabled: false,
			wantCNWallets: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ps := operation_setting.GetPaymentSetting()
			ps.ComplianceConfirmed = true
			ps.ComplianceTermsVersion = operation_setting.CurrentComplianceTermsVersion
			if tc.stripeEnabled {
				setting.StripeApiSecret = "sk_test_fixture"
				setting.StripeWebhookSecret = "fixture-stripe-signing"
				setting.StripePriceId = "price_fixture"
			} else {
				setting.StripeApiSecret = ""
				setting.StripeWebhookSecret = ""
				setting.StripePriceId = ""
			}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodGet, "/api/user/topup/info", nil)
			req.RemoteAddr = tc.remoteAddr
			if tc.forwardedFor != "" {
				req.Header.Set("X-Forwarded-For", tc.forwardedFor)
			}
			if tc.countryHeader != "" {
				header := tc.headerName
				if header == "" {
					header = "CF-IPCountry"
				}
				req.Header.Set(header, tc.countryHeader)
			}
			c.Request = req

			GetTopUpInfo(c)
			require.Equal(t, http.StatusOK, rec.Code)

			var resp struct {
				Success bool `json:"success"`
				Data    struct {
					EnableStripeTopup bool `json:"enable_stripe_topup"`
					StripeCNWallets   bool `json:"stripe_cn_wallets"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
			require.True(t, resp.Success)
			assert.Equal(t, tc.stripeEnabled, resp.Data.EnableStripeTopup)
			assert.Equal(t, tc.wantCNWallets, resp.Data.StripeCNWallets)
		})
	}
}
