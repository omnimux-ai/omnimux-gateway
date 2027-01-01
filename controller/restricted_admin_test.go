package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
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
