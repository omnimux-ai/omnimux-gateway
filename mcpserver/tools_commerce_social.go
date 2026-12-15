package mcpserver

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
)

func handleInfluencerAssets(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	kind := strings.ToLower(stringArg(args, "kind"))
	page := 1
	if p, ok := intArg(args, "page"); ok && p > 0 {
		page = p
	}
	pageSize := 20
	if ps, ok := intArg(args, "page_size"); ok && ps > 0 {
		pageSize = min(ps, 100)
	}

	var (
		pathWithQuery string
		cliCtx        bool
	)
	switch kind {
	case "presets":
		q := url.Values{}
		if s := stringArg(args, "source"); s != "" {
			q.Set("source", s)
		}
		if t := stringArg(args, "tier"); t != "" {
			q.Set("tier", t)
		}
		pathWithQuery = buildQueryPath("/api/influencer/presets", q)
	case "styles":
		q := url.Values{}
		if sk := stringArg(args, "style_kind"); sk != "" {
			q.Set("kind", sk)
		}
		pathWithQuery = buildQueryPath("/api/influencer/styles", q)
	case "templates":
		q := url.Values{}
		for _, key := range []string{"slot", "q", "variant", "modality"} {
			if val := stringArg(args, key); val != "" {
				q.Set(key, val)
			}
		}
		q.Set("page", strconv.Itoa(page))
		q.Set("page_size", strconv.Itoa(pageSize))
		pathWithQuery = buildQueryPath("/api/reference-templates", q)
	case "options":
		cliCtx = true
		pathWithQuery = "/api/influencer/v1/options"
	case "characters":
		cliCtx = true
		q := url.Values{}
		q.Set("page", strconv.Itoa(page))
		q.Set("page_size", strconv.Itoa(pageSize))
		pathWithQuery = buildQueryPath("/api/influencer/v1/characters", q)
	case "character":
		taskID := stringArg(args, "task_id")
		if taskID == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "task_id is required when kind=character"}
		}
		cliCtx = true
		pathWithQuery = "/api/influencer/v1/characters/" + url.PathEscape(taskID)
	case "tasks":
		cliCtx = true
		q := url.Values{}
		q.Set("page", strconv.Itoa(page))
		q.Set("page_size", strconv.Itoa(pageSize))
		if fk := stringArg(args, "filter_kind"); fk != "" {
			q.Set("kind", fk)
		}
		if st := stringArg(args, "status"); st != "" {
			q.Set("status", st)
		}
		pathWithQuery = buildQueryPath("/api/influencer/v1/tasks", q)
	default:
		return nil, &toolFailure{Code: "invalid_kind", Status: http.StatusBadRequest, Message: "kind must be one of options, presets, styles, templates, characters, character, tasks"}
	}

	res, err := dispatchRequest(ctx, http.MethodGet, pathWithQuery, nil, nil, injectGrantUserContext(verified, cliCtx))
	return wrapDispatchResponse(res, err)
}

func handleInfluencerCreate(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	workingArgs := make(map[string]any, len(args))
	for k, v := range args {
		workingArgs[k] = v
	}

	if draftID := stringArg(args, "draft_id"); draftID != "" {
		draft, fErr := consumeDraft(draftID, verified, "omnimux_influencer_create")
		if fErr != nil {
			return nil, fErr
		}
		for k, v := range draft.Params {
			if _, exists := workingArgs[k]; !exists {
				workingArgs[k] = v
			}
		}
	}

	kind := strings.ToLower(stringArg(workingArgs, "kind"))
	requestID := stringArg(workingArgs, "request_id")
	if requestID == "" {
		requestID = "mcp_" + common.GetUUID()
	}

	var (
		endpoint       string
		estimateAction string
		bodyPayload    = map[string]any{"request_id": requestID}
	)

	switch kind {
	case "character":
		endpoint = "/api/influencer/v1/characters"
		estimateAction = "influencer_character"
		copyStringFields(bodyPayload, workingArgs, "tier", "brief", "image_url", "model", "model_version", "view_mode", "prompt", "aspect_ratio", "framing", "resolution")
	case "multiview":
		charTaskID := stringArg(workingArgs, "character_task_id")
		if charTaskID == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "character_task_id is required when kind=multiview"}
		}
		endpoint = "/api/influencer/v1/characters/" + url.PathEscape(charTaskID) + "/multiview"
		estimateAction = "influencer_multiview"
	case "styling":
		endpoint = "/api/influencer/v1/styling"
		estimateAction = "influencer_styling"
		copyStringFields(bodyPayload, workingArgs, "model", "model_version", "resolution", "aspect_ratio", "framing", "preset_id", "prompt")
		if subjects := stringSliceArg(workingArgs, "subject_images"); len(subjects) > 0 {
			bodyPayload["subject_images"] = subjects
		}
	case "video":
		endpoint = "/api/influencer/v1/videos"
		estimateAction = "influencer_video"
		copyStringFields(bodyPayload, workingArgs, "mode", "character_task_id", "video_url", "video_task_id", "resolution", "prompt")
		if ar := stringArg(workingArgs, "aspect_ratio"); ar != "" {
			bodyPayload["aspect_ratio"] = ar
		}
		if imgs := stringSliceArg(workingArgs, "image_urls"); len(imgs) > 0 {
			bodyPayload["image_urls"] = imgs
		}
		if dur, ok := intArg(workingArgs, "duration_sec"); ok && dur > 0 {
			bodyPayload["duration_sec"] = dur
		}
	case "upscale":
		endpoint = "/api/influencer/v1/upscales"
		estimateAction = "influencer_upscale"
		copyStringFields(bodyPayload, workingArgs, "media_type", "model", "source_task_id", "image_url", "video_url", "resolution", "output_format", "scene", "enhance_style")
		if imgs := stringSliceArg(workingArgs, "image_urls"); len(imgs) > 0 {
			bodyPayload["image_urls"] = imgs
		}
	default:
		return nil, &toolFailure{Code: "invalid_kind", Status: http.StatusBadRequest, Message: "kind must be one of character, multiview, styling, video, upscale"}
	}

	durVal, _ := intArg(workingArgs, "duration_sec")
	estReq := costEstimateRequest{
		Action:      estimateAction,
		Model:       stringArg(workingArgs, "model"),
		Resolution:  stringArg(workingArgs, "resolution"),
		DurationSec: durVal,
	}
	if estToken := stringArg(workingArgs, "estimate_token"); estToken != "" {
		if _, cErr := consumeEstimateToken(estToken, verified, estimateAction, estReq.billingParamsHash()); cErr != nil {
			return nil, cErr
		}
	}

	est, estErr := estimateActionQuota(ctx, verified, estReq)
	if estErr != nil {
		return nil, estErr
	}

	if est.EstimatedQuota > 0 {
		user, uErr := model.GetUserById(verified.User.Id, false)
		if uErr == nil && user != nil && int64(user.Quota) < est.EstimatedQuota {
			draftResp, dErr := saveDraftOn402(verified, "omnimux_influencer_create", kind, workingArgs, est.EstimatedQuota, int64(user.Quota))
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

	res, err := dispatchRequest(ctx, http.MethodPost, endpoint, bodyPayload, nil, injectGrantUserContext(verified, true))
	if err != nil || res == nil || res.Status >= 400 {
		resv.refundAll()
		if res != nil && isInsufficientBalanceResponse(res) {
			user, _ := model.GetUserById(verified.User.Id, false)
			curr := int64(0)
			if user != nil {
				curr = int64(user.Quota)
			}
			draftResp, dErr := saveDraftOn402(verified, "omnimux_influencer_create", kind, workingArgs, est.EstimatedQuota, curr)
			if dErr == nil {
				return draftResp, nil
			}
		}
		return wrapDispatchResponse(res, err)
	}

	actualQuota := est.EstimatedQuota
	if res.JSON != nil {
		if dataMap, ok := res.JSON["data"].(map[string]any); ok {
			if rawQ, ok := dataMap["raw_quota"].(float64); ok && rawQ > 0 {
				actualQuota = int64(rawQ)
			}
		}
	}
	resv.reconcileActual(actualQuota)
	return wrapDispatchResponse(res, nil)
}

func handleInfluencerAnalyze(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	action := strings.ToLower(stringArg(args, "action"))
	switch action {
	case "inspect_video":
		payload := map[string]any{}
		copyStringFields(payload, args, "mode", "video_url", "video_task_id")
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/influencer/v1/videos/inspect", payload, nil, injectGrantUserContext(verified, true))
		return wrapDispatchResponse(res, err)
	case "analyze":
		payload := map[string]any{}
		copyStringFields(payload, args, "video_url", "prompt", "resolution")
		if imgs := stringSliceArg(args, "image_urls"); len(imgs) > 0 {
			payload["image_urls"] = imgs
		}
		if tags := stringSliceArg(args, "image_tags"); len(tags) > 0 {
			payload["image_tags"] = tags
		}
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/influencer/v1/recreations/analyze", payload, nil, injectGrantUserContext(verified, true))
		return wrapDispatchResponse(res, err)
	case "get_analysis":
		taskID := stringArg(args, "task_id")
		if taskID == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "task_id is required when action=get_analysis"}
		}
		res, err := dispatchRequest(ctx, http.MethodGet, "/api/influencer/v1/recreations/"+url.PathEscape(taskID), nil, nil, injectGrantUserContext(verified, true))
		return wrapDispatchResponse(res, err)
	default:
		return nil, &toolFailure{Code: "invalid_action", Status: http.StatusBadRequest, Message: "action must be one of inspect_video, analyze, get_analysis"}
	}
}

func handleInspiration(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	action := strings.ToLower(stringArg(args, "action"))
	switch action {
	case "categories":
		res, err := dispatchRequest(ctx, http.MethodGet, "/api/inspiration/v1/categories", nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	case "tags":
		res, err := dispatchRequest(ctx, http.MethodGet, "/api/inspiration/v1/tags", nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	case "list":
		q := url.Values{}
		if kw := stringArg(args, "q"); kw != "" {
			q.Set("q", kw)
		}
		if cat := stringArg(args, "category"); cat != "" {
			q.Set("category", cat)
		}
		if p, ok := intArg(args, "page"); ok && p > 0 {
			q.Set("page", strconv.Itoa(p))
		}
		if ps, ok := intArg(args, "page_size"); ok && ps > 0 {
			q.Set("page_size", strconv.Itoa(min(ps, 100)))
		}
		res, err := dispatchRequest(ctx, http.MethodGet, buildQueryPath("/api/inspiration/v1/inspirations", q), nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	case "get":
		id := stringArg(args, "id")
		if id == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "id is required when action=get"}
		}
		res, err := dispatchRequest(ctx, http.MethodGet, "/api/inspiration/v1/inspirations/"+url.PathEscape(id), nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	case "share":
		payload := map[string]any{}
		copyStringFields(payload, args, "source", "id", "expire", "category", "title", "description", "prompt", "model", "media_type", "media_url", "cover_url")
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/inspiration/v1/share", payload, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	default:
		return nil, &toolFailure{Code: "invalid_action", Status: http.StatusBadRequest, Message: "action must be one of list, get, categories, tags, share"}
	}
}

func handleSocialAccounts(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	action := strings.ToLower(stringArg(args, "action"))
	provider := stringArg(args, "provider")
	if provider == "" {
		provider = "tiktok_direct"
	}
	switch action {
	case "list":
		q := url.Values{}
		q.Set("provider", provider)
		res, err := dispatchRequest(ctx, http.MethodGet, buildQueryPath("/api/social/v1/accounts", q), nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	case "creator_info":
		accID := stringArg(args, "account_id")
		if accID == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "account_id is required when action=creator_info"}
		}
		q := url.Values{}
		q.Set("provider", provider)
		res, err := dispatchRequest(ctx, http.MethodGet, buildQueryPath("/api/social/v1/accounts/"+url.PathEscape(accID)+"/creator-info", q), nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)
	default:
		return nil, &toolFailure{Code: "invalid_action", Status: http.StatusBadRequest, Message: "action must be one of list, creator_info"}
	}
}

func handleSocialPost(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	action := strings.ToLower(stringArg(args, "action"))
	provider := stringArg(args, "provider")
	if provider == "" {
		provider = "tiktok_direct"
	}
	switch action {
	case "get":
		postID := stringArg(args, "post_id")
		if postID == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "post_id is required when action=get"}
		}
		q := url.Values{}
		q.Set("provider", provider)
		res, err := dispatchRequest(ctx, http.MethodGet, buildQueryPath("/api/social/v1/posts/"+url.PathEscape(postID), q), nil, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	case "presign_media":
		contentType := stringArg(args, "content_type")
		if contentType == "" {
			mt := strings.ToLower(stringArg(args, "media_type"))
			switch {
			case strings.Contains(mt, "/"):
				contentType = mt
			case mt == "image":
				contentType = "image/jpeg"
			case mt == "video":
				contentType = "video/mp4"
			}
		}
		payload := map[string]any{
			"provider":     provider,
			"file_name":    stringArg(args, "file_name"),
			"content_type": contentType,
		}
		if fs, ok := intArg(args, "file_size"); ok && fs > 0 {
			payload["size_bytes"] = fs
		}
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/social/v1/media/presign", payload, nil, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	case "create":
		confirmed, ok := boolArg(args, "confirm")
		if !ok || !confirmed {
			return nil, &toolFailure{
				Code:    "confirmation_required",
				Status:  http.StatusPreconditionRequired,
				Message: "Creating a social upload/post is an external write. Review target account_ids, content, and media_url, then re-call with confirm=true.",
			}
		}
		rawAccIDs := stringSliceArg(args, "account_ids")
		if len(rawAccIDs) == 0 {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "account_ids must contain at least one connected social account ID"}
		}
		accountIDs := make([]int64, 0, len(rawAccIDs))
		for _, raw := range rawAccIDs {
			idVal, pErr := strconv.ParseInt(raw, 10, 64)
			if pErr != nil || idVal <= 0 {
				return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "account_ids must be positive integer IDs"}
			}
			accountIDs = append(accountIDs, idVal)
		}

		provider := stringArg(args, "provider")
		if provider == "" {
			provider = "tiktok_direct"
		}
		payload := map[string]any{
			"provider":    provider,
			"account_ids": accountIDs,
			"content":     stringArg(args, "content"),
			"publish_now": true,
		}
		copyStringFields(payload, args, "title", "description")
		if isAIGC, ok := boolArg(args, "is_aigc"); ok {
			payload["is_aigc"] = isAIGC
		}
		if mediaURL := stringArg(args, "media_url"); mediaURL != "" {
			mediaType := stringArg(args, "media_type")
			if mediaType == "" {
				mediaType = "video"
			}
			payload["media_items"] = []map[string]any{
				{"url": mediaURL, "type": mediaType},
			}
		}

		var headers map[string]string
		if idem := stringArg(args, "idempotency_key"); idem != "" {
			headers = map[string]string{"Idempotency-Key": idem}
		}
		res, err := dispatchRequest(ctx, http.MethodPost, "/api/social/v1/posts", payload, headers, injectGrantUserContext(verified, false))
		return wrapDispatchResponse(res, err)

	default:
		return nil, &toolFailure{Code: "invalid_action", Status: http.StatusBadRequest, Message: "action must be one of get, presign_media, create"}
	}
}

func copyStringFields(dst map[string]any, src map[string]any, keys ...string) {
	for _, k := range keys {
		if val := stringArg(src, k); val != "" {
			dst[k] = val
		}
	}
}

func isInsufficientBalanceResponse(res *dispatchResult) bool {
	if res == nil {
		return false
	}
	if res.Status == http.StatusPaymentRequired {
		return true
	}
	if res.JSON != nil {
		if code, _ := res.JSON["code"].(string); strings.Contains(strings.ToLower(code), "insufficient") {
			return true
		}
		if errObj, ok := res.JSON["error"].(map[string]any); ok {
			if code, _ := errObj["code"].(string); strings.Contains(strings.ToLower(code), "insufficient_user_quota") {
				return true
			}
		}
	}
	return false
}
