package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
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
}
