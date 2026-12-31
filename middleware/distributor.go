package middleware

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	relayhelper "github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type ModelRequest struct {
	Model string `json:"model"`
	Group string `json:"group,omitempty"`
}

func Distribute() func(c *gin.Context) {
	return func(c *gin.Context) {
		var channel *model.Channel
		queueEntry := c.Request.Method == http.MethodPost && slices.Contains([]string{
			"/pg/influencer/sheet", "/pg/influencer/styling", "/pg/influencer/multiview", "/pg/influencer/motion",
		}, c.Request.URL.Path)
		if queueEntry {
			// These requests only prepare and accept work. The worker selects
			// credentials when it is ready to send.
			c.Set(service.GenerationQuoteRoutingKey, &service.GenerationQuoteRouting{})
		}
		quote := service.GetGenerationQuoteRouting(c)
		estimateOnly := quote != nil
		defer func() {
			if (queueEntry || !estimateOnly) && c.Writer.Status() >= 400 {
				service.RecordRequestPolicyTermination(c, types.NewErrorWithStatusCode(errors.New("request rejected"), types.ErrorCodeInvalidRequest, c.Writer.Status(), types.ErrOptionWithSkipRetry()))
			}
		}()
		constraints := service.GetChannelConstraints(c)
		constraints.AddFilter(taskdto.ChannelFilter{
			Kind:        taskdto.FilterRequestPath,
			RequestPath: c.Request.URL.Path,
		})
		service.AppendTaskPluginIdentityFilter(c, c.GetString("expected_task_plugin_key"))
		if rejectStandardImageGenerationMultipart(c) {
			return
		}
		modelRequest, shouldSelectChannel, err := getModelRequest(c)
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
			return
		}
		if !applyPerRequestModelGroup(c, modelRequest) {
			return
		}
		// On the real Web entry the ordinary durable-image guard still runs.
		// A quote-only relay context inherits filters from validated product input.
		if modelRequest != nil && (queueEntry || !estimateOnly) {
			if err := relayhelper.AppendImageTaskModeFilter(c, modelRequest.Model); err != nil {
				status := http.StatusBadRequest
				if errors.Is(err, relayhelper.ErrImageTaskDurableEntryRequired) {
					status = http.StatusServiceUnavailable
				}
				abortWithOpenAiMessage(c, status, i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
				return
			}
		}

		pin, pinned, _ := constraints.ResolvedPin()
		// fork: origin affinity selects a channel; only an authenticated admin
		// token pin retains the historical model-limit exemption.
		if !pinned || pin.Source != taskdto.PinSourceToken {
			// Select a channel for the user
			// check token model mapping
			modelLimitEnable := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
			if modelLimitEnable {
				s, ok := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
				if !ok {
					// token model limit is empty, all models are not allowed
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorTokenNoModelAccess))
					return
				}
				var tokenModelLimit map[string]bool
				tokenModelLimit, ok = s.(map[string]bool)
				if !ok {
					tokenModelLimit = map[string]bool{}
				}
				if !TokenModelLimitAllows(tokenModelLimit, modelRequest.Model) {
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorTokenModelForbidden, map[string]any{"Model": modelRequest.Model}))
					return
				}
			}

			if shouldSelectChannel {
				if modelRequest.Model == "" {
					abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorModelNameRequired))
					return
				}
			}
		}
		if pinned || shouldSelectChannel {
			if videoErr := prepareVideoCapabilityFilter(c, modelRequest.Model); videoErr != nil {
				abortWithOpenAiMessage(c, videoErr.StatusCode, videoErr.Error(), videoErr.GetErrorCode())
				return
			}
			if imageErr := prepareGPTImage26CapabilityFilter(c, modelRequest.Model); imageErr != nil {
				abortWithOpenAiMessage(c, imageErr.StatusCode, imageErr.Error(), imageErr.GetErrorCode())
				return
			}
			usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
			var selectErr *service.ChannelSelectError
			if value, exists := c.Get(contextKeyTaskPluginEndpointChannel); exists {
				channel, _ = value.(*model.Channel)
			}
			if channel != nil && !estimateOnly {
				fresh, err := model.CacheGetChannel(channel.Id)
				if err != nil || fresh == nil || fresh.Status != common.ChannelStatusEnabled {
					channel = nil
				} else {
					channel = fresh
				}
			}
			if channel != nil && pinned && pin.ChannelId != channel.Id {
				channel = nil
			}
			if channel != nil && !pinned {
				selectGroup := usingGroup
				if usingGroup == "auto" {
					selectGroup = common.GetContextKeyString(c, constant.ContextKeyAutoGroup)
				}
				if !model.IsChannelEnabledForGroupModel(selectGroup, modelRequest.Model, channel.Id) {
					channel = nil
				}
			}
			if channel != nil {
				if ok, _ := model.ChannelSatisfiesFilters(channel, modelRequest.Model, constraints.Filters); !ok {
					channel = nil
				}
			}
			if channel == nil {
				if _, preselected := c.Get(contextKeyTaskPluginEndpointChannel); preselected {
					delete(c.Keys, string(constant.ContextKeyAutoGroup))
					delete(c.Keys, string(constant.ContextKeyAutoGroupIndex))
					delete(c.Keys, string(constant.ContextKeyAutoGroupRetryIndex))
				}
				channel, _, selectErr = service.SelectChannelForRequest(c, modelRequest.Model, &service.RetryParam{
					Ctx: c, ModelName: modelRequest.Model, TokenGroup: usingGroup,
					RequestPath: c.Request.URL.Path, Retry: common.GetPointer(0),
				})
			}
			if selectErr != nil {
				if quote != nil {
					// A preselected endpoint can restrict later routing to one
					// decoder. Failure there does not exhaust the whole group.
					_, preselected := c.Get(contextKeyTaskPluginEndpointChannel)
					quote.NoEligibleChannel = !preselected && selectErr.Channel == nil &&
						(selectErr.NoAvailableChannel || selectErr.FilterKind == taskdto.FilterVideoCapability)
				}
				if selectErr.FilterKind == taskdto.FilterTaskPluginIdentity {
					logTaskPluginChannelDecision(c, selectErr.Channel, modelRequest.Model, "channel_rejected", "identity_mismatch")
				}
				message := selectErr.Message
				if selectErr.NoAvailableChannel {
					message = noAvailableChannelMessage(c, usingGroup, modelRequest.Model)
				} else if selectErr.MessageID != "" {
					message = i18n.T(c, selectErr.MessageID, selectErr.Params)
				}
				abortWithOpenAiMessage(c, selectErr.StatusCode, message, selectErr.Code)
				return
			}
		}
		common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
		setupErr := SetupContextForSelectedChannel(c, channel, modelRequest.Model)
		if setupErr != nil {
			if _, video := constraints.VideoFilter(); video {
				abortWithOpenAiMessage(c, setupErr.StatusCode, setupErr.Error(), setupErr.GetErrorCode())
				return
			}
		}
		c.Next()
		if !estimateOnly && channel != nil && c.Writer != nil && c.Writer.Status() < http.StatusBadRequest {
			service.RecordChannelAffinity(c, channel.Id)
		}
	}
}

// noAvailableChannelMessage explains a 503 for a task-plugin-claimed model.
// The response tells the caller the model is plugin-claimed without naming the
// plugin; the candidate plugin keys go to the server log under the request id.
func noAvailableChannelMessage(c *gin.Context, group, modelName string) string {
	value, exists := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinned, ok := value.(jsplugin.PinnedPlugin)
	if exists && ok && pinned.Plugin != nil {
		keys := []string{pinned.Plugin.Meta.Key}
		if value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint); exists {
			if endpoint, ok := value.(jsplugin.PinnedEndpoint); ok && len(endpoint.Candidates) > 0 {
				keys = nil
				for _, candidate := range endpoint.Candidates {
					if candidate.Plugin != nil {
						keys = append(keys, candidate.Plugin.Meta.Key)
					}
				}
			}
		}
		logger.LogWarn(c, common.LogText("task_plugin subsystem=distribution event=no_available_channel group=%q model=%q plugins=%q reason=no_eligible_channel", group, modelName, strings.Join(keys, ",")))
		return i18n.T(c, i18n.MsgDistributorNoAvailableChannelTaskPlugin, map[string]any{"Group": group, "Model": modelName})
	}
	return i18n.T(c, i18n.MsgDistributorNoAvailableChannel, map[string]any{"Group": group, "Model": modelName})
}

func channelMatchesExpectedTaskPlugin(c *gin.Context, channel *model.Channel, expected string) bool {
	if channel == nil {
		return false
	}
	if c != nil {
		if _, matched := pinnedEndpointCandidateForChannel(c, channel, expected); matched {
			return true
		}
	}
	if expected == "" {
		return channel.Type != constant.ChannelTypeTaskPlugin
	}
	if channel.Type == constant.ChannelTypeTaskPlugin || channel.Type == constant.ChannelTypeNewAPI {
		return channel.GetSetting().BindsTaskPlugin(expected)
	}

	if c == nil {
		return false
	}
	value, exists := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinned, ok := value.(jsplugin.PinnedPlugin)
	if !exists || !ok || pinned.Generation == nil || pinned.Plugin == nil || pinned.Plugin.Meta.Key != expected {
		return false
	}
	plugin, ok := pinned.Generation.GetByChannelType(channel.Type)
	return ok && plugin == pinned.Plugin
}

func pinnedEndpointCandidateForChannel(c *gin.Context, channel *model.Channel, expected string) (jsplugin.ProtocolBinding, bool) {
	if c == nil || channel == nil || expected == "" {
		return jsplugin.ProtocolBinding{}, false
	}
	value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint)
	pinned, ok := value.(jsplugin.PinnedEndpoint)
	if !exists || !ok || pinned.Generation == nil || pinned.Plugin == nil {
		return jsplugin.ProtocolBinding{}, false
	}
	candidates := pinned.Candidates
	if len(candidates) == 0 {
		candidates = []jsplugin.ProtocolBinding{{Plugin: pinned.Plugin, Protocol: pinned.Protocol, Operation: pinned.Operation, Model: pinned.Model}}
	}
	expectedOwned := false
	selected := jsplugin.ProtocolBinding{}
	setting := channel.GetSetting()
	for _, candidate := range candidates {
		if candidate.Plugin == nil {
			continue
		}
		if candidate.Plugin.Meta.Key == expected {
			expectedOwned = true
		}
		if channel.Type == constant.ChannelTypeTaskPlugin || channel.Type == constant.ChannelTypeNewAPI {
			// A New API channel may bind several candidates. The first bound
			// candidate in generation order executes, so the billing provider
			// depends only on the channel and the request, never on which
			// channels an earlier retry attempt happened to try.
			if selected.Plugin == nil && setting.BindsTaskPlugin(candidate.Plugin.Meta.Key) {
				selected = candidate
			}
			continue
		}
		plugin, indexed := pinned.Generation.GetByChannelType(channel.Type)
		if indexed && plugin == candidate.Plugin {
			selected = candidate
		}
	}
	return selected, expectedOwned && selected.Plugin != nil
}

// getModelFromRequest 从请求中读取模型信息
// 根据 Content-Type 自动处理：
// - application/json
// - application/x-www-form-urlencoded
// - multipart/form-data
func getModelFromRequest(c *gin.Context) (*ModelRequest, error) {
	if cached, exists := c.Get(contextKeyTaskPluginEndpointModel); exists {
		if modelRequest, ok := cached.(ModelRequest); ok {
			cachedRequest := modelRequest
			return &cachedRequest, nil
		}
	}
	if strings.HasPrefix(c.Request.Header.Get("Content-Type"), "application/json") {
		modelRequest, err := getModelFromJSONBody(c)
		if err != nil {
			return nil, errors.New(i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
		}
		return modelRequest, nil
	}

	var modelRequest ModelRequest
	err := common.UnmarshalBodyReusable(c, &modelRequest)
	if err != nil {
		return nil, errors.New(i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
	}
	return &modelRequest, nil
}

func getModelFromJSONBody(c *gin.Context) (*ModelRequest, error) {
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, err
	}
	requestBody, err := storage.Bytes()
	if err != nil {
		return nil, err
	}
	if !gjson.ValidBytes(requestBody) {
		return nil, errors.New("invalid JSON request body")
	}
	if countTopLevelJSONKey(requestBody, "model") > 1 {
		return nil, errors.New("model must be provided once")
	}

	values := gjson.GetManyBytes(requestBody, "model", "group")
	model, err := getJSONStringValue(values[0], "model")
	if err != nil {
		return nil, err
	}
	group, err := getJSONStringValue(values[1], "group")
	if err != nil {
		return nil, err
	}

	if _, seekErr := storage.Seek(0, io.SeekStart); seekErr != nil {
		return nil, seekErr
	}
	c.Request.Body = io.NopCloser(storage)

	return &ModelRequest{
		Model: model,
		Group: group,
	}, nil
}

func countTopLevelJSONKey(data []byte, target string) int {
	depth := 0
	inString := false
	escaped := false
	stringStart := 0
	expectingKey := false
	count := 0
	for index, current := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if current == '\\' {
				escaped = true
				continue
			}
			if current != '"' {
				continue
			}
			inString = false
			if depth == 1 && expectingKey {
				key := string(data[stringStart:index])
				var decodedKey string
				if common.Unmarshal(data[stringStart-1:index+1], &decodedKey) == nil {
					key = decodedKey
				}
				cursor := index + 1
				for cursor < len(data) && (data[cursor] == ' ' || data[cursor] == '\t' || data[cursor] == '\r' || data[cursor] == '\n') {
					cursor++
				}
				if cursor < len(data) && data[cursor] == ':' && key == target {
					count++
				}
				expectingKey = false
			}
			continue
		}
		switch current {
		case '"':
			inString = true
			stringStart = index + 1
		case '{':
			depth++
			if depth == 1 {
				expectingKey = true
			}
		case '}':
			depth--
		case ',':
			if depth == 1 {
				expectingKey = true
			}
		}
	}
	return count
}

func getJSONStringValue(result gjson.Result, field string) (string, error) {
	if !result.Exists() || result.Type == gjson.Null {
		return "", nil
	}
	if result.Type != gjson.String {
		return "", fmt.Errorf("field %s must be a string", field)
	}
	return result.String(), nil
}

func requestedPerRequestModelGroup(c *gin.Context, request *ModelRequest) string {
	requestedGroup := ""
	if request != nil {
		requestedGroup = strings.TrimSpace(request.Group)
		if _, group := parsePerRequestModelGroup(request.Model); group != "" {
			requestedGroup = group
		}
	}
	if group := strings.TrimSpace(c.GetHeader("X-Omnimux-Group")); group != "" {
		requestedGroup = group
	} else if group := strings.TrimSpace(c.GetHeader("New-Api-Group")); group != "" {
		requestedGroup = group
	}
	return requestedGroup
}

// fork: generations never supported multipart model selection. Reject this
// known standard-group carrier instead of enabling a new multipart send path.
func rejectStandardImageGenerationMultipart(c *gin.Context) bool {
	if c.Request.Method != http.MethodPost || c.Request.URL.Path != "/v1/images/generations" || c.ContentType() != gin.MIMEMultipartPOSTForm {
		return false
	}
	var request ModelRequest
	if err := common.UnmarshalBodyReusable(c, &request); err != nil {
		return false
	}
	// fork: the seedream/nano-banana MVP image models accept application/json
	// only. A multipart file part is invisible to their JSON validator and would
	// be rebuilt and forwarded upstream, so reject the whole request before any
	// channel distribution or billing.
	switch request.Model {
	case "seedream-5-5", "nano-banana-2-1", "gpt-image-2.6", "gpt-image-2.6-flare", "gpt-image-2.6-sunburst", "nano-banana-3", "mj-v8-2":
		abortWithOpenAiMessage(c, http.StatusBadRequest, request.Model+" only accepts application/json requests; multipart uploads are not supported", types.ErrorCodeInvalidRequest)
		return true
	}
	if request.Model != "gpt-image-2.5" {
		return false
	}
	group := requestedPerRequestModelGroup(c, &request)
	if group == "" {
		group = common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	}
	if group != "gpt-image-2.5-economy" {
		return false
	}
	if applyPerRequestModelGroup(c, &request) {
		abortWithOpenAiMessage(c, http.StatusBadRequest, "standard image group requires application/json; multipart uploads are not supported", types.ErrorCodeInvalidRequest)
	}
	return true
}

func prepareGPTImage26CapabilityFilter(c *gin.Context, modelName string) *types.NewAPIError {
	if c == nil || c.Request == nil || c.Request.Method != http.MethodPost {
		return nil
	}
	if !modelcontracts.IsGPTImage26FamilyModel(modelName) {
		return nil
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil
	}
	bodyBytes, err := storage.Bytes()
	if err != nil || len(bodyBytes) == 0 {
		return nil
	}
	var raw map[string]any
	if err := common.Unmarshal(bodyBytes, &raw); err != nil || raw == nil {
		return nil
	}

	fixedVer := modelcontracts.GPTImage26FixedVersion(modelName)
	version := "flare"
	if fixedVer != "" {
		version = fixedVer
	}
	if value, exists := raw["version"]; exists && value != nil {
		if rawVer, ok := value.(string); ok {
			ver := strings.ToLower(strings.TrimSpace(rawVer))
			if ver != "" {
				if fixedVer != "" && ver != fixedVer {
					return types.NewErrorWithStatusCode(
						fmt.Errorf("%s does not accept version %q", modelName, rawVer),
						types.ErrorCodeInvalidRequest,
						http.StatusBadRequest,
						types.ErrOptionWithSkipRetry(),
					)
				}
				version = ver
			}
		}
	}

	resolution := "1k"
	if value, exists := raw["resolution"]; exists && value != nil {
		if rawRes, ok := value.(string); ok {
			if res := strings.ToLower(strings.TrimSpace(rawRes)); res != "" {
				if res != "1k" && res != "2k" && res != "4k" {
					return types.NewErrorWithStatusCode(
						fmt.Errorf("gpt-image-2.6 resolution must be one of 1k, 2k, 4k"),
						types.ErrorCodeInvalidRequest,
						http.StatusBadRequest,
						types.ErrOptionWithSkipRetry(),
					)
				}
				resolution = res
			}
		}
	}

	hasRefs := strings.HasSuffix(c.Request.URL.Path, "/images/edits") || strings.Contains(c.Request.URL.Path, "/images/edits")
	if !hasRefs {
		mapsToCheck := []map[string]any{raw}
		var walk func(m map[string]any, depth int)
		walk = func(m map[string]any, depth int) {
			if depth >= 4 {
				return
			}
			for _, nestedKey := range []string{"metadata", "parameters"} {
				nested, ok := m[nestedKey].(map[string]any)
				if !ok || nested == nil {
					continue
				}
				mapsToCheck = append(mapsToCheck, nested)
				walk(nested, depth+1)
			}
		}
		walk(raw, 0)
		refKeys := []string{"image_urls", "images", "image", "image_url", "input_reference", "input_image", "input_images"}
		for _, m := range mapsToCheck {
			for _, key := range refKeys {
				val, exists := m[key]
				if !exists || val == nil {
					continue
				}
				switch typed := val.(type) {
				case string:
					if strings.TrimSpace(typed) != "" {
						hasRefs = true
					}
				case []any:
					if len(typed) > 0 {
						hasRefs = true
					}
				case map[string]any:
					if len(typed) > 0 {
						hasRefs = true
					}
				}
				if hasRefs {
					break
				}
			}
			if hasRefs {
				break
			}
		}
	}

	service.GetChannelConstraints(c).AddFilter(taskdto.ChannelFilter{
		Kind: taskdto.FilterImageCapability,
		ImageRequest: &modelcontracts.GPTImage26RouteIntent{
			Version:       version,
			Resolution:    resolution,
			HasReferences: hasRefs,
		},
	})
	return nil
}

// fork: shared endpoints and distribution authorize the same final group.
func applyPerRequestModelGroup(c *gin.Context, request *ModelRequest) bool {
	requestedGroup := requestedPerRequestModelGroup(c, request)
	if request != nil {
		request.Model, _ = parsePerRequestModelGroup(request.Model)
	}
	if requestedGroup == "" {
		return true
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if userGroup == "" {
		userGroup = usingGroup
	}
	if requestedGroup != "auto" && requestedGroup != usingGroup && requestedGroup != userGroup && !service.GroupInUserUsableGroups(userGroup, requestedGroup) {
		abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorGroupAccessDenied))
		return false
	}
	if requestedGroup != "auto" && !ratio_setting.ContainsGroupRatio(requestedGroup) {
		abortWithOpenAiMessage(c, http.StatusForbidden, fmt.Sprintf("分组 %s 已被弃用", requestedGroup))
		return false
	}
	common.SetContextKey(c, constant.ContextKeyUsingGroup, requestedGroup)
	common.SetContextKey(c, constant.ContextKeyTokenGroup, requestedGroup)
	if request != nil {
		request.Group = requestedGroup
	}
	return true
}

func parsePerRequestModelGroup(modelName string) (string, string) {
	if index := strings.LastIndex(modelName, "@"); index > 0 && index < len(modelName)-1 {
		base := strings.TrimSpace(modelName[:index])
		group := strings.TrimSpace(modelName[index+1:])
		if base != "" && group != "" {
			return base, group
		}
	}
	return modelName, ""
}

func getModelRequest(c *gin.Context) (*ModelRequest, bool, error) {
	var modelRequest ModelRequest
	shouldSelectChannel := true
	var err error
	if modelName := c.GetString("resolved_task_model"); modelName != "" {
		modelRequest.Model = modelName
		if cached, exists := c.Get(contextKeyTaskPluginEndpointModel); exists {
			if request, ok := cached.(ModelRequest); ok {
				modelRequest.Group = request.Group
				if _, suffixGroup := parsePerRequestModelGroup(request.Model); suffixGroup != "" {
					modelRequest.Group = suffixGroup
				}
			}
		}
	} else if strings.Contains(c.Request.URL.Path, "/mj/") {
		relayMode := relayconstant.Path2RelayModeMidjourney(c.Request.URL.Path)
		if relayMode == relayconstant.RelayModeMidjourneyTaskFetch ||
			relayMode == relayconstant.RelayModeMidjourneyTaskFetchByCondition ||
			relayMode == relayconstant.RelayModeMidjourneyNotify ||
			relayMode == relayconstant.RelayModeMidjourneyTaskImageSeed {
			shouldSelectChannel = false
		} else {
			midjourneyRequest := taskdto.MidjourneyRequest{}
			err = common.UnmarshalBodyReusable(c, &midjourneyRequest)
			if err != nil {
				return nil, false, errors.New(i18n.T(c, i18n.MsgDistributorInvalidMidjourney, map[string]any{"Error": err.Error()}))
			}
			midjourneyModel, mjErr, success := service.GetMjRequestModel(relayMode, &midjourneyRequest)
			if mjErr != nil {
				return nil, false, fmt.Errorf("%s", mjErr.Description)
			}
			if midjourneyModel == "" {
				if !success {
					return nil, false, fmt.Errorf("%s", i18n.T(c, i18n.MsgDistributorInvalidParseModel))
				} else {
					// task fetch, task fetch by condition, notify
					shouldSelectChannel = false
				}
			}
			modelRequest.Model = midjourneyModel
		}
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/v1/videos/") && strings.HasSuffix(c.Request.URL.Path, "/remix") {
		relayMode := relayconstant.RelayModeVideoSubmit
		c.Set("relay_mode", relayMode)
		shouldSelectChannel = false
	} else if strings.Contains(c.Request.URL.Path, "/v1/videos") {
		//curl https://api.openai.com/v1/videos \
		//  -H "Authorization: Bearer $OPENAI_API_KEY" \
		//  -F "model=sora-2" \
		//  -F "prompt=A calico cat playing a piano on stage"
		//	-F input_reference="@image.jpg"
		relayMode := relayconstant.RelayModeUnknown
		if c.Request.Method == http.MethodPost {
			relayMode = relayconstant.RelayModeVideoSubmit
			req, err := getModelFromRequest(c)
			if err != nil {
				return nil, false, err
			}
			if req != nil {
				modelRequest.Model = req.Model
			}
		} else if c.Request.Method == http.MethodGet {
			relayMode = relayconstant.RelayModeVideoFetchByID
			shouldSelectChannel = false
			modelRequest.Model = getTaskOriginModelName(c)
		}
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/v1/video/generations") {
		relayMode := relayconstant.RelayModeUnknown
		if c.Request.Method == http.MethodPost {
			req, err := getModelFromRequest(c)
			if err != nil {
				return nil, false, err
			}
			modelRequest.Model = req.Model
			relayMode = relayconstant.RelayModeVideoSubmit
		} else if c.Request.Method == http.MethodGet {
			relayMode = relayconstant.RelayModeVideoFetchByID
			shouldSelectChannel = false
			modelRequest.Model = getTaskOriginModelName(c)
		}
		if _, ok := c.Get("relay_mode"); !ok {
			c.Set("relay_mode", relayMode)
		}
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1/images/tasks/") ||
		(strings.HasPrefix(c.Request.URL.Path, "/v1/images/generations/") && c.Request.Method == http.MethodGet) {
		// Async image task poll: GET /v1/images/generations/:task_id or /v1/images/tasks/:task_id
		c.Set("relay_mode", relayconstant.RelayModeVideoFetchByID)
		shouldSelectChannel = false
		modelRequest.Model = getTaskOriginModelName(c)
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1beta/models/") || strings.HasPrefix(c.Request.URL.Path, "/v1/models/") {
		// Gemini API 路径处理: /v1beta/models/gemini-2.0-flash:generateContent
		relayMode := relayconstant.RelayModeGemini
		modelName := extractModelNameFromGeminiPath(c.Request.URL.Path)
		if modelName != "" {
			modelRequest.Model = modelName
		}
		c.Set("relay_mode", relayMode)
	} else if !strings.HasPrefix(c.Request.URL.Path, "/v1/audio/transcriptions") && !strings.Contains(c.Request.Header.Get("Content-Type"), "multipart/form-data") {
		req, err := getModelFromRequest(c)
		if err != nil {
			return nil, false, err
		}
		modelRequest.Model = req.Model
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/realtime") {
		//wss://api.openai.com/v1/realtime?model=gpt-4o-realtime-preview-2024-10-01
		modelRequest.Model = c.Query("model")
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/moderations") {
		if modelRequest.Model == "" {
			modelRequest.Model = "text-moderation-stable"
		}
	}
	if strings.HasSuffix(c.Request.URL.Path, "embeddings") {
		if modelRequest.Model == "" {
			modelRequest.Model = c.Param("model")
		}
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/images/generations") {
		modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "dall-e")
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1/images/edits") {
		//modelRequest.Model = common.GetStringIfEmpty(c.PostForm("model"), "gpt-image-1")
		contentType := c.ContentType()
		if slices.Contains([]string{gin.MIMEPOSTForm, gin.MIMEMultipartPOSTForm}, contentType) {
			req, err := getModelFromRequest(c)
			if err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
		}
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/audio") {
		relayMode := relayconstant.RelayModeAudioSpeech
		if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/speech") {

			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "tts-1")
		} else if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/translations") {
			// 先尝试从请求读取
			if req, err := getModelFromRequest(c); err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "whisper-1")
			relayMode = relayconstant.RelayModeAudioTranslation
		} else if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/transcriptions") {
			// 先尝试从请求读取
			if req, err := getModelFromRequest(c); err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "whisper-1")
			relayMode = relayconstant.RelayModeAudioTranscription
		}
		c.Set("relay_mode", relayMode)
	}
	if strings.HasPrefix(c.Request.URL.Path, "/pg/chat/completions") {
		// playground chat completions
		req, err := getModelFromRequest(c)
		if err != nil {
			return nil, false, err
		}
		modelRequest.Model = req.Model
		modelRequest.Group = req.Group
		common.SetContextKey(c, constant.ContextKeyTokenGroup, modelRequest.Group)
	}

	// Resolve CN wire aliases (e.g. om-image-2.6-cn -> gpt-image-2.6) before
	// token limits, routing, and billing look up canonical model metadata.
	if modelRequest.Model != "" {
		modelRequest.Model = common.ResolveModelWireAlias(modelRequest.Model)
	}

	return &modelRequest, shouldSelectChannel, nil
}

// TokenModelLimitAllows reports whether a token model-limit map authorizes
// model. Exact name, wildcard-normalized name, and routing-normalized name
// (modifiers and legacy aliases stripped) are all accepted. The Responses
// WebSocket relay shares this rule so both transports admit the same names.
func TokenModelLimitAllows(limit map[string]bool, model string) bool {
	if limit[model] {
		return true
	}
	if formatted := ratio_setting.FormatMatchingModelName(model); limit[formatted] {
		return true
	}
	return limit[ratio_setting.RoutingMatchModelName(model)]
}

// 修复 #4834: GET /v1/video/generations/:task_id && /v1/video/:task_id 此前不解析 model，
// 当 token 启用「可用模型限制」时，下游 modelLimitEnable 校验会因
// modelRequest.Model 为空而误报 "This token has no access to model"。
// 从已存储的任务记录中回填 OriginModelName 即可让校验走在正确的模型上。
func getTaskOriginModelName(c *gin.Context) string {
	if !common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
		return ""
	}

	taskId := c.Param("task_id")
	if taskId == "" {
		return ""
	}

	userId := c.GetInt("id")
	if task, exist, err := model.GetByTaskId(userId, taskId); err == nil && exist && task != nil {
		return task.Properties.OriginModelName
	}
	return ""
}

func SetupContextForSelectedChannel(c *gin.Context, channel *model.Channel, modelName string) *types.NewAPIError {
	c.Set("original_model", modelName) // for retry
	if err := ValidateSelectedVideoChannel(c, channel, modelName); err != nil {
		return err
	}
	expectedPlugin := c.GetString("expected_task_plugin_key")
	if channel == nil {
		logTaskPluginChannelDecision(c, nil, modelName, "channel_rejected", "nil_channel")
		return types.NewError(errors.New("channel is nil"), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if expectedPlugin != "" && !channelMatchesExpectedTaskPlugin(c, channel, expectedPlugin) {
		logTaskPluginChannelDecision(c, channel, modelName, "channel_rejected", "identity_mismatch")
		return types.NewError(
			errors.New("selected channel does not match the pinned task plugin"),
			types.ErrorCodeGetChannelFailed,
			types.ErrOptionWithSkipRetry(),
		)
	}
	if candidate, matched := pinnedEndpointCandidateForChannel(c, channel, expectedPlugin); matched {
		if value, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint); exists {
			if pinned, ok := value.(jsplugin.PinnedEndpoint); ok && candidate.Plugin != nil && candidate.Plugin != pinned.Plugin {
				previousPlugin := pinned.Plugin.Meta.Key
				pinned.Plugin = candidate.Plugin
				pinned.Protocol = candidate.Protocol
				pinned.Operation = candidate.Operation
				c.Set(jsplugin.ContextKeyPinnedEndpoint, pinned)
				c.Set(jsplugin.ContextKeyPinnedPlugin, jsplugin.PinnedPlugin{Generation: pinned.Generation, Plugin: candidate.Plugin})
				c.Set("expected_task_plugin_key", candidate.Plugin.Meta.Key)
				c.Set("task_plugin_key", candidate.Plugin.Meta.Key)
				c.Set("platform", candidate.Plugin.Meta.Key)
				logger.LogDebug(
					c,
					"task_plugin subsystem=endpoint event=provider_selected generation=%d previous_plugin=%q plugin=%q model=%q channel_id=%d channel_type=%d",
					pinned.Generation.Number,
					previousPlugin,
					candidate.Plugin.Meta.Key,
					modelName,
					channel.Id,
					channel.Type,
				)
			}
		}
	}
	common.SetContextKey(c, constant.ContextKeyChannelId, channel.Id)
	common.SetContextKey(c, constant.ContextKeyChannelName, channel.Name)
	common.SetContextKey(c, constant.ContextKeyChannelType, channel.Type)
	common.SetContextKey(c, constant.ContextKeyChannelCreateTime, channel.CreatedTime)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, channel.GetSetting())
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, channel.GetOtherSettings())
	switch channel.Type {
	case constant.ChannelTypeTaskPlugin:
		c.Set("task_plugin_key", channel.GetSetting().TaskPluginKey)
	case constant.ChannelTypeNewAPI:
		// The bound plugin verified above executes; ordinary requests through
		// the same gateway channel carry no pinned plugin.
		if executing := c.GetString("expected_task_plugin_key"); executing != "" {
			c.Set("task_plugin_key", executing)
		}
	}
	logTaskPluginChannelDecision(c, channel, modelName, "channel_selected", "")
	paramOverride := channel.GetParamOverride()
	headerOverride := channel.GetHeaderOverride()
	estimateOnly := service.GetGenerationQuoteRouting(c) != nil
	if !estimateOnly {
		if mergedParam, applied := service.ApplyChannelAffinityOverrideTemplate(c, paramOverride); applied {
			paramOverride = mergedParam
		}
	}
	common.SetContextKey(c, constant.ContextKeyChannelParamOverride, paramOverride)
	common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, headerOverride)
	if nil != channel.OpenAIOrganization && *channel.OpenAIOrganization != "" {
		common.SetContextKey(c, constant.ContextKeyChannelOrganization, *channel.OpenAIOrganization)
	}
	common.SetContextKey(c, constant.ContextKeyChannelAutoBan, channel.GetAutoBan())
	common.SetContextKey(c, constant.ContextKeyChannelModelMapping, channel.GetModelMapping())
	common.SetContextKey(c, constant.ContextKeyChannelStatusCodeMapping, channel.GetStatusCodeMapping())

	if !estimateOnly {
		key, index, newAPIError := channel.GetNextEnabledKey()
		if newAPIError != nil {
			return newAPIError
		}
		common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, channel.ChannelInfo.IsMultiKey)
		if channel.ChannelInfo.IsMultiKey {
			common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, index)
		}
		common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	}
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, channel.GetBaseURL())

	common.SetContextKey(c, constant.ContextKeySystemPromptOverride, false)

	// TODO: api_version统一
	switch channel.Type {
	case constant.ChannelTypeAzure:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeVertexAi:
		c.Set("region", channel.Other)
	case constant.ChannelTypeXunfei:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeGemini:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeAli:
		c.Set("plugin", channel.Other)
	case constant.ChannelCloudflare:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeMokaAI:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeCoze:
		c.Set("bot_id", channel.Other)
	}
	return nil
}

// extractModelNameFromGeminiPath 从 Gemini API URL 路径中提取模型名
// 输入格式: /v1beta/models/gemini-2.0-flash:generateContent
// 输出: gemini-2.0-flash
func extractModelNameFromGeminiPath(path string) string {
	modelName, _, ok := relaycommon.ValidateGeminiModelPath(path)
	if !ok {
		return ""
	}
	return modelName
}
