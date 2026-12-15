package mcpserver

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
)

func handleFileUpload(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	action := strings.ToLower(stringArg(args, "action"))
	switch action {
	case "quota":
		if !slices.Contains(verified.Scopes, "files:read") && !slices.Contains(verified.Scopes, "files:write") {
			return nil, &toolFailure{
				Code:    "insufficient_scope",
				Status:  http.StatusForbidden,
				Message: "Requires files:read or files:write scope.",
				Details: map[string]any{"required_scopes": []string{"files:read"}},
			}
		}
		res, err := dispatchRequest(ctx, http.MethodGet, "/api/v1/files/quota", nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	case "from_url":
		payload := map[string]any{
			"file_url": stringArg(args, "file_url"),
		}
		if fn := stringArg(args, "file_name"); fn != "" {
			payload["file_name"] = fn
		}
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/v1/files/upload/url", payload, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	case "presign":
		size, _ := intArg(args, "file_size")
		payload := map[string]any{
			"file_name": stringArg(args, "file_name"),
			"file_size": int64(size),
			"mime_type": stringArg(args, "mime_type"),
		}
		if purpose := stringArg(args, "purpose"); purpose != "" {
			payload["purpose"] = purpose
		}
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/v1/files/upload/presign", payload, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	case "confirm":
		payload := map[string]any{
			"file_id": stringArg(args, "file_id"),
		}
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/v1/files/upload/confirm", payload, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	default:
		return nil, &toolFailure{
			Code:    "invalid_action",
			Status:  http.StatusBadRequest,
			Message: "action must be one of quota, from_url, presign, confirm",
		}
	}
}

func handleResearch(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	workingArgs := make(map[string]any, len(args))
	for k, v := range args {
		workingArgs[k] = v
	}

	if draftID := stringArg(args, "draft_id"); draftID != "" {
		draft, fErr := consumeDraft(draftID, verified, "omnimux_research")
		if fErr != nil {
			return nil, fErr
		}
		for k, v := range draft.Params {
			if _, exists := workingArgs[k]; !exists {
				workingArgs[k] = v
			}
		}
	}

	action := strings.ToLower(stringArg(workingArgs, "action"))
	var endpoint string
	reqPayload := map[string]any{}
	dryRun, _ := boolArg(workingArgs, "dry_run")
	if dryRun {
		reqPayload["dry_run"] = true
	}

	switch action {
	case "transcript":
		endpoint = "/api/research/v1/transcript"
		reqPayload["url"] = stringArg(workingArgs, "url")
		if hs, ok := intArg(workingArgs, "head_sec"); ok && hs > 0 {
			reqPayload["head_sec"] = hs
		}
		if hc, ok := intArg(workingArgs, "head_chars"); ok && hc > 0 {
			reqPayload["head_chars"] = hc
		}
		if lang := stringArg(workingArgs, "lang"); lang != "" {
			reqPayload["lang"] = lang
		}
		if asr, ok := boolArg(workingArgs, "asr_fallback"); ok {
			reqPayload["asr_fallback"] = asr
		}
	case "search":
		endpoint = "/api/research/v1/search"
		reqPayload["platform"] = stringArg(workingArgs, "platform")
		reqPayload["query"] = stringArg(workingArgs, "query")
		if r := stringArg(workingArgs, "range"); r != "" {
			reqPayload["range"] = r
		}
		if s := stringArg(workingArgs, "sort"); s != "" {
			reqPayload["sort"] = s
		}
		if l, ok := intArg(workingArgs, "limit"); ok && l > 0 {
			reqPayload["limit"] = l
		}
	case "channel":
		endpoint = "/api/research/v1/channel"
		reqPayload["platform"] = stringArg(workingArgs, "platform")
		reqPayload["handle"] = stringArg(workingArgs, "handle")
		if l, ok := intArg(workingArgs, "limit"); ok && l > 0 {
			reqPayload["limit"] = l
		}
		if rt, ok := boolArg(workingArgs, "include_retweets"); ok {
			reqPayload["include_retweets"] = rt
		}
	case "comments":
		endpoint = "/api/research/v1/comments"
		reqPayload["url"] = stringArg(workingArgs, "url")
		if l, ok := intArg(workingArgs, "limit"); ok && l > 0 {
			reqPayload["limit"] = l
		}
		if t, ok := intArg(workingArgs, "top"); ok && t > 0 {
			reqPayload["top"] = t
		}
	case "video":
		endpoint = "/api/research/v1/video"
		reqPayload["url"] = stringArg(workingArgs, "url")
		if q := stringArg(workingArgs, "quality"); q != "" {
			reqPayload["quality"] = q
		}
	default:
		return nil, &toolFailure{
			Code:    "invalid_action",
			Status:  http.StatusBadRequest,
			Message: "action must be one of transcript, search, channel, comments, video",
		}
	}

	if dryRun {
		res, err := dispatchRequest(ctx, http.MethodPost, endpoint, reqPayload, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	}

	asr, _ := boolArg(workingArgs, "asr_fallback")
	estReq := costEstimateRequest{
		Action:         "research",
		ResearchAction: action,
		URL:            stringArg(workingArgs, "url"),
		Platform:       stringArg(workingArgs, "platform"),
		Query:          stringArg(workingArgs, "query"),
		Handle:         stringArg(workingArgs, "handle"),
		ASRFallback:    asr,
	}
	est, fErr := estimateActionQuota(ctx, verified, estReq)
	if fErr != nil {
		return nil, fErr
	}

	if estToken := stringArg(workingArgs, "estimate_token"); estToken != "" {
		if _, cErr := consumeEstimateToken(estToken, verified, "research", estReq.billingParamsHash()); cErr != nil {
			return nil, cErr
		}
	}

	if est.EstimatedQuota > 0 {
		user, uErr := model.GetUserById(verified.User.Id, false)
		if uErr == nil && user != nil && int64(user.Quota) < est.EstimatedQuota {
			draftResp, dErr := saveDraftOn402(verified, "omnimux_research", action, workingArgs, est.EstimatedQuota, int64(user.Quota))
			if dErr != nil {
				return nil, dErr
			}
			return draftResp, nil
		}
	}

	resv, sErr := reserveSpendCap(verified.Grant.GrantID, est.EstimatedQuota)
	if sErr != nil {
		return nil, sErr
	}

	res, err := dispatchRequest(ctx, http.MethodPost, endpoint, reqPayload, nil, injectGrantUserContext(verified, false))
	if err != nil || res == nil || res.Status >= 400 {
		resv.refundAll()
		if res != nil && res.Status == http.StatusPaymentRequired && est.EstimatedQuota > 0 {
			user, _ := model.GetUserById(verified.User.Id, false)
			curr := int64(0)
			if user != nil {
				curr = int64(user.Quota)
			}
			draftResp, dErr := saveDraftOn402(verified, "omnimux_research", action, workingArgs, est.EstimatedQuota, curr)
			if dErr == nil {
				return draftResp, nil
			}
		}
		return wrapDispatchResponse(res, err)
	}

	actualQuota := est.EstimatedQuota
	if res.JSON != nil {
		if dataMap, ok := res.JSON["data"].(map[string]any); ok {
			if costUSD, ok := dataMap["cost_usd"].(float64); ok && costUSD >= 0 {
				if q, qErr := quotaFromUSDStrict(costUSD); qErr == nil {
					actualQuota = q
				}
			}
		}
	}
	resv.reconcileActual(actualQuota)
	return wrapDispatchResponse(res, nil)
}
