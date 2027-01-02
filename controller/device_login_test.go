package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupDeviceLoginTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	previousType := common.MainDatabaseType()
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.AuthFlow{}, &model.Token{}))
	model.DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "device-login-test-secret"
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func deviceLoginJSON(t *testing.T, method, path string, body any, setup func(*gin.Context)) *httptest.ResponseRecorder {
	t.Helper()
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = req
	if setup != nil {
		setup(c)
	}
	switch {
	case strings.HasSuffix(path, "/device/code"):
		CreateDeviceLoginCode(c)
	case strings.HasSuffix(path, "/device/token"):
		PollDeviceLoginToken(c)
	case strings.HasSuffix(path, "/device/approve"):
		ApproveDeviceLogin(c)
	case strings.HasSuffix(path, "/device/deny"):
		DenyDeviceLogin(c)
	default:
		t.Fatalf("unknown path %s", path)
	}
	return rec
}

func TestDeviceLoginPublicGrantLookupNoSecrets(t *testing.T) {
	setupDeviceLoginTestDB(t)
	created := deviceLoginJSON(t, "POST", "/device/code", map[string]string{"client_name": "omnimux-cli"}, nil)
	var body struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(created.Body.Bytes(), &body))
	require.NotNil(t, body.Data["verification_context"], "device grant must be discoverable before browser verification")
	contextMap := body.Data["verification_context"].(map[string]any)
	assert.Equal(t, "omnimux-cli", contextMap["client_name"], "the approver must see which device is asking")
	lookup := deviceLoginJSON(t, "POST", "/device/code", map[string]string{"user_code": body.Data["user_code"].(string)}, nil)
	var lookedUp struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.NoError(t, common.Unmarshal(lookup.Body.Bytes(), &lookedUp))
	require.True(t, lookedUp.Success)
	assert.Equal(t, body.Data["verification_context"], lookedUp.Data["verification_context"])
	assert.NotContains(t, lookedUp.Data, "device_code")
	assert.NotContains(t, lookedUp.Data, "access_token")
}

func TestDeviceLoginHappyPathIssuesPATOnce(t *testing.T) {
	prevInterval := deviceLoginInterval
	deviceLoginInterval = 0
	t.Cleanup(func() { deviceLoginInterval = prevInterval })
	user, identity := setupSecurityEnrollmentTest(t)
	oldPAT := "old-pat-token-value-012345678901"
	require.NoError(t, model.UpdateLegacyUserAccessToken(user.Id, oldPAT))
	codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
		"client_name": "omnimux-cli",
	}, nil)
	require.Equal(t, http.StatusOK, codeRec.Code)
	var codeBody map[string]any
	require.NoError(t, json.Unmarshal(codeRec.Body.Bytes(), &codeBody))
	require.True(t, codeBody["success"].(bool))
	data := codeBody["data"].(map[string]any)
	deviceCode := data["device_code"].(string)
	userCode := data["user_code"].(string)
	proof := issueSecurityEnrollmentProof(t, identity, deviceLoginTestOperation(t, userCode), service.VerificationMethodPassword)
	require.NotEmpty(t, deviceCode)
	require.Contains(t, userCode, "-")

	// Pending before approve
	pendingRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": deviceCode,
		"grant_type":  deviceLoginGrantType,
	}, nil)
	var pendingBody map[string]any
	require.NoError(t, json.Unmarshal(pendingRec.Body.Bytes(), &pendingBody))
	assert.Equal(t, "authorization_pending", pendingBody["code"])

	// Wait past interval to avoid slow_down

	approveRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/approve", map[string]string{
		"user_code": userCode,
	}, func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("session_id", identity.SessionID)
		c.Set("auth_version", identity.UserAuthVersion)
		c.Set("session_version", identity.SessionVersion)
		c.Request.Header.Set("X-Security-Proof", proof)
	})
	var approveBody map[string]any
	require.NoError(t, json.Unmarshal(approveRec.Body.Bytes(), &approveBody))
	require.True(t, approveBody["success"].(bool), approveRec.Body.String())

	tokenRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": deviceCode,
		"grant_type":  deviceLoginGrantType,
	}, nil)
	var tokenBody map[string]any
	require.NoError(t, json.Unmarshal(tokenRec.Body.Bytes(), &tokenBody))
	require.True(t, tokenBody["success"].(bool), tokenRec.Body.String())
	tokenData := tokenBody["data"].(map[string]any)
	pat := tokenData["access_token"].(string)
	require.NotEmpty(t, pat)
	assert.NotEqual(t, oldPAT, pat)
	assert.EqualValues(t, float64(user.Id), tokenData["user_id"])
	assert.Equal(t, user.Username, tokenData["username"])

	// Second poll must fail
	second := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": deviceCode,
	}, nil)
	var secondBody map[string]any
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &secondBody))
	assert.False(t, secondBody["success"].(bool))
	assert.Equal(t, "invalid_grant", secondBody["code"])

	// Native PAT validates; the replaced legacy credential cannot authenticate.
	validated, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(pat))
	require.NoError(t, err)
	require.NotNil(t, validated)
	assert.Equal(t, user.Id, validated.UserId)
	assert.Positive(t, validated.CreatedAt)
	assert.Positive(t, validated.ExpiresAt)
	assert.True(t, validated.DeviceSlot)
	assert.True(t, strings.HasPrefix(pat, "nap_"))
	assert.Equal(t, []string{"api_key:read", "api_key:reveal", "api_key:write", "files:read", "files:write", "hosted:read", "hosted:write", "influencer_creation:read", "influencer_creation:write", "inspiration:read", "inspiration:write", "profile:read", "research:read", "social:read", "social:write", "usage:read", "wallet:read"}, validated.GetScopes())
	var current model.User
	require.NoError(t, model.DB.First(&current, user.Id).Error)
	assert.Empty(t, current.GetAccessToken())
	assert.EqualValues(t, 2, current.AccessTokenGeneration)
	old, err := model.ValidateAccessToken(oldPAT)
	require.NoError(t, err)
	assert.Nil(t, old)
}

func TestDeviceLoginDenyReturnsAccessDenied(t *testing.T) {
	prevInterval := deviceLoginInterval
	deviceLoginInterval = 0
	t.Cleanup(func() { deviceLoginInterval = prevInterval })
	user, identity := setupSecurityEnrollmentTest(t)

	codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{}, nil)
	var codeBody map[string]any
	require.NoError(t, json.Unmarshal(codeRec.Body.Bytes(), &codeBody))
	data := codeBody["data"].(map[string]any)
	deviceCode := data["device_code"].(string)
	userCode := data["user_code"].(string)

	denyRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/deny", map[string]string{
		"user_code": userCode,
	}, func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("session_id", identity.SessionID)
		c.Set("auth_version", identity.UserAuthVersion)
		c.Set("session_version", identity.SessionVersion)
	})
	var denyBody map[string]any
	require.NoError(t, json.Unmarshal(denyRec.Body.Bytes(), &denyBody))
	require.True(t, denyBody["success"].(bool), denyRec.Body.String())

	tokenRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": deviceCode,
	}, nil)
	var tokenBody map[string]any
	require.NoError(t, json.Unmarshal(tokenRec.Body.Bytes(), &tokenBody))
	assert.Equal(t, "access_denied", tokenBody["code"])
}

func TestNormalizeDeviceUserCode(t *testing.T) {
	assert.Equal(t, "BCDF2345", normalizeDeviceUserCode("bcdf-2345"))
	assert.Equal(t, "BCDF2345", normalizeDeviceUserCode(" BCDF2345 "))
	assert.Equal(t, "", normalizeDeviceUserCode("ABC"))
	assert.Equal(t, "", normalizeDeviceUserCode("ABCD-IO10")) // invalid charset (I,O,1,0)
}

// deviceLoginTestCodes issues genuine paired flows through the public handler.
func deviceLoginTestCodes(t *testing.T) (string, string) {
	t.Helper()
	rec := deviceLoginJSON(t, "POST", "/device/code", map[string]string{}, nil)
	var body struct {
		Data struct {
			DeviceCode string `json:"device_code"`
			UserCode   string `json:"user_code"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
	require.NotEmpty(t, body.Data.DeviceCode)
	return body.Data.DeviceCode, body.Data.UserCode
}

func approveDeviceLoginTest(t *testing.T, identity service.AuthIdentity, code string) {
	t.Helper()
	proof := issueSecurityEnrollmentProof(t, identity, deviceLoginTestOperation(t, code), service.VerificationMethodPassword)
	body, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
	require.NoError(t, err)
	rec := securityEnrollmentRequest("POST", "/device/approve", string(body), proof, identity, ApproveDeviceLogin)
	require.Contains(t, rec.Body.String(), `"approved":true`)
}

func TestDeviceLoginApprovalRequiresNativeProof(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	device, code := deviceLoginTestCodes(t)
	body, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
	require.NoError(t, err)
	for _, test := range []struct {
		name, proof string
		identity    service.AuthIdentity
	}{
		{"missing", "", identity},
		{"PAT identity", "", service.AuthIdentity{UserID: identity.UserID}},
		{"scoped PAT identity", "", service.AuthIdentity{UserID: identity.UserID, SessionID: "pat:1", UserAuthVersion: identity.UserAuthVersion, SessionVersion: 1}},
		{"wrong scope", issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeTwoFASetup}, service.VerificationMethodPassword), identity},
	} {
		t.Run(test.name, func(t *testing.T) {
			rec := securityEnrollmentRequest("POST", "/device/approve", string(body), test.proof, test.identity, ApproveDeviceLogin)
			assert.Equal(t, http.StatusForbidden, rec.Code)
			flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
			require.NoError(t, err)
			assert.Equal(t, model.AuthFlowIntentPending, flow.Intent)
		})
	}
	approveDeviceLoginTest(t, identity, code)
}

func TestDeviceLoginRejectsStaleAuthorization(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*testing.T, *model.User, service.AuthIdentity, *model.AuthFlow)
	}{
		{"session revoked", func(t *testing.T, u *model.User, i service.AuthIdentity, _ *model.AuthFlow) {
			_, err := model.RevokeUserSession(u.Id, i.SessionID, "test")
			require.NoError(t, err)
		}},
		{"session expired", func(t *testing.T, _ *model.User, i service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", i.SessionID).Update("expires_at", time.Now().Unix()-1).Error)
		}},
		{"session version", func(t *testing.T, _ *model.User, i service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", i.SessionID).Update("version", i.SessionVersion+1).Error)
		}},
		{"account version", func(t *testing.T, u *model.User, _ service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.DB.Model(u).Update("auth_version", u.AuthVersion+1).Error)
		}},
		{"disabled", func(t *testing.T, u *model.User, _ service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.DB.Model(u).Update("status", common.UserStatusDisabled).Error)
		}},
		{"deleted", func(t *testing.T, u *model.User, _ service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.DB.Delete(u).Error)
		}},
		{"PAT rotated", func(t *testing.T, u *model.User, _ service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.UpdateLegacyUserAccessToken(u.Id, "replacement"))
		}},
		{"PAT revoked", func(t *testing.T, u *model.User, _ service.AuthIdentity, _ *model.AuthFlow) {
			_, err := model.RevokeUserAccessToken(u.Id)
			require.NoError(t, err)
		}},
		{"empty issued revoked ABA", func(t *testing.T, u *model.User, _ service.AuthIdentity, _ *model.AuthFlow) {
			require.NoError(t, model.UpdateLegacyUserAccessToken(u.Id, "transient"))
			_, err := model.RevokeUserAccessToken(u.Id)
			require.NoError(t, err)
		}},
		{"legacy payload", func(t *testing.T, _ *model.User, _ service.AuthIdentity, f *model.AuthFlow) {
			require.NoError(t, model.DB.Model(f).Update("payload", `{}`).Error)
		}},
		{"corrupt payload", func(t *testing.T, _ *model.User, _ service.AuthIdentity, f *model.AuthFlow) {
			require.NoError(t, model.DB.Model(f).Update("payload", `{`).Error)
		}},
		{"different flow", func(t *testing.T, _ *model.User, _ service.AuthIdentity, f *model.AuthFlow) {
			var p deviceLoginDevicePayload
			require.NoError(t, common.UnmarshalJsonStr(f.Payload, &p))
			p.DeviceFlowID++
			b, err := common.Marshal(p)
			require.NoError(t, err)
			require.NoError(t, model.DB.Model(f).Update("payload", string(b)).Error)
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			u, identity := setupSecurityEnrollmentTest(t)
			device, code := deviceLoginTestCodes(t)
			approveDeviceLoginTest(t, identity, code)
			flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
			require.NoError(t, err)
			test.mutate(t, u, identity, flow)
			var before model.User
			require.NoError(t, model.DB.Unscoped().First(&before, u.Id).Error)
			rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
			assert.Contains(t, rec.Body.String(), `"code":"invalid_grant"`)
			var after model.User
			require.NoError(t, model.DB.Unscoped().First(&after, u.Id).Error)
			assert.Equal(t, before.GetAccessToken(), after.GetAccessToken())
			assert.Equal(t, before.AccessTokenGeneration, after.AccessTokenGeneration)
		})
	}
}

func TestDeviceLoginUnrelatedRevocationAndRollback(t *testing.T) {
	u, identity := setupSecurityEnrollmentTest(t)
	other, err := service.CreateLoginSession(u.Id, "password", "127.0.0.1", "unrelated")
	require.NoError(t, err)
	otherIdentity, err := service.ParseAccessToken(other.AccessToken)
	require.NoError(t, err)
	device, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	_, err = model.RevokeUserSession(u.Id, otherIdentity.SessionID, "test")
	require.NoError(t, err)
	require.NoError(t, model.DB.Callback().Update().Before("gorm:update").Register("device_write_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "users" {
			tx.AddError(errors.New("injected PAT failure"))
		}
	}))
	rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
	assert.Contains(t, rec.Body.String(), `"success":false`)
	flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
	require.NoError(t, err)
	assert.Nil(t, flow.ConsumedAt)
	require.NoError(t, model.DB.Callback().Update().Remove("device_write_failure"))
	rec = deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
	assert.Contains(t, rec.Body.String(), `"success":true`)
}

func TestDeviceLoginStalePollCannotEraseApproval(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	device, code := deviceLoginTestCodes(t)
	interleaved := false
	require.NoError(t, model.DB.Callback().Update().Before("gorm:begin_transaction").Register("approve_before_stale_poll", func(tx *gorm.DB) {
		updates, ok := tx.Statement.Dest.(map[string]interface{})
		if !interleaved && ok && len(updates) == 1 && updates["payload"] != nil {
			interleaved = true
			approveDeviceLoginTest(t, identity, code)
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Update().Remove("approve_before_stale_poll") })
	deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
	require.True(t, interleaved)
	rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
	assert.Contains(t, rec.Body.String(), `"success":true`)
}

func TestDeviceLoginConcurrentRedemptionIssuesOnce(t *testing.T) {
	u, identity := setupSecurityEnrollmentTest(t)
	device, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	var wg sync.WaitGroup
	responses := make(chan string, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			responses <- deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil).Body.String()
		}()
	}
	wg.Wait()
	close(responses)
	successes := 0
	for response := range responses {
		if strings.Contains(response, `"success":true`) {
			successes++
		}
	}
	assert.Equal(t, 1, successes)
	var current model.User
	require.NoError(t, model.DB.First(&current, u.Id).Error)
	assert.EqualValues(t, 1, current.AccessTokenGeneration)
}

// TestDeviceLoginRevocationWinsRepeatableReadSnapshot pins the ordering that a
// locking read must resolve, not the transaction's earlier consistent snapshot.
//
// The consumed device flow is read before any locking read, which on MySQL
// REPEATABLE READ fixes the transaction snapshot at a generation that still
// predates the revocation. The revocation below therefore commits strictly
// between the snapshot read and the user-row lock. Only a current read of the
// locked row can observe the advanced generation; a snapshot read would still
// see the stale value, pass the comparison, and hand the caller a fresh PAT
// after the user revoked the credential. Real MySQL is required: SQLite has no
// consistent-snapshot/locking-read split to exercise.
//
// Measured on MySQL 8.0.46: with the stale-read variant the same schedule yields
// snapshotGeneration=1 against a locked generation of 2 and redemption returns
// success with a new access_token, so this test fails closed on that variant.
func TestDeviceLoginRevocationWinsRepeatableReadSnapshot(t *testing.T) {
	if os.Getenv("TEST_SECURITY_DIALECT") != "mysql" {
		t.Skip("requires MySQL: SQLite has no REPEATABLE READ snapshot/locking-read split")
	}
	u, identity := setupSecurityEnrollmentTest(t)
	require.Equal(t, common.DatabaseTypeMySQL, common.MainDatabaseType())
	oldPAT := "revoked-before-redemption-012345" // 32 chars: access_token is char(32)
	require.NoError(t, model.UpdateLegacyUserAccessToken(u.Id, oldPAT))
	device, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)

	var approved model.User
	require.NoError(t, model.DB.First(&approved, u.Id).Error)
	generationAtApproval := approved.AccessTokenGeneration
	require.NotZero(t, generationAtApproval)

	// Barrier: the revoke commits after the redemption transaction has read the
	// consumed device flow (fixing its consistent-read snapshot) and strictly
	// before it takes the user-row lock. The redemption's flow claim and its
	// snapshot read both filter on intent and user_id; the outer pre-check does
	// not, and the barrier is armed only for redemption, so the ordering is
	// deterministic rather than timing-dependent.
	barrierArmed := false
	barrierFired := false
	var generationAfterRevoke int64
	require.NoError(t, model.DB.Callback().Query().After("gorm:query").Register("finding06_snapshot_barrier", func(tx *gorm.DB) {
		if !barrierArmed || barrierFired || tx.Statement.Table != "auth_flows" {
			return
		}
		sql := tx.Statement.SQL.String()
		if !strings.Contains(sql, "intent") || !strings.Contains(sql, "user_id") {
			return
		}
		barrierFired = true
		revoked, err := model.RevokeUserAccessToken(u.Id)
		require.NoError(t, err)
		require.Equal(t, model.AccessTokenFingerprint(oldPAT), revoked)
		var inside model.User
		require.NoError(t, model.DB.First(&inside, u.Id).Error)
		generationAfterRevoke = inside.AccessTokenGeneration
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove("finding06_snapshot_barrier") })

	barrierArmed = true
	response := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil).Body.String()

	require.True(t, barrierFired, "the revocation barrier must have run inside the redemption transaction")
	require.Greater(t, generationAfterRevoke, generationAtApproval, "revocation must advance the credential generation")

	assert.Contains(t, response, `"code":"invalid_grant"`, "a revocation committed before the user-row lock must block the approved flow")

	var final model.User
	require.NoError(t, model.DB.Unscoped().First(&final, u.Id).Error)
	assert.Empty(t, final.GetAccessToken(), "redemption must not re-issue a PAT after revocation")
	assert.Equal(t, generationAfterRevoke, final.AccessTokenGeneration, "redemption must not advance the generation")
}

// TestDeviceLoginRepeatableReadSnapshotControl is the control for the test
// above: it shows that an ordinary (non-locking) read taken before the
// revocation still returns the pre-revocation generation on MySQL after the
// revocation commits, while a locking read returns the current one. Without
// this control the main test would only prove that redemption rejects, not that
// the rejection came from reading the locked row rather than an older snapshot.
func TestDeviceLoginRepeatableReadSnapshotControl(t *testing.T) {
	if os.Getenv("TEST_SECURITY_DIALECT") != "mysql" {
		t.Skip("requires MySQL: SQLite has no REPEATABLE READ snapshot/locking-read split")
	}
	u, _ := setupSecurityEnrollmentTest(t)
	require.Equal(t, common.DatabaseTypeMySQL, common.MainDatabaseType())
	require.NoError(t, model.UpdateLegacyUserAccessToken(u.Id, "control-token-0123456789abcdef"))

	// A device flow must exist for the snapshot read to succeed.
	_, code := deviceLoginTestCodes(t)
	_ = code

	var start model.User
	require.NoError(t, model.DB.First(&start, u.Id).Error)
	snapshotGeneration := start.AccessTokenGeneration

	tx := model.DB.Begin()
	require.NoError(t, tx.Error)
	// Establish the consistent-read snapshot exactly where redemption does:
	// an ordinary read of the device flow row.
	var flow model.AuthFlow
	require.NoError(t, tx.Where("purpose = ?", model.AuthFlowPurposeCliDevice).First(&flow).Error)

	// The revocation commits strictly after the snapshot was established.
	_, err := model.RevokeUserAccessToken(u.Id)
	require.NoError(t, err)
	var afterRevoke model.User
	require.NoError(t, model.DB.First(&afterRevoke, u.Id).Error)
	require.Greater(t, afterRevoke.AccessTokenGeneration, snapshotGeneration)

	var stale model.User
	require.NoError(t, tx.First(&stale, u.Id).Error)
	assert.Equal(t, snapshotGeneration, stale.AccessTokenGeneration,
		"control: an ordinary read inside the open transaction must still see the pre-revocation generation")

	var current model.User
	require.NoError(t, model.LockForUpdate(tx).First(&current, u.Id).Error)
	assert.Equal(t, afterRevoke.AccessTokenGeneration, current.AccessTokenGeneration,
		"control: a locking read must see the committed revocation")

	require.NoError(t, tx.Rollback().Error)
}

func TestDeviceLoginCannotUseSessionOnlyVerification(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	staleCreatedAt := time.Now().Unix() - int64(service.CliDeviceRecentLoginWindow/time.Second) - 10
	require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("created_at", staleCreatedAt).Error)
	device, code := deviceLoginTestCodes(t)
	operation := deviceLoginTestOperation(t, code)
	_, err := service.VerifySecurityInput(identity, service.VerificationInput{Scope: operation.Scope, Context: operation.Context, Method: service.VerificationMethodSession})
	require.ErrorIs(t, err, service.ErrProofMethod)
	_, err = service.VerifySecurityInput(identity, service.VerificationInput{Scope: operation.Scope, Context: operation.Context, Method: service.VerificationMethodPassword, Password: "wrong-password"})
	require.Error(t, err)
	proof, err := service.VerifySecurityInput(identity, service.VerificationInput{Scope: operation.Scope, Context: operation.Context, Method: service.VerificationMethodPassword, Password: "enrollment-password"})
	require.NoError(t, err)
	body, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
	require.NoError(t, err)
	rec := securityEnrollmentRequest("POST", "/device/approve", string(body), proof.ProofToken, identity, ApproveDeviceLogin)
	require.Contains(t, rec.Body.String(), `"approved":true`)
	rec = securityEnrollmentRequest("POST", "/device/approve", string(body), proof.ProofToken, identity, ApproveDeviceLogin)
	assert.NotContains(t, rec.Body.String(), `"approved":true`)
	_, otherCode := deviceLoginTestCodes(t)
	body, err = common.Marshal(deviceUserCodeRequest{UserCode: otherCode})
	require.NoError(t, err)
	rec = securityEnrollmentRequest("POST", "/device/approve", string(body), proof.ProofToken, identity, ApproveDeviceLogin)
	assert.Contains(t, rec.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")
	_, err = service.ConsumeOperationProof(proof.ProofToken, identity, operation)
	assert.ErrorIs(t, err, service.ErrProofConsumed)
	rec = deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
	assert.Contains(t, rec.Body.String(), `"success":true`)
}

func TestDeviceLoginValidatesFreshTransactionState(t *testing.T) {
	for _, mutation := range []string{"session", "authorization"} {
		t.Run(mutation, func(t *testing.T) {
			u, identity := setupSecurityEnrollmentTest(t)
			device, code := deviceLoginTestCodes(t)
			approveDeviceLoginTest(t, identity, code)
			flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
			require.NoError(t, err)
			interleaved := false
			require.NoError(t, model.DB.Callback().Update().Before("gorm:begin_transaction").Register("invalidate_before_device_claim", func(tx *gorm.DB) {
				updates, ok := tx.Statement.Dest.(map[string]interface{})
				if interleaved || !ok || updates["consumed_at"] == nil {
					return
				}
				interleaved = true
				if mutation == "session" {
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("version", identity.SessionVersion+1).Error)
				} else {
					var payload deviceLoginDevicePayload
					require.NoError(t, common.UnmarshalJsonStr(flow.Payload, &payload))
					payload.Authorization.ProofID++
					encoded, err := common.Marshal(payload)
					require.NoError(t, err)
					require.NoError(t, model.DB.Model(flow).Update("payload", string(encoded)).Error)
				}
			}))
			t.Cleanup(func() { _ = model.DB.Callback().Update().Remove("invalidate_before_device_claim") })
			rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
			require.True(t, interleaved)
			assert.Contains(t, rec.Body.String(), `"code":"invalid_grant"`)
			var current model.User
			require.NoError(t, model.DB.First(&current, u.Id).Error)
			assert.Empty(t, current.GetAccessToken())
			assert.Zero(t, current.AccessTokenGeneration)
		})
	}
}

// deviceLoginTestOperation obtains the grant through the same public lookup as
// the browser; expected permissions are asserted independently at issuance.
func deviceLoginTestOperation(t *testing.T, code string) service.VerificationOperation {
	t.Helper()
	rec := deviceLoginJSON(t, "POST", "/device/code", map[string]string{"user_code": code}, nil)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			Scope   string          `json:"verification_scope"`
			Context json.RawMessage `json:"verification_context"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.Equal(t, "cli.device.approve", response.Data.Scope)
	return service.VerificationOperation{Scope: response.Data.Scope, Context: response.Data.Context}
}

func redeemDeviceLoginTest(t *testing.T, device string) string {
	t.Helper()
	rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
	var result struct {
		Success bool `json:"success"`
		Data    struct {
			Token string `json:"access_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
	require.True(t, result.Success)
	require.NotEmpty(t, result.Data.Token)
	return result.Data.Token
}

func TestDeviceLoginSlotReplacementPreservesManualPAT(t *testing.T) {
	u, identity := setupSecurityEnrollmentTest(t)
	// A manual token with the same editable name must never become a CLI slot.
	manual := &model.UserAccessToken{Name: "OmniMux CLI", TokenHash: model.AccessTokenFingerprint("manual-contract-token"), ExpiresAt: time.Now().Unix() + 3600}
	require.NoError(t, manual.SetScopes([]string{"profile:read"}))
	require.NoError(t, model.CreateUserAccessToken(u.Id, manual, 20))
	first, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	firstPAT := redeemDeviceLoginTest(t, first)
	firstEntry, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(firstPAT))
	require.NoError(t, err)
	require.NotNil(t, firstEntry)
	_, err = model.RenameUserAccessToken(u.Id, firstEntry.Id, "renamed device")
	require.NoError(t, err)
	second, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	secondPAT := redeemDeviceLoginTest(t, second)
	assert.NotEqual(t, firstPAT, secondPAT)
	old, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(firstPAT))
	require.NoError(t, err)
	assert.Nil(t, old, "old slot credential must not remain valid")
	kept, err := model.GetUserAccessToken(u.Id, manual.Id)
	require.NoError(t, err)
	assert.Equal(t, manual.TokenHash, kept.TokenHash)
	var current model.User
	require.NoError(t, model.DB.First(&current, u.Id).Error)
	assert.EqualValues(t, 2, current.AccessTokenGeneration)
	entries, err := model.ListUserAccessTokens(u.Id)
	require.NoError(t, err)
	assert.Len(t, entries, 2)

	// An actual native-authenticated request succeeds with the minted grant.
	router := gin.New()
	router.GET("/api/user/self", middleware.UserAuth(), func(c *gin.Context) {
		assert.Equal(t, u.Id, c.GetInt("id"))
		c.Status(http.StatusNoContent)
	})
	req := httptest.NewRequest("GET", "/api/user/self", nil)
	req.Header.Set("Authorization", "Bearer "+secondPAT)
	req.Header.Set("New-Api-User", fmt.Sprint(u.Id))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestDeviceLoginNativeSlotRevokeBlocksPendingApproval(t *testing.T) {
	u, identity := setupSecurityEnrollmentTest(t)
	first, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	pat := redeemDeviceLoginTest(t, first)
	entry, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(pat))
	require.NoError(t, err)
	pending, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	_, err = model.DeleteUserAccessToken(u.Id, entry.Id)
	require.NoError(t, err)
	rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: pending}, nil)
	assert.Contains(t, rec.Body.String(), `"code":"invalid_grant"`)
	var current model.User
	require.NoError(t, model.DB.First(&current, u.Id).Error)
	assert.EqualValues(t, 2, current.AccessTokenGeneration)
	entries, err := model.ListUserAccessTokens(u.Id)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestDeviceLoginNativeCreateFailureRollsBackReplacement(t *testing.T) {
	u, identity := setupSecurityEnrollmentTest(t)
	first, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	pat := redeemDeviceLoginTest(t, first)
	pending, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("device_native_create_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_access_tokens" {
			tx.AddError(errors.New("native PAT insertion failed"))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Create().Remove("device_native_create_failure") })
	rec := deviceLoginJSON(t, "POST", "/device/token", deviceTokenRequest{DeviceCode: pending}, nil)
	assert.Contains(t, rec.Body.String(), `"success":false`)
	flow, err := model.GetAuthFlow(pending, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
	require.NoError(t, err)
	assert.Nil(t, flow.ConsumedAt)
	old, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(pat))
	require.NoError(t, err)
	require.NotNil(t, old, "failed creation must restore replaced slot")
	var current model.User
	require.NoError(t, model.DB.First(&current, u.Id).Error)
	assert.EqualValues(t, 1, current.AccessTokenGeneration)
	require.NoError(t, model.DB.Callback().Create().Remove("device_native_create_failure"))
	redeemDeviceLoginTest(t, pending)
}

func TestDeviceLoginProofBindsExactDeviceGrant(t *testing.T) {
	for _, change := range []string{"device", "user code", "scopes", "expiry", "manual scope"} {
		t.Run(change, func(t *testing.T) {
			_, identity := setupSecurityEnrollmentTest(t)
			device, code := deviceLoginTestCodes(t)
			operation := deviceLoginTestOperation(t, code)
			var grant service.CliDeviceApproveContext
			require.NoError(t, common.Unmarshal(operation.Context, &grant))
			switch change {
			case "device":
				grant.DeviceFlowID++
			case "user code":
				grant.UserCode = "BCDF2345"
			case "scopes":
				grant.Scopes = []string{"profile:read"}
			case "expiry":
				grant.ExpiresAt++
			case "manual scope":
				operation.Scope = service.VerificationScopeAccessTokenGenerate
			}
			var err error
			if change == "manual scope" {
				operation.Context, err = common.Marshal(service.AccessTokenGenerateContext{Scopes: grant.Scopes, ExpiresAt: grant.ExpiresAt})
			} else {
				operation.Context, err = common.Marshal(grant)
			}
			require.NoError(t, err)
			proof := issueSecurityEnrollmentProof(t, identity, operation, service.VerificationMethodPassword)
			body, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
			require.NoError(t, err)
			rec := securityEnrollmentRequest("POST", "/device/approve", string(body), proof, identity, ApproveDeviceLogin)
			assert.Equal(t, http.StatusForbidden, rec.Code)
			flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
			require.NoError(t, err)
			assert.Equal(t, model.AuthFlowIntentPending, flow.Intent)
		})
	}
}

func TestDeviceLoginExpiredSlotCleanupAdvancesGeneration(t *testing.T) {
	u, identity := setupSecurityEnrollmentTest(t)
	device, code := deviceLoginTestCodes(t)
	approveDeviceLoginTest(t, identity, code)
	pat := redeemDeviceLoginTest(t, device)
	entry, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(pat))
	require.NoError(t, err)
	require.NoError(t, model.DB.Model(entry).Update("expires_at", time.Now().Unix()-1).Error)
	require.NoError(t, model.DeleteExpiredUserAccessTokens(time.Now().Unix()))
	var current model.User
	require.NoError(t, model.DB.First(&current, u.Id).Error)
	assert.EqualValues(t, 2, current.AccessTokenGeneration, "native cleanup is a device-slot revocation writer")
}

func TestDeviceLoginLegacyGenerationWriterKeepsABAContract(t *testing.T) {
	u, _ := setupSecurityEnrollmentTest(t)
	for _, change := range []string{"empty revoke", "issue", "revoke", "empty revoke"} {
		var before model.User
		require.NoError(t, model.DB.First(&before, u.Id).Error)
		if change == "issue" {
			require.NoError(t, model.UpdateLegacyUserAccessToken(u.Id, "generation-writer-contract"))
		} else {
			_, err := model.RevokeUserAccessToken(u.Id)
			require.NoError(t, err)
		}
		var after model.User
		require.NoError(t, model.DB.First(&after, u.Id).Error)
		assert.Equal(t, before.AccessTokenGeneration+1, after.AccessTokenGeneration, change)
	}
}

func TestDeviceLoginOldPendingGrantCannotAcquireCreationScopes(t *testing.T) {
	setupDeviceLoginTestDB(t)
	device, code := deviceLoginTestCodes(t)
	flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
	require.NoError(t, err)
	var payload deviceLoginDevicePayload
	require.NoError(t, common.UnmarshalJsonStr(flow.Payload, &payload))
	require.NotNil(t, payload.Grant)
	payload.Grant.Scopes = []string{"api_key:read", "api_key:reveal", "api_key:write", "files:read", "files:write", "hosted:read", "hosted:write", "inspiration:read", "inspiration:write", "profile:read", "social:read", "social:write"}
	encoded, err := common.Marshal(payload)
	require.NoError(t, err)
	require.NoError(t, model.UpdateAuthFlowFields(flow.Id, map[string]interface{}{"payload": string(encoded)}))
	lookup := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{"user_code": code}, nil)
	assert.Contains(t, lookup.Body.String(), `"success":false`)
	stored, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
	require.NoError(t, err)
	assert.Equal(t, string(encoded), stored.Payload, "old grant is never silently rewritten with a broader scope")
}

func TestDeviceLoginRecentInteractiveSessionApproval(t *testing.T) {
	cases := []struct {
		name        string
		loginMethod string
		prepare     func(*testing.T, *model.User)
	}{
		{
			name:        "password",
			loginMethod: "password",
		},
		{
			name:        "oauth",
			loginMethod: "oauth:github",
			prepare: func(t *testing.T, u *model.User) {
				require.NoError(t, model.DB.Model(u).Update("password", "").Error)
				oauth.Register("enrollment-oauth", &enrollmentOAuthProvider{externalID: "linked-user"})
				t.Cleanup(func() { oauth.Unregister("enrollment-oauth") })
				linkProvenGitHubBinding(t, u, "enrollment-oauth", "linked-user")
			},
		},
		{
			name:        "passkey",
			loginMethod: "passkey",
			prepare: func(t *testing.T, u *model.User) {
				require.NoError(t, model.DB.Create(&model.PasskeyCredential{
					UserID:       u.Id,
					CredentialID: "recent-passkey-cred",
					PublicKey:    "recent-passkey-pub",
				}).Error)
			},
		},
		{
			name:        "2fa",
			loginMethod: "2fa",
			prepare: func(t *testing.T, u *model.User) {
				require.NoError(t, model.DB.Create(&model.TwoFA{
					UserId:    u.Id,
					Secret:    "JBSWY3DPEHPK3PXP",
					IsEnabled: true,
				}).Error)
			},
		},
		{
			name:        "sms",
			loginMethod: "sms",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, _ := setupSecurityEnrollmentTest(t)
			if tc.prepare != nil {
				tc.prepare(t, u)
			}
			bundle, err := service.CreateLoginSession(u.Id, tc.loginMethod, "127.0.0.1", "cli-recent-test")
			require.NoError(t, err)
			identity, err := service.ParseAccessToken(bundle.AccessToken)
			require.NoError(t, err)

			device, code := deviceLoginTestCodes(t)
			operation := deviceLoginTestOperation(t, code)

			methodsRec := securityEnrollmentRequest("GET", "/api/verify/methods?scope="+service.VerificationScopeCliDeviceApprove, "", "", identity, GetVerificationMethods)
			var methodsResp struct {
				Success bool                             `json:"success"`
				Data    service.VerificationRequirements `json:"data"`
			}
			require.NoError(t, common.Unmarshal(methodsRec.Body.Bytes(), &methodsResp))
			require.True(t, methodsResp.Success, methodsRec.Body.String())
			assert.Equal(t, []service.VerificationMethodOption{{Method: service.VerificationMethodSession, Available: true}}, methodsResp.Data.Methods)
			assert.Empty(t, methodsResp.Data.OAuthProviders)

			verifyBody, err := common.Marshal(service.VerificationInput{
				Method:  service.VerificationMethodSession,
				Scope:   operation.Scope,
				Context: operation.Context,
			})
			require.NoError(t, err)
			verifyRec := securityEnrollmentRequest("POST", "/api/verify", string(verifyBody), "", identity, UniversalVerify)
			var verifyResp struct {
				Success bool                  `json:"success"`
				Data    service.SecurityProof `json:"data"`
			}
			require.NoError(t, common.Unmarshal(verifyRec.Body.Bytes(), &verifyResp))
			require.True(t, verifyResp.Success, verifyRec.Body.String())
			assert.Equal(t, service.VerificationMethodSession, verifyResp.Data.Method)
			assert.Equal(t, service.VerificationScopeCliDeviceApprove, verifyResp.Data.Scope)

			var audits []model.AuditLog
			require.NoError(t, model.LOG_DB.Where("user_id = ? AND action = ?", u.Id, "user.security_verify").Find(&audits).Error)
			require.Len(t, audits, 1)
			assert.Equal(t, json.RawMessage(`"`+service.VerificationMethodSession+`"`), audits[0].Other.Op.Params["method"])
			assert.Equal(t, json.RawMessage(`"`+service.VerificationScopeCliDeviceApprove+`"`), audits[0].Other.Op.Params["scope"])

			approveBody, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
			require.NoError(t, err)
			approveRec := securityEnrollmentRequest("POST", "/device/approve", string(approveBody), verifyResp.Data.ProofToken, identity, ApproveDeviceLogin)
			require.Contains(t, approveRec.Body.String(), `"approved":true`)

			replayRec := securityEnrollmentRequest("POST", "/device/approve", string(approveBody), verifyResp.Data.ProofToken, identity, ApproveDeviceLogin)
			assert.NotContains(t, replayRec.Body.String(), `"approved":true`)

			_, otherCode := deviceLoginTestCodes(t)
			otherApproveBody, err := common.Marshal(deviceUserCodeRequest{UserCode: otherCode})
			require.NoError(t, err)
			mismatchRec := securityEnrollmentRequest("POST", "/device/approve", string(otherApproveBody), verifyResp.Data.ProofToken, identity, ApproveDeviceLogin)
			assert.Contains(t, mismatchRec.Body.String(), "SECURITY_PROOF_CONTEXT_MISMATCH")

			// Model polling after the 5-minute login window has elapsed while
			// preserving the fact that approval occurred inside the window.
			shiftSeconds := int64(service.CliDeviceRecentLoginWindow/time.Second) + 60
			var sessionRow model.UserSession
			require.NoError(t, model.DB.Where("sid = ?", identity.SessionID).First(&sessionRow).Error)
			require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("created_at", sessionRow.CreatedAt-shiftSeconds).Error)
			flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
			require.NoError(t, err)
			var devicePayload deviceLoginDevicePayload
			require.NoError(t, common.UnmarshalJsonStr(flow.Payload, &devicePayload))
			require.NotNil(t, devicePayload.Authorization)
			devicePayload.Authorization.VerifiedAt -= shiftSeconds
			encodedPayload, err := common.Marshal(devicePayload)
			require.NoError(t, err)
			require.NoError(t, model.DB.Model(flow).Update("payload", string(encodedPayload)).Error)

			postWindowReqs, err := service.GetVerificationRequirements(identity, service.VerificationScopeCliDeviceApprove)
			require.NoError(t, err)
			for _, opt := range postWindowReqs.Methods {
				assert.NotEqual(t, service.VerificationMethodSession, opt.Method)
			}

			pat := redeemDeviceLoginTest(t, device)
			assert.True(t, strings.HasPrefix(pat, model.AccessTokenPrefix))
		})
	}
}

func TestDeviceLoginRecentSessionBypassRejected(t *testing.T) {
	t.Run("ineligible sessions and scopes", func(t *testing.T) {
		cases := []struct {
			name  string
			setup func(*testing.T, *model.User, service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation)
		}{
			{
				name: "stale interactive session",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					stale := time.Now().Unix() - int64(service.CliDeviceRecentLoginWindow/time.Second) - 1
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("created_at", stale).Error)
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "desktop_embed session",
				setup: func(t *testing.T, u *model.User, _ service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					bundle, err := service.CreateLoginSession(u.Id, service.LoginMethodDesktopEmbed, "127.0.0.1", "desktop")
					require.NoError(t, err)
					embedIdentity, err := service.ParseAccessToken(bundle.AccessToken)
					require.NoError(t, err)
					_, code := deviceLoginTestCodes(t)
					return embedIdentity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "unknown login method",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("login_method", "unknown").Error)
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "empty login method",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("login_method", "").Error)
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "mutated session version",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					rotated, err := service.AdvanceCurrentSessionSecurity(identity, "test_security_change")
					require.NoError(t, err)
					nextIdentity, err := service.ParseAccessToken(rotated.AccessToken)
					require.NoError(t, err)
					_, code := deviceLoginTestCodes(t)
					return nextIdentity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "locked 2fa",
				setup: func(t *testing.T, u *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					until := time.Now().Add(time.Hour)
					require.NoError(t, model.DB.Create(&model.TwoFA{UserId: u.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true, LockedUntil: &until}).Error)
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "disabled passkey",
				setup: func(t *testing.T, u *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					require.NoError(t, model.DB.Create(&model.PasskeyCredential{UserID: u.Id, CredentialID: "disabled-pk", PublicKey: "pk"}).Error)
					system_setting.GetPasskeySettings().Enabled = false
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "unavailable oauth baseline",
				setup: func(t *testing.T, u *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					require.NoError(t, model.DB.Model(u).Updates(map[string]any{"password": "", "wechat_id": "wx-only"}).Error)
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("login_method", "wechat").Error)
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "stale sms session",
				setup: func(t *testing.T, u *model.User, _ service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					bundle, err := service.CreateLoginSession(u.Id, "sms", "127.0.0.1", "cli-recent-sms-stale")
					require.NoError(t, err)
					smsIdentity, err := service.ParseAccessToken(bundle.AccessToken)
					require.NoError(t, err)
					stale := time.Now().Unix() - int64(service.CliDeviceRecentLoginWindow/time.Second) - 1
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", smsIdentity.SessionID).Update("created_at", stale).Error)
					_, code := deviceLoginTestCodes(t)
					return smsIdentity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "mutated auth version sms session",
				setup: func(t *testing.T, u *model.User, _ service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					bundle, err := service.CreateLoginSession(u.Id, "sms", "127.0.0.1", "cli-recent-sms-rotated")
					require.NoError(t, err)
					smsIdentity, err := service.ParseAccessToken(bundle.AccessToken)
					require.NoError(t, err)
					rotated, err := service.AdvanceCurrentSessionSecurity(smsIdentity, "test_security_change")
					require.NoError(t, err)
					nextIdentity, err := service.ParseAccessToken(rotated.AccessToken)
					require.NoError(t, err)
					_, code := deviceLoginTestCodes(t)
					return nextIdentity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "sms session without available baseline method",
				setup: func(t *testing.T, u *model.User, _ service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					require.NoError(t, model.DB.Model(u).Update("password", "").Error)
					bundle, err := service.CreateLoginSession(u.Id, "sms", "127.0.0.1", "cli-recent-sms-no-baseline")
					require.NoError(t, err)
					smsIdentity, err := service.ParseAccessToken(bundle.AccessToken)
					require.NoError(t, err)
					_, code := deviceLoginTestCodes(t)
					return smsIdentity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "future created_at beyond leeway",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					future := time.Now().Unix() + 60
					require.NoError(t, model.DB.Model(&model.UserSession{}).Where("sid = ?", identity.SessionID).Update("created_at", future).Error)
					_, code := deviceLoginTestCodes(t)
					return identity, deviceLoginTestOperation(t, code)
				},
			},
			{
				name: "access_token.generate scope",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					ctx, err := common.Marshal(service.AccessTokenGenerateContext{Scopes: []string{"profile:read"}, ExpiresAt: time.Now().Unix() + 3600})
					require.NoError(t, err)
					return identity, service.VerificationOperation{Scope: service.VerificationScopeAccessTokenGenerate, Context: ctx}
				},
			},
			{
				name: "2fa.setup scope",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					return identity, service.VerificationOperation{Scope: service.VerificationScopeTwoFASetup}
				},
			},
			{
				name: "account.password.change scope",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					return identity, service.VerificationOperation{Scope: service.VerificationScopePasswordChange}
				},
			},
			{
				name: "account.delete scope",
				setup: func(t *testing.T, _ *model.User, identity service.AuthIdentity) (service.AuthIdentity, service.VerificationOperation) {
					return identity, service.VerificationOperation{Scope: service.VerificationScopeAccountDelete}
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				u, identity := setupSecurityEnrollmentTest(t)
				targetIdentity, op := tc.setup(t, u, identity)

				reqs, err := service.GetVerificationRequirements(targetIdentity, op.Scope)
				require.NoError(t, err)
				for _, opt := range reqs.Methods {
					assert.NotEqual(t, service.VerificationMethodSession, opt.Method)
				}

				_, err = service.VerifySecurityInput(targetIdentity, service.VerificationInput{
					Method:  service.VerificationMethodSession,
					Scope:   op.Scope,
					Context: op.Context,
				})
				require.ErrorIs(t, err, service.ErrProofMethod)
			})
		}
	})

	t.Run("mfa account cannot downgrade to password but can verify with 2fa", func(t *testing.T) {
		u, identity := setupSecurityEnrollmentTest(t)
		require.NoError(t, model.DB.Create(&model.TwoFA{UserId: u.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
		_, code := deviceLoginTestCodes(t)
		op := deviceLoginTestOperation(t, code)

		_, err := service.VerifySecurityInput(identity, service.VerificationInput{
			Method:   service.VerificationMethodPassword,
			Scope:    op.Scope,
			Context:  op.Context,
			Password: "enrollment-password",
		})
		require.ErrorIs(t, err, service.ErrProofMethod)

		totpCode, err := totp.GenerateCode("JBSWY3DPEHPK3PXP", time.Now())
		require.NoError(t, err)
		proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
			Method:  service.VerificationMethodTwoFA,
			Scope:   op.Scope,
			Context: op.Context,
			Code:    totpCode,
		})
		require.NoError(t, err)
		assert.Equal(t, service.VerificationMethodTwoFA, proof.Method)
	})

	t.Run("tampered verified_at or post-approval invalidation blocks redemption", func(t *testing.T) {
		for _, scenario := range []string{"zero verified_at", "post-window verified_at", "session revoked", "2fa locked"} {
			t.Run(scenario, func(t *testing.T) {
				u, identity := setupSecurityEnrollmentTest(t)
				device, code := deviceLoginTestCodes(t)
				op := deviceLoginTestOperation(t, code)

				proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
					Method:  service.VerificationMethodSession,
					Scope:   op.Scope,
					Context: op.Context,
				})
				require.NoError(t, err)
				approveBody, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
				require.NoError(t, err)
				rec := securityEnrollmentRequest("POST", "/device/approve", string(approveBody), proof.ProofToken, identity, ApproveDeviceLogin)
				require.Contains(t, rec.Body.String(), `"approved":true`)

				switch scenario {
				case "zero verified_at", "post-window verified_at":
					flow, err := model.GetAuthFlow(device, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeCliDevice})
					require.NoError(t, err)
					var payload deviceLoginDevicePayload
					require.NoError(t, common.UnmarshalJsonStr(flow.Payload, &payload))
					if scenario == "zero verified_at" {
						payload.Authorization.VerifiedAt = 0
					} else {
						var session model.UserSession
						require.NoError(t, model.DB.Where("sid = ?", identity.SessionID).First(&session).Error)
						payload.Authorization.VerifiedAt = session.CreatedAt + int64(service.CliDeviceRecentLoginWindow/time.Second) + 10
					}
					encoded, err := common.Marshal(payload)
					require.NoError(t, err)
					require.NoError(t, model.DB.Model(flow).Update("payload", string(encoded)).Error)
				case "session revoked":
					_, err := model.RevokeUserSession(u.Id, identity.SessionID, "test_revoke")
					require.NoError(t, err)
				case "2fa locked":
					until := time.Now().Add(time.Hour)
					require.NoError(t, model.DB.Create(&model.TwoFA{UserId: u.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true, LockedUntil: &until}).Error)
				}

				tokenRec := deviceLoginJSON(t, http.MethodPost, "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
				assert.Contains(t, tokenRec.Body.String(), `"code":"invalid_grant"`)
				var current model.User
				require.NoError(t, model.DB.First(&current, u.Id).Error)
				assert.Zero(t, current.AccessTokenGeneration)
			})
		}
	})
}

func approveAndRedeemDeviceLogin(t *testing.T, identity service.AuthIdentity) *httptest.ResponseRecorder {
	t.Helper()
	device, code := deviceLoginTestCodes(t)
	op := deviceLoginTestOperation(t, code)
	proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
		Method:  service.VerificationMethodSession,
		Scope:   op.Scope,
		Context: op.Context,
	})
	require.NoError(t, err)
	approveBody, err := common.Marshal(deviceUserCodeRequest{UserCode: code})
	require.NoError(t, err)
	approveRec := securityEnrollmentRequest("POST", "/device/approve", string(approveBody), proof.ProofToken, identity, ApproveDeviceLogin)
	require.Contains(t, approveRec.Body.String(), `"approved":true`)
	return deviceLoginJSON(t, http.MethodPost, "/device/token", deviceTokenRequest{DeviceCode: device}, nil)
}

func TestDeviceLoginDefaultGatewayTokenZeroKeyAndExistingBoundary(t *testing.T) {
	prevInterval := deviceLoginInterval
	deviceLoginInterval = 0
	t.Cleanup(func() { deviceLoginInterval = prevInterval })

	t.Run("zero-key user gets one default token without leaking key and repeat login stays idempotent", func(t *testing.T) {
		u, identity := setupSecurityEnrollmentTest(t)
		rec := approveAndRedeemDeviceLogin(t, identity)
		assert.Contains(t, rec.Body.String(), `"success":true`)

		var tokens []model.Token
		require.NoError(t, model.DB.Where("user_id = ?", u.Id).Find(&tokens).Error)
		require.Len(t, tokens, 1)
		tok := tokens[0]
		assert.Equal(t, "OmniMux Desktop", tok.Name)
		assert.Equal(t, common.TokenStatusEnabled, tok.Status)
		assert.True(t, tok.UnlimitedQuota)
		assert.Zero(t, tok.RemainQuota)
		assert.Equal(t, int64(-1), tok.ExpiredTime)
		assert.NotEmpty(t, tok.Key)
		assert.NotContains(t, rec.Body.String(), tok.Key)
		assert.NotContains(t, rec.Body.String(), "sk-")

		// Second device login must not create another token.
		rec2 := approveAndRedeemDeviceLogin(t, identity)
		assert.Contains(t, rec2.Body.String(), `"success":true`)
		var tokensAfter []model.Token
		require.NoError(t, model.DB.Where("user_id = ?", u.Id).Find(&tokensAfter).Error)
		require.Len(t, tokensAfter, 1)
		assert.Equal(t, tok.Id, tokensAfter[0].Id)
		assert.Equal(t, tok.Key, tokensAfter[0].Key)
	})

	t.Run("existing disabled, expired, or exhausted token is never recreated", func(t *testing.T) {
		past := time.Now().Add(-time.Hour).Unix()
		cases := []struct {
			name string
			seed model.Token
		}{
			{
				name: "disabled",
				seed: model.Token{Name: "manual-disabled", Status: common.TokenStatusDisabled, ExpiredTime: -1, UnlimitedQuota: true},
			},
			{
				name: "expired",
				seed: model.Token{Name: "manual-expired", Status: common.TokenStatusExpired, ExpiredTime: past, UnlimitedQuota: true},
			},
			{
				name: "exhausted",
				seed: model.Token{Name: "manual-exhausted", Status: common.TokenStatusExhausted, ExpiredTime: -1, UnlimitedQuota: false, RemainQuota: 0},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				u, identity := setupSecurityEnrollmentTest(t)
				key, err := common.GenerateKey()
				require.NoError(t, err)
				existing := tc.seed
				existing.UserId = u.Id
				existing.Key = key
				require.NoError(t, model.DB.Create(&existing).Error)

				rec := approveAndRedeemDeviceLogin(t, identity)
				assert.Contains(t, rec.Body.String(), `"success":true`)

				var tokens []model.Token
				require.NoError(t, model.DB.Where("user_id = ?", u.Id).Find(&tokens).Error)
				require.Len(t, tokens, 1)
				assert.Equal(t, existing.Id, tokens[0].Id)
				assert.Equal(t, existing.Key, tokens[0].Key)
				assert.Equal(t, existing.Name, tokens[0].Name)
				assert.Equal(t, existing.Status, tokens[0].Status)
				assert.Equal(t, existing.UnlimitedQuota, tokens[0].UnlimitedQuota)
				assert.Equal(t, existing.RemainQuota, tokens[0].RemainQuota)
				assert.Equal(t, existing.ExpiredTime, tokens[0].ExpiredTime)
			})
		}
	})

	t.Run("max user tokens zero skips auto-provisioning without failing login", func(t *testing.T) {
		u, identity := setupSecurityEnrollmentTest(t)
		prevMax := operation_setting.GetTokenSetting().MaxUserTokens
		operation_setting.GetTokenSetting().MaxUserTokens = 0
		t.Cleanup(func() { operation_setting.GetTokenSetting().MaxUserTokens = prevMax })

		rec := approveAndRedeemDeviceLogin(t, identity)
		assert.Contains(t, rec.Body.String(), `"success":true`)
		count, err := model.CountUserTokens(u.Id)
		require.NoError(t, err)
		assert.Zero(t, count)
	})
}

func TestDefaultGatewayTokenSignupPaths(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		label := "disabled"
		wantCount := int64(0)
		if enabled {
			label = "enabled"
			wantCount = 1
		}
		t.Run("password/"+label, func(t *testing.T) {
			setupSecurityEnrollmentTest(t)
			prevReg, prevPw, prevVerify, prevGen := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken
			common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken = true, true, false, enabled
			t.Cleanup(func() {
				common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken = prevReg, prevPw, prevVerify, prevGen
			})

			rec := securityEnrollmentRequest(http.MethodPost, "/api/user/register", `{"username":"pw-signup-user","password":"test-signup-password"}`, "", service.AuthIdentity{}, Register)
			var res securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &res))
			require.True(t, res.Success, rec.Body.String())

			var user model.User
			require.NoError(t, model.DB.Where("username = ?", "pw-signup-user").First(&user).Error)
			count, err := model.CountUserTokens(user.Id)
			require.NoError(t, err)
			assert.Equal(t, wantCount, count)
		})

		t.Run("wechat/"+label, func(t *testing.T) {
			setupSecurityEnrollmentTest(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"success":true,"data":"wc-subject-1"}`))
			}))
			t.Cleanup(upstream.Close)
			prevReg, prevEnabled, prevAddr, prevGen := common.RegisterEnabled, common.WeChatAuthEnabled, common.WeChatServerAddress, constant.GenerateDefaultToken
			common.RegisterEnabled, common.WeChatAuthEnabled, common.WeChatServerAddress, constant.GenerateDefaultToken = true, true, upstream.URL, enabled
			t.Cleanup(func() {
				common.RegisterEnabled, common.WeChatAuthEnabled, common.WeChatServerAddress, constant.GenerateDefaultToken = prevReg, prevEnabled, prevAddr, prevGen
			})

			rec := securityEnrollmentRequest(http.MethodGet, "/api/oauth/wechat?code=wc-code", "", "", service.AuthIdentity{}, WeChatAuth)
			var res securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &res))
			require.True(t, res.Success, rec.Body.String())

			var user model.User
			require.NoError(t, model.DB.Where("wechat_id = ?", "wc-subject-1").First(&user).Error)
			count, err := model.CountUserTokens(user.Id)
			require.NoError(t, err)
			assert.Equal(t, wantCount, count)
		})

		t.Run("oauth/"+label, func(t *testing.T) {
			setupSecurityEnrollmentTest(t)
			prevReg, prevGen := common.RegisterEnabled, constant.GenerateDefaultToken
			common.RegisterEnabled, constant.GenerateDefaultToken = true, enabled
			t.Cleanup(func() {
				common.RegisterEnabled, constant.GenerateDefaultToken = prevReg, prevGen
			})
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/test", nil)
			provider := &authFlowTestOAuthProvider{}
			user, err := findOrCreateOAuthUser(c, "auth-flow-test", provider, &oauth.OAuthUser{
				ProviderUserID: "oauth-subj-1",
				Username:       "oauth-new-user",
			}, "")
			require.NoError(t, err)
			count, err := model.CountUserTokens(user.Id)
			require.NoError(t, err)
			assert.Equal(t, wantCount, count)
		})
	}
}

func TestEnsureDefaultGatewayTokenConcurrent(t *testing.T) {
	u, _ := setupSecurityEnrollmentTestForConcurrentWrites(t)
	start := make(chan struct{})
	var mu sync.Mutex
	createdCount := 0
	errs := make([]error, 0)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			<-start
			created, err := model.EnsureDefaultGatewayToken(u.Id, "OmniMux Desktop")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if created {
				createdCount++
			}
		})
	}
	close(start)
	wg.Wait()
	require.Empty(t, errs)
	assert.Equal(t, 1, createdCount)
	count, err := model.CountUserTokens(u.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestDeviceLoginInfluencerAdminScopeProfile(t *testing.T) {
	prevInterval := deviceLoginInterval
	deviceLoginInterval = 0
	t.Cleanup(func() { deviceLoginInterval = prevInterval })

	t.Run("invalid scope_profile rejected with 400", func(t *testing.T) {
		rec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
			"client_name":   "starmiro",
			"scope_profile": "root_all",
		}, nil)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("common user cannot approve influencer_admin scope", func(t *testing.T) {
		user, identity := setupSecurityEnrollmentTest(t)
		codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
			"client_name":   "starmiro",
			"scope_profile": "influencer_admin",
		}, nil)
		require.Equal(t, http.StatusOK, codeRec.Code)
		var codeBody map[string]any
		require.NoError(t, json.Unmarshal(codeRec.Body.Bytes(), &codeBody))
		data := codeBody["data"].(map[string]any)
		userCode := data["user_code"].(string)

		op := deviceLoginTestOperation(t, userCode)
		proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
			Method:  service.VerificationMethodSession,
			Scope:   op.Scope,
			Context: op.Context,
		})
		require.NoError(t, err)

		approveRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/approve", map[string]string{
			"user_code": userCode,
		}, func(c *gin.Context) {
			c.Set("id", user.Id)
			c.Set("role", common.RoleCommonUser)
			c.Set("session_id", identity.SessionID)
			c.Set("auth_version", identity.UserAuthVersion)
			c.Set("session_version", identity.SessionVersion)
			c.Request.Header.Set("X-Security-Proof", proof.ProofToken)
		})
		assert.Equal(t, http.StatusForbidden, approveRec.Code)
		assert.Contains(t, approveRec.Body.String(), "AUTH_INSUFFICIENT_PRIVILEGE")
	})

	t.Run("admin user gets influencer_admin:write and GetSelf exposes capability", func(t *testing.T) {
		user, identity := setupSecurityEnrollmentTest(t)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("role", common.RoleAdminUser).Error)

		codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
			"client_name":   "starmiro",
			"scope_profile": "influencer_admin",
		}, nil)
		require.Equal(t, http.StatusOK, codeRec.Code)
		var codeBody map[string]any
		require.NoError(t, json.Unmarshal(codeRec.Body.Bytes(), &codeBody))
		data := codeBody["data"].(map[string]any)
		deviceCode := data["device_code"].(string)
		userCode := data["user_code"].(string)

		op := deviceLoginTestOperation(t, userCode)
		proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
			Method:  service.VerificationMethodSession,
			Scope:   op.Scope,
			Context: op.Context,
		})
		require.NoError(t, err)

		approveRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/approve", map[string]string{
			"user_code": userCode,
		}, func(c *gin.Context) {
			c.Set("id", user.Id)
			c.Set("role", common.RoleAdminUser)
			c.Set("session_id", identity.SessionID)
			c.Set("auth_version", identity.UserAuthVersion)
			c.Set("session_version", identity.SessionVersion)
			c.Request.Header.Set("X-Security-Proof", proof.ProofToken)
		})
		require.Equal(t, http.StatusOK, approveRec.Code, approveRec.Body.String())
		assert.Contains(t, approveRec.Body.String(), `"approved":true`)

		tokenRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
			"device_code": deviceCode,
			"grant_type":  deviceLoginGrantType,
		}, nil)
		require.Equal(t, http.StatusOK, tokenRec.Code)
		var tokenBody map[string]any
		require.NoError(t, json.Unmarshal(tokenRec.Body.Bytes(), &tokenBody))
		require.True(t, tokenBody["success"].(bool), tokenRec.Body.String())
		pat := tokenBody["data"].(map[string]any)["access_token"].(string)

		validated, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(pat))
		require.NoError(t, err)
		require.NotNil(t, validated)
		assert.Contains(t, validated.GetScopes(), "influencer_admin:write")

		// Verify GetSelf exposes permissions.influencer_admin_write accurately.
		checkSelf := func(role int, usePAT bool, scopes []string) bool {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
			c.Set("id", user.Id)
			c.Set("role", role)
			c.Set("use_access_token", usePAT)
			c.Set("access_token_scopes", scopes)
			GetSelf(c)
			require.Equal(t, http.StatusOK, rec.Code)
			var selfResp struct {
				Data struct {
					Permissions map[string]any `json:"permissions"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &selfResp))
			flag, _ := selfResp.Data.Permissions["influencer_admin_write"].(bool)
			return flag
		}
		assert.True(t, checkSelf(common.RoleAdminUser, true, validated.GetScopes()))
		assert.False(t, checkSelf(common.RoleAdminUser, true, deviceLoginScopes()))
		assert.False(t, checkSelf(common.RoleCommonUser, true, validated.GetScopes()))
		assert.True(t, checkSelf(common.RoleAdminUser, false, nil))
	})

	t.Run("demoted admin cannot redeem previously approved admin grant", func(t *testing.T) {
		user, identity := setupSecurityEnrollmentTest(t)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("role", common.RoleAdminUser).Error)

		codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
			"client_name":   "starmiro",
			"scope_profile": "influencer_admin",
		}, nil)
		require.Equal(t, http.StatusOK, codeRec.Code)
		var codeBody map[string]any
		require.NoError(t, json.Unmarshal(codeRec.Body.Bytes(), &codeBody))
		data := codeBody["data"].(map[string]any)
		deviceCode := data["device_code"].(string)
		userCode := data["user_code"].(string)

		op := deviceLoginTestOperation(t, userCode)
		proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
			Method:  service.VerificationMethodSession,
			Scope:   op.Scope,
			Context: op.Context,
		})
		require.NoError(t, err)

		approveRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/approve", map[string]string{
			"user_code": userCode,
		}, func(c *gin.Context) {
			c.Set("id", user.Id)
			c.Set("role", common.RoleAdminUser)
			c.Set("session_id", identity.SessionID)
			c.Set("auth_version", identity.UserAuthVersion)
			c.Set("session_version", identity.SessionVersion)
			c.Request.Header.Set("X-Security-Proof", proof.ProofToken)
		})
		require.Contains(t, approveRec.Body.String(), `"approved":true`)

		// Demote before redemption.
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("role", common.RoleCommonUser).Error)
		tokenRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
			"device_code": deviceCode,
			"grant_type":  deviceLoginGrantType,
		}, nil)
		assert.Contains(t, tokenRec.Body.String(), `"code":"invalid_grant"`)
	})
}

func TestDeviceLoginVerificationURIPrefersConsoleAddress(t *testing.T) {
	setupDeviceLoginTestDB(t)
	previousConsole, previousServer := system_setting.ConsoleAddress, system_setting.ServerAddress
	t.Cleanup(func() {
		system_setting.ConsoleAddress, system_setting.ServerAddress = previousConsole, previousServer
	})
	system_setting.ServerAddress = "https://api.example.test"
	verificationComplete := func() string {
		rec := deviceLoginJSON(t, http.MethodPost, "/device/code", map[string]string{"client_name": "starmiro"}, nil)
		var body struct {
			Data struct {
				VerificationURIComplete string `json:"verification_uri_complete"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
		return body.Data.VerificationURIComplete
	}

	system_setting.ConsoleAddress = ""
	assert.True(t, strings.HasPrefix(verificationComplete(), "https://api.example.test/cli/login?user_code="), "empty ConsoleAddress keeps ServerAddress")

	system_setting.ConsoleAddress = "https://console.example.test/"
	assert.True(t, strings.HasPrefix(verificationComplete(), "https://console.example.test/cli/login?user_code="), "the browser authorization page lives on the console origin")
}

func TestDeviceLoginDefaultPollIntervalIsTwoSeconds(t *testing.T) {
	setupDeviceLoginTestDB(t)
	assert.Equal(t, 2, deviceLoginInterval)

	codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
		"client_name": "starmiro",
	}, nil)
	require.Equal(t, http.StatusOK, codeRec.Code)
	var codeBody struct {
		Success bool `json:"success"`
		Data    struct {
			DeviceCode string `json:"device_code"`
			Interval   int    `json:"interval"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(codeRec.Body.Bytes(), &codeBody))
	require.True(t, codeBody.Success)
	assert.Equal(t, 2, codeBody.Data.Interval)

	first := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": codeBody.Data.DeviceCode,
		"grant_type":  deviceLoginGrantType,
	}, nil)
	assert.Contains(t, first.Body.String(), `"code":"authorization_pending"`)
	assert.Contains(t, first.Body.String(), `"interval":2`)

	immediateSecond := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": codeBody.Data.DeviceCode,
		"grant_type":  deviceLoginGrantType,
	}, nil)
	assert.Contains(t, immediateSecond.Body.String(), `"code":"slow_down"`)
	assert.Contains(t, immediateSecond.Body.String(), `"interval":2`)
}
