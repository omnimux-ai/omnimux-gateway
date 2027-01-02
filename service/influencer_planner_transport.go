package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/bytedance/gopkg/util/gopool"
)

type influencerPlannerProtocol string

const (
	influencerPlannerProtocolGeminiNative influencerPlannerProtocol = "gemini_native"
	influencerPlannerProtocolOpenAIChat   influencerPlannerProtocol = "openai_chat"
	influencerPlannerModelEnv                                       = "INFLUENCER_PLANNER_MODEL"
	influencerPlannerGroupEnv                                       = "INFLUENCER_PLANNER_GROUP"
	// fork: pin internal unbilled multimodal planners and tools to a dedicated
	// low-cost group so they never inherit or fall back to general groups'
	// higher-cost channels.
	InfluencerPlannerDefaultModel         = "gemini-4-hydrogen"
	InfluencerPlannerDefaultGroup         = "inf-planner-multimodal"
	influencerPlannerThinkingLevelEnv     = "INFLUENCER_PLANNER_THINKING_LEVEL"
	influencerPlannerDefaultThinkingLevel = "low"
)

func parseInfluencerPlannerModelList(raw string) []string {
	var models []string
	for part := range strings.SplitSeq(raw, ",") {
		modelName := strings.TrimSpace(part)
		if modelName == "" || slices.Contains(models, modelName) {
			continue
		}
		models = append(models, modelName)
	}
	return models
}

func resolveInfluencerPlannerModels(defaultModel string, envKeys ...string) []string {
	for _, envKey := range envKeys {
		if models := parseInfluencerPlannerModelList(os.Getenv(envKey)); len(models) > 0 {
			return models
		}
	}
	return parseInfluencerPlannerModelList(defaultModel)
}

func resolveInfluencerPlannerModel(defaultModel string, envKeys ...string) string {
	if models := resolveInfluencerPlannerModels(defaultModel, envKeys...); len(models) > 0 {
		return models[0]
	}
	return ""
}

func isValidGeminiThinkingLevel(level string) bool {
	switch level {
	case "minimal", "low", "medium", "high", "xhigh":
		return true
	default:
		return false
	}
}

// resolveInfluencerPlannerThinkingLevel resolves the Gemini Native thinking
// level from INFLUENCER_PLANNER_THINKING_LEVEL, accepting an optional bare
// default and comma-separated model=level overrides (e.g. "gemini-helium=high").
// Upstream mapped model IDs take precedence over logical model aliases; invalid
// or unset values fall back to "low".
func resolveInfluencerPlannerThinkingLevel(upstreamModel, logicalModel string) string {
	defaultLevel := influencerPlannerDefaultThinkingLevel
	overrides := make(map[string]string)
	for rawEntry := range strings.SplitSeq(os.Getenv(influencerPlannerThinkingLevelEnv), ",") {
		entry := strings.TrimSpace(rawEntry)
		if entry == "" {
			continue
		}
		if key, val, ok := strings.Cut(entry, "="); ok {
			normKey := strings.ToLower(strings.TrimSpace(key))
			normVal := strings.ToLower(strings.TrimSpace(val))
			if normKey != "" && isValidGeminiThinkingLevel(normVal) {
				overrides[normKey] = normVal
			}
			continue
		}
		normLevel := strings.ToLower(entry)
		if isValidGeminiThinkingLevel(normLevel) {
			defaultLevel = normLevel
		}
	}
	for _, candidate := range []string{upstreamModel, logicalModel} {
		if level, ok := overrides[strings.ToLower(strings.TrimSpace(candidate))]; ok {
			return level
		}
	}
	return defaultLevel
}

func validateInfluencerPlannerGroup(raw string) (string, error) {
	if strings.Contains(raw, ",") {
		return "", errors.New("planner group must be a single group name without commas")
	}
	group := strings.TrimSpace(raw)
	if group == "" {
		return "", errors.New("planner group is empty")
	}
	if strings.EqualFold(group, "auto") {
		return "", errors.New("planner group must not be auto")
	}
	return group, nil
}

var influencerPlannerGroupEnvKeys = []string{
	influencerPlannerGroupEnv,
	influencerMotionPlannerGroupEnv,
	influencerRecreatePlannerGroupEnv,
	influencerObjectSwapPlannerGroupEnv,
	influencerScreenshotAnalyzerGroupEnv,
	tiktokToolAIGroupEnv,
}

func validateInfluencerPlannerGroupEnv(envKey string) (string, bool, error) {
	raw := os.Getenv(envKey)
	if strings.Contains(raw, ",") {
		return "", true, fmt.Errorf("planner group env %s must specify a single group without commas", envKey)
	}
	group := strings.TrimSpace(raw)
	if group == "" {
		return "", false, nil
	}
	if strings.EqualFold(group, "auto") {
		return "", true, fmt.Errorf("planner group env %s must not be auto", envKey)
	}
	return group, true, nil
}

func resolveInfluencerPlannerGroup(defaultGroup string, envKeys ...string) (string, error) {
	for _, envKey := range envKeys {
		group, set, err := validateInfluencerPlannerGroupEnv(envKey)
		if err != nil {
			return "", err
		}
		if set {
			return group, nil
		}
	}
	return validateInfluencerPlannerGroup(defaultGroup)
}

// LogInvalidInfluencerPlannerGroupEnvs inspects all internal planner group env
// vars at startup and logs explicit errors for legacy comma-separated or "auto"
// values without halting unrelated gateway relay traffic.
func LogInvalidInfluencerPlannerGroupEnvs() []error {
	var errs []error
	for _, envKey := range influencerPlannerGroupEnvKeys {
		if _, _, err := validateInfluencerPlannerGroupEnv(envKey); err != nil {
			errs = append(errs, err)
			common.SysError(common.LogText(
				"invalid internal planner group configuration: %v; set a single low-cost group name or unset to use default %q",
				err,
				InfluencerPlannerDefaultGroup,
			))
		}
	}
	return errs
}

func influencerPlannerProtocolForChannel(modelName string, channel *model.Channel) influencerPlannerProtocol {
	if channel != nil && channel.Type == constant.ChannelTypeOpenAI {
		return influencerPlannerProtocolOpenAIChat
	}
	return influencerPlannerProtocolForModel(modelName)
}

func influencerPlannerProtocolForModel(modelName string) influencerPlannerProtocol {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelName)), "gemini-") {
		return influencerPlannerProtocolGeminiNative
	}
	return influencerPlannerProtocolOpenAIChat
}

type influencerPlannerRouteKey struct {
	group    string
	model    string
	priority int64
}

// InfluencerPlannerTrace captures credential-free delivery and usage evidence
// for one internal multimodal planning attempt. Missing Usage stays empty
// rather than zero so billing/audit callers never confuse unknown with free.
type InfluencerPlannerTrace struct {
	Model        string          `json:"model"`
	Group        string          `json:"group"`
	ChannelID    int             `json:"channel_id,omitempty"`
	RequestID    string          `json:"request_id,omitempty"`
	Outcome      string          `json:"outcome"`
	Transport    string          `json:"transport,omitempty"`
	Media        []string        `json:"media,omitempty"`
	Usage        json.RawMessage `json:"usage,omitempty"`
	FinishReason string          `json:"finish_reason,omitempty"`
	LatencyMs    int64           `json:"latency_ms,omitempty"`
}

type influencerPlannerExchange struct {
	Text         string
	Model        string
	Group        string
	ChannelID    int
	RequestID    string
	Transport    string
	Usage        json.RawMessage
	FinishReason string
	Outcome      string
	LatencyMs    int64
	Media        []string
}

func (e influencerPlannerExchange) trace() InfluencerPlannerTrace {
	outcome := strings.TrimSpace(e.Outcome)
	if outcome == "" {
		outcome = "unknown"
	}
	return InfluencerPlannerTrace{
		Model:        e.Model,
		Group:        e.Group,
		ChannelID:    e.ChannelID,
		RequestID:    e.RequestID,
		Outcome:      outcome,
		Transport:    e.Transport,
		Media:        slicesCloneStrings(e.Media),
		Usage:        slicesCloneBytes(e.Usage),
		FinishReason: e.FinishReason,
		LatencyMs:    e.LatencyMs,
	}
}

func slicesCloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func slicesCloneBytes(in json.RawMessage) json.RawMessage {
	if len(in) == 0 {
		return nil
	}
	out := make(json.RawMessage, len(in))
	copy(out, in)
	return out
}

// influencerPlannerSession coordinates rejected (group, priority) route keys
// and failed channel IDs, collecting credential-free exchange traces across
// concurrent or sequential planner turns.
type influencerPlannerSession struct {
	mu             sync.RWMutex
	failed         map[influencerPlannerRouteKey]bool
	failedChannels map[int]bool
	exchanges      []influencerPlannerExchange
}

func newInfluencerPlannerSession() *influencerPlannerSession {
	return &influencerPlannerSession{
		failed:         make(map[influencerPlannerRouteKey]bool),
		failedChannels: make(map[int]bool),
	}
}

func (s *influencerPlannerSession) isFailed(key influencerPlannerRouteKey) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.failed[key] {
		return true
	}
	if key.model == "" {
		for k, failed := range s.failed {
			if failed && k.group == key.group && k.priority == key.priority {
				return true
			}
		}
	}
	return false
}

func (s *influencerPlannerSession) markFailed(key influencerPlannerRouteKey) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.failed == nil {
		s.failed = make(map[influencerPlannerRouteKey]bool)
	}
	s.failed[key] = true
	s.mu.Unlock()
}

func (s *influencerPlannerSession) markChannelFailed(channelID int) {
	if s == nil || channelID <= 0 {
		return
	}
	s.mu.Lock()
	if s.failedChannels == nil {
		s.failedChannels = make(map[int]bool)
	}
	s.failedChannels[channelID] = true
	s.mu.Unlock()
}

func (s *influencerPlannerSession) failedChannelIDs() []int {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.failedChannels) == 0 {
		return nil
	}
	ids := make([]int, 0, len(s.failedChannels))
	for id, failed := range s.failedChannels {
		if failed && id > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (s *influencerPlannerSession) failedPriorities(group string) []int64 {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var priorities []int64
	for key, failed := range s.failed {
		if failed && key.group == group {
			priorities = append(priorities, key.priority)
		}
	}
	return priorities
}

func (s *influencerPlannerSession) recordExchange(exchange influencerPlannerExchange) {
	if s == nil || exchange.ChannelID == 0 {
		return
	}
	s.mu.Lock()
	s.exchanges = append(s.exchanges, exchange)
	s.mu.Unlock()
}

func (s *influencerPlannerSession) snapshotTraces() []InfluencerPlannerTrace {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.exchanges) == 0 {
		return nil
	}
	traces := make([]InfluencerPlannerTrace, 0, len(s.exchanges))
	for _, ex := range s.exchanges {
		traces = append(traces, ex.trace())
	}
	return traces
}

type influencerPlannerChannelSelector func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error)

type influencerPlannerDispatchConfig struct {
	Model            string
	FallbackModels   []string
	Group            string
	MaxRoutes        int
	Protocol         influencerPlannerProtocol
	System           string
	Content          []map[string]any
	ResponseMIMEType string
	MaxOutputTokens  int
	Session          *influencerPlannerSession
	SelectChannel    influencerPlannerChannelSelector
	Check            func(influencerPlannerExchange) error
	SkipAutoDisable  bool
	LogPrefix        string
	UserSafeErrors   bool
}

func resolveInfluencerPlannerBaseURL(channel *model.Channel) string {
	baseURL := strings.TrimSpace(channel.GetBaseURL())
	if baseURL == "" {
		baseURL = strings.TrimSpace(constant.GetChannelBaseURL(channel.Type))
	}
	return strings.TrimRight(baseURL, "/")
}

func resolveInfluencerPlannerUpstreamModel(channel *model.Channel, modelName string) string {
	upstreamModel := modelName
	if mappingRaw := strings.TrimSpace(channel.GetModelMapping()); mappingRaw != "" {
		var mapping map[string]string
		if common.UnmarshalJsonStr(mappingRaw, &mapping) == nil {
			if mapped := strings.TrimSpace(mapping[modelName]); mapped != "" {
				upstreamModel = mapped
			}
		}
	}
	return upstreamModel
}

func unwrapInfluencerPlannerURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) && uerr.Err != nil {
		return uerr.Err
	}
	return err
}

func applyInfluencerPlannerHeaderOverrides(req *http.Request, channel *model.Channel, key string) {
	for rawKey, rawVal := range channel.GetHeaderOverride() {
		headerKey := strings.TrimSpace(rawKey)
		if headerKey == "" || headerKey == "*" {
			continue
		}
		lowerKey := strings.ToLower(headerKey)
		if strings.HasPrefix(lowerKey, "re:") || strings.HasPrefix(lowerKey, "regex:") {
			continue
		}
		valStr, ok := rawVal.(string)
		if !ok {
			continue
		}
		trimmedVal := strings.TrimSpace(valStr)
		// Background workers have no inbound client request; ignore client-header passthrough templates.
		if strings.HasPrefix(trimmedVal, "{client_header:") {
			continue
		}
		resolved := strings.ReplaceAll(trimmedVal, "{api_key}", key)
		if resolved == "" {
			continue
		}
		req.Header.Set(headerKey, resolved)
		if strings.EqualFold(headerKey, "Host") {
			req.Host = resolved
		}
	}
}

const influencerPlannerConsecutiveFailureDisableThreshold = 3

var (
	influencerPlannerDisableChannel = DisableChannel
	influencerPlannerRunAsync       = func(fn func()) { gopool.Go(fn) }

	influencerPlannerFailureMu      sync.Mutex
	influencerPlannerFailureStreaks = make(map[int]int)
)

func resetInfluencerPlannerFailureStreak(channelID int) {
	if channelID <= 0 {
		return
	}
	influencerPlannerFailureMu.Lock()
	delete(influencerPlannerFailureStreaks, channelID)
	influencerPlannerFailureMu.Unlock()
}

func resetInfluencerPlannerFailureStreaks() {
	influencerPlannerFailureMu.Lock()
	clear(influencerPlannerFailureStreaks)
	influencerPlannerFailureMu.Unlock()
}

func recordInfluencerPlannerFailureStreak(channelID int) int {
	if channelID <= 0 {
		return 0
	}
	influencerPlannerFailureMu.Lock()
	influencerPlannerFailureStreaks[channelID]++
	count := influencerPlannerFailureStreaks[channelID]
	if count >= influencerPlannerConsecutiveFailureDisableThreshold {
		delete(influencerPlannerFailureStreaks, channelID)
	}
	influencerPlannerFailureMu.Unlock()
	return count
}

func handleInfluencerPlannerAttemptHealth(channel *model.Channel, key string, handOff bool, upstreamErr *types.NewAPIError) {
	if channel == nil || channel.Id <= 0 || upstreamErr == nil || !channel.GetAutoBan() {
		return
	}
	channelErr := *types.NewChannelError(
		channel.Id,
		channel.Type,
		channel.Name,
		channel.ChannelInfo.IsMultiKey,
		key,
		channel.GetAutoBan(),
	)
	if ShouldDisableChannel(upstreamErr) {
		resetInfluencerPlannerFailureStreak(channel.Id)
		reason := upstreamErr.MaskSensitiveErrorWithStatusCode()
		influencerPlannerRunAsync(func() {
			influencerPlannerDisableChannel(channelErr, reason)
		})
		return
	}
	if handOff && common.AutomaticDisableChannelEnabled {
		count := recordInfluencerPlannerFailureStreak(channel.Id)
		if count >= influencerPlannerConsecutiveFailureDisableThreshold {
			reason := fmt.Sprintf("consecutive planner failures (%d): %s", count, upstreamErr.MaskSensitiveErrorWithStatusCode())
			influencerPlannerRunAsync(func() {
				influencerPlannerDisableChannel(channelErr, reason)
			})
		}
	}
}

func influencerPlannerShouldHandOffStatus(statusCode int, raw []byte, protocol influencerPlannerProtocol) bool {
	if statusCode == http.StatusUnauthorized ||
		statusCode == http.StatusPaymentRequired ||
		statusCode == http.StatusForbidden ||
		statusCode == http.StatusNotFound ||
		statusCode == http.StatusTooManyRequests ||
		statusCode >= http.StatusInternalServerError {
		return true
	}
	return protocol == influencerPlannerProtocolGeminiNative && isArgonNativeRejection(statusCode, raw)
}

func isInfluencerPlannerPreSendTransportError(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

func newInfluencerPlannerUpstreamError(statusCode int, raw []byte) *types.NewAPIError {
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 512 {
		msg = msg[:512]
	}
	if msg == "" {
		msg = fmt.Sprintf("upstream returned status %d", statusCode)
	}
	return types.NewOpenAIError(errors.New(msg), types.ErrorCodeBadResponseStatusCode, statusCode)
}

func influencerPlannerHandleHTTPError(
	cfg influencerPlannerDispatchConfig,
	channel *model.Channel,
	protocol influencerPlannerProtocol,
	result influencerPlannerExchange,
	statusCode int,
	raw []byte,
) (influencerPlannerExchange, bool, *types.NewAPIError, error) {
	common.SysError(common.LogText("%s answered status %d on channel %d", cfg.LogPrefix, statusCode, channel.Id))
	handOff := influencerPlannerShouldHandOffStatus(statusCode, raw, protocol)
	result.Outcome = "rejected"
	upstreamErr := newInfluencerPlannerUpstreamError(statusCode, raw)
	var callErr error
	if protocol == influencerPlannerProtocolGeminiNative {
		callErr = plannerTransportError(cfg.UserSafeErrors, "视频分析服务暂不可用，请稍后重试", fmt.Errorf("planner answered status %d on channel %d", statusCode, channel.Id))
	} else {
		callErr = errors.New("视频分析服务暂不可用，请稍后重试")
	}
	return result, handOff, upstreamErr, callErr
}

func influencerPlannerHandleDoError(
	ctx context.Context,
	cfg influencerPlannerDispatchConfig,
	channel *model.Channel,
	sanitizedEndpoint string,
	protocol influencerPlannerProtocol,
	result influencerPlannerExchange,
	err error,
) (influencerPlannerExchange, bool, *types.NewAPIError, error) {
	cause := unwrapInfluencerPlannerURLError(err)
	common.SysError(common.LogText("%s request failed on channel %d (%s): %v", cfg.LogPrefix, channel.Id, sanitizedEndpoint, cause))
	if ctx.Err() != nil {
		return result, false, nil, ctx.Err()
	}
	handOff := isInfluencerPlannerPreSendTransportError(ctx, err)
	var upstreamErr *types.NewAPIError
	if handOff {
		result.Outcome = "not_sent"
		upstreamErr = types.NewError(cause, types.ErrorCodeDoRequestFailed)
	}
	if protocol == influencerPlannerProtocolGeminiNative {
		return result, handOff, upstreamErr, plannerTransportError(cfg.UserSafeErrors, "视频分析服务连接异常，请稍后重试", fmt.Errorf("planner request failed on channel %d: %w", channel.Id, cause))
	}
	return result, handOff, upstreamErr, errors.New("视频分析服务连接异常，请稍后重试")
}

func influencerPlannerDispatch(ctx context.Context, cfg influencerPlannerDispatchConfig) (influencerPlannerExchange, error) {
	candidateModels := parseInfluencerPlannerModelList(cfg.Model)
	for _, fallback := range cfg.FallbackModels {
		for _, part := range parseInfluencerPlannerModelList(fallback) {
			if !slices.Contains(candidateModels, part) {
				candidateModels = append(candidateModels, part)
			}
		}
	}
	result := influencerPlannerExchange{
		Outcome: "not_sent",
	}
	if len(candidateModels) > 0 {
		result.Model = candidateModels[0]
	}
	group, groupErr := validateInfluencerPlannerGroup(cfg.Group)
	if groupErr != nil {
		common.SysError(common.LogText("%s invalid group config: %v", cfg.LogPrefix, groupErr))
		if cfg.UserSafeErrors {
			return result, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
		}
		return result, groupErr
	}
	result.Group = group
	if len(candidateModels) == 0 {
		if cfg.UserSafeErrors {
			return result, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
		}
		return result, errors.New("no planner model is configured")
	}
	if cfg.SelectChannel == nil || cfg.MaxRoutes <= 0 {
		if cfg.UserSafeErrors {
			return result, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
		}
		return result, errors.New("no planner channel is available")
	}

	type modelPriorityKey struct {
		model    string
		priority int64
	}
	var (
		preparedParts      []map[string]any
		preparedPartsReady bool
		lastErr            error
		hasAttemptErr      bool
		attemptsUsed       int
	)
	seenChannelID := make(map[int]bool, cfg.MaxRoutes)
	seenPriority := make(map[modelPriorityKey]bool, cfg.MaxRoutes)
	excludedSet := make(map[int]bool, cfg.MaxRoutes)
	for _, id := range cfg.Session.failedChannelIDs() {
		excludedSet[id] = true
	}
	excludeChannel := func(id int) {
		if id > 0 {
			excludedSet[id] = true
		}
	}
	buildFilters := func() []appdto.ChannelFilter {
		if len(excludedSet) == 0 {
			return nil
		}
		ids := make([]int, 0, len(excludedSet))
		for id := range excludedSet {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return []appdto.ChannelFilter{{
			Kind:              appdto.FilterExcludeChannels,
			ExcludeChannelIDs: ids,
		}}
	}

	for modelIdx, candidateModel := range candidateModels {
		if attemptsUsed >= cfg.MaxRoutes {
			break
		}

		for attemptsUsed < cfg.MaxRoutes {
			// Pass retry=0 with FilterExcludeChannels so removing or auto-disabling
			// a higher-priority channel never skips the next priority tier and allows
			// failing over across channels sharing the same priority.
			channel, selectErr := cfg.SelectChannel(group, candidateModel, 0, buildFilters())
			if selectErr != nil {
				common.SysError(common.LogText("%s selection failed for group %s model %s: %v", cfg.LogPrefix, group, candidateModel, selectErr))
				if !hasAttemptErr {
					if cfg.UserSafeErrors {
						lastErr = errors.New("视频分析服务暂未配置可用线路，请稍后重试")
					} else {
						lastErr = selectErr
					}
				}
				break
			}
			if channel == nil {
				break
			}
			priority := channel.GetPriority()
			if channel.Id > 0 {
				if seenChannelID[channel.Id] || excludedSet[channel.Id] {
					break
				}
				seenChannelID[channel.Id] = true
			} else {
				mpk := modelPriorityKey{model: candidateModel, priority: priority}
				if seenPriority[mpk] {
					break
				}
				seenPriority[mpk] = true
			}
			routeKey := influencerPlannerRouteKey{group: group, model: candidateModel, priority: priority}
			if channel.Id <= 0 && cfg.Session.isFailed(routeKey) {
				break
			}

			attemptProtocol := influencerPlannerProtocolForChannel(candidateModel, channel)
			if modelIdx == 0 && cfg.Protocol != "" && channel.Type != constant.ChannelTypeOpenAI {
				attemptProtocol = cfg.Protocol
			}
			if attemptProtocol == influencerPlannerProtocolGeminiNative && !preparedPartsReady {
				var err error
				preparedParts, err = influencerMotionNativeParts(cfg.Content)
				if err != nil {
					common.SysError(common.LogText("%s failed to build native parts: %v", cfg.LogPrefix, err))
					buildErr := err
					if cfg.UserSafeErrors {
						buildErr = errors.New("视频分析请求构造失败，请重试")
					}
					if modelIdx == 0 {
						return result, buildErr
					}
					if !hasAttemptErr {
						lastErr = buildErr
					}
					break
				}
				preparedPartsReady = true
			} else if attemptProtocol != influencerPlannerProtocolGeminiNative && len(cfg.Content) == 0 {
				emptyErr := errors.New("planner content is empty")
				if cfg.UserSafeErrors {
					emptyErr = errors.New("视频分析请求内容为空，请重试")
				}
				if modelIdx == 0 {
					return result, emptyErr
				}
				if !hasAttemptErr {
					lastErr = emptyErr
				}
				break
			}

			attemptsUsed++
			key, _, keyErr := channel.GetNextEnabledKey()
			if keyErr != nil || key == "" {
				if cfg.UserSafeErrors {
					common.SysError(common.LogText("%s channel %d has no usable key", cfg.LogPrefix, channel.Id))
					lastErr = errors.New("视频分析服务暂未配置可用线路，请稍后重试")
				} else {
					lastErr = errors.New("planner channel has no usable key")
				}
				hasAttemptErr = true
				cfg.Session.markFailed(routeKey)
				cfg.Session.markChannelFailed(channel.Id)
				excludeChannel(channel.Id)
				continue
			}

			started := time.Now()
			var (
				exchange    influencerPlannerExchange
				handOff     bool
				upstreamErr *types.NewAPIError
				callErr     error
			)
			if attemptProtocol == influencerPlannerProtocolGeminiNative {
				exchange, handOff, upstreamErr, callErr = influencerPlannerGeminiNativeGenerate(ctx, cfg, candidateModel, group, channel, key, preparedParts)
			} else {
				exchange, handOff, upstreamErr, callErr = influencerPlannerOpenAIChatGenerate(ctx, cfg, candidateModel, group, channel, key)
			}
			exchange.Model = candidateModel
			exchange.Group = group
			exchange.Transport = string(attemptProtocol)
			exchange.LatencyMs = time.Since(started).Milliseconds()
			if len(exchange.Usage) > 0 {
				if modalities, reported := influencerObservedPromptModalities(exchange.Usage); reported {
					exchange.Media = modalities
				}
			}

			if callErr == nil {
				if cfg.Check != nil {
					if checkErr := cfg.Check(exchange); checkErr != nil {
						if cfg.UserSafeErrors {
							common.SysError(common.LogText("%s reply on channel %d rejected by validator: %v", cfg.LogPrefix, channel.Id, checkErr))
							if errors.Is(checkErr, ErrInfluencerRecreateVideoUnobserved) || errors.Is(checkErr, ErrInfluencerRecreateImageUnobserved) {
								lastErr = checkErr
							} else {
								lastErr = errors.New("视频分析结果不可用，请稍后重试")
							}
						} else {
							common.SysLog(fmt.Sprintf("%s rejected channel %d: %v", cfg.LogPrefix, channel.Id, checkErr))
							lastErr = fmt.Errorf("planner reply on channel %d was unusable: %w", channel.Id, checkErr)
						}
						hasAttemptErr = true
						cfg.Session.recordExchange(exchange)
						result = exchange
						cfg.Session.markFailed(routeKey)
						cfg.Session.markChannelFailed(channel.Id)
						excludeChannel(channel.Id)
						continue
					}
				}
				resetInfluencerPlannerFailureStreak(channel.Id)
				cfg.Session.recordExchange(exchange)
				common.SysLog(common.LogText("%s used channel %d in %s", cfg.LogPrefix, channel.Id, time.Since(started).Round(time.Millisecond)))
				return exchange, nil
			}

			if !cfg.SkipAutoDisable {
				handleInfluencerPlannerAttemptHealth(channel, key, handOff, upstreamErr)
			}
			cfg.Session.recordExchange(exchange)
			result = exchange
			lastErr = callErr
			hasAttemptErr = true
			if !handOff {
				return result, callErr
			}
			cfg.Session.markFailed(routeKey)
			cfg.Session.markChannelFailed(channel.Id)
			excludeChannel(channel.Id)
		}
	}

	if lastErr == nil {
		if cfg.UserSafeErrors {
			lastErr = errors.New("视频分析服务暂未配置可用线路，请稍后重试")
		} else {
			lastErr = errors.New("no planner channel is available")
		}
	}
	return result, lastErr
}

func influencerPlannerGeminiNativeGenerate(
	ctx context.Context,
	cfg influencerPlannerDispatchConfig,
	modelName string,
	group string,
	channel *model.Channel,
	key string,
	parts []map[string]any,
) (influencerPlannerExchange, bool, *types.NewAPIError, error) {
	result := influencerPlannerExchange{
		Model:     modelName,
		Group:     group,
		ChannelID: channel.Id,
		Outcome:   "not_sent",
	}
	baseURL := resolveInfluencerPlannerBaseURL(channel)
	if baseURL == "" || (!strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://")) {
		common.SysError(common.LogText("%s skipping invalid base url on channel %d", cfg.LogPrefix, channel.Id))
		return result, true, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析服务暂未配置可用线路，请稍后重试", errors.New("planner channel has invalid base url"))
	}

	upstreamModel := resolveInfluencerPlannerUpstreamModel(channel, modelName)
	maxTokens := cfg.MaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = influencerMotionPlannerMaxOutputTokens
	}
	thinkingLevel := resolveInfluencerPlannerThinkingLevel(upstreamModel, modelName)
	generationConfig := map[string]any{
		"maxOutputTokens": maxTokens,
		// Keep default thinking effort low inside the queue's time budget while
		// allowing per-model overrides via INFLUENCER_PLANNER_THINKING_LEVEL.
		"thinkingConfig": map[string]any{"thinkingLevel": thinkingLevel},
	}
	if mimeType := strings.TrimSpace(cfg.ResponseMIMEType); mimeType != "" {
		generationConfig["responseMimeType"] = mimeType
	}
	body, err := common.Marshal(map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]any{{"text": cfg.System}}},
		"contents":          []map[string]any{{"role": "user", "parts": parts}},
		"generationConfig":  generationConfig,
	})
	if err != nil {
		return result, false, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析请求构造失败，请稍后重试", err)
	}

	endpoint := baseURL + "/v1beta/models/" + upstreamModel + ":generateContent"
	sanitizedEndpoint := relaycommon.SanitizeURLForLog(endpoint)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		cause := unwrapInfluencerPlannerURLError(err)
		common.SysError(common.LogText("%s failed to build request for channel %d (%s): %v", cfg.LogPrefix, channel.Id, sanitizedEndpoint, cause))
		return result, true, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析服务暂未配置可用线路，请稍后重试", fmt.Errorf("failed to build planner request on channel %d: %w", channel.Id, cause))
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("x-goog-api-key", key)
	req.Header.Set("Content-Type", "application/json")
	applyInfluencerPlannerHeaderOverrides(req, channel, key)

	client, err := GetHttpClientWithProxySettings(channel.GetSetting().Proxy, channel.GetSetting())
	if err != nil {
		common.SysError(common.LogText("%s proxy setup failed on channel %d: %v", cfg.LogPrefix, channel.Id, err))
		return result, true, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析服务暂未配置可用线路，请稍后重试", err)
	}
	// Once dialed, a transport error has an unknown remote state; only pre-send dial errors fail over.
	result.Outcome = "unknown"
	resp, err := client.Do(req)
	if err != nil {
		return influencerPlannerHandleDoError(ctx, cfg, channel, sanitizedEndpoint, influencerPlannerProtocolGeminiNative, result, err)
	}
	defer resp.Body.Close()

	result.RequestID = resp.Header.Get("X-Request-Id")
	limitReader := &io.LimitedReader{R: resp.Body, N: influencerMotionMaxReplyBytes + 1}
	raw, readErr := io.ReadAll(limitReader)
	if readErr != nil {
		common.SysError(common.LogText("%s reply read failed on channel %d: %v", cfg.LogPrefix, channel.Id, readErr))
		if ctx.Err() != nil {
			return result, false, nil, ctx.Err()
		}
		return result, false, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析服务连接中断，请稍后重试", fmt.Errorf("planner reply is unreadable: %w", readErr))
	}
	if limitReader.N <= 0 {
		common.SysError(common.LogText("%s native reply exceeded size limit on channel %d", cfg.LogPrefix, channel.Id))
		return result, false, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析结果过长被截断，请稍后重试", errors.New("planner reply exceeded size limit"))
	}
	if resp.StatusCode != http.StatusOK {
		return influencerPlannerHandleHTTPError(cfg, channel, influencerPlannerProtocolGeminiNative, result, resp.StatusCode, raw)
	}

	reply := influencerPlannerNativeReply(raw)
	result.Outcome = "received"
	if reply.ResponseID != "" {
		result.RequestID = reply.ResponseID
	}
	result.Usage = reply.Usage
	result.FinishReason = reply.FinishReason
	if strings.EqualFold(strings.TrimSpace(reply.FinishReason), "MAX_TOKENS") {
		common.SysError(common.LogText("%s truncated at native MAX_TOKENS on channel %d", cfg.LogPrefix, channel.Id))
		return result, false, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析结果超出长度上限，请稍后重试", errors.New("planner reply exceeded token limit"))
	}
	if reply.Text == "" {
		return result, false, nil, plannerTransportError(cfg.UserSafeErrors, "视频分析结果不可用，请稍后重试", errors.New("planner returned no content"))
	}
	result.Text = reply.Text
	return result, false, nil, nil
}

func plannerTransportError(userSafe bool, safeMsg string, internalErr error) error {
	if userSafe {
		return errors.New(safeMsg)
	}
	return internalErr
}

func influencerPlannerOpenAIChatGenerate(
	ctx context.Context,
	cfg influencerPlannerDispatchConfig,
	modelName string,
	group string,
	channel *model.Channel,
	key string,
) (influencerPlannerExchange, bool, *types.NewAPIError, error) {
	result := influencerPlannerExchange{
		Model:     modelName,
		Group:     group,
		ChannelID: channel.Id,
		Outcome:   "not_sent",
	}
	if len(cfg.Content) == 0 {
		return result, false, nil, errors.New("视频分析请求内容为空，请重试")
	}
	if channel.Type == constant.ChannelTypeAzure {
		common.SysError(common.LogText("%s skipping unsupported azure channel %d", cfg.LogPrefix, channel.Id))
		return result, true, nil, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	for _, block := range cfg.Content {
		if typ, _ := block["type"].(string); typ == "file_uri" {
			common.SysError(common.LogText("%s skipping openai_chat channel %d for file_uri media input", cfg.LogPrefix, channel.Id))
			return result, true, nil, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
		}
	}

	baseURL := resolveInfluencerPlannerBaseURL(channel)
	if baseURL == "" || (!strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://")) {
		common.SysError(common.LogText("%s skipping invalid base url on channel %d", cfg.LogPrefix, channel.Id))
		return result, true, nil, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}

	upstreamModel := resolveInfluencerPlannerUpstreamModel(channel, modelName)
	maxTokens := cfg.MaxOutputTokens
	if maxTokens <= 0 {
		maxTokens = influencerMotionPlannerMaxOutputTokens
	}
	payload := map[string]any{
		"model":                 upstreamModel,
		"stream":                true,
		"stream_options":        map[string]any{"include_usage": true},
		"max_completion_tokens": maxTokens,
		"reasoning_effort":      "low",
		"messages": []map[string]any{
			{"role": "developer", "content": cfg.System},
			{"role": "user", "content": cfg.Content},
		},
	}
	if strings.EqualFold(strings.TrimSpace(cfg.ResponseMIMEType), "application/json") {
		payload["response_format"] = map[string]any{"type": "json_object"}
	}
	body, err := common.Marshal(payload)
	if err != nil {
		return result, false, nil, errors.New("视频分析请求构造失败，请稍后重试")
	}

	var endpoint string
	if strings.HasSuffix(baseURL, "/v1") {
		endpoint = baseURL + "/chat/completions"
	} else {
		endpoint = relaycommon.GetFullRequestURL(baseURL, "/v1/chat/completions", channel.Type)
	}
	sanitizedEndpoint := relaycommon.SanitizeURLForLog(endpoint)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		common.SysError(common.LogText("%s failed to build request for channel %d (%s)", cfg.LogPrefix, channel.Id, sanitizedEndpoint))
		return result, true, nil, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	applyInfluencerPlannerHeaderOverrides(req, channel, key)

	client, err := GetHttpClientWithProxySettings(channel.GetSetting().Proxy, channel.GetSetting())
	if err != nil {
		common.SysError(common.LogText("%s proxy setup failed on channel %d: %v", cfg.LogPrefix, channel.Id, err))
		return result, true, nil, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}

	result.Outcome = "unknown"
	resp, err := client.Do(req)
	if err != nil {
		return influencerPlannerHandleDoError(ctx, cfg, channel, sanitizedEndpoint, influencerPlannerProtocolOpenAIChat, result, err)
	}
	defer resp.Body.Close()

	result.RequestID = resp.Header.Get("X-Request-Id")
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return influencerPlannerHandleHTTPError(cfg, channel, influencerPlannerProtocolOpenAIChat, result, resp.StatusCode, raw)
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") {
		text, usage, finishReason, responseID, readErr := readInfluencerPlannerOpenAISSE(ctx, resp.Body, cfg.LogPrefix, channel.Id)
		if result.RequestID == "" && responseID != "" {
			result.RequestID = responseID
		}
		result.Usage = usage
		result.FinishReason = finishReason
		if readErr != nil {
			return result, false, nil, readErr
		}
		result.Outcome = "received"
		result.Text = text
		return result, false, nil, nil
	}

	text, usage, finishReason, responseID, readErr := readInfluencerPlannerOpenAIJSON(ctx, resp.Body, cfg.LogPrefix, channel.Id)
	if result.RequestID == "" && responseID != "" {
		result.RequestID = responseID
	}
	result.Usage = usage
	result.FinishReason = finishReason
	if readErr != nil {
		return result, false, nil, readErr
	}
	result.Outcome = "received"
	result.Text = text
	return result, false, nil, nil
}

func readInfluencerPlannerOpenAISSE(ctx context.Context, body io.Reader, logPrefix string, channelID int) (string, json.RawMessage, string, string, error) {
	limitReader := &io.LimitedReader{R: body, N: influencerRecreateMaxStreamBytes + 1}
	scanner := bufio.NewScanner(limitReader)
	scanner.Buffer(make([]byte, 64*1024), influencerMotionMaxReplyBytes)

	var text strings.Builder
	sawDone := false
	finishReason := ""
	responseID := ""
	var usage json.RawMessage
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			sawDone = true
			break
		}
		var chunk struct {
			ID      string          `json:"id"`
			Error   json.RawMessage `json:"error"`
			Usage   json.RawMessage `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content any `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if common.UnmarshalJsonStr(payload, &chunk) != nil {
			continue
		}
		if id := strings.TrimSpace(chunk.ID); id != "" && responseID == "" {
			responseID = id
		}
		if len(chunk.Usage) > 0 && string(chunk.Usage) != "null" {
			usage = slicesCloneBytes(chunk.Usage)
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			common.SysError(common.LogText("%s stream error on channel %d", logPrefix, channelID))
			return "", usage, finishReason, responseID, errors.New("视频分析结果不可用，请稍后重试")
		}
		if len(chunk.Choices) > 0 {
			text.WriteString(extractOpenAIMessageText(chunk.Choices[0].Delta.Content))
			if reason := strings.TrimSpace(chunk.Choices[0].FinishReason); reason != "" {
				finishReason = reason
			}
		}
	}
	if limitReader.N <= 0 {
		common.SysError(common.LogText("%s SSE exceeded size limit on channel %d", logPrefix, channelID))
		return "", usage, finishReason, responseID, errors.New("视频分析结果过长被截断，请稍后重试")
	}
	if err := scanner.Err(); err != nil {
		common.SysError(common.LogText("%s SSE read failed on channel %d: %v", logPrefix, channelID, err))
		if ctx.Err() != nil {
			return "", usage, finishReason, responseID, ctx.Err()
		}
		return "", usage, finishReason, responseID, errors.New("视频分析服务连接中断，请稍后重试")
	}
	if finishReason == "length" {
		common.SysError(common.LogText("%s truncated at length limit on channel %d", logPrefix, channelID))
		return "", usage, finishReason, responseID, errors.New("视频分析结果超出长度上限，请稍后重试")
	}
	if !sawDone && finishReason == "" {
		common.SysError(common.LogText("%s SSE closed without completion marker on channel %d", logPrefix, channelID))
		return "", usage, finishReason, responseID, errors.New("视频分析服务连接中断，请稍后重试")
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		common.SysError(common.LogText("%s returned empty SSE content on channel %d", logPrefix, channelID))
		return "", usage, finishReason, responseID, errors.New("视频分析结果不可用，请稍后重试")
	}
	return out, usage, finishReason, responseID, nil
}

func readInfluencerPlannerOpenAIJSON(ctx context.Context, body io.Reader, logPrefix string, channelID int) (string, json.RawMessage, string, string, error) {
	limitReader := &io.LimitedReader{R: body, N: influencerRecreateMaxJSONBytes + 1}
	raw, err := io.ReadAll(limitReader)
	if err != nil {
		common.SysError(common.LogText("%s reply read failed on channel %d: %v", logPrefix, channelID, err))
		if ctx.Err() != nil {
			return "", nil, "", "", ctx.Err()
		}
		return "", nil, "", "", errors.New("视频分析结果不可用，请稍后重试")
	}
	if limitReader.N <= 0 {
		common.SysError(common.LogText("%s JSON reply exceeded size limit on channel %d", logPrefix, channelID))
		return "", nil, "", "", errors.New("视频分析结果过长被截断，请稍后重试")
	}
	var reply struct {
		ID      string          `json:"id"`
		Error   json.RawMessage `json:"error"`
		Usage   json.RawMessage `json:"usage"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := common.Unmarshal(raw, &reply); err != nil {
		common.SysError(common.LogText("%s JSON decode failed on channel %d: %v", logPrefix, channelID, err))
		return "", nil, "", "", errors.New("视频分析结果不可用，请稍后重试")
	}
	responseID := strings.TrimSpace(reply.ID)
	var usage json.RawMessage
	if len(reply.Usage) > 0 && string(reply.Usage) != "null" {
		usage = slicesCloneBytes(reply.Usage)
	}
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		common.SysError(common.LogText("%s JSON returned error on channel %d", logPrefix, channelID))
		return "", usage, "", responseID, errors.New("视频分析结果不可用，请稍后重试")
	}
	if len(reply.Choices) == 0 {
		common.SysError(common.LogText("%s returned zero choices on channel %d", logPrefix, channelID))
		return "", usage, "", responseID, errors.New("视频分析结果不可用，请稍后重试")
	}
	finishReason := strings.TrimSpace(reply.Choices[0].FinishReason)
	if finishReason == "length" {
		common.SysError(common.LogText("%s JSON truncated at length limit on channel %d", logPrefix, channelID))
		return "", usage, finishReason, responseID, errors.New("视频分析结果超出长度上限，请稍后重试")
	}
	out := strings.TrimSpace(extractOpenAIMessageText(reply.Choices[0].Message.Content))
	if out == "" {
		common.SysError(common.LogText("%s returned empty JSON content on channel %d", logPrefix, channelID))
		return "", usage, finishReason, responseID, errors.New("视频分析结果不可用，请稍后重试")
	}
	return out, usage, finishReason, responseID, nil
}
