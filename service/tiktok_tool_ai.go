package service

import (
	"context"
	"strings"
	"time"
)

const (
	tiktokToolAIModelEnv     = "TIKTOK_TOOL_AI_MODEL"
	tiktokToolAIGroupEnv     = "TIKTOK_TOOL_AI_GROUP"
	TikTokToolAIDefaultGroup = "gemini-4-multimodal"
)

// ResolveTikTokToolAIModels returns the ordered candidate models for TikTok
// transcript AI tasks, defaulting to gemini-4-hydrogen.
func ResolveTikTokToolAIModels() []string {
	return resolveInfluencerPlannerModels(InfluencerMotionPlannerModel, tiktokToolAIModelEnv, influencerPlannerModelEnv)
}

// ResolveTikTokToolAIModel returns the configured primary model for TikTok
// transcript AI tasks, defaulting to gemini-4-hydrogen.
func ResolveTikTokToolAIModel() string {
	return resolveInfluencerPlannerModel(InfluencerMotionPlannerModel, tiktokToolAIModelEnv, influencerPlannerModelEnv)
}

// ResolveTikTokToolAIGroup returns the single configured low-cost group for
// TikTok transcript AI tasks, decoupled from Influencer's private planner group.
func ResolveTikTokToolAIGroup() (string, error) {
	return resolveInfluencerPlannerGroup(TikTokToolAIDefaultGroup, tiktokToolAIGroupEnv)
}

// TikTokToolAIChat executes an internal structured-JSON prompt on the shared
// planner channel transport. Tests replace this variable to avoid upstream calls.
var TikTokToolAIChat = tiktokToolAIChatViaChannel

// StripJSONFence removes markdown code fences around model JSON replies.
func StripJSONFence(text string) string {
	return influencerMotionStripFence(text)
}

func tiktokToolAIChatViaChannel(ctx context.Context, modelName, group, system, userPrompt string, check func(string) error) (string, error) {
	boundedCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	content := []map[string]any{{"type": "text", "text": userPrompt}}
	var exchangeCheck func(influencerPlannerChatResult) error
	if check != nil {
		exchangeCheck = func(exchange influencerPlannerChatResult) error {
			return check(exchange.Text)
		}
	}
	var fallbackModels []string
	trimmedModel := strings.TrimSpace(modelName)
	if configured := ResolveTikTokToolAIModels(); len(configured) > 1 && trimmedModel == configured[0] {
		fallbackModels = configured[1:]
	}
	result, err := influencerPlannerChatViaChannel(boundedCtx, trimmedModel, group, system, content, exchangeCheck, newInfluencerMotionPlanSession(), fallbackModels...)
	return result.Text, err
}
