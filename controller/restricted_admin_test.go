package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestRestrictedAdminLosesRoleBasedPrivileges(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain := common.MainDatabaseType()
	oldMaster := common.IsMasterNode
	oldRedis := common.RedisEnabled
	oldCache := common.MemoryCacheEnabled
	oldSecret := common.SessionSecret

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CasbinRule{}, &model.AuthzRole{}, &model.Option{}, &model.AuditLog{}))

	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.IsMasterNode = true
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	common.SessionSecret = "restricted-admin-test-secret"
	require.NoError(t, authz.Init(db))

	const adminID = 801
	t.Cleanup(func() {
		_ = authz.ClearUserPermissions(adminID)
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetMainDatabaseType(oldMain)
		common.IsMasterNode = oldMaster
		common.RedisEnabled = oldRedis
		common.MemoryCacheEnabled = oldCache
		common.SessionSecret = oldSecret
		_ = sqlDB.Close()
	})

	admin := &model.User{
		Id: adminID, Username: "restricted-controller-admin", Password: "password-placeholder",
		Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Group: "default",
		AuthVersion: 1, AffCode: "aff-restricted",
	}
	require.NoError(t, db.Create(admin).Error)

	gin.SetMode(gin.TestMode)
	inspirationAdmin := func() bool {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("role", common.RoleAdminUser)
		return inspirationRequesterIsAdmin(c, adminID)
	}
	publishFlag := func() bool {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
		c.Set("id", adminID)
		c.Set("role", common.RoleAdminUser)
		c.Set("use_access_token", false)
		GetSelf(c)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		var body struct {
			Data struct {
				Permissions map[string]any `json:"permissions"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
		flag, _ := body.Data.Permissions["influencer_admin_write"].(bool)
		return flag
	}

	assert.True(t, inspirationAdmin())
	assert.True(t, publishFlag())

	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{
		authz.ResourceAdminConsole:     {authz.ActionFullAccess: false},
		authz.ResourceInfluencerPreset: {authz.ActionPublish: true},
	}))
	assert.False(t, inspirationAdmin(), "a restricted administrator only shares like an ordinary user")
	assert.True(t, publishFlag(), "the granted preset permission keeps the publish flag")

	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{
		authz.ResourceAdminConsole:     {authz.ActionFullAccess: false},
		authz.ResourceInfluencerPreset: {authz.ActionPublish: false},
	}))
	assert.False(t, publishFlag())
}

func TestRestrictedAdminTemplatePublishDeviceGrant(t *testing.T) {
	previousInterval := deviceLoginInterval
	deviceLoginInterval = 0
	t.Cleanup(func() { deviceLoginInterval = previousInterval })
	previousMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = previousMaster })

	approveAdminGrant := func(t *testing.T, publishGranted bool) (*httptest.ResponseRecorder, string) {
		t.Helper()
		user, identity := setupSecurityEnrollmentTest(t)
		require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
		require.NoError(t, authz.Init(model.DB))
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("role", common.RoleAdminUser).Error)
		require.NoError(t, authz.SetUserPermissions(user.Id, authz.PermissionsMap{
			authz.ResourceAdminConsole:     {authz.ActionFullAccess: false},
			authz.ResourceInfluencerPreset: {authz.ActionPublish: publishGranted},
		}))
		t.Cleanup(func() { _ = authz.ClearUserPermissions(user.Id) })

		codeRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/code", map[string]string{
			"client_name":   "starmiro",
			"scope_profile": "influencer_admin",
		}, nil)
		require.Equal(t, http.StatusOK, codeRec.Code)
		var codeBody struct {
			Data struct {
				DeviceCode string `json:"device_code"`
				UserCode   string `json:"user_code"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(codeRec.Body.Bytes(), &codeBody))

		operation := deviceLoginTestOperation(t, codeBody.Data.UserCode)
		proof, err := service.VerifySecurityInput(identity, service.VerificationInput{
			Method:  service.VerificationMethodSession,
			Scope:   operation.Scope,
			Context: operation.Context,
		})
		require.NoError(t, err)

		approveRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/approve", map[string]string{
			"user_code": codeBody.Data.UserCode,
		}, func(c *gin.Context) {
			c.Set("id", user.Id)
			c.Set("role", common.RoleAdminUser)
			c.Set("session_id", identity.SessionID)
			c.Set("auth_version", identity.UserAuthVersion)
			c.Set("session_version", identity.SessionVersion)
			c.Request.Header.Set("X-Security-Proof", proof.ProofToken)
		})
		return approveRec, codeBody.Data.DeviceCode
	}

	approved, deviceCode := approveAdminGrant(t, true)
	require.Equal(t, http.StatusOK, approved.Code, approved.Body.String())
	assert.Contains(t, approved.Body.String(), `"approved":true`)

	tokenRec := deviceLoginJSON(t, http.MethodPost, "/api/user/device/token", map[string]string{
		"device_code": deviceCode,
		"grant_type":  deviceLoginGrantType,
	}, nil)
	require.Equal(t, http.StatusOK, tokenRec.Code)
	var tokenBody struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string `json:"access_token"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(tokenRec.Body.Bytes(), &tokenBody))
	require.True(t, tokenBody.Success, tokenRec.Body.String())
	issued, err := model.FindUserAccessTokenByHash(model.AccessTokenFingerprint(tokenBody.Data.AccessToken))
	require.NoError(t, err)
	require.NotNil(t, issued)
	assert.Contains(t, issued.GetScopes(), "influencer_admin:write")

	denied, _ := approveAdminGrant(t, false)
	assert.Equal(t, http.StatusForbidden, denied.Code)
	assert.Contains(t, denied.Body.String(), "AUTH_INSUFFICIENT_PRIVILEGE")
}
