package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestChannelHasSensitiveChanges(t *testing.T) {
	baseURL := "https://api.example.com"
	headerOverride := `{"Authorization":"Bearer {api_key}"}`
	origin := &model.Channel{
		Type:           1,
		Key:            "old-key",
		BaseURL:        &baseURL,
		HeaderOverride: &headerOverride,
		Models:         "gpt-4o",
		Group:          "default",
	}

	t.Run("non-sensitive routing fields", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Models = "gpt-4o,gpt-4o-mini"
		updated.Group = "vip"

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"models": updated.Models,
			"group":  updated.Group,
		}))
	})

	t.Run("key change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Key = "new-key"

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"key": updated.Key}))
	})

	t.Run("base url change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newBaseURL := "https://leak.example.com"
		updated.BaseURL = &newBaseURL

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"base_url": newBaseURL}))
	})

	t.Run("header override change", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		newHeaderOverride := `{"X-Key":"{api_key}"}`
		updated.HeaderOverride = &newHeaderOverride

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"header_override": newHeaderOverride}))
	})

	t.Run("omitted sensitive fields do not use zero values", func(t *testing.T) {
		updated := PatchChannel{}
		updated.Id = origin.Id
		updated.Priority = origin.Priority

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"priority": 10}))
	})

	t.Run("unknown field fails closed", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}

		assert.True(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"future_secret_field": "x"}))
	})

	t.Run("status is operational", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Status = common.ChannelStatusManuallyDisabled

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{"status": updated.Status}))
	})

	t.Run("read-only fields are ignored by sensitivity check", func(t *testing.T) {
		updated := PatchChannel{Channel: *origin}
		updated.Balance = 99
		updated.UsedQuota = 100
		updated.ResponseTime = 200

		assert.False(t, channelHasSensitiveChanges(&updated, origin, map[string]any{
			"balance":       updated.Balance,
			"used_quota":    updated.UsedQuota,
			"response_time": updated.ResponseTime,
		}))
	})
}

func TestClearChannelReadOnlyFields(t *testing.T) {
	channel := PatchChannel{Channel: model.Channel{
		CreatedTime:        11,
		TestTime:           22,
		ResponseTime:       33,
		Balance:            44.5,
		BalanceUpdatedTime: 55,
		UsedQuota:          66,
		Models:             "gpt-4o",
		Group:              "default",
	}}

	clearChannelReadOnlyFields(&channel, map[string]any{
		"created_time":         channel.CreatedTime,
		"test_time":            channel.TestTime,
		"response_time":        channel.ResponseTime,
		"balance":              channel.Balance,
		"balance_updated_time": channel.BalanceUpdatedTime,
		"used_quota":           channel.UsedQuota,
		"models":               channel.Models,
		"group":                channel.Group,
	})

	assert.Zero(t, channel.CreatedTime)
	assert.Zero(t, channel.TestTime)
	assert.Zero(t, channel.ResponseTime)
	assert.Zero(t, channel.Balance)
	assert.Zero(t, channel.BalanceUpdatedTime)
	assert.Zero(t, channel.UsedQuota)
	assert.Equal(t, "gpt-4o", channel.Models)
	assert.Equal(t, "default", channel.Group)
}

func TestUpdateChannelRejectsStatusField(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(
		http.MethodPut,
		"/api/channel/",
		bytes.NewBufferString(`{"id":1,"status":2}`),
	)
	ctx.Request.Header.Set("Content-Type", "application/json")

	UpdateChannel(ctx)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.False(t, response.Success)
}

func TestChannelStatusValidation(t *testing.T) {
	assert.True(t, isManageableChannelStatus(common.ChannelStatusEnabled))
	assert.True(t, isManageableChannelStatus(common.ChannelStatusManuallyDisabled))
	assert.False(t, isManageableChannelStatus(common.ChannelStatusAutoDisabled))
	assert.False(t, isManageableChannelStatus(0))
}

// TestChannelFieldsAreClassified guards the fail-closed sensitivity check: every
// JSON field of PatchChannel (including the embedded model.Channel) must be listed
// in channelSensitiveFields, channelNonSensitiveFields, or
// channelOperationalFields. A newly added field that is left unclassified will
// fail this test, forcing a conscious permission decision instead of silently
// defaulting either way.
func TestChannelFieldsAreClassified(t *testing.T) {
	classified := func(name string) bool {
		if _, ok := channelSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelNonSensitiveFields[name]; ok {
			return true
		}
		if _, ok := channelOperationalFields[name]; ok {
			return true
		}
		_, ok := channelReadOnlyFields[name]
		return ok
	}

	var collect func(rt reflect.Type) []string
	collect = func(rt reflect.Type) []string {
		var names []string
		for i := 0; i < rt.NumField(); i++ {
			field := rt.Field(i)
			if field.Anonymous && field.Type.Kind() == reflect.Struct {
				names = append(names, collect(field.Type)...)
				continue
			}
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" || name == "-" {
				continue
			}
			names = append(names, name)
		}
		return names
	}

	for _, name := range collect(reflect.TypeFor[PatchChannel]()) {
		assert.Truef(t, classified(name),
			"channel field %q is not classified; add it to channelSensitiveFields, channelNonSensitiveFields, channelOperationalFields, or channelReadOnlyFields in channel_authz.go", name)
	}
}

func TestChannelSecretViewRequiredOnUpdateAndTagHeaderOverride(t *testing.T) {
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain := common.MainDatabaseType()
	oldMaster := common.IsMasterNode
	oldRedis := common.RedisEnabled
	oldCache := common.MemoryCacheEnabled

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.CasbinRule{}, &model.AuthzRole{}, &model.Ability{}, &model.Option{}, &model.AuditLog{}))

	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.IsMasterNode = true
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	require.NoError(t, authz.Init(db))

	const adminID = 701
	t.Cleanup(func() {
		_ = authz.ClearUserPermissions(adminID)
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetMainDatabaseType(oldMain)
		common.IsMasterNode = oldMaster
		common.RedisEnabled = oldRedis
		common.MemoryCacheEnabled = oldCache
		_ = sqlDB.Close()
	})

	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionSensitiveWrite: true},
	}))
	require.True(t, authz.Can(adminID, common.RoleAdminUser, authz.ChannelSensitiveWrite))
	require.False(t, authz.Can(adminID, common.RoleAdminUser, authz.ChannelSecretView))

	tagName := "acl-tag"
	require.NoError(t, db.Create(&model.Channel{
		Id:     11,
		Name:   "acl-ch",
		Tag:    &tagName,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "sk-saved-secret",
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "gpt-4o",
	}).Error)

	gin.SetMode(gin.TestMode)
	callHandler := func(method, path, body string, fn gin.HandlerFunc) (bool, string) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("id", adminID)
		c.Set("role", common.RoleAdminUser)
		fn(c)
		var resp struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		return resp.Success, resp.Message
	}

	ok, msg := callHandler(http.MethodPut, "/api/channel/", `{"id":11,"type":14,"models":"gpt-4o","group":"default"}`, UpdateChannel)
	assert.False(t, ok)
	assert.Contains(t, msg, "Unauthorized")

	ok, msg = callHandler(http.MethodPut, "/api/channel/", `{"id":11,"settings":"{\"force_format\":true}","models":"gpt-4o","group":"default"}`, UpdateChannel)
	assert.False(t, ok)
	assert.Contains(t, msg, "Unauthorized")

	var stored model.Channel
	require.NoError(t, db.First(&stored, 11).Error)
	assert.Equal(t, constant.ChannelTypeOpenAI, stored.Type)

	ok, msg = callHandler(http.MethodPut, "/api/channel/tag", `{"tag":"acl-tag","header_override":"{\"Authorization\":\"Bearer {api_key}\"}"}`, EditTagChannels)
	assert.False(t, ok)
	assert.Contains(t, msg, "Unauthorized")

	require.NoError(t, authz.SetUserPermissions(adminID, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionSensitiveWrite: true, authz.ActionSecretView: true},
	}))
	require.True(t, authz.Can(adminID, common.RoleAdminUser, authz.ChannelSecretView))

	ok, msg = callHandler(http.MethodPut, "/api/channel/tag", `{"tag":"acl-tag","header_override":"{\"Authorization\":\"Bearer {api_key}\"}"}`, EditTagChannels)
	assert.True(t, ok, msg)
	require.NoError(t, db.First(&stored, 11).Error)
	require.NotNil(t, stored.HeaderOverride)
	assert.Contains(t, *stored.HeaderOverride, "{api_key}")
}

func TestChannelReaderResponses(t *testing.T) {
	setupChannelManagementTest(t)
	common.IsMasterNode = true
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(model.DB))
	row := model.Channel{
		Type: 1, Name: "routing-only", Models: "test-model", Group: "default", Tag: new("routing-group"),
		OtherInfo: `{"base_url":"hidden-legacy","public_url":"hidden-public","api_url":"hidden-api","status_time":12345}`,
		BaseURL:   new("https://hidden-host.example"), OpenAIOrganization: new("hidden-org"), Other: "hidden-other",
		Key: "short-key\nlong-private-credential", ChannelInfo: model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2},
		Setting:       new(`{"proxy":"http://hidden-proxy","task_extend_plugin_keys":["image"],"pass_through_body_enabled":true,"system_prompt":"hidden-prompt"}`),
		OtherSettings: `{"plugin_config":{"key":"hidden-plugin"},"upstream_model_update_last_detected_models":["pending-model"]}`,
		ParamOverride: new(`{"k":"hidden-param"}`), HeaderOverride: new(`{"X-Key":"hidden-header"}`),
	}
	require.NoError(t, model.DB.Create(&row).Error)
	t.Cleanup(func() { require.NoError(t, model.DB.Unscoped().Delete(&row).Error) })
	id := strconv.Itoa(row.Id)
	request := func(t *testing.T, handler gin.HandlerFunc, path, body string, user, role int, scopes ...string) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", user)
		c.Set("role", role)
		if scopes != nil {
			c.Set("use_access_token", true)
			c.Set("access_token_scopes", scopes)
		}
		c.Params = gin.Params{{Key: "id", Value: id}}
		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		handler(c)
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"success":true`)
		return w.Body.String()
	}
	require.NoError(t, authz.SetUserPermissions(43, authz.PermissionsMap{
		authz.ResourceChannel: {authz.ActionRead: true, authz.ActionSensitiveWrite: true},
	}))
	for user, role := range map[int]int{1: common.RoleRootUser, 43: common.RoleAdminUser} {
		full := request(t, GetChannel, "/api/channel/"+id, "", user, role)
		assert.Contains(t, full, "hidden-host")
		assert.Contains(t, full, "hidden-plugin")
		assert.Contains(t, full, "hidden-header")
		assert.NotContains(t, full, "short-key")
	}
	// A restricted token cannot inherit the account's wider permissions.
	readOnly := request(t, GetChannel, "/api/channel/"+id, "", 1, common.RoleRootUser, "channel:read")
	assert.NotContains(t, readOnly, "hidden-")
	fullScope := request(t, GetChannel, "/api/channel/"+id, "", 43, common.RoleAdminUser, "channel:read", "channel:sensitive_write")
	assert.Contains(t, fullScope, "hidden-header")
	assert.NotContains(t, fullScope, "short-key")
	revoked := request(t, GetChannel, "/api/channel/"+id, "", 2, common.RoleAdminUser, "channel:read", "channel:sensitive_write")
	assert.NotContains(t, revoked, "hidden-")
	for _, mode := range []string{"false", "true"} {
		search := "/api/channel/search?tag_mode=" + mode + "&keyword="
		byName := request(t, SearchChannels, search+"routing-only", "", 2, common.RoleAdminUser)
		assert.Contains(t, byName, `"total":1`)
		assert.Contains(t, byName, "status_time")
		assert.NotContains(t, byName, "hidden-")
		for _, keyword := range []string{"hidden-host", "short-key%0Along-private-credential"} {
			limited := request(t, SearchChannels, search+keyword, "", 1, common.RoleRootUser, "channel:read")
			assert.Contains(t, limited, `"total":0`)
			full := request(t, SearchChannels, search+keyword, "", 1, common.RoleRootUser)
			assert.Contains(t, full, `"total":1`)
		}
		byKey := request(t, SearchChannels, search+"short-key%0Along-private-credential", "", 43, common.RoleAdminUser)
		assert.Contains(t, byKey, `"total":0`)
	}
	for _, tc := range []struct {
		name       string
		handler    gin.HandlerFunc
		path, body string
	}{
		{"list", GetAllChannels, "/api/channel/", ""},
		{"search", SearchChannels, "/api/channel/search?keyword=routing-only", ""},
		{"detail", GetChannel, "/api/channel/" + id, ""},
		{"upstream", ApplyChannelUpstreamModelUpdates, "/api/channel/upstream", fmt.Sprintf(`{"id":%d}`, row.Id)},
		{"keys", ManageMultiKeys, "/api/channel/multi_key", fmt.Sprintf(`{"channel_id":%d,"action":"get_key_status"}`, row.Id)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := request(t, tc.handler, tc.path, tc.body, 2, common.RoleAdminUser)
			assert.NotContains(t, reply, "hidden-")
			assert.NotContains(t, reply, "short-key")
			assert.NotContains(t, reply, "long-private-credential")
			if tc.name == "keys" {
				assert.Contains(t, reply, `"total":2`)
				assert.Contains(t, reply, `"key_preview":"****"`)
				assert.Contains(t, reply, `"key_preview":"long****"`)
				return
			}
			assert.Contains(t, reply, "pending-model")
			if tc.name != "upstream" {
				assert.Contains(t, reply, "pass_through_body_enabled")
				assert.Contains(t, reply, "task_extend_plugin_keys")
				assert.Contains(t, reply, `"has_param_override":true`)
			}
		})
	}
	rename := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"renamed"}`, row.Id))
	require.Contains(t, rename.Body.String(), `"success":true`)
	assert.NotContains(t, rename.Body.String(), "hidden-")
	denied := putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"param_override":"{}"}`, row.Id))
	assert.Contains(t, denied.Body.String(), `"success":false`)
	var stored model.Channel
	require.NoError(t, model.DB.First(&stored, row.Id).Error)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, row.HeaderOverride, stored.HeaderOverride)
	assert.Equal(t, row.ParamOverride, stored.ParamOverride)
	assert.Equal(t, row.Setting, stored.Setting)
	assert.Equal(t, row.Key, stored.Key)
	require.NoError(t, model.DB.Model(&row).Updates(map[string]any{"setting": "hidden-bad", "settings": "hidden-data"}).Error)
	assert.NotContains(t, request(t, GetChannel, "/api/channel/"+id, "", 2, common.RoleAdminUser), "hidden-")
	rename = putUpdateChannel(t, 2, common.RoleAdminUser, fmt.Sprintf(`{"id":%d,"name":"routing-again"}`, row.Id))
	require.Contains(t, rename.Body.String(), `"success":true`)
	assert.NotContains(t, rename.Body.String(), "hidden-")
	require.NoError(t, model.DB.First(&stored, row.Id).Error)
	assert.Equal(t, "hidden-data", stored.OtherSettings)
	assert.Equal(t, new("hidden-bad"), stored.Setting)
}
