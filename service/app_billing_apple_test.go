package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type testApplePKI struct {
	rootPool    *x509.CertPool
	interDER    []byte
	leafDER     []byte
	leafPrivKey *ecdsa.PrivateKey
}

func newTestApplePKI(t *testing.T) *testApplePKI {
	t.Helper()
	now := time.Now()
	makeCert := func(tmpl, parent *x509.Certificate, pub any, signer any) ([]byte, *x509.Certificate) {
		der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, signer)
		require.NoError(t, err)
		cert, err := x509.ParseCertificate(der)
		require.NoError(t, err)
		return der, cert
	}

	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Apple Root CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	rootDER, rootCert := makeCert(rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)

	interKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	interTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "Test Apple Intermediate CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		ExtraExtensions: []pkix.Extension{
			{Id: asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}, Value: []byte{0x05, 0x00}},
		},
	}
	interDER, interCert := makeCert(interTmpl, rootCert, &interKey.PublicKey, rootKey)

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "Test StoreKit Leaf"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		ExtraExtensions: []pkix.Extension{
			{Id: asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}, Value: []byte{0x05, 0x00}},
		},
	}
	leafDER, _ := makeCert(leafTmpl, interCert, &leafKey.PublicKey, interKey)

	pool := x509.NewCertPool()
	rootParsed, err := x509.ParseCertificate(rootDER)
	require.NoError(t, err)
	pool.AddCert(rootParsed)

	return &testApplePKI{
		rootPool:    pool,
		interDER:    interDER,
		leafDER:     leafDER,
		leafPrivKey: leafKey,
	}
}

func (p *testApplePKI) signJWS(t *testing.T, payload any, keyOverride *ecdsa.PrivateKey) string {
	t.Helper()
	hdrBytes, err := common.Marshal(map[string]any{
		"alg": "ES256",
		"x5c": []string{
			base64.StdEncoding.EncodeToString(p.leafDER),
			base64.StdEncoding.EncodeToString(p.interDER),
		},
	})
	require.NoError(t, err)
	bodyBytes, err := common.Marshal(payload)
	require.NoError(t, err)
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(bodyBytes)
	digest := sha256.Sum256([]byte(signingInput))
	key := p.leafPrivKey
	if keyOverride != nil {
		key = keyOverride
	}
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	require.NoError(t, err)
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func setupAppBillingServiceTest(t *testing.T) (*gorm.DB, *testApplePKI) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "svc.db")), &gorm.Config{})
	require.NoError(t, err)
	prevDB, prevMain, prevLog := model.DB, common.MainDatabaseType(), common.LogDatabaseType()
	model.DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)

	pki := newTestApplePKI(t)
	prevPool := appleRootCertPoolOverride
	appleRootCertPoolOverride = pki.rootPool
	restoreCfg := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:                    true,
		AllowGatewayWalletFallback: true,
		AppleBundleID:              "app.xingjingpai",
		AppleAllowSandbox:          false,
		AccountTokenSalt:           "unit-test-salt-only",
		OnboardingDeviceMaxGrants:  2,
	})
	t.Cleanup(func() {
		restoreCfg()
		appleRootCertPoolOverride = prevPool
		model.DB = prevDB
		common.SetDatabaseTypes(prevMain, prevLog)
	})
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.AppBillingProduct{},
		&model.AppBillingOrder{},
		&model.AppSubscription{},
		&model.AppCreditWallet{},
		&model.AppQuotaReservation{},
		&model.AppOnboardingGrant{},
		&model.AppBenefitCounter{},
		&model.AppWebhookEvent{},
	))
	require.NoError(t, db.Create(&model.User{Id: 301, Username: "u301", AffCode: "u301", Status: common.UserStatusEnabled}).Error)
	weeklyID := "app.xingjingpai.sub.weekly.pro"
	packID := "app.xingjingpai.pack.90"
	nowUnix := time.Now().Unix()
	require.NoError(t, db.Create(&model.AppBillingProduct{
		SKUCode:                "starmiro_weekly_pro",
		ProductType:            model.AppProductTypeSubscription,
		BillingPeriod:          model.AppBillingPeriodWeekly,
		Title:                  "连续包周",
		Currency:               "CNY",
		PriceCents:             4800,
		IntroPriceCents:        2800,
		IntroPeriod:            "P1W",
		GrantQuota:             4500000,
		AllowanceResetInterval: model.AppAllowanceResetNone,
		BenefitsJSON:           `{"daily_free_styling_1k":5,"unlimited_image_upscale":true}`,
		AppleProductID:         &weeklyID,
		Status:                 model.AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}).Error)
	require.NoError(t, db.Create(&model.AppBillingProduct{
		SKUCode:                "starmiro_pack_90",
		ProductType:            model.AppProductTypeAddonPack,
		BillingPeriod:          model.AppBillingPeriodOnce,
		Title:                  "90 星钻加油包",
		Currency:               "CNY",
		PriceCents:             4800,
		GrantQuota:             4500000,
		AllowanceResetInterval: model.AppAllowanceResetNone,
		BenefitsJSON:           `{}`,
		AppleProductID:         &packID,
		Status:                 model.AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}).Error)
	return db, pki
}

func TestAppBillingAppleJWSVerifyAndASNV2StateMachine(t *testing.T) {
	db, pki := setupAppBillingServiceTest(t)
	ctx := context.Background()
	nowMs := time.Now().UnixMilli()
	token301, err := ComputeAppAccountToken(301)
	require.NoError(t, err)

	// Forged signature fails closed.
	wrongKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	forged := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:   "tx-forged",
		BundleID:        "app.xingjingpai",
		ProductID:       "app.xingjingpai.pack.90",
		AppAccountToken: token301,
		Environment:     "Production",
	}, wrongKey)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 301, forged)
	assert.ErrorIs(t, err, ErrAppleJWSInvalid)

	// Wrong bundleId and disallowed Sandbox fail closed.
	wrongBundle := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:   "tx-bundle",
		BundleID:        "com.evil.other",
		ProductID:       "app.xingjingpai.pack.90",
		AppAccountToken: token301,
		Environment:     "Production",
	}, nil)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 301, wrongBundle)
	assert.ErrorIs(t, err, ErrAppleBundleIDMismatch)

	sandboxTx := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:   "tx-sandbox",
		BundleID:        "app.xingjingpai",
		ProductID:       "app.xingjingpai.pack.90",
		AppAccountToken: token301,
		Environment:     "Sandbox",
	}, nil)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 301, sandboxTx)
	assert.ErrorIs(t, err, ErrAppleEnvDisallowed)

	// Mismatched appAccountToken blocks cross-account receipt hijack.
	tokenOther, err := ComputeAppAccountToken(999)
	require.NoError(t, err)
	hijackTx := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:   "tx-hijack",
		BundleID:        "app.xingjingpai",
		ProductID:       "app.xingjingpai.pack.90",
		AppAccountToken: tokenOther,
		Environment:     "Production",
	}, nil)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 301, hijackTx)
	assert.ErrorIs(t, err, ErrAppleAccountMismatch)

	// Valid add-on pack grants once and replays idempotently.
	validPack := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-pack-1",
		OriginalTransactionID: "tx-pack-1",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.pack.90",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs,
		Environment:           "Production",
	}, nil)
	res1, err := VerifyAndFulfillAppleTransaction(ctx, 301, validPack)
	require.NoError(t, err)
	assert.False(t, res1.Replayed)
	assert.Equal(t, int64(4500000), res1.Wallet.PermanentQuota)

	res2, err := VerifyAndFulfillAppleTransaction(ctx, 301, validPack)
	require.NoError(t, err)
	assert.True(t, res2.Replayed)
	assert.Equal(t, int64(4500000), res2.Wallet.PermanentQuota)

	// Valid subscription via Verify, then ASN v2 lifecycle: DID_RENEW -> DID_CHANGE_RENEWAL_STATUS -> DID_FAIL_TO_RENEW -> REFUND.
	subTx1 := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-sub-w1",
		OriginalTransactionID: "orig-sub-301",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.sub.weekly.pro",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs,
		ExpiresDate:           nowMs + 7*24*3600*1000,
		OfferType:             1,
		Environment:           "Production",
	}, nil)
	subRes, err := VerifyAndFulfillAppleTransaction(ctx, 301, subTx1)
	require.NoError(t, err)
	require.NotNil(t, subRes.Subscription)
	assert.True(t, subRes.Subscription.IsIntroOffer)
	assert.Equal(t, int64(1), subRes.Subscription.AllowanceEpoch)
	assert.Equal(t, int64(2800), subRes.Order.AmountCents)

	// Simulate partial usage before DID_RENEW resets allowance and bumps epoch.
	require.NoError(t, db.Model(&model.AppSubscription{}).Where("id = ?", subRes.Subscription.ID).
		Update("allowance_used", 2000000).Error)

	renewTx := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-sub-w2",
		OriginalTransactionID: "orig-sub-301",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.sub.weekly.pro",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs + 7*24*3600*1000,
		ExpiresDate:           nowMs + 14*24*3600*1000,
		Environment:           "Production",
	}, nil)
	sendNotif := func(id, nType, subtype, signedTx string) {
		var p AppleNotificationPayload
		p.NotificationType = nType
		p.Subtype = subtype
		p.NotificationUUID = id
		p.Data.BundleID = "app.xingjingpai"
		p.Data.Environment = "Production"
		p.Data.SignedTransactionInfo = signedTx
		require.NoError(t, HandleAppleServerNotification(ctx, pki.signJWS(t, p, nil)))
	}
	sendNotif("ev-renew-1", "DID_RENEW", "", renewTx)
	// Duplicate notificationUUID is ignored idempotently.
	sendNotif("ev-renew-1", "DID_RENEW", "", renewTx)

	var sub model.AppSubscription
	require.NoError(t, db.Where("original_tx_id = ?", "orig-sub-301").First(&sub).Error)
	assert.Equal(t, int64(2), sub.AllowanceEpoch)
	assert.Equal(t, int64(0), sub.AllowanceUsed)
	assert.Equal(t, "tx-sub-w2", sub.LatestTxID)

	sendNotif("ev-cancel-1", "DID_CHANGE_RENEWAL_STATUS", "AUTO_RENEW_DISABLED", renewTx)
	require.NoError(t, db.Where("original_tx_id = ?", "orig-sub-301").First(&sub).Error)
	assert.False(t, sub.AutoRenew)

	sendNotif("ev-grace-1", "DID_FAIL_TO_RENEW", "GRACE_PERIOD", renewTx)
	require.NoError(t, db.Where("original_tx_id = ?", "orig-sub-301").First(&sub).Error)
	assert.Equal(t, model.AppSubscriptionStatusInGrace, sub.Status)

	sendNotif("ev-refund-1", "REFUND", "", renewTx)
	require.NoError(t, db.Where("original_tx_id = ?", "orig-sub-301").First(&sub).Error)
	assert.Equal(t, model.AppSubscriptionStatusRevoked, sub.Status)
	assert.Equal(t, int64(0), sub.AllowanceTotal)

	// Pack refund claws back permanent credits cleanly.
	sendNotif("ev-pack-refund", "REFUND", "", validPack)
	var wallet model.AppCreditWallet
	require.NoError(t, db.Where("user_id = ?", 301).First(&wallet).Error)
	assert.Equal(t, int64(0), wallet.PermanentQuota)

	// Empty appAccountToken must be rejected (no unbound hijack).
	emptyTokenTx := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:   "tx-empty-tok",
		BundleID:        "app.xingjingpai",
		ProductID:       "app.xingjingpai.pack.90",
		AppAccountToken: "",
		Environment:     "Production",
	}, nil)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 301, emptyTokenTx)
	assert.ErrorIs(t, err, ErrAppleAccountMismatch)

	// Cross-account replay of an existing fulfilled order must fail without leaking victim order.
	require.NoError(t, db.Create(&model.User{Id: 302, Username: "u302", AffCode: "u302", Status: common.UserStatusEnabled}).Error)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 302, validPack)
	assert.ErrorIs(t, err, ErrAppleAccountMismatch)

	// Historical transaction replay must not overwrite a newer subscription or reactivate revoked state.
	staleTx := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-sub-w0-stale",
		OriginalTransactionID: "orig-sub-301",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.sub.weekly.pro",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs - 7*24*3600*1000,
		ExpiresDate:           nowMs + 1*24*3600*1000,
		Environment:           "Production",
	}, nil)
	staleRes, err := VerifyAndFulfillAppleTransaction(ctx, 301, staleTx)
	require.NoError(t, err)
	assert.Equal(t, model.AppSubscriptionStatusRevoked, staleRes.Subscription.Status)
	assert.Equal(t, "tx-sub-w2", staleRes.Subscription.LatestTxID)

	// Old-period REFUND after renewal must NOT revoke the newer active subscription.
	subActiveTx1 := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-m-1",
		OriginalTransactionID: "orig-m-301",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.sub.weekly.pro",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs,
		ExpiresDate:           nowMs + 7*24*3600*1000,
		Environment:           "Production",
	}, nil)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 301, subActiveTx1)
	require.NoError(t, err)
	subActiveTx2 := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-m-2",
		OriginalTransactionID: "orig-m-301",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.sub.weekly.pro",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs + 7*24*3600*1000,
		ExpiresDate:           nowMs + 14*24*3600*1000,
		Environment:           "Production",
	}, nil)
	sendNotif("ev-m-renew", "DID_RENEW", "", subActiveTx2)
	sendNotif("ev-m-old-refund", "REFUND", "", subActiveTx1)
	var mSub model.AppSubscription
	require.NoError(t, db.Where("original_tx_id = ?", "orig-m-301").First(&mSub).Error)
	assert.Equal(t, model.AppSubscriptionStatusActive, mSub.Status)
	assert.Equal(t, "tx-m-2", mSub.LatestTxID)

	// Pre-verify REFUND writes tombstone so delayed client /apple/verify grants 0 credits.
	preRefundPack := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-pack-prerefund",
		OriginalTransactionID: "tx-pack-prerefund",
		BundleID:              "app.xingjingpai",
		ProductID:             "app.xingjingpai.pack.90",
		AppAccountToken:       token301,
		PurchaseDate:          nowMs,
		Environment:           "Production",
	}, nil)
	sendNotif("ev-pack-prerefund", "REFUND", "", preRefundPack)
	replayTomb, err := VerifyAndFulfillAppleTransaction(ctx, 301, preRefundPack)
	require.NoError(t, err)
	assert.True(t, replayTomb.Replayed)
	assert.Equal(t, model.AppOrderStatusRefunded, replayTomb.Order.Status)
	require.NoError(t, db.Where("user_id = ?", 301).First(&wallet).Error)
	assert.Equal(t, int64(0), wallet.PermanentQuota)

	// Certificate without Apple StoreKit leaf OID must fail closed.
	badKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	badLeafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(9),
		Subject:      pkix.Name{CommonName: "Non-StoreKit Leaf"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}
	badLeafDER, err := x509.CreateCertificate(rand.Reader, badLeafTmpl, badLeafTmpl, &badKey.PublicKey, badKey)
	require.NoError(t, err)
	badHdr, err := common.Marshal(map[string]any{
		"alg": "ES256",
		"x5c": []string{
			base64.StdEncoding.EncodeToString(badLeafDER),
			base64.StdEncoding.EncodeToString(pki.interDER),
		},
	})
	require.NoError(t, err)
	badBody, err := common.Marshal(AppleJWSTransaction{TransactionID: "tx-bad-oid", BundleID: "app.xingjingpai", ProductID: "app.xingjingpai.pack.90", Environment: "Production"})
	require.NoError(t, err)
	badInput := base64.RawURLEncoding.EncodeToString(badHdr) + "." + base64.RawURLEncoding.EncodeToString(badBody)
	badDigest := sha256.Sum256([]byte(badInput))
	br, bs, err := ecdsa.Sign(rand.Reader, badKey, badDigest[:])
	require.NoError(t, err)
	badSig := make([]byte, 64)
	br.FillBytes(badSig[:32])
	bs.FillBytes(badSig[32:])
	var outTx AppleJWSTransaction
	assert.ErrorIs(t, VerifyAppleJWS(badInput+"."+base64.RawURLEncoding.EncodeToString(badSig), &outTx), ErrAppleJWSInvalid)

	// Direct fulfillAppleTransactionForUser cross-account replay check rejects victim order.
	_, err = fulfillAppleTransactionForUser(ctx, 302, &AppleJWSTransaction{
		TransactionID:   "tx-pack-1",
		BundleID:        "app.xingjingpai",
		ProductID:       "app.xingjingpai.pack.90",
		AppAccountToken: token301,
		Environment:     "Production",
	}, "hash-test", tokenOther)
	assert.ErrorIs(t, err, ErrAppleAccountMismatch)

	// REFUND with empty transactionId must fail closed.
	var emptyRefundPayload AppleNotificationPayload
	emptyRefundPayload.NotificationType = "REFUND"
	emptyRefundPayload.NotificationUUID = "ev-empty-refund"
	emptyRefundPayload.Data.BundleID = "app.xingjingpai"
	emptyRefundPayload.Data.Environment = "Production"
	assert.ErrorIs(t, HandleAppleServerNotification(ctx, pki.signJWS(t, emptyRefundPayload, nil)), ErrAppleJWSInvalid)
}

func TestAppBillingAppleNonRenewingStarterPassAndUpgrade(t *testing.T) {
	db, pki := setupAppBillingServiceTest(t)
	ctx := context.Background()
	nowUnix := time.Now().Unix()
	nowMs := nowUnix * 1000

	starterAppleID := "app.xingjingpai.pass.weekly.newuser"
	dailyAppleID := "app.xingjingpai.sub.daily_cadence.monthly"
	require.NoError(t, db.Create(&model.User{Id: 310, Username: "u310", AffCode: "u310", Status: common.UserStatusEnabled}).Error)
	require.NoError(t, db.Create(&model.AppBillingProduct{
		SKUCode:                "starmiro_new_user_weekly",
		ProductType:            model.AppProductTypeSubscription,
		BillingPeriod:          model.AppBillingPeriodOnce,
		Title:                  "新人专享周卡",
		Currency:               "CNY",
		PriceCents:             3800,
		GrantQuota:             5_000_000,
		AllowanceResetInterval: model.AppAllowanceResetNone,
		BenefitsJSON:           `{"daily_free_styling_1k":5,"unlimited_image_upscale":true,"max_identities":3,"tier_code":"starter","new_user_only":true,"non_renewing":true,"duration_days":7}`,
		AppleProductID:         &starterAppleID,
		Status:                 model.AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}).Error)
	require.NoError(t, db.Create(&model.AppBillingProduct{
		SKUCode:                "starmiro_daily_cadence_monthly",
		ProductType:            model.AppProductTypeSubscription,
		BillingPeriod:          model.AppBillingPeriodMonthly,
		Title:                  "日更版 包月",
		Currency:               "CNY",
		PriceCents:             24800,
		GrantQuota:             30_000_000,
		AllowanceResetInterval: model.AppAllowanceResetNone,
		BenefitsJSON:           `{"daily_free_styling_1k":10,"unlimited_image_upscale":true,"max_identities":30,"priority_queue":true,"tier_code":"daily"}`,
		AppleProductID:         &dailyAppleID,
		Status:                 model.AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}).Error)

	token310, err := ComputeAppAccountToken(310)
	require.NoError(t, err)

	// 1) First purchase of Non-Renewing Subscription (expiresDate=0 -> 7 days, auto_renew=false, 100 credits).
	passTx1 := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-310-pass-1",
		OriginalTransactionID: "orig-310-pass-1",
		BundleID:              "app.xingjingpai",
		ProductID:             starterAppleID,
		AppAccountToken:       token310,
		PurchaseDate:          nowMs,
		ExpiresDate:           0,
		Type:                  "Non-Renewing Subscription",
		Environment:           "Production",
	}, nil)
	res1, err := VerifyAndFulfillAppleTransaction(ctx, 310, passTx1)
	require.NoError(t, err)
	assert.False(t, res1.Replayed)
	require.NotNil(t, res1.Subscription)
	assert.False(t, res1.Subscription.AutoRenew)
	assert.Equal(t, int64(5_000_000), res1.Subscription.AllowanceTotal)
	assert.Equal(t, nowUnix+7*24*3600, res1.Subscription.CurrentPeriodEnd)

	// 2) Replay / Restore of the legitimate first purchase remains idempotent.
	replayRes, err := VerifyAndFulfillAppleTransaction(ctx, 310, passTx1)
	require.NoError(t, err)
	assert.True(t, replayRes.Replayed)
	assert.Equal(t, res1.Order.ID, replayRes.Order.ID)

	// 3) Second distinct transaction for the new-user-only pass is rejected.
	passTx2 := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-310-pass-2",
		OriginalTransactionID: "orig-310-pass-2",
		BundleID:              "app.xingjingpai",
		ProductID:             starterAppleID,
		AppAccountToken:       token310,
		PurchaseDate:          nowMs + 60_000,
		ExpiresDate:           0,
		Type:                  "Non-Renewing Subscription",
		Environment:           "Production",
	}, nil)
	_, err = VerifyAndFulfillAppleTransaction(ctx, 310, passTx2)
	assert.ErrorIs(t, err, ErrAppleNewUserOfferIneligible)

	// 4) Mid-week upgrade to recurring daily cadence plan succeeds and becomes primary.
	dailyTx := pki.signJWS(t, AppleJWSTransaction{
		TransactionID:         "tx-310-daily-1",
		OriginalTransactionID: "orig-310-daily-1",
		BundleID:              "app.xingjingpai",
		ProductID:             dailyAppleID,
		AppAccountToken:       token310,
		PurchaseDate:          nowMs + 120_000,
		ExpiresDate:           nowMs + 30*24*3600*1000,
		Type:                  "Auto-Renewable Subscription",
		Environment:           "Production",
	}, nil)
	dailyRes, err := VerifyAndFulfillAppleTransaction(ctx, 310, dailyTx)
	require.NoError(t, err)
	require.NotNil(t, dailyRes.Subscription)
	assert.True(t, dailyRes.Subscription.AutoRenew)
	assert.Equal(t, "starmiro_daily_cadence_monthly", dailyRes.Subscription.SKUCode)

	primary, err := model.GetActiveAppSubscription(ctx, 310, nowUnix)
	require.NoError(t, err)
	require.NotNil(t, primary)
	assert.Equal(t, "starmiro_daily_cadence_monthly", primary.SKUCode)
}
