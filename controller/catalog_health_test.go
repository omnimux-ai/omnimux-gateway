package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupCatalogHealthSuiteDB(t *testing.T) {
	t.Helper()

	originalAutoGroups := setting.AutoGroups2JsonString()
	originalUsableGroups := setting.UserUsableGroups2JSONString()
	originalRatios := ratio_setting.GroupRatio2JSONString()
	originalSpecialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup.ReadAll()

	common.OptionMapRWMutex.Lock()
	originalOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()

	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = originalOptionMap
		common.OptionMapRWMutex.Unlock()
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
		specialGroups := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup
		specialGroups.Clear()
		specialGroups.AddAll(originalSpecialGroups)
		model.InvalidatePricingCache()
	})

	db := setupModelListControllerTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.Token{}, &model.AuditLog{}))
	model.InvalidatePricingCache()
}

func TestCatalogHealthEndpointCleanAndDriftDetection(t *testing.T) {
	withSelfUseModeDisabled(t)
	setupCatalogHealthSuiteDB(t)
	withTieredBillingConfig(t, map[string]string{
		"jina-reader-v1":   "tiered_expr",
		"gemini-3.8-flash": "tiered_expr",
	}, map[string]string{
		"jina-reader-v1":   `tier("base", p * 0.1 + c * 0.1)`,
		"gemini-3.8-flash": `tier("base", p * 1 + c * 2)`,
	})

	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto","default":"Default","data-reader":"Data Reader"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"data-reader":1}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default","data-reader"]`))

	require.NoError(t, model.DB.Create([]*model.Channel{
		{Id: 1, Name: "primary-llm", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k1", Group: "default", Models: "gemini-3.8-flash"},
		{Id: 2, Name: "reader-line", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k2", Group: "data-reader", Models: "jina-reader-v1"},
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Model{
		{ModelName: "gemini-3.8-flash", Status: 1},
		{ModelName: "jina-reader-v1", Status: 1},
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Ability{
		{Group: "default", Model: "gemini-3.8-flash", ChannelId: 1, Enabled: true},
		{Group: "data-reader", Model: "jina-reader-v1", ChannelId: 2, Enabled: true},
	}).Error)

	mpgValue, err := common.Marshal(model.PricingGroupConfig{
		Version: 0,
		Models: map[string]model.PricingGroupEntry{
			"gemini-3.8-flash": {DefaultGroup: "default", GroupOrder: []string{"default"}},
			"jina-reader-v1":   {DefaultGroup: "data-reader", GroupOrder: []string{"data-reader"}},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.UpdateOption(model.PricingGroupConfigKey, string(mpgValue)))

	callHealth := func() model.CatalogHealthReport {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/option/catalog_health", nil)
		GetCatalogHealth(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		assert.Equal(t, "private, no-store", recorder.Header().Get("Cache-Control"))
		var env struct {
			Success bool                      `json:"success"`
			Data    model.CatalogHealthReport `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &env))
		require.True(t, env.Success)
		return env.Data
	}

	clean := callHealth()
	assert.True(t, clean.Healthy)
	assert.True(t, clean.CatalogContractGate)
	assert.Empty(t, clean.AutoGroupCoverageGaps)
	assert.Empty(t, clean.EmptyUsableGroups)
	assert.Empty(t, clean.LiteralAutoChannels)
	assert.Empty(t, clean.DisabledModelAbilities)
	assert.Empty(t, clean.UncontractedServed)
	assert.NotNil(t, clean.InternalUnlistedServed)
	assert.Empty(t, clean.InternalUnlistedServed)
	assert.Empty(t, clean.PricingGroupConfigIssues)
	assert.Contains(t, clean.UnservedLiveContracts, "seedance-2-5")

	// Add an intentionally unlisted private-group channel and an internal-tagged channel; neither triggers drift.
	tagPrivate := "data-api"
	tagInternal := "internal"
	require.NoError(t, model.DB.Create([]*model.Channel{
		{Id: 4, Name: "private-research-ch", Tag: &tagPrivate, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k4", Group: "private-research", Models: "zz-internal-research"},
		{Id: 5, Name: "internal-sidecar-ch", Tag: &tagInternal, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Key: "k5", Group: "default,internal-sidecar", Models: "zz-internal-sidecar"},
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Model{
		{ModelName: "zz-internal-research", Status: 1},
		{ModelName: "zz-internal-sidecar", Status: 1},
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Ability{
		{Group: "private-research", Model: "zz-internal-research", ChannelId: 4, Enabled: true},
		{Group: "default", Model: "zz-internal-sidecar", ChannelId: 5, Enabled: true},
		{Group: "internal-sidecar", Model: "zz-internal-sidecar", ChannelId: 5, Enabled: true},
	}).Error)

	cleanWithInternal := callHealth()
	assert.True(t, cleanWithInternal.Healthy)
	assert.Empty(t, cleanWithInternal.UncontractedServed)
	assert.Equal(t, []string{"zz-internal-research", "zz-internal-sidecar"}, cleanWithInternal.InternalUnlistedServed)

	// Inject every category of drift at once and confirm every bucket surfaces accurately.
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto","default":"Default","data-reader":"Data Reader","ghost-empty":"Ghost"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"data-reader":1,"ghost-empty":1}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default"]`))

	require.NoError(t, model.DB.Create(&model.Channel{
		Id: 3, Name: "legacy-auto-channel", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k3", Group: "default,auto", Models: "whisper-1",
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Model{
		{ModelName: "whisper-1", Status: 1},
		{ModelName: "zz-uncontracted-served", Status: 1},
		{ModelName: "gemini-", NameRule: model.NameRulePrefix, Status: 1},
	}).Error)
	require.NoError(t, model.DB.Model(&model.Model{}).Where("model_name IN ?", []string{"whisper-1", "gemini-"}).Update("status", 0).Error)
	require.NoError(t, model.DB.Create([]*model.Ability{
		{Group: "default", Model: "whisper-1", ChannelId: 3, Enabled: true},
		{Group: "auto", Model: "whisper-1", ChannelId: 3, Enabled: true},
		{Group: "default", Model: "gemini-99-disabled", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "zz-uncontracted-served", ChannelId: 1, Enabled: true},
	}).Error)

	drifted := callHealth()
	assert.False(t, drifted.Healthy)
	assert.Equal(t, []model.CatalogModelGroupsIssue{{ModelName: "jina-reader-v1", EnableGroups: []string{"data-reader"}}}, drifted.AutoGroupCoverageGaps)
	assert.Equal(t, []string{"ghost-empty"}, drifted.EmptyUsableGroups)
	assert.Equal(t, []model.CatalogChannelGroupIssue{{ChannelID: 3, ChannelName: "legacy-auto-channel", Groups: []string{"default", "auto"}}}, drifted.LiteralAutoChannels)
	assert.Equal(t, []string{"gemini-99-disabled", "whisper-1"}, drifted.DisabledModelAbilities)
	assert.Equal(t, []string{"zz-uncontracted-served"}, drifted.UncontractedServed)
	assert.Equal(t, []string{"zz-internal-research", "zz-internal-sidecar"}, drifted.InternalUnlistedServed)
	assert.Empty(t, drifted.PricingGroupConfigIssues)
}

func TestCatalogWriteValidationGuards(t *testing.T) {
	setupCatalogHealthSuiteDB(t)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto","default":"Default","vip":"VIP"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1}`))
	require.NoError(t, model.DB.Create(&model.User{
		Id:       501,
		Username: "guard-user",
		Password: "password",
		Group:    "default",
		Status:   common.UserStatusEnabled,
	}).Error)

	t.Run("AutoGroups and UserUsableGroups validation", func(t *testing.T) {
		putOpt := func(key, value string) (int, bool, string) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Set("id", 501)
			body := fmt.Sprintf(`{"key":%q,"value":%q}`, key, value)
			ctx.Request = httptest.NewRequest(http.MethodPut, "/api/option/", strings.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			UpdateOption(ctx)
			var resp tokenAPIResponse
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
			return recorder.Code, resp.Success, resp.Message
		}

		for _, bad := range []string{`not-json`, `null`, `[""]`, `[" default "]`, `["a,b"]`, `["auto"]`, `["default","default"]`} {
			_, ok, msg := putOpt("AutoGroups", bad)
			assert.False(t, ok, "AutoGroups=%s should be rejected: %s", bad, msg)
		}
		_, ok, msg := putOpt("AutoGroups", `["unknown-group"]`)
		assert.False(t, ok)
		assert.Contains(t, msg, "unknown-group")

		_, ok, msg = putOpt("AutoGroups", `["default","vip"]`)
		assert.True(t, ok, msg)

		for _, bad := range []string{`not-json`, `null`, `{"":"Default"}`, `{" default ":"Default"}`, `{"a,b":"Comma"}`} {
			_, ok, _ := putOpt("UserUsableGroups", bad)
			assert.False(t, ok, "UserUsableGroups=%s should be rejected", bad)
		}
		_, ok, msg = putOpt("UserUsableGroups", `{"default":"Default","vip":"VIP"}`)
		assert.True(t, ok, msg)
	})

	t.Run("Channel rejects reserved group auto", func(t *testing.T) {
		for _, badGroup := range []string{"auto", "default,auto", " default , auto "} {
			err := validateChannel(&model.Channel{Type: constant.ChannelTypeOpenAI, Key: "sk-test", Group: badGroup, Models: "gpt-5.4"}, true)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "reserved group")
		}
		require.NoError(t, validateChannel(&model.Channel{Type: constant.ChannelTypeOpenAI, Key: "sk-test", Group: "default,vip", Models: "gpt-5.4"}, true))

		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Set("id", 501)
		ctx.Set("role", common.RoleRootUser)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/api/channel/", strings.NewReader(`{"mode":"single","channel":{"type":1,"name":"bad","key":"sk-test","group":"default,auto","models":"gpt-5.4"}}`))
		ctx.Request.Header.Set("Content-Type", "application/json")
		AddChannel(ctx)
		var resp tokenAPIResponse
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assert.False(t, resp.Success)
		assert.Contains(t, resp.Message, "reserved group")

		tagName := "tag-guard"
		require.NoError(t, model.DB.Create(&model.Channel{
			Id: 31, Name: "tagged-ch", Tag: &tagName, Type: constant.ChannelTypeOpenAI,
			Status: common.ChannelStatusEnabled, Key: "sk-tag", Group: "default", Models: "gpt-5.4",
		}).Error)
		tagRec := httptest.NewRecorder()
		tagCtx, _ := gin.CreateTestContext(tagRec)
		tagCtx.Set("id", 501)
		tagCtx.Set("role", common.RoleRootUser)
		tagCtx.Request = httptest.NewRequest(http.MethodPut, "/api/channel/tag", strings.NewReader(`{"tag":"tag-guard","groups":"default,auto"}`))
		tagCtx.Request.Header.Set("Content-Type", "application/json")
		EditTagChannels(tagCtx)
		var tagResp tokenAPIResponse
		require.NoError(t, common.Unmarshal(tagRec.Body.Bytes(), &tagResp))
		assert.False(t, tagResp.Success)
		assert.Contains(t, tagResp.Message, "reserved group")

		var stored model.Channel
		require.NoError(t, model.DB.First(&stored, 31).Error)
		assert.Equal(t, "default", stored.Group)
		require.Error(t, model.EditChannelByTag(tagName, nil, nil, nil, common.GetPointer("auto"), nil, nil, nil, nil))
	})

	t.Run("AddToken and UpdateToken group selection validation", func(t *testing.T) {
		postAdd := func(group string) tokenAPIResponse {
			body := map[string]any{"name": "tok-" + group, "unlimited_quota": true, "expired_time": -1, "group": group}
			ctx, rec := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", body, 501)
			AddToken(ctx)
			return decodeAPIResponse(t, rec)
		}

		for _, invalid := range []string{"ghost-group", "private-admin-group"} {
			resp := postAdd(invalid)
			assert.False(t, resp.Success, "group %s should be rejected", invalid)
			assert.Contains(t, resp.Message, "unavailable or unauthorized")
		}
		for _, allowed := range []string{"", "auto", "default", "vip"} {
			resp := postAdd(allowed)
			assert.True(t, resp.Success, "group %q should succeed: %s", allowed, resp.Message)
		}

		legacyTok := &model.Token{
			UserId: 501, Name: "legacy-ghost", Key: "legacyghosttokenkey1234567890", Status: common.TokenStatusEnabled,
			ExpiredTime: -1, RemainQuota: 100, UnlimitedQuota: true, Group: "retired-group",
		}
		require.NoError(t, model.DB.Create(legacyTok).Error)

		// Renaming without changing the legacy group succeeds.
		sameGroupCtx, sameGroupRec := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", map[string]any{
			"id": legacyTok.Id, "name": "legacy-renamed", "expired_time": -1, "remain_quota": 100, "unlimited_quota": true, "group": "retired-group",
		}, 501)
		UpdateToken(sameGroupCtx)
		assert.True(t, decodeAPIResponse(t, sameGroupRec).Success)

		// Switching to another invalid group is rejected.
		badSwitchCtx, badSwitchRec := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", map[string]any{
			"id": legacyTok.Id, "name": "legacy-renamed", "expired_time": -1, "remain_quota": 100, "unlimited_quota": true, "group": "another-ghost",
		}, 501)
		UpdateToken(badSwitchCtx)
		badSwitchResp := decodeAPIResponse(t, badSwitchRec)
		assert.False(t, badSwitchResp.Success)
		assert.Contains(t, badSwitchResp.Message, "unavailable or unauthorized")
	})
}

func TestCatalogVisibilityConvergenceAcrossEndpoints(t *testing.T) {
	withSelfUseModeDisabled(t)
	setupCatalogHealthSuiteDB(t)
	withTieredBillingConfig(t, map[string]string{
		"gemini-3.8-flash":        "tiered_expr",
		"jina-reader-v1":          "tiered_expr",
		"whisper-1":               "tiered_expr",
		"volc-video-upscale-fast": "tiered_expr",
		"zz-uncontracted-leak":    "tiered_expr",
	}, map[string]string{
		"gemini-3.8-flash":        `tier("base", p * 1)`,
		"jina-reader-v1":          `tier("base", p * 0.1)`,
		"whisper-1":               `tier("base", p * 1)`,
		"volc-video-upscale-fast": `tier("base", p * 1)`,
		"zz-uncontracted-leak":    `tier("base", p * 1)`,
	})

	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto","default":"Default","empty-ghost":"Empty Ghost","member-only":"Member Only"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"empty-ghost":1,"member-only":1}`))
	special := ratio_setting.GetGroupRatioSetting().GroupSpecialUsableGroup
	special.Clear()
	special.Set("member-group", map[string]string{"+:vip-secret": "VIP Secret"})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"empty-ghost":1,"member-only":1,"vip-secret":1}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default"]`))

	require.NoError(t, model.DB.Create([]*model.User{
		{Id: 601, Username: "default-user", Password: "password", Group: "default", Status: common.UserStatusEnabled, AffCode: "default-user"},
		{Id: 602, Username: "member-user", Password: "password", Group: "member-group", Status: common.UserStatusEnabled, AffCode: "member-user"},
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Channel{
		{Id: 11, Name: "default-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k1", Group: "default", Models: "gemini-3.8-flash,whisper-1,volc-video-upscale-fast,zz-uncontracted-leak"},
		{Id: 12, Name: "member-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k2", Group: "vip-secret", Models: "jina-reader-v1"},
	}).Error)
	require.NoError(t, model.DB.Create([]*model.Model{
		{ModelName: "gemini-3.8-flash", Status: 1},
		{ModelName: "gemini-", NameRule: model.NameRulePrefix, Status: 1},
		{ModelName: "jina-reader-v1", Status: 1},
		{ModelName: "whisper-1", Status: 1},
		{ModelName: "volc-video-upscale-fast", Status: 1},
		{ModelName: "zz-uncontracted-leak", Status: 1},
	}).Error)
	require.NoError(t, model.DB.Model(&model.Model{}).Where("model_name IN ?", []string{"whisper-1", "gemini-"}).Update("status", 0).Error)
	require.NoError(t, model.DB.Create([]*model.Ability{
		{Group: "default", Model: "gemini-3.8-flash", ChannelId: 11, Enabled: true},
		{Group: "default", Model: "gemini-99-disabled", ChannelId: 11, Enabled: true},
		{Group: "default", Model: "whisper-1", ChannelId: 11, Enabled: true},
		{Group: "default", Model: "volc-video-upscale-fast", ChannelId: 11, Enabled: true},
		{Group: "default", Model: "zz-uncontracted-leak", ChannelId: 11, Enabled: true},
		{Group: "vip-secret", Model: "jina-reader-v1", ChannelId: 12, Enabled: true},
	}).Error)

	// 1. /api/user/models and /v1/models hide exact-disabled (whisper-1), prefix-disabled (gemini-99-disabled), stub, and uncontracted models.
	umRec := httptest.NewRecorder()
	umCtx, _ := gin.CreateTestContext(umRec)
	umCtx.Request = httptest.NewRequest(http.MethodGet, "/api/user/models?group=auto", nil)
	umCtx.Set("id", 601)
	GetUserModels(umCtx)
	assert.Equal(t, []string{"gemini-3.8-flash"}, decodeUserModelsResponse(t, umRec))

	v1Rec := httptest.NewRecorder()
	v1Ctx, _ := gin.CreateTestContext(v1Rec)
	v1Ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	common.SetContextKey(v1Ctx, constant.ContextKeyUserGroup, "default")
	common.SetContextKey(v1Ctx, constant.ContextKeyTokenGroup, "auto")
	ListModels(v1Ctx, constant.ChannelTypeOpenAI)
	assert.Equal(t, map[string]struct{}{"gemini-3.8-flash": {}}, decodeListModelsResponse(t, v1Rec))

	// Escape hatch restores legacy uncontracted/stub visibility while still respecting exact and wildcard models.status != 1.
	t.Run("allow uncontracted env keeps non-disabled models", func(t *testing.T) {
		t.Setenv("OMNIMUX_MODEL_CATALOG_ALLOW_UNCONTRACTED", "1")
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
		common.SetContextKey(ctx, constant.ContextKeyTokenGroup, "auto")
		ListModels(ctx, constant.ChannelTypeOpenAI)
		ids := decodeListModelsResponse(t, rec)
		assert.Contains(t, ids, "gemini-3.8-flash")
		assert.Contains(t, ids, "volc-video-upscale-fast")
		assert.Contains(t, ids, "zz-uncontracted-leak")
		assert.NotContains(t, ids, "whisper-1")
		assert.NotContains(t, ids, "gemini-99-disabled")
	})

	// 2. /api/user/groups hides empty ghost groups ("empty-ghost", "member-only").
	grpRec := httptest.NewRecorder()
	grpCtx, _ := gin.CreateTestContext(grpRec)
	grpCtx.Request = httptest.NewRequest(http.MethodGet, "/api/user/groups", nil)
	GetUserGroups(grpCtx)
	grpResp := decodeAPIResponse(t, grpRec)
	require.True(t, grpResp.Success)
	var grpData map[string]map[string]any
	require.NoError(t, common.Unmarshal(grpResp.Data, &grpData))
	assert.Contains(t, grpData, "default")
	assert.Contains(t, grpData, "auto")
	assert.NotContains(t, grpData, "empty-ghost")
	assert.NotContains(t, grpData, "member-only")

	// If no group in AutoGroups has enabled abilities, "auto" is also omitted.
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["empty-ghost"]`))
	noAutoRec := httptest.NewRecorder()
	noAutoCtx, _ := gin.CreateTestContext(noAutoRec)
	noAutoCtx.Request = httptest.NewRequest(http.MethodGet, "/api/user/groups", nil)
	GetUserGroups(noAutoCtx)
	noAutoResp := decodeAPIResponse(t, noAutoRec)
	var noAutoData map[string]map[string]any
	require.NoError(t, common.Unmarshal(noAutoResp.Data, &noAutoData))
	assert.NotContains(t, noAutoData, "auto")
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default"]`))

	// 3. /api/model_contract/:model surfaces served, reachable_groups, and auto_reachable accurately.
	readContract := func(modelID string, userID int) (bool, []string, bool, modelcontracts.Contract) {
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Params = gin.Params{{Key: "model", Value: modelID}}
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/model_contract/"+modelID, nil)
		if userID > 0 {
			ctx.Set("id", userID)
		}
		GetModelContract(ctx)
		require.Equal(t, http.StatusOK, rec.Code)
		var env struct {
			Success bool `json:"success"`
			Data    struct {
				Contract        modelcontracts.Contract `json:"contract"`
				Served          bool                    `json:"served"`
				ReachableGroups []string                `json:"reachable_groups"`
				AutoReachable   bool                    `json:"auto_reachable"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
		require.True(t, env.Success)
		return env.Data.Served, env.Data.ReachableGroups, env.Data.AutoReachable, env.Data.Contract
	}

	served, groups, autoReachable, _ := readContract("gemini-3.8-flash", 0)
	assert.True(t, served)
	assert.Equal(t, []string{"default"}, groups)
	assert.True(t, autoReachable)

	// Unserved static live contract (no ability): served=false, reachable_groups=[], auto_reachable=false.
	served, groups, autoReachable, _ = readContract("claude-opus-5", 0)
	assert.False(t, served)
	assert.Empty(t, groups)
	assert.False(t, autoReachable)

	// Scoped to caller group: anonymous sees jina-reader-v1 unserved, while member-user sees vip-secret (outside auto_groups).
	served, groups, autoReachable, _ = readContract("jina-reader-v1", 0)
	assert.False(t, served)
	assert.Empty(t, groups)
	assert.False(t, autoReachable)

	served, groups, autoReachable, _ = readContract("jina-reader-v1", 602)
	assert.True(t, served)
	assert.Equal(t, []string{"vip-secret"}, groups)
	assert.False(t, autoReachable)

	// Literal "auto" ability alone must not mark a model served or expose "auto" in reachable_groups.
	require.NoError(t, model.DB.Create(&model.Ability{Group: "auto", Model: "claude-opus-5", ChannelId: 11, Enabled: true}).Error)
	model.InvalidatePricingCache()
	served, groups, autoReachable, _ = readContract("claude-opus-5", 0)
	assert.False(t, served)
	assert.Empty(t, groups)
	assert.False(t, autoReachable)
}
