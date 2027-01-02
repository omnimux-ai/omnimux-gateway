package relay

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	appconstant "github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	appmodel "github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/wsmanager"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

const (
	miniMaxWSMaxIdleDuration = 150 * time.Second
	miniMaxWSWriteTimeout    = 30 * time.Second
	miniMaxWSStartTimeout    = 30 * time.Second
)

type miniMaxWSBaseResp struct {
	StatusCode int64  `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

type miniMaxWSClientEnvelope struct {
	Event        string `json:"event"`
	Model        string `json:"model,omitempty"`
	Text         string `json:"text,omitempty"`
	VoiceSetting *struct {
		VoiceID string   `json:"voice_id,omitempty"`
		Speed   *float64 `json:"speed,omitempty"`
		Vol     *float64 `json:"vol,omitempty"`
		Pitch   *int     `json:"pitch,omitempty"`
	} `json:"voice_setting,omitempty"`
	VoiceModify *struct {
		Pitch     *int `json:"pitch,omitempty"`
		Intensity *int `json:"intensity,omitempty"`
		Timbre    *int `json:"timbre,omitempty"`
	} `json:"voice_modify,omitempty"`
	TimbreWeights []struct {
		VoiceID string `json:"voice_id"`
		Weight  int    `json:"weight"`
	} `json:"timbre_weights,omitempty"`
}

type miniMaxWSUpstreamEvent struct {
	Event     string `json:"event"`
	SessionID string `json:"session_id,omitempty"`
	TraceID   string `json:"trace_id,omitempty"`
	IsFinal   bool   `json:"is_final,omitempty"`
	Data      *struct {
		Audio string `json:"audio,omitempty"`
	} `json:"data,omitempty"`
	ExtraInfo *struct {
		UsageCharacters int64 `json:"usage_characters,omitempty"`
	} `json:"extra_info,omitempty"`
	BaseResp miniMaxWSBaseResp `json:"base_resp"`
}

// MiniMaxSpeechWebSocketHelper proxies MiniMax synchronous (/ws/v1/t2a_v2) and
// bidirectional streaming (/ws/v1/t2a_v2_bidi) TTS WebSocket sessions with
// tenant voice-ownership enforcement, incremental quota reservation, keepalive
// Ping forwarding, and single-shot settlement on close.
func MiniMaxSpeechWebSocketHelper(c *gin.Context, client *websocket.Conn, upstreamPath string, isBidi bool) *types.NewAPIError {
	sessionID := common.NewRequestId()
	traceID := c.GetString(common.RequestIdKey)
	if traceID == "" {
		traceID = sessionID
	}

	var clientWriteMu sync.Mutex
	writeClientJSON := func(payload any) error {
		encoded, err := common.Marshal(payload)
		if err != nil {
			return err
		}
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		_ = client.SetWriteDeadline(time.Now().Add(miniMaxWSWriteTimeout))
		return client.WriteMessage(websocket.TextMessage, encoded)
	}
	writeClientRaw := func(messageType int, body []byte) error {
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		_ = client.SetWriteDeadline(time.Now().Add(miniMaxWSWriteTimeout))
		return client.WriteMessage(messageType, body)
	}
	sendClientEvent := func(event string, code int64, msg string) {
		_ = writeClientJSON(map[string]any{
			"event":      event,
			"session_id": sessionID,
			"trace_id":   traceID,
			"base_resp": map[string]any{
				"status_code": code,
				"status_msg":  msg,
			},
		})
	}

	maxMB := appconstant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = 16
	}
	client.SetReadLimit(int64(maxMB) << 20)

	// Send initial connected_success per MiniMax protocol contract.
	sendClientEvent("connected_success", 0, "success")

	// Bound the wait for the mandatory task_start frame so idle unstarted
	// sockets cannot stay open indefinitely (Ping frames do not extend it).
	startDeadline := time.Now().Add(miniMaxWSStartTimeout)
	if ctxDeadline, ok := c.Request.Context().Deadline(); ok && ctxDeadline.Before(startDeadline) {
		startDeadline = ctxDeadline
	}
	_ = client.SetReadDeadline(startDeadline)

	// Wait for the mandatory task_start event before allocating a channel.
	var (
		startRaw []byte
		startEnv miniMaxWSClientEnvelope
	)
	for {
		msgType, raw, err := client.ReadMessage()
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				sendClientEvent("task_failed", 2201, "timed out waiting for task_start")
			}
			return nil
		}
		if msgType != websocket.TextMessage {
			sendClientEvent("task_failed", 2202, "expected JSON text frame for task_start")
			return nil
		}
		if err := common.Unmarshal(raw, &startEnv); err != nil {
			sendClientEvent("task_failed", 2202, "invalid task_start JSON")
			return nil
		}
		if startEnv.Event != "task_start" {
			sendClientEvent("task_failed", 2206, "first event must be task_start")
			return nil
		}
		startRaw = raw
		break
	}
	_ = client.SetReadDeadline(time.Time{})

	modelName := strings.TrimSpace(startEnv.Model)
	if modelName == "" {
		modelName = "minimax-speech-2.8-hd"
	}
	requestedGroup := ""
	if idx := strings.LastIndex(modelName, "@"); idx > 0 && idx < len(modelName)-1 {
		requestedGroup = strings.TrimSpace(modelName[idx+1:])
		modelName = strings.TrimSpace(modelName[:idx])
	}
	if headerGroup := strings.TrimSpace(c.GetHeader("X-Omnimux-Group")); headerGroup != "" {
		requestedGroup = headerGroup
	}
	modelName = common.ResolveModelWireAlias(modelName)

	// Validate model limits on the token.
	if common.GetContextKeyBool(c, appconstant.ContextKeyTokenModelLimitEnabled) {
		var allowed map[string]bool
		if s, ok := common.GetContextKey(c, appconstant.ContextKeyTokenModelLimit); ok {
			allowed, _ = s.(map[string]bool)
		}
		if !allowed[modelName] && !allowed["*"] {
			sendClientEvent("task_failed", 1004, fmt.Sprintf("token does not have access to model %s", modelName))
			return nil
		}
	}

	userGroup := common.GetContextKeyString(c, appconstant.ContextKeyUserGroup)
	usingGroup := common.GetContextKeyString(c, appconstant.ContextKeyUsingGroup)
	if userGroup == "" {
		userGroup = usingGroup
	}
	if requestedGroup != "" {
		if requestedGroup != "auto" && requestedGroup != usingGroup && requestedGroup != userGroup && !service.GroupInUserUsableGroups(userGroup, requestedGroup) {
			sendClientEvent("task_failed", 1004, "group access denied")
			return nil
		}
		if requestedGroup != "auto" && !ratio_setting.ContainsGroupRatio(requestedGroup) {
			sendClientEvent("task_failed", 2013, "group is deprecated")
			return nil
		}
		usingGroup = requestedGroup
		common.SetContextKey(c, appconstant.ContextKeyUsingGroup, requestedGroup)
		common.SetContextKey(c, appconstant.ContextKeyTokenGroup, requestedGroup)
	}

	// Validate voice_setting / voice_modify bounds and voice ownership fail-closed.
	if err := validateMiniMaxWSStart(&startEnv, c.GetInt("id")); err != nil {
		sendClientEvent("task_failed", 2013, err.Error())
		return nil
	}

	common.SetContextKey(c, appconstant.ContextKeyOriginalModel, modelName)
	exprStr, ok := billing_setting.GetBillingExpr(modelName)
	if !ok || strings.TrimSpace(exprStr) == "" {
		sendClientEvent("task_failed", 2013, fmt.Sprintf("model %s has no billing expression configured", modelName))
		return nil
	}

	// Pin selection to MiniMax channels so WS credentials cannot route to another provider.
	service.GetChannelConstraints(c).AddFilter(taskdto.ChannelFilter{
		Kind:                taskdto.FilterChannelTypes,
		AllowedChannelTypes: []int{appconstant.ChannelTypeMiniMax},
	})
	retry := &service.RetryParam{
		Ctx:         c,
		TokenGroup:  usingGroup,
		ModelName:   modelName,
		RequestPath: c.Request.URL.Path,
		Retry:       common.GetPointer(0),
	}
	ch, _, selectErr := service.SelectChannelForRequest(c, modelName, retry)
	if selectErr != nil || ch == nil {
		msg := "no available channel for model"
		if selectErr != nil && selectErr.Message != "" {
			msg = selectErr.Message
		}
		sendClientEvent("task_failed", 1000, msg)
		return nil
	}
	apiKey, _, keyErr := ch.GetNextEnabledKey()
	if keyErr != nil {
		sendClientEvent("task_failed", 1004, "channel has no available API key")
		return nil
	}
	modelMapping := ch.GetModelMapping()
	upstreamModel := modelName
	if modelMapping != "" {
		var mapping map[string]string
		if common.UnmarshalJsonStr(modelMapping, &mapping) == nil {
			if mapped, found := mapping[modelName]; found && mapped != "" {
				upstreamModel = mapped
			}
		}
	}

	chSetting := ch.GetSetting()
	info := &relaycommon.RelayInfo{
		RequestId:         traceID,
		AppBillingSurface: common.GetContextKeyString(c, appconstant.ContextKeyAppBillingSurface),
		OriginModelName:   modelName,
		UserId:            c.GetInt("id"),
		UserGroup:         userGroup,
		UsingGroup:        usingGroup,
		TokenId:           c.GetInt("token_id"),
		TokenKey:          c.GetString("token_key"),
		TokenUnlimited:    c.GetBool("token_unlimited_quota"),
		ForcePreConsume:   true,
		IsStream:          true,
		StartTime:         time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:         ch.Id,
			ChannelType:       ch.Type,
			ChannelBaseUrl:    ch.GetBaseURL(),
			ApiKey:            apiKey,
			UpstreamModelName: upstreamModel,
			ChannelSetting:    chSetting,
		},
	}
	if apiErr := service.CheckGenerationDebt(info); apiErr != nil {
		sendClientEvent("task_failed", 1008, apiErr.Error())
		return nil
	}

	groupRatioInfo := helper.HandleGroupRatio(c, info)
	info.PriceData.GroupRatioInfo = groupRatioInfo
	snap := &billingexpr.BillingSnapshot{
		BillingMode:  billing_setting.BillingModeTieredExpr,
		ModelName:    modelName,
		ExprString:   exprStr,
		ExprHash:     billingexpr.ExprHashString(exprStr),
		ExprVersion:  billingexpr.ExprVersion(exprStr),
		GroupRatio:   groupRatioInfo.GroupRatio,
		QuotaPerUnit: common.QuotaPerUnit,
	}
	info.TieredBillingSnapshot = snap

	// Dial upstream MiniMax WebSocket endpoint.
	baseHTTP := minimax.ResolveBaseURL(ch.GetBaseURL())
	upstreamURL := toMiniMaxWSSURL(baseHTTP) + upstreamPath
	targetHeaders := http.Header{}
	targetHeaders.Set("Authorization", "Bearer "+apiKey)
	if headerOverrides, err := relaychannel.ResolveHeaderOverride(info, c); err == nil {
		for k, v := range headerOverrides {
			targetHeaders.Set(k, v)
		}
	}
	dialer := *websocket.DefaultDialer
	if chSetting.Proxy != "" {
		proxyURL, _, proxyErr := common.ParseProxyURLRuntime(chSetting.Proxy)
		if proxyErr != nil {
			sendClientEvent("task_failed", 1000, "invalid channel proxy")
			return nil
		}
		dialer.Proxy = http.ProxyURL(proxyURL)
	}
	if chSetting.TLSInsecureSkipVerify {
		dialer.TLSClientConfig = common.InsecureTLSConfig
	}
	target, resp, err := dialer.DialContext(c.Request.Context(), upstreamURL, targetHeaders)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		sendClientEvent("task_failed", 1001, "failed to connect upstream speech websocket")
		return nil
	}
	defer target.Close()

	var targetWriteMu sync.Mutex
	writeTarget := func(messageType int, data []byte) error {
		targetWriteMu.Lock()
		defer targetWriteMu.Unlock()
		_ = target.SetWriteDeadline(time.Now().Add(miniMaxWSWriteTimeout))
		return target.WriteMessage(messageType, data)
	}

	// Consume upstream connected_success handshake.
	_ = target.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, helloRaw, err := target.ReadMessage()
	if err != nil {
		sendClientEvent("task_failed", 1001, "upstream handshake failed")
		return nil
	}
	var helloEnv miniMaxWSUpstreamEvent
	if common.Unmarshal(helloRaw, &helloEnv) != nil || helloEnv.Event != "connected_success" {
		if len(helloRaw) > 0 {
			_ = writeClientRaw(websocket.TextMessage, helloRaw)
		} else {
			sendClientEvent("task_failed", 1001, "unexpected upstream handshake event")
		}
		return nil
	}
	_ = target.SetReadDeadline(time.Time{})

	// Rewrite task_start.model to upstream model name before forwarding.
	var startMap map[string]any
	if err := common.Unmarshal(startRaw, &startMap); err != nil {
		sendClientEvent("task_failed", 2202, "invalid task_start payload")
		return nil
	}
	startMap["model"] = minimax.ResolveUpstreamSpeechModel(info, modelName)
	rewrittenStart, err := common.Marshal(startMap)
	if err != nil {
		sendClientEvent("task_failed", 1000, "failed to encode task_start")
		return nil
	}
	if err := writeTarget(websocket.TextMessage, rewrittenStart); err != nil {
		sendClientEvent("task_failed", 1001, "failed to send task_start upstream")
		return nil
	}

	// Forward Ping frames from client to upstream so MiniMax's 120s idle timer refreshes.
	client.SetPingHandler(func(appData string) error {
		_ = client.SetReadDeadline(time.Now().Add(miniMaxWSMaxIdleDuration))
		targetWriteMu.Lock()
		_ = target.WriteControl(websocket.PingMessage, []byte(appData), time.Now().Add(5*time.Second))
		targetWriteMu.Unlock()
		clientWriteMu.Lock()
		defer clientWriteMu.Unlock()
		return client.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(5*time.Second))
	})

	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = client.Close()
			_ = target.Close()
		})
	}
	unregister := wsmanager.Register(info.ChannelId, wsmanager.KindRealtime, func(reason string) {
		closeBoth()
	})
	defer unregister()

	var (
		billingMu          sync.Mutex
		reservedChars      int
		reservedQuota      int
		upstreamUsageChars int64
		audioDelivered     bool
		lastQuotaClamp     *common.QuotaClamp
		billingSettleOnce  sync.Once
	)

	computeQuotaForChars := func(chars int) (int, *billingexpr.TieredResult, error) {
		if chars <= 0 {
			return 0, nil, nil
		}
		res, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{
			P:   float64(chars),
			Len: float64(chars),
		}, billingexpr.RequestInput{})
		if err != nil {
			return 0, nil, err
		}
		return res.ActualQuotaAfterGroup, &res, nil
	}

	reserveIncrementalChars := func(deltaChars int) error {
		if deltaChars <= 0 {
			return nil
		}
		billingMu.Lock()
		defer billingMu.Unlock()
		nextChars := reservedChars + deltaChars
		targetQuota, res, err := computeQuotaForChars(nextChars)
		if err != nil {
			return err
		}
		if res != nil && res.Clamp != nil {
			return errors.New("quota overflow")
		}
		if targetQuota > reservedQuota && snap.GroupRatio > 0 {
			if info.Billing == nil {
				if apiErr := service.PreConsumeBilling(c, targetQuota, info); apiErr != nil {
					return errors.New(apiErr.Error())
				}
			} else if session, ok := info.Billing.(*service.BillingSession); ok && session != nil {
				if err := session.ReserveStrict(targetQuota); err != nil {
					return err
				}
			}
			reservedQuota = targetQuota
		}
		reservedChars = nextChars
		return nil
	}

	settleSession := func() {
		billingSettleOnce.Do(func() {
			billingMu.Lock()
			finalChars := 0
			switch {
			case upstreamUsageChars > 0:
				rounded, clamp := common.QuotaRoundChecked(float64(upstreamUsageChars))
				if clamp != nil {
					lastQuotaClamp = clamp
				}
				finalChars = rounded
			case audioDelivered:
				finalChars = reservedChars
			default:
				finalChars = 0
			}
			localReservedQuota := reservedQuota
			localReservedChars := reservedChars
			localClamp := lastQuotaClamp
			billingMu.Unlock()

			localPreConsumed := 0
			if info.Billing != nil {
				localPreConsumed = info.Billing.GetPreConsumedQuota()
			}
			if localPreConsumed == 0 && localReservedQuota == 0 && finalChars == 0 && localReservedChars == 0 {
				return
			}
			var (
				actualQuota  int
				tieredResult *billingexpr.TieredResult
				err          error
			)
			if finalChars > 0 {
				actualQuota, tieredResult, err = computeQuotaForChars(finalChars)
				if err != nil {
					logger.LogError(c, common.LogText("minimax ws settlement compute failed: %v", err))
					actualQuota = localPreConsumed
				}
			}
			if tieredResult != nil && tieredResult.Clamp != nil && localClamp == nil {
				localClamp = tieredResult.Clamp
			}
			if localClamp != nil && info.QuotaClamp == nil {
				info.QuotaClamp = localClamp
			}
			loggedQuota := actualQuota
			var settlementFailure map[string]any
			if info.Billing == nil && actualQuota > 0 && snap.GroupRatio > 0 {
				if apiErr := service.PreConsumeBilling(c, 0, info); apiErr != nil {
					logger.LogError(c, common.LogText("minimax ws settlement session init failed: %s", apiErr.Error()))
					settlementFailure = map[string]any{
						"expected_quota":     actualQuota,
						"pre_consumed_quota": 0,
						"commit_unknown":     false,
					}
					loggedQuota = 0
				}
			}
			if info.Billing != nil {
				if err := service.SettleBilling(c, info, actualQuota); err != nil {
					logger.LogError(c, common.LogText("minimax ws settlement failed: %v", err))
					unknown := errors.Is(err, appmodel.ErrSettlementCommitUnknown)
					settlementFailure = map[string]any{
						"expected_quota":     actualQuota,
						"pre_consumed_quota": localPreConsumed,
						"commit_unknown":     unknown,
					}
					if !unknown && info.BillingSource != service.BillingSourceApp {
						loggedQuota = localPreConsumed
					}
				}
			}
			if loggedQuota > 0 {
				appmodel.UpdateUserUsedQuotaAndRequestCount(info.UserId, loggedQuota)
				appmodel.UpdateChannelUsedQuota(info.ChannelId, loggedQuota)
			}

			other := service.GenerateAudioOtherInfo(c, info, &dto.Usage{
				PromptTokens: finalChars,
				TotalTokens:  finalChars,
			}, 0, snap.GroupRatio, 0, 0, 0, 0, info.PriceData.GroupRatioInfo.GroupSpecialRatio)
			if tieredResult != nil {
				service.InjectTieredBillingInfo(other, info, tieredResult)
			}
			if settlementFailure != nil {
				other.SetAdmin("settlement_failure", settlementFailure)
			}
			if localClamp != nil {
				logger.LogWarn(c, common.LogText("minimax ws quota saturation: %s", localClamp.Error()))
				other.SetAdmin("quota_saturation", localClamp.AuditMap())
			}
			useTime := max(int(time.Since(info.StartTime).Seconds()), 0)
			if finalChars == 0 && localReservedChars > 0 {
				other.SetPublic("refunded", true)
			}
			appmodel.RecordConsumeLog(c, info.UserId, appmodel.RecordConsumeLogParams{
				ChannelId:      info.ChannelId,
				PromptTokens:   finalChars,
				ModelName:      info.OriginModelName,
				TokenName:      c.GetString("token_name"),
				Quota:          loggedQuota,
				TokenId:        info.TokenId,
				UseTimeSeconds: useTime,
				IsStream:       true,
				Group:          info.UsingGroup,
				Other:          other,
			})
		})
	}
	defer settleSession()

	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()

	var wg sync.WaitGroup
	// Upstream -> Client pump.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		// Close both connections first (LIFO) after final write completes so
		// the client reader unblocks immediately instead of waiting for idle timeout.
		defer closeBoth()
		for {
			_ = target.SetReadDeadline(time.Now().Add(miniMaxWSMaxIdleDuration))
			msgType, raw, err := target.ReadMessage()
			if err != nil {
				return
			}
			if msgType == websocket.TextMessage {
				var ev miniMaxWSUpstreamEvent
				if common.Unmarshal(raw, &ev) == nil {
					billingMu.Lock()
					if ev.Data != nil && ev.Data.Audio != "" {
						audioDelivered = true
					}
					if ev.ExtraInfo != nil && ev.ExtraInfo.UsageCharacters > 0 {
						if ev.ExtraInfo.UsageCharacters > math.MaxInt64-upstreamUsageChars {
							upstreamUsageChars = math.MaxInt64
							if lastQuotaClamp == nil {
								_, clamp := common.QuotaRoundChecked(float64(math.MaxInt64))
								lastQuotaClamp = clamp
							}
						} else {
							upstreamUsageChars += ev.ExtraInfo.UsageCharacters
						}
					}
					billingMu.Unlock()
					if err := writeClientRaw(msgType, raw); err != nil {
						return
					}
					if ev.Event == "task_finished" || ev.Event == "task_failed" {
						return
					}
					continue
				}
			}
			if err := writeClientRaw(msgType, raw); err != nil {
				return
			}
		}
	}()

	// Client -> Upstream pump.
	for {
		select {
		case <-ctx.Done():
			closeBoth()
			wg.Wait()
			return nil
		default:
		}
		_ = client.SetReadDeadline(time.Now().Add(miniMaxWSMaxIdleDuration))
		msgType, raw, err := client.ReadMessage()
		if err != nil {
			cancel()
			closeBoth()
			wg.Wait()
			return nil
		}
		if msgType != websocket.TextMessage {
			if err := writeTarget(msgType, raw); err != nil {
				cancel()
				closeBoth()
				wg.Wait()
				return nil
			}
			continue
		}
		var env miniMaxWSClientEnvelope
		if err := common.Unmarshal(raw, &env); err != nil {
			sendClientEvent("task_failed", 2202, "invalid JSON message")
			cancel()
			closeBoth()
			wg.Wait()
			return nil
		}
		switch env.Event {
		case "task_start":
			// Per MiniMax spec, duplicate task_start returns 2206 and closes the connection.
			sendClientEvent("task_failed", 2206, "task already started on this connection")
			cancel()
			closeBoth()
			wg.Wait()
			return nil
		case "task_continue":
			chars := dto.CountMiniMaxTTSBillableChars(env.Text)
			if chars > dto.MiniMaxTTSSyncMaxBillableChars {
				// Soft failure 2204: skip this chunk while keeping session alive.
				sendClientEvent("task_continued", 2204, fmt.Sprintf("text exceeds %d billable characters", dto.MiniMaxTTSSyncMaxBillableChars))
				continue
			}
			if err := reserveIncrementalChars(chars); err != nil {
				sendClientEvent("task_failed", 1008, err.Error())
				cancel()
				closeBoth()
				wg.Wait()
				return nil
			}
			if err := writeTarget(msgType, raw); err != nil {
				cancel()
				closeBoth()
				wg.Wait()
				return nil
			}
		case "task_flush", "task_cancel":
			if env.Event == "task_cancel" && !isBidi {
				sendClientEvent("task_failed", 2202, "task_cancel is only supported on bidirectional stream endpoint")
				continue
			}
			if err := writeTarget(msgType, raw); err != nil {
				cancel()
				closeBoth()
				wg.Wait()
				return nil
			}
		case "task_finish":
			if err := writeTarget(msgType, raw); err != nil {
				cancel()
				closeBoth()
				wg.Wait()
				return nil
			}
			wg.Wait()
			return nil
		default:
			sendClientEvent("task_failed", 2202, fmt.Sprintf("unsupported event %q", env.Event))
			continue
		}
	}
}

func validateMiniMaxWSStart(env *miniMaxWSClientEnvelope, userID int) error {
	if env.VoiceSetting != nil {
		if env.VoiceSetting.Speed != nil && (*env.VoiceSetting.Speed < 0.5 || *env.VoiceSetting.Speed > 2.0) {
			return errors.New("voice_setting.speed must be between 0.5 and 2.0")
		}
		if env.VoiceSetting.Vol != nil && (*env.VoiceSetting.Vol <= 0 || *env.VoiceSetting.Vol > 10.0) {
			return errors.New("voice_setting.vol must be in (0, 10]")
		}
		if env.VoiceSetting.Pitch != nil && (*env.VoiceSetting.Pitch < -12 || *env.VoiceSetting.Pitch > 12) {
			return errors.New("voice_setting.pitch must be between -12 and 12")
		}
		if err := checkWSVoiceOwnership(userID, env.VoiceSetting.VoiceID); err != nil {
			return err
		}
	}
	if env.VoiceModify != nil {
		for name, v := range map[string]*int{
			"voice_modify.pitch":     env.VoiceModify.Pitch,
			"voice_modify.intensity": env.VoiceModify.Intensity,
			"voice_modify.timbre":    env.VoiceModify.Timbre,
		} {
			if v != nil && (*v < -100 || *v > 100) {
				return fmt.Errorf("%s must be between -100 and 100", name)
			}
		}
	}
	if len(env.TimbreWeights) > 4 {
		return errors.New("timbre_weights accepts at most 4 voices")
	}
	for _, w := range env.TimbreWeights {
		if w.Weight < 1 || w.Weight > 100 {
			return errors.New("timbre_weights[].weight must be between 1 and 100")
		}
		if err := checkWSVoiceOwnership(userID, w.VoiceID); err != nil {
			return err
		}
	}
	return nil
}

func checkWSVoiceOwnership(userID int, rawVoiceID string) error {
	voiceID := strings.TrimSpace(rawVoiceID)
	if voiceID == "" || !strings.HasPrefix(strings.ToLower(voiceID), appmodel.VoiceCloneNamespacePrefix) {
		return nil
	}
	allowed, err := appmodel.CheckVoiceCloneAccess(userID, voiceID)
	if err != nil {
		return fmt.Errorf("voice ownership check failed: %w", err)
	}
	if !allowed {
		return fmt.Errorf("voice %q belongs to another user", voiceID)
	}
	return nil
}

func toMiniMaxWSSURL(baseHTTP string) string {
	switch {
	case strings.HasPrefix(baseHTTP, "https://"):
		return "wss://" + strings.TrimPrefix(baseHTTP, "https://")
	case strings.HasPrefix(baseHTTP, "http://"):
		return "ws://" + strings.TrimPrefix(baseHTTP, "http://")
	default:
		return baseHTTP
	}
}
