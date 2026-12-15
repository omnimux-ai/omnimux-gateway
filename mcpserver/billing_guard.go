package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

const (
	// QuotaPerCredit converts internal raw quota to user-facing OmniMux credits
	// (1 USD = 500,000 raw quota = 10 credits => 50,000 raw quota = 1 credit).
	QuotaPerCredit int64 = 50_000

	estimateTokenTTL = 10 * time.Minute
	draftTokenTTL    = 24 * time.Hour

	defaultRelayChatEstimateUSD  = 0.02
	defaultRelayImageEstimateUSD = 0.04
	defaultRelayVideoEstimateUSD = 0.25
	defaultInfluencerEstimateUSD = 0.05
)

type toolFailure struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Status  int            `json:"http_status,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

func (f *toolFailure) Error() string {
	if f == nil {
		return ""
	}
	return f.Message
}

func creditsFromQuota(quota int64) float64 {
	return float64(quota) / float64(QuotaPerCredit)
}

func usdFromQuota(quota int64) float64 {
	unit := common.QuotaPerUnit
	if unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) {
		unit = 500_000
	}
	return float64(quota) / unit
}

func quotaFromUSDStrict(usd float64) (int64, error) {
	if math.IsNaN(usd) || math.IsInf(usd, 0) || usd < 0 {
		return 0, fmt.Errorf("invalid USD cost value")
	}
	if usd == 0 {
		return 0, nil
	}
	unit := common.QuotaPerUnit
	if unit <= 0 || math.IsNaN(unit) || math.IsInf(unit, 0) {
		unit = 500_000
	}
	q, err := common.QuotaRoundStrict(usd * unit)
	if err != nil {
		return 0, err
	}
	if q < 0 {
		return 0, fmt.Errorf("negative quota result")
	}
	return int64(q), nil
}

type estimatePayload struct {
	GrantID        string `json:"grant_id"`
	Action         string `json:"action"`
	ParamsHash     string `json:"params_hash"`
	Model          string `json:"model,omitempty"`
	Group          string `json:"group,omitempty"`
	EstimatedQuota int64  `json:"estimated_raw_quota"`
	PricingBasis   string `json:"pricing_basis"`
}

type draftPayload struct {
	GrantID     string         `json:"grant_id"`
	Tool        string         `json:"tool"`
	Action      string         `json:"action,omitempty"`
	Params      map[string]any `json:"params"`
	NeededQuota int64          `json:"needed_raw_quota"`
}

// billingParamsHash computes a deterministic SHA-256 over the normalized
// cost-determining fields so an estimate_token cannot be reused with modified
// model, group, multiplier, duration, resolution, or research target inputs.
func (r costEstimateRequest) billingParamsHash() string {
	canon := map[string]any{
		"action": strings.ToLower(strings.TrimSpace(r.Action)),
	}
	if m := strings.TrimSpace(r.Model); m != "" {
		canon["model"] = m
	}
	if g := strings.TrimSpace(r.Group); g != "" {
		canon["group"] = g
	}
	if res := strings.TrimSpace(r.Resolution); res != "" {
		canon["resolution"] = strings.ToLower(res)
	}
	if r.DurationSec > 0 {
		canon["duration_sec"] = r.DurationSec
	}
	if r.N > 1 {
		canon["n"] = r.N
	}
	if r.MaxTokens > 0 {
		canon["max_tokens"] = r.MaxTokens
	}
	if ra := strings.ToLower(strings.TrimSpace(r.ResearchAction)); ra != "" {
		canon["research_action"] = ra
	}
	if u := strings.TrimSpace(r.URL); u != "" {
		canon["url"] = u
	}
	if p := strings.ToLower(strings.TrimSpace(r.Platform)); p != "" {
		canon["platform"] = p
	}
	if q := strings.TrimSpace(r.Query); q != "" {
		canon["query"] = q
	}
	if h := strings.TrimSpace(r.Handle); h != "" {
		canon["handle"] = h
	}
	if r.ASRFallback {
		canon["asr_fallback"] = true
	}
	raw, err := common.Marshal(canon)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validateTokenSlotBridge(userID, boundTokenID int, userGroup, modelName string) (*model.Token, *toolFailure) {
	if boundTokenID <= 0 {
		return nil, &toolFailure{
			Code:    "bound_token_required",
			Status:  http.StatusForbidden,
			Message: "This OAuth grant has no bound API token slot. Bind an active API token (with no IP allowlist) to this grant before calling omnimux_relay_execute.",
		}
	}
	token, err := model.GetTokenByIds(boundTokenID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, &toolFailure{
				Code:    "bound_token_not_found",
				Status:  http.StatusForbidden,
				Message: "Bound API token does not exist or does not belong to this account.",
			}
		}
		return nil, &toolFailure{
			Code:    "bound_token_unavailable",
			Status:  http.StatusServiceUnavailable,
			Message: "Unable to load bound API token.",
		}
	}
	if token.Status != common.TokenStatusEnabled {
		return nil, &toolFailure{
			Code:    "bound_token_disabled",
			Status:  http.StatusForbidden,
			Message: "Bound API token is disabled or exhausted.",
		}
	}
	now := time.Now().Unix()
	if token.ExpiredTime != -1 && token.ExpiredTime <= now {
		return nil, &toolFailure{
			Code:    "bound_token_expired",
			Status:  http.StatusForbidden,
			Message: "Bound API token has expired.",
		}
	}
	if (token.AllowIps != nil && strings.TrimSpace(*token.AllowIps) != "") || len(token.GetIpLimits()) > 0 {
		return nil, &toolFailure{
			Code:    "token_ip_restricted",
			Status:  http.StatusForbidden,
			Message: "Bound API token has IP allowlist restrictions, which cannot be used over cloud MCP. Bind a dedicated API token with AllowIps empty.",
		}
	}
	if token.Group != "" {
		usable := service.GetUserUsableGroups(userGroup)
		if _, ok := usable[token.Group]; !ok || (!ratio_setting.ContainsGroupRatio(token.Group) && token.Group != "auto") {
			return nil, &toolFailure{
				Code:    "token_group_forbidden",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("Bound API token group %q is not permitted or unavailable for this account.", token.Group),
			}
		}
	}
	if strings.TrimSpace(modelName) != "" && token.ModelLimitsEnabled {
		allowed := token.GetModelLimitsMap()
		if !allowed[strings.TrimSpace(modelName)] {
			return nil, &toolFailure{
				Code:    "token_model_not_allowed",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("Model %q is not permitted by the bound API token model limits.", modelName),
			}
		}
	}
	if !token.UnlimitedQuota && token.RemainQuota <= 0 {
		return nil, &toolFailure{
			Code:    "bound_token_quota_insufficient",
			Status:  http.StatusPaymentRequired,
			Message: "Bound API token remaining quota is exhausted.",
		}
	}
	return token, nil
}

func issueEstimateToken(verified *oauth2as.VerifiedGrant, payload estimatePayload) (string, time.Time, error) {
	if verified == nil || verified.Grant == nil || verified.User == nil {
		return "", time.Time{}, errors.New("verified grant is required")
	}
	payload.GrantID = verified.Grant.GrantID
	encoded, err := common.Marshal(payload)
	if err != nil {
		return "", time.Time{}, err
	}
	expiresAt := time.Now().Add(estimateTokenTTL)
	tok, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeMCPEstimate,
		Provider:  "mcp",
		Intent:    payload.Action,
		UserId:    verified.User.Id,
		SessionId: verified.Grant.GrantID,
		Payload:   string(encoded),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return tok, expiresAt, nil
}

func consumeEstimateToken(token string, verified *oauth2as.VerifiedGrant, action, paramsHash string) (*estimatePayload, *toolFailure) {
	flow, err := model.ConsumeAuthFlow(strings.TrimSpace(token), model.AuthFlowMatch{
		Purpose:   model.AuthFlowPurposeMCPEstimate,
		Provider:  "mcp",
		Intent:    action,
		UserId:    verified.User.Id,
		SessionId: verified.Grant.GrantID,
	})
	if err != nil {
		return nil, &toolFailure{
			Code:    "invalid_estimate_token",
			Status:  http.StatusBadRequest,
			Message: "estimate_token is invalid, expired, already consumed, or belongs to a different grant/action.",
		}
	}
	var payload estimatePayload
	if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
		return nil, &toolFailure{
			Code:    "invalid_estimate_token",
			Status:  http.StatusBadRequest,
			Message: "estimate_token payload is corrupted.",
		}
	}
	if payload.ParamsHash != "" && paramsHash != "" && payload.ParamsHash != paramsHash {
		return nil, &toolFailure{
			Code:    "estimate_params_mismatch",
			Status:  http.StatusConflict,
			Message: "Request parameters differ from the consumed estimate_token; call omnimux_estimate_cost again before executing.",
		}
	}
	return &payload, nil
}

func saveDraftOn402(verified *oauth2as.VerifiedGrant, toolName, action string, params map[string]any, neededQuota, currentQuota int64) (map[string]any, *toolFailure) {
	if verified == nil || verified.Grant == nil || verified.User == nil {
		return nil, &toolFailure{Code: "unauthorized", Status: http.StatusUnauthorized, Message: "authentication required"}
	}
	sanitized := make(map[string]any, len(params))
	for k, v := range params {
		switch k {
		case "draft_id", "estimate_token":
			continue
		}
		sanitized[k] = v
	}
	payload := draftPayload{
		GrantID:     verified.Grant.GrantID,
		Tool:        toolName,
		Action:      action,
		Params:      sanitized,
		NeededQuota: neededQuota,
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return nil, &toolFailure{Code: "internal_error", Status: http.StatusInternalServerError, Message: "failed to encode resume draft"}
	}
	expiresAt := time.Now().Add(draftTokenTTL)
	draftID, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeMCPDraft,
		Provider:  "mcp",
		Intent:    toolName,
		UserId:    verified.User.Id,
		SessionId: verified.Grant.GrantID,
		Payload:   string(encoded),
		ExpiresAt: expiresAt,
	})
	if err != nil {
		return nil, &toolFailure{Code: "internal_error", Status: http.StatusInternalServerError, Message: "failed to store resume draft"}
	}
	shortfall := max(int64(0), neededQuota-currentQuota)
	return map[string]any{
		"success":           false,
		"http_status":       http.StatusPaymentRequired,
		"code":              "insufficient_balance",
		"message":           "Insufficient credit balance. Top up credits and resume with draft_id.",
		"draft_id":          draftID,
		"draft_expires_at":  expiresAt.UTC().Format(time.RFC3339),
		"needed_raw_quota":  neededQuota,
		"needed_credits":    creditsFromQuota(neededQuota),
		"current_raw_quota": currentQuota,
		"current_credits":   creditsFromQuota(currentQuota),
		"shortfall_credits": creditsFromQuota(shortfall),
		"topup_url":         "/wallet",
		"resume_hint":       fmt.Sprintf("After topping up credits, re-call %s with draft_id=%q.", toolName, draftID),
	}, nil
}

func consumeDraft(draftID string, verified *oauth2as.VerifiedGrant, toolName string) (*draftPayload, *toolFailure) {
	flow, err := model.ConsumeAuthFlow(strings.TrimSpace(draftID), model.AuthFlowMatch{
		Purpose:   model.AuthFlowPurposeMCPDraft,
		Provider:  "mcp",
		Intent:    toolName,
		UserId:    verified.User.Id,
		SessionId: verified.Grant.GrantID,
	})
	if err != nil {
		return nil, &toolFailure{
			Code:    "invalid_draft_id",
			Status:  http.StatusBadRequest,
			Message: "draft_id is invalid, expired, already resumed, or belongs to a different grant/tool.",
		}
	}
	var payload draftPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
		return nil, &toolFailure{
			Code:    "invalid_draft_id",
			Status:  http.StatusBadRequest,
			Message: "draft_id payload could not be decoded.",
		}
	}
	return &payload, nil
}

type spendReservation struct {
	grantID     string
	quota       int64
	spentDayUTC string
	released    bool
}

func reserveSpendCap(grantID string, estQuota int64) (*spendReservation, *toolFailure) {
	if estQuota <= 0 {
		return &spendReservation{grantID: grantID, quota: 0, released: true}, nil
	}
	dayUTC, err := model.ReserveOmnimuxOAuthGrantSpend(grantID, estQuota, time.Now())
	if err != nil {
		code := "spend_cap_exceeded"
		msg := err.Error()
		switch {
		case errors.Is(err, model.ErrOAuthGrantSingleQuotaExceeded):
			code = "single_limit_exceeded"
			msg = fmt.Sprintf("Estimated cost (%.4f credits) exceeds this OAuth grant single-request cap.", creditsFromQuota(estQuota))
		case errors.Is(err, model.ErrOAuthGrantDailyQuotaExceeded):
			code = "daily_limit_exceeded"
			msg = fmt.Sprintf("Estimated cost (%.4f credits) exceeds this OAuth grant remaining daily cap.", creditsFromQuota(estQuota))
		case errors.Is(err, model.ErrOAuthGrantRevoked):
			code = "grant_revoked"
		}
		return nil, &toolFailure{
			Code:    code,
			Status:  http.StatusForbidden,
			Message: msg,
			Details: map[string]any{
				"estimated_raw_quota": estQuota,
				"estimated_credits":   creditsFromQuota(estQuota),
			},
		}
	}
	return &spendReservation{
		grantID:     grantID,
		quota:       estQuota,
		spentDayUTC: dayUTC,
	}, nil
}

func (r *spendReservation) refundAll() {
	if r == nil || r.released || r.quota <= 0 {
		return
	}
	r.released = true
	_ = model.RefundOmnimuxOAuthGrantSpend(r.grantID, r.quota, r.spentDayUTC, time.Now())
}

func (r *spendReservation) reconcileActual(actualQuota int64) {
	if r == nil || r.released || r.quota <= 0 {
		return
	}
	r.released = true
	if actualQuota <= 0 {
		_ = model.RefundOmnimuxOAuthGrantSpend(r.grantID, r.quota, r.spentDayUTC, time.Now())
		return
	}
	if actualQuota < r.quota {
		_ = model.RefundOmnimuxOAuthGrantSpend(r.grantID, r.quota-actualQuota, r.spentDayUTC, time.Now())
	} else if actualQuota > r.quota {
		// Best-effort record extra actual spend inside daily cap when post-execution settled higher.
		_, _ = model.ReserveOmnimuxOAuthGrantSpend(r.grantID, actualQuota-r.quota, time.Now())
	}
}

type costEstimateRequest struct {
	Action         string
	Model          string
	Group          string
	Resolution     string
	DurationSec    int
	N              int
	MaxTokens      int
	ResearchAction string
	URL            string
	Platform       string
	Query          string
	Handle         string
	ASRFallback    bool
}

type costEstimateResult struct {
	EstimatedQuota int64
	EstimatedUSD   float64
	PricingBasis   string
	ModelName      string
	Group          string
	FreeModel      bool
	Details        map[string]any
}

func resolveEffectiveGroup(userGroup, requestedGroup string) (string, float64, *toolFailure) {
	group := strings.TrimSpace(requestedGroup)
	if group == "" {
		group = userGroup
	}
	if group == "" {
		group = "default"
	}
	if !service.IsUserSelectableGroup(userGroup, group) {
		usable := service.GetUserUsableGroups(userGroup)
		if _, ok := usable[group]; !ok {
			return "", 0, &toolFailure{
				Code:    "invalid_group",
				Status:  http.StatusForbidden,
				Message: fmt.Sprintf("Group %q is not available for this account.", group),
			}
		}
	}
	ratio := service.GetUserGroupRatio(userGroup, group)
	if ratio < 0 {
		ratio = ratio_setting.GetGroupRatio(group)
	}
	if ratio < 0 {
		ratio = 1.0
	}
	return group, ratio, nil
}

func estimateActionQuota(ctx context.Context, verified *oauth2as.VerifiedGrant, req costEstimateRequest) (*costEstimateResult, *toolFailure) {
	if req.N != 0 && (req.N < 1 || req.N > dto.MaxImageN) {
		return nil, &toolFailure{
			Code:    "invalid_multiplier",
			Status:  http.StatusBadRequest,
			Message: fmt.Sprintf("n must be between 1 and %d", dto.MaxImageN),
		}
	}
	if req.DurationSec != 0 && (req.DurationSec < 1 || req.DurationSec > relaycommon.MaxTaskDurationSeconds) {
		return nil, &toolFailure{
			Code:    "invalid_duration",
			Status:  http.StatusBadRequest,
			Message: fmt.Sprintf("duration_sec must be between 1 and %d", relaycommon.MaxTaskDurationSeconds),
		}
	}

	group, groupRatio, gErr := resolveEffectiveGroup(verified.User.Group, req.Group)
	if gErr != nil {
		return nil, gErr
	}

	if req.Action == "research" {
		return estimateResearchCost(ctx, req, group)
	}

	// Catalog lookup by model name when provided.
	n := req.N
	if n <= 0 {
		n = 1
	}
	dur := req.DurationSec
	if dur <= 0 {
		dur = 5
	}

	pricingList := model.GetCatalogPricing()
	var matched *model.Pricing
	modelName := strings.TrimSpace(req.Model)
	if modelName != "" {
		for i := range pricingList {
			if pricingList[i].ModelName == modelName {
				matched = &pricingList[i]
				break
			}
		}
	}

	var estUSD float64
	basis := "fallback_estimate"
	freeModel := false

	if matched != nil {
		basis = "catalog_pricing"
		if groupRatio == 0 {
			freeModel = true
			estUSD = 0
		} else {
			quote := matched.BillingQuoteForGroups(map[string]float64{group: groupRatio})
			gq, hasGroup := quote.Groups[group]
			switch {
			case hasGroup && gq.UnitUSD != nil:
				unitUSD := *gq.UnitUSD
				switch req.Action {
				case "relay_video", "influencer_video":
					estUSD = unitUSD * float64(dur)
				case "relay_image", "influencer_character", "influencer_multiview", "influencer_styling", "influencer_upscale":
					estUSD = unitUSD * float64(n)
				default:
					estUSD = unitUSD
				}
			case hasGroup && len(gq.Tiers) > 0:
				unitUSD := gq.Tiers[0].UnitUSD
				for _, tier := range gq.Tiers {
					if req.Resolution != "" {
						if resVal, ok := tier.When["resolution"].(string); ok && strings.EqualFold(resVal, req.Resolution) {
							unitUSD = tier.UnitUSD
							break
						}
					}
				}
				if req.Action == "relay_video" || req.Action == "influencer_video" {
					estUSD = unitUSD * float64(dur)
				} else {
					estUSD = unitUSD * float64(n)
				}
			case matched.ModelPrice > 0:
				if req.Action == "relay_image" {
					estUSD = matched.ModelPrice * groupRatio * float64(n)
				} else {
					estUSD = matched.ModelPrice * groupRatio
				}
			case matched.ModelRatio > 0:
				tokens := clampEstimateTokens(req.MaxTokens)
				// Base ModelRatio is relative to $2 / 1M tokens -> USD = ModelRatio * 2.0 * (tokens / 1_000_000) * groupRatio
				compRatio := matched.CompletionRatio
				if compRatio <= 0 {
					compRatio = 1
				}
				estUSD = matched.ModelRatio * compRatio * 2.0 * (float64(tokens) / 1_000_000.0) * groupRatio
			case hasGroup && gq.TokenRates != nil:
				tokens := clampEstimateTokens(req.MaxTokens)
				var inputRate, outputRate float64
				if gq.TokenRates.InputUSDPer1M != nil && *gq.TokenRates.InputUSDPer1M > 0 {
					inputRate = *gq.TokenRates.InputUSDPer1M
				}
				if gq.TokenRates.OutputUSDPer1M != nil && *gq.TokenRates.OutputUSDPer1M > 0 {
					outputRate = *gq.TokenRates.OutputUSDPer1M
				}
				const assumedInputTokens = 1024
				estUSD = (inputRate*float64(assumedInputTokens) + outputRate*float64(tokens)) / 1_000_000.0
				if estUSD > 0 {
					basis = "billing_quote_token_rates"
				}
			}
		}
	}

	if estUSD <= 0 && !freeModel {
		basis = "conservative_floor"
		switch req.Action {
		case "relay_chat":
			estUSD = defaultRelayChatEstimateUSD * groupRatio
		case "relay_image":
			estUSD = defaultRelayImageEstimateUSD * float64(n) * groupRatio
		case "relay_video", "influencer_video":
			durUnits := max(1.0, float64(dur)/5.0)
			estUSD = defaultRelayVideoEstimateUSD * durUnits * groupRatio
		default:
			estUSD = defaultInfluencerEstimateUSD * float64(n) * groupRatio
		}
		if estUSD == 0 && groupRatio == 0 {
			freeModel = true
		}
	}

	estQuota, qErr := quotaFromUSDStrict(estUSD)
	if qErr != nil {
		return nil, &toolFailure{
			Code:    "quota_overflow",
			Status:  http.StatusBadRequest,
			Message: "Estimated quota exceeds safe bounds: " + qErr.Error(),
		}
	}
	if estQuota == 0 && !freeModel {
		estQuota = 1
	}

	return &costEstimateResult{
		EstimatedQuota: estQuota,
		EstimatedUSD:   estUSD,
		PricingBasis:   basis,
		ModelName:      modelName,
		Group:          group,
		FreeModel:      freeModel,
	}, nil
}

func clampEstimateTokens(maxTokens int) int {
	if maxTokens <= 0 {
		return 4096
	}
	if maxTokens > 200000 {
		return 200000
	}
	return maxTokens
}

func estimateResearchCost(ctx context.Context, req costEstimateRequest, group string) (*costEstimateResult, *toolFailure) {
	svc := research.NewService()
	var (
		preview *research.DryRunPreview
		rErr    *research.ResearchError
	)
	switch strings.ToLower(strings.TrimSpace(req.ResearchAction)) {
	case "transcript":
		_, preview, rErr = svc.Transcript(ctx, research.TranscriptRequest{
			URL:         req.URL,
			ASRFallback: req.ASRFallback,
			DryRun:      true,
		}, nil)
	case "search":
		_, preview, rErr = svc.Search(ctx, research.SearchRequest{
			Platform: req.Platform,
			Query:    req.Query,
			DryRun:   true,
		}, nil)
	case "channel":
		_, preview, rErr = svc.Channel(ctx, research.ChannelRequest{
			Platform: req.Platform,
			Handle:   req.Handle,
			DryRun:   true,
		}, nil)
	case "comments":
		_, preview, rErr = svc.Comments(ctx, research.CommentsRequest{
			URL:    req.URL,
			DryRun: true,
		}, nil)
	case "video":
		_, preview, rErr = svc.Video(ctx, research.VideoRequest{
			URL:    req.URL,
			DryRun: true,
		}, nil)
	default:
		return nil, &toolFailure{
			Code:    "invalid_research_action",
			Status:  http.StatusBadRequest,
			Message: "research_action must be one of transcript, search, channel, comments, video",
		}
	}
	if rErr != nil {
		return nil, &toolFailure{
			Code:    rErr.Code,
			Status:  rErr.HTTPStatus,
			Message: rErr.Message,
		}
	}
	if preview == nil {
		return nil, &toolFailure{
			Code:    "research_estimate_unavailable",
			Status:  http.StatusServiceUnavailable,
			Message: "research preview unavailable",
		}
	}
	estQuota, qErr := quotaFromUSDStrict(preview.EstimatedMaxCostUSD)
	if qErr != nil {
		return nil, &toolFailure{
			Code:    "quota_overflow",
			Status:  http.StatusBadRequest,
			Message: "Estimated quota exceeds safe bounds: " + qErr.Error(),
		}
	}
	return &costEstimateResult{
		EstimatedQuota: estQuota,
		EstimatedUSD:   preview.EstimatedMaxCostUSD,
		PricingBasis:   "research_dry_run",
		Group:          group,
		FreeModel:      !preview.RequiresPayment && estQuota == 0,
		Details: map[string]any{
			"planned_channel":  preview.PlannedChannel,
			"requires_payment": preview.RequiresPayment,
			"notes":            preview.Notes,
		},
	}, nil
}
