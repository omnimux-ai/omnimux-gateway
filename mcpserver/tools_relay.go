package mcpserver

import (
	"context"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
	"github.com/QuantumNous/new-api/service"
)

func handleRelayExecute(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure) {
	workingArgs := make(map[string]any, len(args))
	for k, v := range args {
		workingArgs[k] = v
	}

	if draftID := stringArg(args, "draft_id"); draftID != "" {
		draft, fErr := consumeDraft(draftID, verified, "omnimux_relay_execute")
		if fErr != nil {
			return nil, fErr
		}
		for k, v := range draft.Params {
			if _, exists := workingArgs[k]; !exists {
				workingArgs[k] = v
			}
		}
	}

	mode := strings.ToLower(stringArg(workingArgs, "mode"))
	modelName := stringArg(workingArgs, "model")
	if modelName == "" {
		return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "model is required"}
	}

	tok, tErr := validateTokenSlotBridge(verified.User.Id, verified.Grant.BoundAPITokenID, verified.User.Group, modelName)
	if tErr != nil {
		return nil, tErr
	}

	var (
		endpoint       string
		estimateAction string
		reqPayload     = map[string]any{
			"model":  modelName,
			"stream": false,
		}
	)
	requestedGroup := stringArg(workingArgs, "group")
	if requestedGroup != "" {
		reqPayload["group"] = requestedGroup
	}

	switch mode {
	case "chat":
		endpoint = "/v1/chat/completions"
		estimateAction = "relay_chat"
		if rawMsgs := stringArg(workingArgs, "messages_json"); rawMsgs != "" {
			var parsed []any
			if err := common.UnmarshalJsonStr(rawMsgs, &parsed); err != nil || len(parsed) == 0 {
				return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "messages_json must be a non-empty JSON array of chat messages"}
			}
			reqPayload["messages"] = parsed
		} else {
			prompt := stringArg(workingArgs, "prompt")
			if prompt == "" {
				return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "prompt or messages_json is required when mode=chat"}
			}
			var msgs []map[string]any
			if sys := stringArg(workingArgs, "system"); sys != "" {
				msgs = append(msgs, map[string]any{"role": "system", "content": sys})
			}
			msgs = append(msgs, map[string]any{"role": "user", "content": prompt})
			reqPayload["messages"] = msgs
		}
		if maxTok, ok := intArg(workingArgs, "max_tokens"); ok && maxTok > 0 {
			reqPayload["max_tokens"] = maxTok
		}
		if temp, ok := floatArg(workingArgs, "temperature"); ok {
			reqPayload["temperature"] = temp
		}

	case "responses":
		endpoint = "/v1/responses"
		estimateAction = "relay_chat"
		prompt := stringArg(workingArgs, "prompt")
		if prompt == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "prompt is required when mode=responses"}
		}
		reqPayload["input"] = prompt
		if sys := stringArg(workingArgs, "system"); sys != "" {
			reqPayload["instructions"] = sys
		}
		if maxTok, ok := intArg(workingArgs, "max_tokens"); ok && maxTok > 0 {
			reqPayload["max_output_tokens"] = maxTok
		}

	case "image":
		endpoint = "/v1/images/generations"
		estimateAction = "relay_image"
		delete(reqPayload, "stream")
		prompt := stringArg(workingArgs, "prompt")
		if prompt == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "prompt is required when mode=image"}
		}
		reqPayload["prompt"] = prompt
		if nVal, ok := intArg(workingArgs, "n"); ok && nVal > 0 {
			reqPayload["n"] = nVal
		}
		copyStringFields(reqPayload, workingArgs, "size", "aspect_ratio")
		if imgURL := stringArg(workingArgs, "image_url"); imgURL != "" {
			reqPayload["image_url"] = imgURL
		}

	case "video":
		endpoint = "/v1/video/generations"
		estimateAction = "relay_video"
		delete(reqPayload, "stream")
		prompt := stringArg(workingArgs, "prompt")
		if prompt == "" && stringArg(workingArgs, "image_url") == "" {
			return nil, &toolFailure{Code: "invalid_request", Status: http.StatusBadRequest, Message: "prompt or image_url is required when mode=video"}
		}
		if prompt != "" {
			reqPayload["prompt"] = prompt
		}
		if imgURL := stringArg(workingArgs, "image_url"); imgURL != "" {
			reqPayload["image_url"] = imgURL
		}
		copyStringFields(reqPayload, workingArgs, "size", "aspect_ratio")
		if dur, ok := intArg(workingArgs, "duration_sec"); ok && dur > 0 {
			reqPayload["seconds"] = dur
		}

	default:
		return nil, &toolFailure{Code: "invalid_mode", Status: http.StatusBadRequest, Message: "mode must be one of chat, responses, image, video"}
	}

	nVal, _ := intArg(workingArgs, "n")
	durVal, _ := intArg(workingArgs, "duration_sec")
	maxTok, _ := intArg(workingArgs, "max_tokens")
	resolution := stringArg(workingArgs, "size")
	if resolution == "" {
		resolution = stringArg(workingArgs, "resolution")
	}
	estReq := costEstimateRequest{
		Action:      estimateAction,
		Model:       modelName,
		Group:       requestedGroup,
		Resolution:  resolution,
		DurationSec: durVal,
		N:           nVal,
		MaxTokens:   maxTok,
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

	userBefore, uErr := model.GetUserById(verified.User.Id, false)
	quotaBefore := int64(0)
	if uErr == nil && userBefore != nil {
		quotaBefore = int64(userBefore.Quota)
	}
	if est.EstimatedQuota > 0 && quotaBefore < est.EstimatedQuota {
		draftResp, dErr := saveDraftOn402(verified, "omnimux_relay_execute", mode, workingArgs, est.EstimatedQuota, quotaBefore)
		if dErr != nil {
			return nil, dErr
		}
		return draftResp, nil
	}
	if !tok.UnlimitedQuota && est.EstimatedQuota > 0 && int64(tok.RemainQuota) < est.EstimatedQuota {
		return nil, &toolFailure{
			Code:    "bound_token_quota_insufficient",
			Status:  http.StatusPaymentRequired,
			Message: "Bound API token remaining quota is insufficient for this request.",
		}
	}

	resv, sErr := reserveSpendCap(verified.Grant.GrantID, est.EstimatedQuota)
	if sErr != nil {
		return nil, sErr
	}

	res, err := dispatchRequest(ctx, http.MethodPost, endpoint, reqPayload, nil, injectRelayTokenContext(verified, tok, requestedGroup))
	if err != nil || res == nil || res.Status >= 400 {
		resv.refundAll()
		if res != nil && isInsufficientBalanceResponse(res) {
			userNow, _ := model.GetUserById(verified.User.Id, false)
			curr := quotaBefore
			if userNow != nil {
				curr = int64(userNow.Quota)
			}
			draftResp, dErr := saveDraftOn402(verified, "omnimux_relay_execute", mode, workingArgs, est.EstimatedQuota, curr)
			if dErr == nil {
				return draftResp, nil
			}
		}
		return wrapDispatchResponse(res, err)
	}

	if res.HasSettled && res.Settlement != nil {
		if res.Settlement.BillingSource == service.BillingSourceSubscription {
			// Subscription settlement leaves user.Quota unchanged; retain at least
			// the estimated Spend Cap reservation so subscriptions cannot bypass MaxDailyQuota.
			resv.reconcileActual(max(est.EstimatedQuota, int64(res.Settlement.Quota)))
			return wrapDispatchResponse(res, nil)
		}
		resv.reconcileActual(int64(res.Settlement.Quota))
		return wrapDispatchResponse(res, nil)
	}

	// For async submissions (or paths without captured sync settlement), retain the
	// estimated Spend Cap reservation if user.Quota delta is 0 rather than refunding to 0.
	if userAfter, errAfter := model.GetUserById(verified.User.Id, false); errAfter == nil && userAfter != nil {
		delta := quotaBefore - int64(userAfter.Quota)
		if delta > 0 {
			resv.reconcileActual(delta)
			return wrapDispatchResponse(res, nil)
		}
	}
	resv.released = true
	return wrapDispatchResponse(res, nil)
}
