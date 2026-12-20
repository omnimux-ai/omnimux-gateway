package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrAppleJWSInvalid             = errors.New("invalid Apple JWS signature or certificate chain")
	ErrAppleBundleIDMismatch       = errors.New("Apple bundleId does not match configured app bundle")
	ErrAppleEnvDisallowed          = errors.New("Apple transaction environment is not allowed")
	ErrAppleAccountMismatch        = errors.New("Apple appAccountToken does not match current account")
	ErrAppleProductNotFound        = errors.New("App billing product not found for Apple productId")
	ErrAppleNewUserOfferIneligible = errors.New("new-user offer is only eligible once per account")
	ErrAppleConfigMissing          = errors.New("APP_BILLING_APPLE_BUNDLE_ID is not configured")
	ErrAppleUserUnresolved         = errors.New("unable to resolve Gateway user for Apple notification")

	// Apple StoreKit 2 certificate extension OIDs:
	// - Leaf (StoreKit / App Store Receipt signing): 1.2.840.113635.100.6.11.1
	// - Intermediate (WWDR):                         1.2.840.113635.100.6.2.1
	appleOIDStoreKitLeaf     = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	appleOIDWWDRIntermediate = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
)

type appleJWSHeader struct {
	Alg string   `json:"alg"`
	X5C []string `json:"x5c"`
}

type AppleJWSTransaction struct {
	TransactionID         string `json:"transactionId"`
	OriginalTransactionID string `json:"originalTransactionId"`
	BundleID              string `json:"bundleId"`
	ProductID             string `json:"productId"`
	AppAccountToken       string `json:"appAccountToken"`
	PurchaseDate          int64  `json:"purchaseDate"`
	OriginalPurchaseDate  int64  `json:"originalPurchaseDate"`
	ExpiresDate           int64  `json:"expiresDate"`
	RevocationDate        int64  `json:"revocationDate"`
	RevocationReason      int    `json:"revocationReason"`
	Type                  string `json:"type"`
	Environment           string `json:"environment"`
	OfferType             int    `json:"offerType"`
	Price                 int64  `json:"price"`
	Currency              string `json:"currency"`
	TransactionReason     string `json:"transactionReason"`
}

type AppleJWSRenewalInfo struct {
	OriginalTransactionID  string `json:"originalTransactionId"`
	AutoRenewProductID     string `json:"autoRenewProductId"`
	AutoRenewStatus        int    `json:"autoRenewStatus"`
	ExpirationIntent       int    `json:"expirationIntent"`
	GracePeriodExpiresDate int64  `json:"gracePeriodExpiresDate"`
	Environment            string `json:"environment"`
}

type AppleNotificationPayload struct {
	NotificationType string `json:"notificationType"`
	Subtype          string `json:"subtype"`
	NotificationUUID string `json:"notificationUUID"`
	Data             struct {
		BundleID              string `json:"bundleId"`
		Environment           string `json:"environment"`
		SignedTransactionInfo string `json:"signedTransactionInfo"`
		SignedRenewalInfo     string `json:"signedRenewalInfo"`
	} `json:"data"`
	SignedDate int64 `json:"signedDate"`
}

func certHasExtensionOID(cert *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	if cert == nil {
		return false
	}
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(oid) {
			return true
		}
	}
	return false
}

// VerifyAppleJWS validates an Apple StoreKit 2 / ASN v2 JWS compact string
// offline against the embedded Apple Root CA - G3 certificate pool, requiring
// ES256 P-256 and Apple StoreKit leaf / WWDR intermediate OIDs.
func VerifyAppleJWS(jwsToken string, out any) error {
	parts := strings.Split(strings.TrimSpace(jwsToken), ".")
	if len(parts) != 3 {
		return ErrAppleJWSInvalid
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ErrAppleJWSInvalid
	}
	var hdr appleJWSHeader
	if err := common.Unmarshal(headerBytes, &hdr); err != nil {
		return ErrAppleJWSInvalid
	}
	if hdr.Alg != "ES256" || len(hdr.X5C) < 2 {
		return ErrAppleJWSInvalid
	}

	certs := make([]*x509.Certificate, 0, len(hdr.X5C))
	for _, b64Cert := range hdr.X5C {
		der, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(b64Cert))
		if decErr != nil {
			return ErrAppleJWSInvalid
		}
		cert, parseErr := x509.ParseCertificate(der)
		if parseErr != nil {
			return ErrAppleJWSInvalid
		}
		certs = append(certs, cert)
	}

	leaf := certs[0]
	if !certHasExtensionOID(leaf, appleOIDStoreKitLeaf) {
		return fmt.Errorf("%w: missing Apple StoreKit leaf certificate extension OID", ErrAppleJWSInvalid)
	}
	intermediates := x509.NewCertPool()
	for i := 1; i < len(certs); i++ {
		intermediates.AddCert(certs[i])
	}
	chains, err := leaf.Verify(x509.VerifyOptions{
		Roots:         getAppleRootCertPool(),
		Intermediates: intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrAppleJWSInvalid, err)
	}
	if len(chains) == 0 || len(chains[0]) < 2 || !certHasExtensionOID(chains[0][1], appleOIDWWDRIntermediate) {
		return fmt.Errorf("%w: missing Apple WWDR intermediate certificate extension OID", ErrAppleJWSInvalid)
	}

	ecPub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || ecPub.Curve != elliptic.P256() {
		return ErrAppleJWSInvalid
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != 64 {
		return ErrAppleJWSInvalid
	}
	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(ecPub, digest[:], r, s) {
		return ErrAppleJWSInvalid
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ErrAppleJWSInvalid
	}
	if err := common.Unmarshal(payloadBytes, out); err != nil {
		return ErrAppleJWSInvalid
	}
	return nil
}

func validateAppleTxPolicy(bundleID, env string) error {
	expectedBundle := setting.AppBillingAppleBundleID()
	if expectedBundle == "" {
		return ErrAppleConfigMissing
	}
	if bundleID != expectedBundle {
		return ErrAppleBundleIDMismatch
	}
	switch env {
	case "Production":
		return nil
	case "Sandbox":
		if setting.AppBillingAppleAllowSandbox() {
			return nil
		}
		return ErrAppleEnvDisallowed
	default:
		return ErrAppleEnvDisallowed
	}
}

func hashRawPayload(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// VerifyAndFulfillAppleTransaction verifies a client-supplied StoreKit 2 JWS
// transaction and fulfills the matching isolated App SKU idempotently.
// appAccountToken is required and must match the authenticated Gateway account.
func VerifyAndFulfillAppleTransaction(ctx context.Context, userID int, signedTx string) (*AppBillingFulfillmentResult, error) {
	if userID <= 0 {
		return nil, errors.New("invalid user id")
	}
	var tx AppleJWSTransaction
	if err := VerifyAppleJWS(signedTx, &tx); err != nil {
		return nil, err
	}
	if err := validateAppleTxPolicy(tx.BundleID, tx.Environment); err != nil {
		return nil, err
	}
	if strings.TrimSpace(tx.TransactionID) == "" || strings.TrimSpace(tx.ProductID) == "" {
		return nil, ErrAppleJWSInvalid
	}
	expectedToken, err := ComputeAppAccountToken(userID)
	if err != nil {
		return nil, err
	}
	txToken := strings.TrimSpace(tx.AppAccountToken)
	if txToken == "" || !strings.EqualFold(txToken, expectedToken) {
		return nil, ErrAppleAccountMismatch
	}
	if _, err := model.EnsureAppCreditWallet(ctx, userID, expectedToken); err != nil {
		return nil, err
	}
	return fulfillAppleTransactionForUser(ctx, userID, &tx, hashRawPayload(signedTx), expectedToken)
}

func fulfillAppleTransactionForUser(ctx context.Context, userID int, tx *AppleJWSTransaction, payloadHash, appAccountToken string) (*AppBillingFulfillmentResult, error) {
	product, err := model.GetAppBillingProductByAppleID(ctx, tx.ProductID, false)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAppleProductNotFound
		}
		return nil, err
	}
	nowUnix := time.Now().Unix()
	txID := strings.TrimSpace(tx.TransactionID)
	origTxID := strings.TrimSpace(tx.OriginalTransactionID)
	if origTxID == "" {
		origTxID = txID
	}
	purchaseSec := tx.PurchaseDate / 1000
	if purchaseSec <= 0 {
		purchaseSec = nowUnix
	}
	expiresSec := tx.ExpiresDate / 1000
	currency := strings.TrimSpace(tx.Currency)
	if currency == "" {
		currency = product.Currency
	}
	amountCents := product.PriceCents
	if tx.OfferType == 1 && product.IntroPriceCents > 0 {
		amountCents = product.IntroPriceCents
	}

	var result AppBillingFulfillmentResult
	err = model.DB.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := db.Model(&model.User{}).Where("id = ?", userID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		// Global lock order: User -> AppSubscription -> AppCreditWallet -> AppBillingOrder.
		var user model.User
		if err := model.LockForUpdate(db).Select("id", "status").First(&user, userID).Error; err != nil {
			return err
		}

		// Lock subscription row (if any) before wallet to avoid AB-BA deadlocks with pre-consume/settle.
		var existingSub model.AppSubscription
		subExists := false
		if product.ProductType == model.AppProductTypeSubscription || origTxID != "" {
			subErr := model.LockForUpdate(db).Where("original_tx_id = ?", origTxID).First(&existingSub).Error
			if subErr == nil {
				if existingSub.UserID != userID {
					return ErrAppleAccountMismatch
				}
				subExists = true
			} else if !errors.Is(subErr, gorm.ErrRecordNotFound) {
				return subErr
			}
		}

		var tokenPtr *string
		if appAccountToken != "" {
			t := appAccountToken
			tokenPtr = &t
		}
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.AppCreditWallet{
			UserID:          userID,
			AppAccountToken: tokenPtr,
			UpdatedAt:       nowUnix,
		}).Error; err != nil {
			return err
		}
		var wallet model.AppCreditWallet
		if err := model.LockForUpdate(db).Where("user_id = ?", userID).First(&wallet).Error; err != nil {
			return err
		}

		// Idempotency & tombstone check: reject cross-account replay and never re-fulfill refunded/revoked rows.
		var existingOrder model.AppBillingOrder
		if err := model.LockForUpdate(db).
			Where("provider = ? AND provider_tx_id = ?", model.AppBillingProviderAppleIAP, txID).
			First(&existingOrder).Error; err == nil {
			if existingOrder.UserID != 0 && existingOrder.UserID != userID {
				return ErrAppleAccountMismatch
			}
			result.Order = &existingOrder
			result.Replayed = true
			result.Wallet = &wallet
			if subExists && existingSub.UserID == userID {
				result.Subscription = &existingSub
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		productBenefits := product.ParseBenefits()
		if product.ProductType == model.AppProductTypeSubscription && productBenefits.NewUserOnly && tx.RevocationDate == 0 {
			extraIDs := []string{product.SKUCode}
			if product.AppleProductID != nil && *product.AppleProductID != "" {
				extraIDs = append(extraIDs, *product.AppleProductID)
			}
			eligible, eligErr := model.IsUserEligibleForNewUserAppPassTx(db, userID, extraIDs...)
			if eligErr != nil {
				return eligErr
			}
			if !eligible {
				return ErrAppleNewUserOfferIneligible
			}
		}

		initialOrderStatus := model.AppOrderStatusFulfilled
		grantedQuota := product.GrantQuota
		refundedAt := int64(0)
		if tx.RevocationDate > 0 {
			initialOrderStatus = model.AppOrderStatusRevoked
			grantedQuota = 0
			refundedAt = nowUnix
		}

		orderNo := "APP" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
		txIDCopy := txID
		order := &model.AppBillingOrder{
			OrderNo:              orderNo,
			UserID:               userID,
			ProductID:            product.ID,
			SKUCode:              product.SKUCode,
			Provider:             model.AppBillingProviderAppleIAP,
			ProviderTxID:         &txIDCopy,
			ProviderOriginalTxID: origTxID,
			Environment:          tx.Environment,
			AmountCents:          amountCents,
			Currency:             currency,
			GrantedQuota:         grantedQuota,
			Status:               initialOrderStatus,
			RawPayloadHash:       payloadHash,
			CreatedAt:            nowUnix,
			UpdatedAt:            nowUnix,
			FulfilledAt:          nowUnix,
			RefundedAt:           refundedAt,
		}
		if err := db.Create(order).Error; err != nil {
			return err
		}
		result.Order = order

		if product.ProductType == model.AppProductTypeAddonPack {
			if tx.RevocationDate == 0 {
				if err := db.Model(&model.AppCreditWallet{}).Where("id = ?", wallet.ID).Updates(map[string]any{
					"permanent_quota": gorm.Expr("permanent_quota + ?", product.GrantQuota),
					"total_purchased": gorm.Expr("total_purchased + ?", product.GrantQuota),
					"updated_at":      nowUnix,
				}).Error; err != nil {
					return err
				}
				wallet.PermanentQuota += product.GrantQuota
				wallet.TotalPurchased += product.GrantQuota
			}
			result.Wallet = &wallet
			return nil
		}

		// Subscription fulfillment / strictly monotonic renewal / upgrade.
		isNonRenewing := strings.EqualFold(strings.TrimSpace(tx.Type), "Non-Renewing Subscription") ||
			product.BillingPeriod == model.AppBillingPeriodOnce ||
			productBenefits.NonRenewing
		autoRenew := !isNonRenewing
		if expiresSec <= 0 {
			expiresSec = purchaseSec + defaultAppSubscriptionDurationSeconds(product.BillingPeriod, productBenefits.DurationDays)
		}
		nextReset := int64(0)
		if product.AllowanceResetInterval == model.AppAllowanceResetMonthly {
			nextReset = model.AppBillingNextMonthlyReset(purchaseSec, expiresSec)
		}
		if !subExists {
			sub := model.AppSubscription{
				UserID:               userID,
				ProductID:            product.ID,
				SKUCode:              product.SKUCode,
				Provider:             model.AppBillingProviderAppleIAP,
				OriginalTxID:         origTxID,
				LatestTxID:           txID,
				Environment:          tx.Environment,
				Status:               model.AppSubscriptionStatusActive,
				AutoRenew:            autoRenew,
				IsIntroOffer:         tx.OfferType == 1,
				CurrentPeriodStart:   purchaseSec,
				CurrentPeriodEnd:     expiresSec,
				AllowanceTotal:       product.GrantQuota,
				AllowanceUsed:        0,
				AllowanceEpoch:       1,
				NextAllowanceResetAt: nextReset,
				BenefitsJSON:         product.BenefitsJSON,
				CreatedAt:            nowUnix,
				UpdatedAt:            nowUnix,
			}
			if tx.RevocationDate > 0 {
				sub.Status = model.AppSubscriptionStatusRevoked
				sub.AutoRenew = false
				sub.AllowanceTotal = 0
			}
			if err := db.Create(&sub).Error; err != nil {
				return err
			}
			result.Subscription = &sub
			result.Wallet = &wallet
			return nil
		}

		updates := map[string]any{"updated_at": nowUnix}
		isNewerPeriod := expiresSec > existingSub.CurrentPeriodEnd
		isSamePeriodUpgrade := expiresSec == existingSub.CurrentPeriodEnd &&
			purchaseSec >= existingSub.CurrentPeriodStart &&
			txID != existingSub.LatestTxID

		if tx.RevocationDate > 0 {
			if existingSub.LatestTxID == "" || existingSub.LatestTxID == txID || expiresSec >= existingSub.CurrentPeriodEnd {
				updates["status"] = model.AppSubscriptionStatusRevoked
				updates["auto_renew"] = false
				updates["allowance_total"] = 0
				existingSub.Status = model.AppSubscriptionStatusRevoked
				existingSub.AutoRenew = false
				existingSub.AllowanceTotal = 0
			}
		} else if existingSub.Status == model.AppSubscriptionStatusRevoked {
			// Never reactivate a revoked subscription from an older or same-period transaction.
			if isNewerPeriod {
				applySubscriptionAdvanceUpdates(&existingSub, updates, product, tx, txID, purchaseSec, expiresSec, nextReset, autoRenew)
			}
		} else if isNewerPeriod || isSamePeriodUpgrade {
			applySubscriptionAdvanceUpdates(&existingSub, updates, product, tx, txID, purchaseSec, expiresSec, nextReset, autoRenew)
		}

		if len(updates) > 1 {
			if err := db.Model(&model.AppSubscription{}).Where("id = ?", existingSub.ID).Updates(updates).Error; err != nil {
				return err
			}
		}
		result.Subscription = &existingSub
		result.Wallet = &wallet
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func applySubscriptionAdvanceUpdates(
	sub *model.AppSubscription,
	updates map[string]any,
	product *model.AppBillingProduct,
	tx *AppleJWSTransaction,
	txID string,
	purchaseSec, expiresSec, nextReset int64,
	autoRenew bool,
) {
	updates["product_id"] = product.ID
	updates["sku_code"] = product.SKUCode
	updates["latest_tx_id"] = txID
	updates["environment"] = tx.Environment
	updates["status"] = model.AppSubscriptionStatusActive
	updates["auto_renew"] = autoRenew
	updates["is_intro_offer"] = tx.OfferType == 1
	updates["current_period_start"] = purchaseSec
	updates["current_period_end"] = expiresSec
	updates["allowance_total"] = product.GrantQuota
	updates["allowance_used"] = 0
	updates["allowance_epoch"] = sub.AllowanceEpoch + 1
	updates["next_allowance_reset_at"] = nextReset
	updates["benefits_json"] = product.BenefitsJSON
	sub.ProductID = product.ID
	sub.SKUCode = product.SKUCode
	sub.LatestTxID = txID
	sub.Environment = tx.Environment
	sub.Status = model.AppSubscriptionStatusActive
	sub.AutoRenew = autoRenew
	sub.IsIntroOffer = tx.OfferType == 1
	sub.CurrentPeriodStart = purchaseSec
	sub.CurrentPeriodEnd = expiresSec
	sub.AllowanceTotal = product.GrantQuota
	sub.AllowanceUsed = 0
	sub.AllowanceEpoch++
	sub.NextAllowanceResetAt = nextReset
	sub.BenefitsJSON = product.BenefitsJSON
}

func defaultAppSubscriptionDurationSeconds(period string, durationDays int) int64 {
	if durationDays > 0 {
		return int64(durationDays) * 24 * 3600
	}
	switch period {
	case model.AppBillingPeriodWeekly, model.AppBillingPeriodOnce:
		return 7 * 24 * 3600
	case model.AppBillingPeriodMonthly:
		return 30 * 24 * 3600
	case model.AppBillingPeriodQuarterly:
		return 90 * 24 * 3600
	case model.AppBillingPeriodYearly:
		return 365 * 24 * 3600
	default:
		return 30 * 24 * 3600
	}
}

// HandleAppleServerNotification verifies and processes App Store Server
// Notifications v2 idempotently by notificationUUID.
func HandleAppleServerNotification(ctx context.Context, signedPayload string) error {
	var payload AppleNotificationPayload
	if err := VerifyAppleJWS(signedPayload, &payload); err != nil {
		return err
	}
	if err := validateAppleTxPolicy(payload.Data.BundleID, payload.Data.Environment); err != nil {
		return err
	}
	eventID := strings.TrimSpace(payload.NotificationUUID)
	if eventID == "" {
		return ErrAppleJWSInvalid
	}
	var tx AppleJWSTransaction
	if payload.Data.SignedTransactionInfo != "" {
		if err := VerifyAppleJWS(payload.Data.SignedTransactionInfo, &tx); err != nil {
			return err
		}
		if err := validateAppleTxPolicy(tx.BundleID, tx.Environment); err != nil {
			return err
		}
	}
	var renewal AppleJWSRenewalInfo
	if payload.Data.SignedRenewalInfo != "" {
		if err := VerifyAppleJWS(payload.Data.SignedRenewalInfo, &renewal); err != nil {
			return err
		}
	}

	nowUnix := time.Now().Unix()
	var existingEvent model.AppWebhookEvent
	if err := model.DB.WithContext(ctx).
		Where("provider = ? AND event_id = ?", model.AppBillingProviderAppleIAP, eventID).
		First(&existingEvent).Error; err == nil {
		return nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	origTxID := strings.TrimSpace(tx.OriginalTransactionID)
	if origTxID == "" {
		origTxID = strings.TrimSpace(renewal.OriginalTransactionID)
	}
	txExpiresSec := tx.ExpiresDate / 1000
	status := model.AppWebhookStatusIgnored

	switch payload.NotificationType {
	case "SUBSCRIBED", "DID_RENEW", "OFFER_REDEEMED", "DID_CHANGE_RENEWAL_PREF", "ONE_TIME_CHARGE":
		if strings.TrimSpace(tx.TransactionID) != "" && !(payload.NotificationType == "DID_CHANGE_RENEWAL_PREF" && payload.Subtype == "DOWNGRADE") {
			userID, err := resolveAppleNotificationUserID(ctx, tx.AppAccountToken, origTxID)
			if err != nil {
				return err
			}
			if _, err := fulfillAppleTransactionForUser(ctx, userID, &tx, hashRawPayload(signedPayload), tx.AppAccountToken); err != nil {
				return err
			}
			status = model.AppWebhookStatusProcessed
		}
	case "DID_CHANGE_RENEWAL_STATUS":
		if origTxID != "" {
			autoRenew := payload.Subtype == "AUTO_RENEW_ENABLED"
			if payload.Subtype == "" && renewal.OriginalTransactionID != "" {
				autoRenew = renewal.AutoRenewStatus == 1
			}
			if err := applyAppleLifecycleUpdate(ctx, origTxID, strings.TrimSpace(tx.TransactionID), txExpiresSec, func(sub *model.AppSubscription) map[string]any {
				if sub.Status == model.AppSubscriptionStatusRevoked {
					return nil
				}
				return map[string]any{"auto_renew": autoRenew, "updated_at": nowUnix}
			}); err != nil {
				return err
			}
			status = model.AppWebhookStatusProcessed
		}
	case "DID_FAIL_TO_RENEW":
		if origTxID != "" {
			nextStatus := model.AppSubscriptionStatusBillingRetry
			if payload.Subtype == "GRACE_PERIOD" {
				nextStatus = model.AppSubscriptionStatusInGrace
			}
			if err := applyAppleLifecycleUpdate(ctx, origTxID, strings.TrimSpace(tx.TransactionID), txExpiresSec, func(sub *model.AppSubscription) map[string]any {
				if sub.Status == model.AppSubscriptionStatusRevoked || sub.Status == model.AppSubscriptionStatusExpired {
					return nil
				}
				if txExpiresSec > 0 && txExpiresSec < sub.CurrentPeriodEnd {
					return nil
				}
				return map[string]any{"status": nextStatus, "updated_at": nowUnix}
			}); err != nil {
				return err
			}
			status = model.AppWebhookStatusProcessed
		}
	case "EXPIRED":
		if origTxID != "" {
			if err := applyAppleLifecycleUpdate(ctx, origTxID, strings.TrimSpace(tx.TransactionID), txExpiresSec, func(sub *model.AppSubscription) map[string]any {
				if sub.Status == model.AppSubscriptionStatusRevoked {
					return nil
				}
				if txExpiresSec > 0 && txExpiresSec < sub.CurrentPeriodEnd {
					return nil
				}
				return map[string]any{
					"status":     model.AppSubscriptionStatusExpired,
					"auto_renew": false,
					"updated_at": nowUnix,
				}
			}); err != nil {
				return err
			}
			status = model.AppWebhookStatusProcessed
		}
	case "REFUND", "REVOKE":
		if strings.TrimSpace(tx.TransactionID) == "" {
			return ErrAppleJWSInvalid
		}
		if err := applyAppleRefundOrRevoke(ctx, &tx, payload.NotificationType, hashRawPayload(signedPayload), nowUnix); err != nil {
			return err
		}
		status = model.AppWebhookStatusProcessed
	}

	ev := &model.AppWebhookEvent{
		Provider:     model.AppBillingProviderAppleIAP,
		EventID:      eventID,
		EventType:    payload.NotificationType,
		Subtype:      payload.Subtype,
		OriginalTxID: origTxID,
		Status:       status,
		ProcessedAt:  nowUnix,
		CreatedAt:    nowUnix,
	}
	return model.DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(ev).Error
}

func applyAppleLifecycleUpdate(
	ctx context.Context,
	origTxID, txID string,
	txExpiresSec int64,
	build func(sub *model.AppSubscription) map[string]any,
) error {
	return model.DB.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := db.Model(&model.AppSubscription{}).Where("original_tx_id = ?", origTxID).UpdateColumn("updated_at", gorm.Expr("updated_at")).Error; err != nil {
				return err
			}
		}
		var sub model.AppSubscription
		err := model.LockForUpdate(db).Where("original_tx_id = ?", origTxID).First(&sub).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if txID != "" && sub.LatestTxID != "" && txID != sub.LatestTxID && txExpiresSec > 0 && txExpiresSec < sub.CurrentPeriodEnd {
			return nil
		}
		updates := build(&sub)
		if len(updates) == 0 {
			return nil
		}
		return db.Model(&model.AppSubscription{}).Where("id = ?", sub.ID).Updates(updates).Error
	})
}

func resolveAppleNotificationUserID(ctx context.Context, appAccountToken, origTxID string) (int, error) {
	if strings.TrimSpace(appAccountToken) != "" {
		if userID, err := model.ResolveAppUserIDByAccountToken(ctx, appAccountToken); err == nil && userID > 0 {
			return userID, nil
		}
	}
	if origTxID != "" {
		if userID, err := model.ResolveAppUserIDByOriginalTxID(ctx, origTxID); err == nil && userID > 0 {
			return userID, nil
		}
	}
	return 0, ErrAppleUserUnresolved
}

func applyAppleRefundOrRevoke(ctx context.Context, tx *AppleJWSTransaction, eventType, payloadHash string, nowUnix int64) error {
	txID := strings.TrimSpace(tx.TransactionID)
	if txID == "" {
		return ErrAppleJWSInvalid
	}
	origTxID := strings.TrimSpace(tx.OriginalTransactionID)
	if origTxID == "" {
		origTxID = txID
	}
	expiresSec := tx.ExpiresDate / 1000
	targetStatus := model.AppOrderStatusRefunded
	if eventType == "REVOKE" {
		targetStatus = model.AppOrderStatusRevoked
	}
	// Unlocked probe resolves the durable owner before acquiring any locks so the
	// transaction always follows User -> AppSubscription -> AppCreditWallet -> AppBillingOrder.
	resolvedUserID := 0
	var probeOrder model.AppBillingOrder
	if err := model.DB.WithContext(ctx).Select("user_id", "provider_original_tx_id").
		Where("provider = ? AND provider_tx_id = ?", model.AppBillingProviderAppleIAP, txID).
		First(&probeOrder).Error; err == nil {
		if probeOrder.UserID > 0 {
			resolvedUserID = probeOrder.UserID
		}
		if tx.OriginalTransactionID == "" && probeOrder.ProviderOriginalTxID != "" {
			origTxID = probeOrder.ProviderOriginalTxID
		}
	}
	if resolvedUserID == 0 {
		resolvedUserID, _ = resolveAppleNotificationUserID(ctx, tx.AppAccountToken, origTxID)
	}

	return model.DB.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := db.Model(&model.AppBillingOrder{}).
				Where("provider = ? AND provider_tx_id = ?", model.AppBillingProviderAppleIAP, txID).
				UpdateColumn("updated_at", gorm.Expr("updated_at")).Error; err != nil {
				return err
			}
		}

		// Global lock order: User -> AppSubscription -> AppCreditWallet -> AppBillingOrder.
		if resolvedUserID > 0 {
			var user model.User
			if err := model.LockForUpdate(db).Select("id", "status").First(&user, resolvedUserID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		var sub model.AppSubscription
		subExists := false
		if err := model.LockForUpdate(db).Where("original_tx_id = ?", origTxID).First(&sub).Error; err == nil {
			subExists = true
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var wallet model.AppCreditWallet
		walletExists := false
		if resolvedUserID > 0 {
			if err := model.LockForUpdate(db).Where("user_id = ?", resolvedUserID).First(&wallet).Error; err == nil {
				walletExists = true
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}

		var order model.AppBillingOrder
		orderErr := model.LockForUpdate(db).
			Where("provider = ? AND provider_tx_id = ?", model.AppBillingProviderAppleIAP, txID).
			First(&order).Error
		if errors.Is(orderErr, gorm.ErrRecordNotFound) {
			// Write a tombstone order row so a delayed client /apple/verify replay
			// of this pre-refund JWS cannot fulfill credits or reactivate access.
			txIDCopy := txID
			tombstone := &model.AppBillingOrder{
				OrderNo:              "TMB" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24],
				UserID:               resolvedUserID,
				SKUCode:              tx.ProductID,
				Provider:             model.AppBillingProviderAppleIAP,
				ProviderTxID:         &txIDCopy,
				ProviderOriginalTxID: origTxID,
				Environment:          tx.Environment,
				Currency:             strings.TrimSpace(tx.Currency),
				GrantedQuota:         0,
				Status:               targetStatus,
				RawPayloadHash:       payloadHash,
				CreatedAt:            nowUnix,
				UpdatedAt:            nowUnix,
				RefundedAt:           nowUnix,
			}
			if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(tombstone).Error; err != nil {
				return err
			}
			if subExists && (sub.LatestTxID == "" || sub.LatestTxID == txID || expiresSec >= sub.CurrentPeriodEnd) {
				return db.Model(&model.AppSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
					"status":          model.AppSubscriptionStatusRevoked,
					"auto_renew":      false,
					"allowance_total": 0,
					"updated_at":      nowUnix,
				}).Error
			}
			return nil
		}
		if orderErr != nil {
			return orderErr
		}
		if order.Status == model.AppOrderStatusRefunded || order.Status == model.AppOrderStatusRevoked {
			return nil
		}
		if err := db.Model(&model.AppBillingOrder{}).Where("id = ?", order.ID).Updates(map[string]any{
			"status":      targetStatus,
			"refunded_at": nowUnix,
			"updated_at":  nowUnix,
		}).Error; err != nil {
			return err
		}

		var product model.AppBillingProduct
		if err := db.First(&product, order.ProductID).Error; err == nil && product.ProductType == model.AppProductTypeAddonPack {
			if !walletExists && order.UserID > 0 {
				if wErr := model.LockForUpdate(db).Where("user_id = ?", order.UserID).First(&wallet).Error; wErr == nil {
					walletExists = true
				}
			}
			if walletExists && wallet.UserID == order.UserID {
				clawback := min(wallet.PermanentQuota, order.GrantedQuota)
				if clawback > 0 {
					return db.Model(&model.AppCreditWallet{}).Where("id = ?", wallet.ID).Updates(map[string]any{
						"permanent_quota": gorm.Expr("permanent_quota - ?", clawback),
						"total_refunded":  gorm.Expr("total_refunded + ?", clawback),
						"updated_at":      nowUnix,
					}).Error
				}
			}
			return nil
		}

		// Revoke subscription only if this refund targets the current or newer period.
		if subExists && (sub.LatestTxID == "" || sub.LatestTxID == txID || expiresSec >= sub.CurrentPeriodEnd) {
			return db.Model(&model.AppSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
				"status":          model.AppSubscriptionStatusRevoked,
				"auto_renew":      false,
				"allowance_total": 0,
				"updated_at":      nowUnix,
			}).Error
		}
		return nil
	})
}
