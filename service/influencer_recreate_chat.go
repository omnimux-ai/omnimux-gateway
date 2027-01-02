package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	// InfluencerRecreatePlannerModel and InfluencerRecreatePlannerDefaultGroup
	// identify the internal multimodal model and dedicated low-cost group used
	// for viral video recreation decomposition, image reading, and prompt composition.
	InfluencerRecreatePlannerModel        = InfluencerPlannerDefaultModel
	InfluencerRecreatePlannerDefaultGroup = InfluencerPlannerDefaultGroup
	influencerRecreatePlannerModelEnv     = "INFLUENCER_RECREATE_PLANNER_MODEL"
	influencerRecreatePlannerGroupEnv     = "INFLUENCER_RECREATE_PLANNER_GROUP"

	influencerRecreateAnalysisMaxTokens = 16384
	influencerRecreateImageMaxTokens    = 4096
	influencerRecreateComposeMaxTokens  = 8192
	influencerRecreateDirectMaxTokens   = 8192

	influencerRecreateMaxJSONBytes = influencerMotionMaxReplyBytes
)

// ErrInfluencerRecreateVideoUnobserved reports that the planner provider failed
// to confirm VIDEO prompt tokens when a reference clip was supplied.
var ErrInfluencerRecreateVideoUnobserved = errors.New("视频分析未能读取参考视频画面，请稍后重试")

// ErrInfluencerRecreateImageUnobserved reports that the planner provider failed
// to confirm IMAGE prompt tokens when reference images were supplied.
var ErrInfluencerRecreateImageUnobserved = errors.New("图片分析未能读取参考图片画面，请稍后重试")

// influencerRecreateMaxStreamBytes caps raw SSE wire bytes; 16 MiB accommodates
// 16384 streamed completion tokens without silent mid-JSON truncation.
var influencerRecreateMaxStreamBytes int64 = 16 * 1024 * 1024

type influencerRecreateRouteKey = influencerPlannerRouteKey

// influencerRecreatePlanSession remembers group+priority routes rejected in an
// earlier turn so concurrent or later turns skip them without masking identical
// numeric priorities across distinct groups.
type influencerRecreatePlanSession struct {
	mu        sync.Mutex
	transport *influencerPlannerSession
	traces    []InfluencerPlannerTrace
}

func newInfluencerRecreatePlanSession() *influencerRecreatePlanSession {
	return &influencerRecreatePlanSession{transport: newInfluencerPlannerSession()}
}

func (s *influencerRecreatePlanSession) ensureTransport() *influencerPlannerSession {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.transport == nil {
		s.transport = newInfluencerPlannerSession()
	}
	return s.transport
}

func (s *influencerRecreatePlanSession) recordTrace(trace InfluencerPlannerTrace) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.traces = append(s.traces, trace)
}

func (s *influencerRecreatePlanSession) tracesCopy() []InfluencerPlannerTrace {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.traces) == 0 {
		return nil
	}
	out := make([]InfluencerPlannerTrace, len(s.traces))
	copy(out, s.traces)
	return out
}

func (s *influencerRecreatePlanSession) isFailed(key influencerRecreateRouteKey) bool {
	if s == nil {
		return false
	}
	return s.ensureTransport().isFailed(key)
}

func (s *influencerRecreatePlanSession) markFailed(key influencerRecreateRouteKey) {
	if s == nil {
		return
	}
	s.ensureTransport().markFailed(key)
}

// InfluencerRecreateChat sends one recreation planner turn via the configured
// multimodal planner group. Tests replace this hook to stay offline.
var InfluencerRecreateChat = influencerRecreateChatViaChannel

// influencerRecreateSelectChannel picks a candidate channel for the recreate
// planner; tests replace it to verify fail-closed routing without a database.
var influencerRecreateSelectChannel = model.GetRandomSatisfiedChannel

// ResolveInfluencerRecreatePlannerModels returns the ordered candidate models
// for recreation planning, defaulting to gemini-4-hydrogen.
func ResolveInfluencerRecreatePlannerModels() []string {
	return resolveInfluencerPlannerModels(InfluencerRecreatePlannerModel, influencerRecreatePlannerModelEnv, influencerPlannerModelEnv)
}

// ResolveInfluencerRecreatePlannerModel returns the configured primary model
// for recreation planning, defaulting to gemini-4-hydrogen.
func ResolveInfluencerRecreatePlannerModel() string {
	return resolveInfluencerPlannerModel(InfluencerRecreatePlannerModel, influencerRecreatePlannerModelEnv, influencerPlannerModelEnv)
}

func influencerRecreatePlannerGroup() (string, error) {
	return resolveInfluencerPlannerGroup(InfluencerRecreatePlannerDefaultGroup, influencerRecreatePlannerGroupEnv, influencerPlannerGroupEnv)
}

func influencerContentHasFileURI(content []map[string]any) bool {
	for _, block := range content {
		if blockType, _ := block["type"].(string); blockType == "file_uri" {
			return true
		}
	}
	return false
}

// influencerRecreateChatViaChannel routes one recreation planner turn inside the
// single configured low-cost group via the shared multimodal planner transport,
// selecting protocol from the resolved model family and never falling back
// across groups.
func influencerRecreateChatViaChannel(
	ctx context.Context,
	system string,
	content []map[string]any,
	maxOutputTokens int,
	check func(string) error,
	session *influencerRecreatePlanSession,
) (string, error) {
	group, err := influencerRecreatePlannerGroup()
	if err != nil {
		common.SysError(common.LogText("influencer recreate planner invalid group config: %v", err))
		return "", errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	requiredModalities := influencerContentRequiredModalities(content)
	exchangeCheck := func(ex influencerPlannerExchange) error {
		if len(requiredModalities) > 0 {
			obs := influencerPlannerObservedRequiredModalities(ex.Usage, ex.Transport, requiredModalities)
			if !obs.Observed {
				if slices.Contains(obs.Missing, "VIDEO") {
					return ErrInfluencerRecreateVideoUnobserved
				}
				return ErrInfluencerRecreateImageUnobserved
			}
		}
		if check != nil {
			return check(ex.Text)
		}
		return nil
	}
	models := ResolveInfluencerRecreatePlannerModels()
	primaryModel := ""
	var fallbackModels []string
	if len(models) > 0 {
		primaryModel = models[0]
		fallbackModels = models[1:]
	}
	protocol := influencerPlannerProtocolForModel(primaryModel)
	exchange, err := influencerPlannerDispatch(ctx, influencerPlannerDispatchConfig{
		Model:            primaryModel,
		FallbackModels:   fallbackModels,
		Group:            group,
		MaxRoutes:        influencerMotionPlannerMaxRoutes,
		Protocol:         protocol,
		System:           system,
		Content:          content,
		ResponseMIMEType: "application/json",
		MaxOutputTokens:  maxOutputTokens,
		Session:          session.ensureTransport(),
		SelectChannel:    influencerRecreateSelectChannel,
		Check:            exchangeCheck,
		SkipAutoDisable:  influencerContentHasFileURI(content),
		LogPrefix:        "influencer recreate planner",
		UserSafeErrors:   true,
	})
	session.recordTrace(exchange.trace())
	return exchange.Text, err
}

func extractOpenAIMessageText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var out strings.Builder
		for _, item := range v {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			partType, _ := part["type"].(string)
			if partType != "" && partType != "text" && partType != "output_text" {
				continue
			}
			if text, ok := part["text"].(string); ok {
				out.WriteString(text)
			}
		}
		return out.String()
	default:
		return ""
	}
}
