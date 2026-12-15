package mcpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
)

func wrapDispatchResponse(res *dispatchResult, err error) (map[string]any, *toolFailure) {
	if err != nil {
		return nil, &toolFailure{
			Code:    "dispatch_error",
			Status:  http.StatusInternalServerError,
			Message: err.Error(),
		}
	}
	if res == nil {
		return nil, &toolFailure{
			Code:    "empty_response",
			Status:  http.StatusInternalServerError,
			Message: "empty downstream response",
		}
	}
	if res.Status >= 400 {
		code := fmt.Sprintf("http_%d", res.Status)
		msg := strings.TrimSpace(string(res.Body))
		if res.JSON != nil {
			if cStr, ok := res.JSON["code"].(string); ok && cStr != "" {
				code = cStr
			}
			for _, k := range []string{"message", "msg", "error_description"} {
				if s, ok := res.JSON[k].(string); ok && strings.TrimSpace(s) != "" {
					msg = s
					break
				}
			}
			if errMap, ok := res.JSON["error"].(map[string]any); ok {
				if cStr, ok := errMap["code"].(string); ok && cStr != "" {
					code = cStr
				}
				if s, ok := errMap["message"].(string); ok && strings.TrimSpace(s) != "" {
					msg = s
				}
			}
		}
		if msg == "" {
			msg = http.StatusText(res.Status)
		}
		return nil, &toolFailure{
			Code:    code,
			Status:  res.Status,
			Message: msg,
			Details: res.JSON,
		}
	}
	if res.JSON != nil {
		out := make(map[string]any, len(res.JSON)+1)
		for k, v := range res.JSON {
			out[k] = v
		}
		if _, hasOK := out["success"]; !hasOK {
			out["success"] = true
		}
		return out, nil
	}
	return map[string]any{
		"success": true,
		"raw":     string(res.Body),
	}, nil
}

func handleAccountInfo(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	hasProfile := slices.Contains(verified.Scopes, "profile:read")
	hasWallet := slices.Contains(verified.Scopes, "wallet:read")
	if !hasProfile && !hasWallet {
		return nil, &toolFailure{
			Code:    "insufficient_scope",
			Status:  http.StatusForbidden,
			Message: "Requires profile:read or wallet:read scope.",
			Details: map[string]any{"required_scopes": []string{"profile:read", "wallet:read"}},
		}
	}

	user, err := model.GetUserById(verified.User.Id, false)
	if err != nil {
		return nil, &toolFailure{Code: "user_lookup_failed", Status: http.StatusInternalServerError, Message: "Failed to load user record."}
	}

	out := map[string]any{
		"success": true,
		"pricing_unit": map[string]any{
			"credits_per_usd":      10,
			"raw_quota_per_credit": QuotaPerCredit,
		},
	}

	if hasProfile {
		out["profile"] = map[string]any{
			"id":           user.Id,
			"username":     user.Username,
			"display_name": user.DisplayName,
			"group":        user.Group,
			"role":         user.Role,
		}
	}

	if hasWallet {
		out["wallet"] = map[string]any{
			"raw_quota":    user.Quota,
			"credits":      creditsFromQuota(int64(user.Quota)),
			"usd":          usdFromQuota(int64(user.Quota)),
			"used_quota":   user.UsedQuota,
			"used_credits": creditsFromQuota(int64(user.UsedQuota)),
		}
		if includeSubs, ok := boolArg(args, "include_subscriptions"); ok && includeSubs {
			subRes, subErr := dispatchRequest(ctx, http.MethodGet, "/internal/account/subscription", nil, nil, injectGrantUserContext(verified, false))
			if subErr == nil && subRes != nil && subRes.Status < 400 && subRes.JSON != nil {
				out["subscription"] = subRes.JSON["data"]
			}
		}
	}

	grant, gErr := model.GetOmnimuxOAuthGrantByID(verified.Grant.GrantID)
	if gErr != nil {
		grant = verified.Grant
	}
	todayUTC := time.Now().UTC().Format("2006-01-02")
	spentToday := grant.DailySpentQuota
	if grant.DailySpentDayUTC != todayUTC {
		spentToday = 0
	}
	dailyRemain := max(int64(0), grant.MaxDailyQuota-spentToday)

	out["grant"] = map[string]any{
		"grant_id":                grant.GrantID,
		"scopes":                  verified.Scopes,
		"bound_token_id":          grant.BoundAPITokenID,
		"max_single_raw_quota":    grant.MaxSingleQuota,
		"max_single_credits":      creditsFromQuota(grant.MaxSingleQuota),
		"max_daily_raw_quota":     grant.MaxDailyQuota,
		"max_daily_credits":       creditsFromQuota(grant.MaxDailyQuota),
		"daily_spent_raw_quota":   spentToday,
		"daily_spent_credits":     creditsFromQuota(spentToday),
		"daily_remaining_credits": creditsFromQuota(dailyRemain),
	}
	return out, nil
}

func handleUsageLogs(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	page := 1
	if p, ok := intArg(args, "page"); ok && p > 0 {
		page = p
	}
	pageSize := 20
	if ps, ok := intArg(args, "page_size"); ok && ps > 0 {
		pageSize = min(ps, 50)
	}
	q := url.Values{}
	q.Set("p", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	if tVal, ok := intArg(args, "type"); ok && tVal > 0 {
		q.Set("type", strconv.Itoa(tVal))
	}
	if modelName := stringArg(args, "model_name"); modelName != "" {
		q.Set("model_name", modelName)
	}
	if startTS, ok := intArg(args, "start_timestamp"); ok && startTS > 0 {
		q.Set("start_timestamp", strconv.Itoa(startTS))
	}
	if endTS, ok := intArg(args, "end_timestamp"); ok && endTS > 0 {
		q.Set("end_timestamp", strconv.Itoa(endTS))
	}

	res, err := dispatchRequest(ctx, http.MethodGet, buildQueryPath("/internal/account/logs", q), nil, nil, injectGrantUserContext(verified, false))
	return wrapDispatchResponse(res, err)
}

func handleModelsList(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	res, err := dispatchRequest(ctx, http.MethodGet, "/internal/pricing", nil, nil, injectGrantUserContext(verified, false))
	wrapped, failure := wrapDispatchResponse(res, err)
	if failure != nil {
		return nil, failure
	}

	typeFilter := strings.ToLower(stringArg(args, "type"))
	if typeFilter == "" {
		typeFilter = "all"
	}
	searchFilter := strings.ToLower(stringArg(args, "search"))
	groupFilter := stringArg(args, "group")
	limit := 50
	if lVal, ok := intArg(args, "limit"); ok && lVal > 0 {
		limit = min(lVal, 200)
	}

	var tokenLimits map[string]bool
	tokenLimited := false
	if verified.Grant.BoundAPITokenID > 0 {
		if tok, tErr := model.GetTokenByIds(verified.Grant.BoundAPITokenID, verified.User.Id); tErr == nil && tok != nil && tok.ModelLimitsEnabled {
			tokenLimited = true
			tokenLimits = tok.GetModelLimitsMap()
		}
	}

	rawRows, _ := wrapped["data"].([]any)
	filtered := make([]map[string]any, 0, min(limit, len(rawRows)))
	totalMatched := 0

	for _, entry := range rawRows {
		row, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		name, _ := row["model_name"].(string)
		if tokenLimited && !tokenLimits[name] {
			continue
		}
		if searchFilter != "" {
			brandName, _ := row["brand_name"].(string)
			brandID, _ := row["brand_id"].(string)
			if !strings.Contains(strings.ToLower(name), searchFilter) &&
				!strings.Contains(strings.ToLower(brandName), searchFilter) &&
				!strings.Contains(strings.ToLower(brandID), searchFilter) {
				continue
			}
		}
		if groupFilter != "" {
			groups, _ := row["enable_groups"].([]any)
			matchedGroup := false
			for _, g := range groups {
				if gs, ok := g.(string); ok && gs == groupFilter {
					matchedGroup = true
					break
				}
			}
			if !matchedGroup {
				continue
			}
		}
		if typeFilter != "all" && !matchesModelTypeFilter(row, typeFilter) {
			continue
		}
		totalMatched++
		if len(filtered) >= limit {
			continue
		}
		summary := map[string]any{
			"model_name":               name,
			"display_name":             row["display_name"],
			"brand_id":                 row["brand_id"],
			"brand_name":               row["brand_name"],
			"default_group":            row["default_group"],
			"enable_groups":            row["enable_groups"],
			"supported_endpoint_types": row["supported_endpoint_types"],
			"billing_quote":            row["billing_quote"],
		}
		if contract, ok := row["contract"].(map[string]any); ok {
			summary["contract_modality"] = contract["modality"]
		}
		filtered = append(filtered, summary)
	}

	return map[string]any{
		"success":       true,
		"total_matched": totalMatched,
		"returned":      len(filtered),
		"usable_group":  wrapped["usable_group"],
		"group_ratio":   wrapped["group_ratio"],
		"models":        filtered,
	}, nil
}

func matchesModelTypeFilter(row map[string]any, filter string) bool {
	if contract, ok := row["contract"].(map[string]any); ok {
		if mod, ok := contract["modality"].(string); ok && strings.EqualFold(mod, filter) {
			return true
		}
	}
	endpoints, _ := row["supported_endpoint_types"].([]any)
	for _, ep := range endpoints {
		s, ok := ep.(string)
		if !ok {
			continue
		}
		lower := strings.ToLower(s)
		switch filter {
		case "text":
			if strings.Contains(lower, "openai") || strings.Contains(lower, "anthropic") || strings.Contains(lower, "gemini") || strings.Contains(lower, "response") {
				return true
			}
		case "image":
			if strings.Contains(lower, "image") || strings.Contains(lower, "midjourney") {
				return true
			}
		case "video":
			if strings.Contains(lower, "video") || strings.Contains(lower, "sora") || strings.Contains(lower, "kling") || strings.Contains(lower, "vidu") || strings.Contains(lower, "runway") || strings.Contains(lower, "jimeng") {
				return true
			}
		case "audio":
			if strings.Contains(lower, "audio") || strings.Contains(lower, "suno") {
				return true
			}
		case "embedding":
			if strings.Contains(lower, "embed") || strings.Contains(lower, "rerank") {
				return true
			}
		}
	}
	return false
}

func handleEstimateCost(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	action := strings.ToLower(stringArg(args, "action"))
	if action == "" {
		return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "action is required"}
	}
	nVal, _ := intArg(args, "n")
	durVal, _ := intArg(args, "duration_sec")
	maxTok, _ := intArg(args, "max_tokens")
	asrVal, _ := boolArg(args, "asr_fallback")

	resolution := stringArg(args, "resolution")
	if resolution == "" {
		resolution = stringArg(args, "size")
	}
	estReq := costEstimateRequest{
		Action:         action,
		Model:          stringArg(args, "model"),
		Group:          stringArg(args, "group"),
		Resolution:     resolution,
		DurationSec:    durVal,
		N:              nVal,
		MaxTokens:      maxTok,
		ResearchAction: stringArg(args, "research_action"),
		URL:            stringArg(args, "url"),
		Platform:       stringArg(args, "platform"),
		Query:          stringArg(args, "query"),
		Handle:         stringArg(args, "handle"),
		ASRFallback:    asrVal,
	}
	est, fErr := estimateActionQuota(ctx, verified, estReq)
	if fErr != nil {
		return nil, fErr
	}

	paramsHash := estReq.billingParamsHash()
	estToken, expiresAt, err := issueEstimateToken(verified, estimatePayload{
		Action:         action,
		ParamsHash:     paramsHash,
		Model:          est.ModelName,
		Group:          est.Group,
		EstimatedQuota: est.EstimatedQuota,
		PricingBasis:   est.PricingBasis,
	})
	if err != nil {
		return nil, &toolFailure{Code: "estimate_token_failed", Status: http.StatusInternalServerError, Message: "failed to issue estimate_token"}
	}

	user, err := model.GetUserById(verified.User.Id, false)
	currentQuota := int64(0)
	if err == nil && user != nil {
		currentQuota = int64(user.Quota)
	}
	walletOK := currentQuota >= est.EstimatedQuota
	shortfall := max(int64(0), est.EstimatedQuota-currentQuota)

	grant, gErr := model.GetOmnimuxOAuthGrantByID(verified.Grant.GrantID)
	if gErr != nil {
		grant = verified.Grant
	}
	todayUTC := time.Now().UTC().Format("2006-01-02")
	spentToday := grant.DailySpentQuota
	if grant.DailySpentDayUTC != todayUTC {
		spentToday = 0
	}
	grantCapOK := est.EstimatedQuota == 0 || (grant.MaxSingleQuota > 0 && grant.MaxDailyQuota > 0 && est.EstimatedQuota <= grant.MaxSingleQuota && est.EstimatedQuota <= grant.MaxDailyQuota-spentToday)

	out := map[string]any{
		"success":               true,
		"estimate_token":        estToken,
		"estimate_expires_at":   expiresAt.UTC().Format(time.RFC3339),
		"action":                action,
		"params_hash":           paramsHash,
		"model":                 est.ModelName,
		"group":                 est.Group,
		"pricing_basis":         est.PricingBasis,
		"estimated_raw_quota":   est.EstimatedQuota,
		"estimated_credits":     creditsFromQuota(est.EstimatedQuota),
		"estimated_usd":         est.EstimatedUSD,
		"wallet_sufficient":     walletOK,
		"current_credits":       creditsFromQuota(currentQuota),
		"shortfall_credits":     creditsFromQuota(shortfall),
		"grant_cap_ok":          grantCapOK,
		"grant_single_limit":    creditsFromQuota(grant.MaxSingleQuota),
		"grant_daily_remaining": creditsFromQuota(max(int64(0), grant.MaxDailyQuota-spentToday)),
	}
	if len(est.Details) > 0 {
		out["details"] = est.Details
	}
	return out, nil
}

func handleTaskGet(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	kind := strings.ToLower(stringArg(args, "kind"))
	id := stringArg(args, "id")
	if kind == "" || id == "" {
		return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "kind and id are required"}
	}

	var videoSlotTok *model.Token
	if kind == "video_task" {
		tok, tErr := validateTokenSlotBridge(verified.User.Id, verified.Grant.BoundAPITokenID, verified.User.Group, "")
		if tErr != nil {
			return nil, tErr
		}
		videoSlotTok = tok
	}

	if cached, hit := getCachedTask(verified.User.Id, kind, id); hit {
		cloned := make(map[string]any, len(cached)+1)
		for k, v := range cached {
			cloned[k] = v
		}
		cloned["cached"] = true
		return cloned, nil
	}

	var (
		res *dispatchResult
		err error
	)
	switch kind {
	case "influencer_task":
		res, err = dispatchRequest(ctx, http.MethodGet, "/api/influencer/v1/tasks/"+url.PathEscape(id), nil, nil, injectGrantUserContext(verified, true))
	case "influencer_request":
		res, err = dispatchRequest(ctx, http.MethodGet, "/api/influencer/v1/requests/"+url.PathEscape(id), nil, nil, injectGrantUserContext(verified, true))
	case "video_task":
		res, err = dispatchRequest(ctx, http.MethodGet, "/v1/video/generations/"+url.PathEscape(id), nil, nil, injectRelayTokenContext(verified, videoSlotTok, ""))
	case "social_post":
		q := url.Values{}
		p := stringArg(args, "provider")
		if p == "" {
			p = "tiktok_direct"
		}
		q.Set("provider", p)
		if ref, hasRef := boolArg(args, "refresh"); hasRef {
			if ref {
				q.Set("refresh", "1")
			} else {
				q.Set("refresh", "0")
			}
		}
		res, err = dispatchRequest(ctx, http.MethodGet, buildQueryPath("/api/social/v1/posts/"+url.PathEscape(id), q), nil, nil, injectGrantUserContext(verified, false))
	default:
		return nil, &toolFailure{Code: "invalid_kind", Status: http.StatusBadRequest, Message: "kind must be one of influencer_task, influencer_request, video_task, social_post"}
	}

	out, failure := wrapDispatchResponse(res, err)
	if failure != nil {
		return nil, failure
	}
	setCachedTask(verified.User.Id, kind, id, out)
	return out, nil
}
