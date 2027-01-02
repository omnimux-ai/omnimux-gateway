package controller

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupMiniMaxControllerTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldMaster := common.IsMasterNode
	oldOptions := common.OptionMap
	oldRedis := common.RedisEnabled
	oldGroupRatio := ratio_setting.GroupRatio2JSONString()
	oldMainDBType := common.MainDatabaseType()
	oldLogDBType := common.LogDatabaseType()

	t.Setenv("LOG_SQL_DSN", "")
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.IsMasterNode = false
	require.NoError(t, i18n.Init())

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.Log{}, &model.Task{}, &model.VoiceClone{}, &model.Option{}))
	model.DB = db
	model.LOG_DB = db
	require.NoError(t, model.InitLogDB())
	common.OptionMap = map[string]string{
		"billing_setting.billing_mode": `{}`,
		"billing_setting.billing_expr": `{}`,
	}
	require.NoError(t, config.GlobalConfig.LoadFromDB(common.OptionMap))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))

	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.IsMasterNode = oldMaster
		common.OptionMap = oldOptions
		_ = config.GlobalConfig.LoadFromDB(oldOptions)
		_ = ratio_setting.UpdateGroupRatioByJSONString(oldGroupRatio)
		common.RedisEnabled = oldRedis
		common.SetDatabaseTypes(oldMainDBType, oldLogDBType)
	})
	return db
}

func TestMiniMaxVoiceManagementIsolationAndAudioOwnership(t *testing.T) {
	db := setupMiniMaxControllerTestDB(t)
	require.NoError(t, model.ConfirmVoiceCloneOwner(101, "omnimux_mm_vc_owner101", "t101"))
	require.NoError(t, model.ConfirmVoiceCloneOwner(202, "omnimux_mm_vd_owner202", "t202"))
	require.NoError(t, db.Create(&model.Task{
		TaskID:   "t202",
		UserId:   202,
		Platform: constant.TaskPlatformMiniMaxSpeech,
		Action:   constant.TaskActionVoiceDesign,
		Status:   model.TaskStatusSuccess,
		Data:     json.RawMessage(`{"voice_id":"omnimux_mm_vd_owner202","voice_type":"voice_generation","prompt":"warm narrator"}`),
	}).Error)

	var deleteCalls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/get_voice":
			_, _ = io.WriteString(w, `{"system_voice":[{"voice_id":"male-qn-qingse","voice_name":"Qingse"}],"base_resp":{"status_code":0,"status_msg":"success"}}`)
		case "/v1/delete_voice":
			deleteCalls++
			_, _ = io.WriteString(w, `{"voice_id":"omnimux_mm_vc_owner101","created_time":"2027-01-02","base_resp":{"status_code":0,"status_msg":"success"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	t.Run("GET /v1/audio/voices returns only caller-owned custom voices alongside system voices", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/audio/voices?voice_type=all", nil)
		c.Set("id", 101)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(c, constant.ContextKeyChannelKey, "test-key")
		ListAudioVoices(c)
		require.Equal(t, http.StatusOK, rec.Code)

		var resp struct {
			SystemVoice     []map[string]any `json:"system_voice"`
			VoiceCloning    []map[string]any `json:"voice_cloning"`
			VoiceGeneration []map[string]any `json:"voice_generation"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Len(t, resp.SystemVoice, 1)
		require.Len(t, resp.VoiceCloning, 1)
		assert.Equal(t, "omnimux_mm_vc_owner101", resp.VoiceCloning[0]["voice_id"])
		assert.Empty(t, resp.VoiceGeneration, "user 101 must not see user 202's designed voice")
	})

	t.Run("DELETE /v1/audio/voices rejects non-owner without calling upstream, allows owner and fails closed afterwards", func(t *testing.T) {
		recForbidden := httptest.NewRecorder()
		cForbidden, _ := gin.CreateTestContext(recForbidden)
		cForbidden.Request = httptest.NewRequest(http.MethodDelete, "/v1/audio/voices/omnimux_mm_vc_owner101", nil)
		cForbidden.Params = gin.Params{{Key: "voice_id", Value: "omnimux_mm_vc_owner101"}}
		cForbidden.Set("id", 202)
		common.SetContextKey(cForbidden, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(cForbidden, constant.ContextKeyChannelKey, "test-key")
		DeleteAudioVoice(cForbidden)
		assert.Equal(t, http.StatusForbidden, recForbidden.Code)
		assert.Zero(t, deleteCalls)

		recOK := httptest.NewRecorder()
		cOK, _ := gin.CreateTestContext(recOK)
		cOK.Request = httptest.NewRequest(http.MethodDelete, "/v1/audio/voices/omnimux_mm_vc_owner101", nil)
		cOK.Params = gin.Params{{Key: "voice_id", Value: "omnimux_mm_vc_owner101"}}
		cOK.Set("id", 101)
		common.SetContextKey(cOK, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(cOK, constant.ContextKeyChannelKey, "test-key")
		DeleteAudioVoice(cOK)
		assert.Equal(t, http.StatusOK, recOK.Code)
		assert.Equal(t, 1, deleteCalls)

		allowed, err := model.CheckVoiceCloneAccess(101, "omnimux_mm_vc_owner101")
		require.NoError(t, err)
		assert.False(t, allowed)
	})

	t.Run("AudioHelper denies foreign voice hidden in metadata.timbre_weights", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		info := &relaycommon.RelayInfo{
			UserId:    101,
			RelayMode: relayconstant.RelayModeAudioSpeech,
			Request: &dto.AudioRequest{
				Model:    "minimax-speech-2.8-hd",
				Input:    "hello",
				Metadata: json.RawMessage(`{"timbre_weights":[{"voice_id":"omnimux_mm_vd_owner202","weight":100}]}`),
			},
			ChannelMeta: &relaycommon.ChannelMeta{
				ApiType:        constant.APITypeMiniMax,
				ChannelBaseUrl: upstream.URL,
			},
		}
		apiErr := relay.AudioHelper(c, info)
		require.NotNil(t, apiErr)
		assert.Contains(t, apiErr.Error(), "another user")
	})

	t.Run("voice routes reject non-MiniMax model, allow clone-only token for local list, and refuse deleting non-MiniMax voice", func(t *testing.T) {
		// Reject non-MiniMax ?model= before channel selection or upstream call.
		recBadModel := httptest.NewRecorder()
		cBadModel, _ := gin.CreateTestContext(recBadModel)
		cBadModel.Request = httptest.NewRequest(http.MethodGet, "/v1/audio/voices?voice_type=system&model=gpt-4o", nil)
		cBadModel.Set("id", 101)
		ListAudioVoices(cBadModel)
		assert.Equal(t, http.StatusBadRequest, recBadModel.Code)

		// Local-only voice_cloning list works for a token limited to minimax-voice-clone.
		recLocal := httptest.NewRecorder()
		cLocal, _ := gin.CreateTestContext(recLocal)
		cLocal.Request = httptest.NewRequest(http.MethodGet, "/v1/audio/voices?voice_type=voice_cloning", nil)
		cLocal.Set("id", 101)
		common.SetContextKey(cLocal, constant.ContextKeyTokenModelLimitEnabled, true)
		common.SetContextKey(cLocal, constant.ContextKeyTokenModelLimit, map[string]bool{"minimax-voice-clone": true})
		ListAudioVoices(cLocal)
		assert.Equal(t, http.StatusOK, recLocal.Code)

		// Reject deleting a caller-owned non-MiniMax (e.g. volcvoice) voice record.
		require.NoError(t, model.ConfirmVoiceCloneOwner(101, "omnimux_volc_vc_other", "t_volc_1"))
		recCross := httptest.NewRecorder()
		cCross, _ := gin.CreateTestContext(recCross)
		cCross.Request = httptest.NewRequest(http.MethodDelete, "/v1/audio/voices/omnimux_volc_vc_other", nil)
		cCross.Params = gin.Params{{Key: "voice_id", Value: "omnimux_volc_vc_other"}}
		cCross.Set("id", 101)
		common.SetContextKey(cCross, constant.ContextKeyChannelBaseUrl, upstream.URL)
		common.SetContextKey(cCross, constant.ContextKeyChannelKey, "test-key")
		DeleteAudioVoice(cCross)
		assert.Equal(t, http.StatusForbidden, recCross.Code)
		allowedVolc, vErr := model.CheckVoiceCloneAccess(101, "omnimux_volc_vc_other")
		require.NoError(t, vErr)
		assert.True(t, allowedVolc, "non-MiniMax voice record must remain active")
	})

	t.Run("GetAsyncSpeechTask decodes string file_id and emits content_url", func(t *testing.T) {
		require.NoError(t, db.Create(&model.Task{
			TaskID:   "async_str_file_1",
			UserId:   101,
			Platform: constant.TaskPlatformMiniMaxSpeech,
			Action:   constant.TaskActionAsyncTTS,
			Status:   model.TaskStatusSuccess,
			Data:     json.RawMessage(`{"task_id":"123","file_id":"999001","usage_characters":42,"model":"minimax-speech-2.8-hd","audio_format":"mp3"}`),
		}).Error)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/audio/speech/async/async_str_file_1", nil)
		c.Params = gin.Params{{Key: "task_id", Value: "async_str_file_1"}}
		c.Set("id", 101)
		GetAsyncSpeechTask(c)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp map[string]any
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, float64(999001), resp["file_id"])
		assert.Equal(t, float64(42), resp["usage_characters"])
		assert.Equal(t, "minimax-speech-2.8-hd", resp["model"])
		assert.Equal(t, "/v1/audio/speech/async/async_str_file_1/content", resp["content_url"])
	})

	t.Run("ListAudioVoices and DeleteAudioVoice fail closed on non-2xx JSON without base_resp", func(t *testing.T) {
		errUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"gateway timeout"}`)
		}))
		defer errUpstream.Close()

		require.NoError(t, model.ConfirmVoiceCloneOwner(101, "omnimux_mm_vc_keepalive", "t_keep_1"))

		recList := httptest.NewRecorder()
		cList, _ := gin.CreateTestContext(recList)
		cList.Request = httptest.NewRequest(http.MethodGet, "/v1/audio/voices?voice_type=system", nil)
		cList.Set("id", 101)
		common.SetContextKey(cList, constant.ContextKeyChannelBaseUrl, errUpstream.URL)
		common.SetContextKey(cList, constant.ContextKeyChannelKey, "test-key")
		ListAudioVoices(cList)
		assert.Equal(t, http.StatusBadGateway, recList.Code)

		recDel := httptest.NewRecorder()
		cDel, _ := gin.CreateTestContext(recDel)
		cDel.Request = httptest.NewRequest(http.MethodDelete, "/v1/audio/voices/omnimux_mm_vc_keepalive", nil)
		cDel.Params = gin.Params{{Key: "voice_id", Value: "omnimux_mm_vc_keepalive"}}
		cDel.Set("id", 101)
		common.SetContextKey(cDel, constant.ContextKeyChannelBaseUrl, errUpstream.URL)
		common.SetContextKey(cDel, constant.ContextKeyChannelKey, "test-key")
		DeleteAudioVoice(cDel)
		assert.Equal(t, http.StatusBadGateway, recDel.Code)

		allowed, err := model.CheckVoiceCloneAccess(101, "omnimux_mm_vc_keepalive")
		require.NoError(t, err)
		assert.True(t, allowed, "non-2xx delete response without base_resp must not soft-delete voice")
	})
}

func TestMiniMaxSpeechWebSocketSyncAndBidi(t *testing.T) {
	db := setupMiniMaxControllerTestDB(t)
	user := &model.User{
		Id:       501,
		Username: "mmws",
		Password: "pw",
		AffCode:  "mmws501",
		Group:    "default",
		Quota:    10000,
		Status:   common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{
		Id:             501,
		UserId:         501,
		Key:            "sk-mmws-key",
		Status:         common.TokenStatusEnabled,
		UnlimitedQuota: true,
	}
	require.NoError(t, db.Create(token).Error)

	var (
		mu             sync.Mutex
		receivedEvents []string
		startModel     string
	)
	wsUpgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/ws/v1/t2a_v2_bidi", r.URL.Path)
		conn, err := wsUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(map[string]any{"event": "connected_success", "base_resp": map[string]any{"status_code": 0}})
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg map[string]any
			if common.Unmarshal(raw, &msg) != nil {
				return
			}
			ev, _ := msg["event"].(string)
			mu.Lock()
			receivedEvents = append(receivedEvents, ev)
			if ev == "task_start" {
				startModel, _ = msg["model"].(string)
			}
			mu.Unlock()
			switch ev {
			case "task_start":
				_ = conn.WriteJSON(map[string]any{"event": "task_started", "base_resp": map[string]any{"status_code": 0}})
			case "task_continue":
				_ = conn.WriteJSON(map[string]any{
					"event": "task_continued",
					"data":  map[string]any{"audio": "aabb"},
					"extra_info": map[string]any{
						"usage_characters": 10,
					},
					"is_final":  true,
					"base_resp": map[string]any{"status_code": 0},
				})
			case "task_flush":
				_ = conn.WriteJSON(map[string]any{"event": "task_flushed", "base_resp": map[string]any{"status_code": 0}})
			case "task_finish":
				_ = conn.WriteJSON(map[string]any{"event": "task_finished", "base_resp": map[string]any{"status_code": 0}})
				return
			}
		}
	}))
	defer upstream.Close()

	ch := &model.Channel{
		Id:      901,
		Type:    constant.ChannelTypeMiniMax,
		Name:    "minimax-ws-test",
		Key:     "upstream-key",
		Status:  common.ChannelStatusEnabled,
		Models:  "minimax-speech-2.8-hd",
		Group:   "default",
		BaseURL: &upstream.URL,
	}
	require.NoError(t, db.Create(ch).Error)
	require.NoError(t, db.Create(&model.Ability{
		Group:     "default",
		Model:     "minimax-speech-2.8-hd",
		ChannelId: ch.Id,
		Enabled:   true,
		Priority:  common.GetPointer(int64(1)),
		Weight:    1,
	}).Error)
	model.InitChannelCache()

	engine := gin.New()
	engine.GET("/v1/audio/speech/ws/bidi", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("token_id", token.Id)
		c.Set("token_key", token.Key)
		c.Set("token_unlimited_quota", true)
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		MiniMaxSpeechBidiWebSocket(c)
	})
	gw := httptest.NewServer(engine)
	defer gw.Close()

	wsURL := "ws" + strings.TrimPrefix(gw.URL, "http") + "/v1/audio/speech/ws/bidi"
	client, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	require.NoError(t, err)
	defer client.Close()

	readEvent := func() map[string]any {
		t.Helper()
		var out map[string]any
		require.NoError(t, client.ReadJSON(&out))
		return out
	}

	assert.Equal(t, "connected_success", readEvent()["event"])
	require.NoError(t, client.WriteJSON(map[string]any{
		"event":         "task_start",
		"model":         "minimax-speech-2.8-hd",
		"voice_setting": map[string]any{"voice_id": "male-qn-qingse"},
	}))
	assert.Equal(t, "task_started", readEvent()["event"])

	// Duplicate task_start? Test >10k soft error 2204 first without closing session.
	require.NoError(t, client.WriteJSON(map[string]any{
		"event": "task_continue",
		"text":  strings.Repeat("汉", 5001),
	}))
	softErr := readEvent()
	assert.Equal(t, float64(2204), softErr["base_resp"].(map[string]any)["status_code"])

	// Normal task_continue reserves quota and delivers audio + usage.
	require.NoError(t, client.WriteJSON(map[string]any{
		"event": "task_continue",
		"text":  "你好",
	}))
	assert.Equal(t, "task_continued", readEvent()["event"])

	require.NoError(t, client.WriteJSON(map[string]any{"event": "task_flush"}))
	assert.Equal(t, "task_flushed", readEvent()["event"])

	require.NoError(t, client.WriteJSON(map[string]any{"event": "task_finish"}))
	assert.Equal(t, "task_finished", readEvent()["event"])
	_ = client.Close()

	mu.Lock()
	assert.Equal(t, "speech-2.8-hd", startModel)
	assert.Equal(t, []string{"task_start", "task_continue", "task_flush", "task_finish"}, receivedEvents)
	mu.Unlock()

	// Verify settlement charged 10 upstream usage_characters at $100/1M = 500 quota.
	require.Eventually(t, func() bool {
		var reloaded model.User
		if err := db.First(&reloaded, user.Id).Error; err != nil || reloaded.Quota != 9500 {
			return false
		}
		var logs []model.Log
		if err := db.Where("user_id = ? AND model_name = ?", user.Id, "minimax-speech-2.8-hd").Find(&logs).Error; err != nil {
			return false
		}
		return len(logs) == 1 && logs[0].PromptTokens == 10 && logs[0].Quota == 500
	}, 2*time.Second, 10*time.Millisecond)

	t.Run("limited-quota token applies positive settlement delta once", func(t *testing.T) {
		u := &model.User{
			Id:       502,
			Username: "mmws_lim_ok",
			Password: "pw",
			AffCode:  "mmws502",
			Group:    "default",
			Quota:    10000,
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, db.Create(u).Error)
		tok := &model.Token{
			Id:             502,
			UserId:         502,
			Key:            "sk-mmws-lim-ok",
			Status:         common.TokenStatusEnabled,
			UnlimitedQuota: false,
			RemainQuota:    1000,
			UsedQuota:      0,
		}
		require.NoError(t, db.Create(tok).Error)

		limEngine := gin.New()
		limEngine.GET("/v1/audio/speech/ws/bidi", func(c *gin.Context) {
			c.Set("id", u.Id)
			c.Set("token_id", tok.Id)
			c.Set("token_key", tok.Key)
			c.Set("token_unlimited_quota", false)
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			MiniMaxSpeechBidiWebSocket(c)
		})
		limGW := httptest.NewServer(limEngine)
		defer limGW.Close()

		conn, _, dialErr := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(limGW.URL, "http")+"/v1/audio/speech/ws/bidi", nil)
		require.NoError(t, dialErr)
		defer conn.Close()
		read := func() map[string]any {
			t.Helper()
			var out map[string]any
			require.NoError(t, conn.ReadJSON(&out))
			return out
		}
		assert.Equal(t, "connected_success", read()["event"])
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_start", "model": "minimax-speech-2.8-hd"}))
		assert.Equal(t, "task_started", read()["event"])
		// "你好" reserves 4 billable chars (200 quota); upstream bills 10 chars (500 quota), delta +300.
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_continue", "text": "你好"}))
		assert.Equal(t, "task_continued", read()["event"])
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_finish"}))
		assert.Equal(t, "task_finished", read()["event"])
		_ = conn.Close()

		require.Eventually(t, func() bool {
			var ru model.User
			var rt model.Token
			if db.First(&ru, u.Id).Error != nil || db.First(&rt, tok.Id).Error != nil {
				return false
			}
			return ru.Quota == 9500 && rt.RemainQuota == 500 && rt.UsedQuota == 500
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("limited-quota token refunds wallet and token once on task_failed without audio", func(t *testing.T) {
		failUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := wsUpgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{"event": "connected_success", "base_resp": map[string]any{"status_code": 0}})
			for {
				_, raw, err := conn.ReadMessage()
				if err != nil {
					return
				}
				var msg map[string]any
				if common.Unmarshal(raw, &msg) != nil {
					return
				}
				switch msg["event"] {
				case "task_start":
					_ = conn.WriteJSON(map[string]any{"event": "task_started", "base_resp": map[string]any{"status_code": 0}})
				case "task_continue":
					_ = conn.WriteJSON(map[string]any{"event": "task_failed", "base_resp": map[string]any{"status_code": 2013, "status_msg": "failed"}})
					return
				}
			}
		}))
		defer failUpstream.Close()

		failCh := &model.Channel{
			Id:      902,
			Type:    constant.ChannelTypeMiniMax,
			Name:    "minimax-ws-fail-test",
			Key:     "upstream-key",
			Status:  common.ChannelStatusEnabled,
			Models:  "minimax-speech-2.8-turbo",
			Group:   "default",
			BaseURL: &failUpstream.URL,
		}
		require.NoError(t, db.Create(failCh).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     "minimax-speech-2.8-turbo",
			ChannelId: failCh.Id,
			Enabled:   true,
			Priority:  common.GetPointer(int64(1)),
			Weight:    1,
		}).Error)
		model.InitChannelCache()

		u := &model.User{
			Id:       503,
			Username: "mmws_lim_fail",
			Password: "pw",
			AffCode:  "mmws503",
			Group:    "default",
			Quota:    10000,
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, db.Create(u).Error)
		tok := &model.Token{
			Id:             503,
			UserId:         503,
			Key:            "sk-mmws-lim-fail",
			Status:         common.TokenStatusEnabled,
			UnlimitedQuota: false,
			RemainQuota:    1000,
			UsedQuota:      0,
		}
		require.NoError(t, db.Create(tok).Error)

		failEngine := gin.New()
		failEngine.GET("/v1/audio/speech/ws", func(c *gin.Context) {
			c.Set("id", u.Id)
			c.Set("token_id", tok.Id)
			c.Set("token_key", tok.Key)
			c.Set("token_unlimited_quota", false)
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			MiniMaxSpeechWebSocket(c)
		})
		failGW := httptest.NewServer(failEngine)
		defer failGW.Close()

		conn, _, dialErr := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(failGW.URL, "http")+"/v1/audio/speech/ws", nil)
		require.NoError(t, dialErr)
		defer conn.Close()
		read := func() map[string]any {
			t.Helper()
			var out map[string]any
			require.NoError(t, conn.ReadJSON(&out))
			return out
		}
		assert.Equal(t, "connected_success", read()["event"])
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_start", "model": "minimax-speech-2.8-turbo"}))
		assert.Equal(t, "task_started", read()["event"])
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_continue", "text": "你好"}))
		assert.Equal(t, "task_failed", read()["event"])
		_ = conn.Close()

		require.Eventually(t, func() bool {
			var ru model.User
			var rt model.Token
			if db.First(&ru, u.Id).Error != nil || db.First(&rt, tok.Id).Error != nil {
				return false
			}
			var logs []model.Log
			if db.Where("user_id = ? AND model_name = ?", u.Id, "minimax-speech-2.8-turbo").Find(&logs).Error != nil || len(logs) != 1 {
				return false
			}
			return ru.Quota == 10000 && rt.RemainQuota == 1000 && rt.UsedQuota == 0 && logs[0].Quota == 0 && strings.Contains(logs[0].Other, `"refunded":true`)
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("strict reservation rejects overdraft on second task_continue and disables trust bypass", func(t *testing.T) {
		var (
			strictMu   sync.Mutex
			chunkCalls int
		)
		strictUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := wsUpgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]any{"event": "connected_success", "base_resp": map[string]any{"status_code": 0}})
			for {
				_, raw, err := conn.ReadMessage()
				if err != nil {
					return
				}
				var msg map[string]any
				if common.Unmarshal(raw, &msg) != nil {
					return
				}
				switch msg["event"] {
				case "task_start":
					_ = conn.WriteJSON(map[string]any{"event": "task_started", "base_resp": map[string]any{"status_code": 0}})
				case "task_continue":
					strictMu.Lock()
					chunkCalls++
					strictMu.Unlock()
					_ = conn.WriteJSON(map[string]any{
						"event":      "task_continued",
						"data":       map[string]any{"audio": "aabb"},
						"extra_info": map[string]any{"usage_characters": 4},
						"is_final":   true,
						"base_resp":  map[string]any{"status_code": 0},
					})
				case "task_finish":
					_ = conn.WriteJSON(map[string]any{"event": "task_finished", "base_resp": map[string]any{"status_code": 0}})
					return
				}
			}
		}))
		defer strictUpstream.Close()

		strictCh := &model.Channel{
			Id:      903,
			Type:    constant.ChannelTypeMiniMax,
			Name:    "minimax-ws-strict-test",
			Key:     "upstream-key",
			Status:  common.ChannelStatusEnabled,
			Models:  "speech-2.6-hd",
			Group:   "default",
			BaseURL: &strictUpstream.URL,
		}
		require.NoError(t, db.Create(strictCh).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     "speech-2.6-hd",
			ChannelId: strictCh.Id,
			Enabled:   true,
			Priority:  common.GetPointer(int64(1)),
			Weight:    1,
		}).Error)
		model.InitChannelCache()

		u := &model.User{
			Id:       504,
			Username: "mmws_strict_overdraft",
			Password: "pw",
			AffCode:  "mmws504",
			Group:    "default",
			Quota:    250,
			Status:   common.UserStatusEnabled,
		}
		require.NoError(t, db.Create(u).Error)
		tok := &model.Token{
			Id:             504,
			UserId:         504,
			Key:            "sk-mmws-strict",
			Status:         common.TokenStatusEnabled,
			UnlimitedQuota: true,
		}
		require.NoError(t, db.Create(tok).Error)

		strictEngine := gin.New()
		strictEngine.GET("/v1/audio/speech/ws/bidi", func(c *gin.Context) {
			c.Set("id", u.Id)
			c.Set("token_id", tok.Id)
			c.Set("token_key", tok.Key)
			c.Set("token_unlimited_quota", true)
			common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
			common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
			MiniMaxSpeechBidiWebSocket(c)
		})
		strictGW := httptest.NewServer(strictEngine)
		defer strictGW.Close()

		conn, _, dialErr := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(strictGW.URL, "http")+"/v1/audio/speech/ws/bidi", nil)
		require.NoError(t, dialErr)
		defer conn.Close()
		read := func() map[string]any {
			t.Helper()
			var out map[string]any
			require.NoError(t, conn.ReadJSON(&out))
			return out
		}
		assert.Equal(t, "connected_success", read()["event"])
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_start", "model": "speech-2.6-hd"}))
		assert.Equal(t, "task_started", read()["event"])
		// First chunk reserves 200 quota (remaining 50).
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_continue", "text": "你好"}))
		assert.Equal(t, "task_continued", read()["event"])
		// Second chunk requires +200 more quota (> 50 available) and must fail with 1008 without reaching upstream.
		require.NoError(t, conn.WriteJSON(map[string]any{"event": "task_continue", "text": "世界"}))
		failEvt := read()
		assert.Equal(t, "task_failed", failEvt["event"])
		assert.Equal(t, float64(1008), failEvt["base_resp"].(map[string]any)["status_code"])
		_ = conn.Close()

		require.Eventually(t, func() bool {
			var ru model.User
			if db.First(&ru, u.Id).Error != nil {
				return false
			}
			strictMu.Lock()
			calls := chunkCalls
			strictMu.Unlock()
			return ru.Quota == 50 && calls == 1
		}, 2*time.Second, 10*time.Millisecond)
	})
}
