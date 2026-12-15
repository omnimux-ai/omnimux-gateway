package service

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const (
	// InfluencerRecreatePlannerModel and InfluencerRecreatePlannerDefaultGroup
	// identify the internal OpenAI-compatible multimodal model and dedicated
	// low-cost group used for viral video recreation decomposition, image
	// reading, and prompt composition.
	InfluencerRecreatePlannerModel        = "gpt-6.3-astra"
	InfluencerRecreatePlannerDefaultGroup = InfluencerPlannerDefaultGroup
	influencerRecreatePlannerGroupEnv     = "INFLUENCER_RECREATE_PLANNER_GROUP"

	influencerRecreateAnalysisMaxTokens = 16384
	influencerRecreateImageMaxTokens    = 4096
	influencerRecreateComposeMaxTokens  = 8192

	influencerRecreateMaxJSONBytes = influencerMotionMaxReplyBytes
)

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
// OpenAI-compatible multimodal group. Tests replace this hook to stay offline.
var InfluencerRecreateChat = influencerRecreateChatViaChannel

// influencerRecreateSelectChannel picks a candidate channel for the recreate
// planner; tests replace it to verify fail-closed routing without a database.
var influencerRecreateSelectChannel = model.GetRandomSatisfiedChannel

func influencerRecreatePlannerGroup() (string, error) {
	return resolveInfluencerPlannerGroup(InfluencerRecreatePlannerDefaultGroup, influencerRecreatePlannerGroupEnv, influencerPlannerGroupEnv)
}

// influencerRecreateChatViaChannel routes one recreation planner turn strictly
// to gpt-6.3-astra inside the single configured low-cost group via the shared
// multimodal planner transport, never falling back across groups.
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
	var exchangeCheck func(influencerPlannerExchange) error
	if check != nil {
		exchangeCheck = func(ex influencerPlannerExchange) error {
			return check(ex.Text)
		}
	}
	exchange, err := influencerPlannerDispatch(ctx, influencerPlannerDispatchConfig{
		Model:           InfluencerRecreatePlannerModel,
		Group:           group,
		MaxRoutes:       influencerMotionPlannerMaxRoutes,
		Protocol:        influencerPlannerProtocolOpenAIChat,
		System:          system,
		Content:         content,
		MaxOutputTokens: maxOutputTokens,
		Session:         session.ensureTransport(),
		SelectChannel:   influencerRecreateSelectChannel,
		Check:           exchangeCheck,
		LogPrefix:       "influencer recreate planner",
		UserSafeErrors:  true,
	})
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
