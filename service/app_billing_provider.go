package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/google/uuid"
)

var (
	ErrAppBillingProviderNotConfigured = errors.New("app billing provider is not configured")
	ErrAppBillingSaltMissing           = errors.New("APP_BILLING_ACCOUNT_TOKEN_SALT is required")
)

type AppBillingFulfillmentResult struct {
	Order        *model.AppBillingOrder
	Subscription *model.AppSubscription
	Wallet       *model.AppCreditWallet
	Replayed     bool
}

// AppBillingProvider defines the pluggable payment backend contract so Phase 2
// providers (such as WeChat Pay) can attach without altering billing settlement.
type AppBillingProvider interface {
	Name() string
	VerifyClientReceipt(ctx context.Context, userID int, receipt string) (*AppBillingFulfillmentResult, error)
	HandleWebhook(ctx context.Context, payload []byte) error
}

type appleIAPProvider struct{}

func (appleIAPProvider) Name() string { return model.AppBillingProviderAppleIAP }

func (appleIAPProvider) VerifyClientReceipt(ctx context.Context, userID int, receipt string) (*AppBillingFulfillmentResult, error) {
	return VerifyAndFulfillAppleTransaction(ctx, userID, receipt)
}

func (appleIAPProvider) HandleWebhook(ctx context.Context, payload []byte) error {
	return HandleAppleServerNotification(ctx, string(payload))
}

type weChatPayStubProvider struct{}

func (weChatPayStubProvider) Name() string { return model.AppBillingProviderWeChatPay }

func (weChatPayStubProvider) VerifyClientReceipt(context.Context, int, string) (*AppBillingFulfillmentResult, error) {
	return nil, ErrAppBillingProviderNotConfigured
}

func (weChatPayStubProvider) HandleWebhook(context.Context, []byte) error {
	return ErrAppBillingProviderNotConfigured
}

func GetAppBillingProvider(name string) (AppBillingProvider, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case model.AppBillingProviderAppleIAP:
		return appleIAPProvider{}, true
	case model.AppBillingProviderWeChatPay:
		return weChatPayStubProvider{}, true
	default:
		return nil, false
	}
}

// ComputeAppAccountToken derives a deterministic UUIDv5 bound to a Gateway
// user_id and server salt so Apple StoreKit 2 appAccountToken verification and
// ASN v2 webhooks map cleanly without exposing sequential user IDs.
func ComputeAppAccountToken(userID int) (string, error) {
	if userID <= 0 {
		return "", errors.New("invalid user id")
	}
	salt := setting.AppBillingAccountTokenSalt()
	if salt == "" {
		return "", ErrAppBillingSaltMissing
	}
	name := "starmiro:app-account:" + salt + ":" + strconv.Itoa(userID)
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(name)).String(), nil
}

// HashAppDeviceID produces a salted HMAC-SHA256 digest of a client install
// identifier for onboarding abuse limits. Empty inputs return "".
func HashAppDeviceID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	salt := setting.AppBillingAccountTokenSalt()
	if salt == "" {
		sum := sha256.Sum256([]byte("starmiro:device:" + trimmed))
		return hex.EncodeToString(sum[:])
	}
	mac := hmac.New(sha256.New, []byte(salt))
	mac.Write([]byte("starmiro:device:"))
	mac.Write([]byte(trimmed))
	return hex.EncodeToString(mac.Sum(nil))
}
