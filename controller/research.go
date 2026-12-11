package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
)

const maxResearchRequestBodyBytes = 64 << 10

var researchServiceFactory = research.NewService

// ResearchTranscript POST /api/research/v1/transcript
func ResearchTranscript(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var req research.TranscriptRequest
	if !decodeResearchJSON(c, &req) {
		return
	}
	svc := researchServiceFactory()
	charge := makeResearchChargeCallback(c, c.GetInt("id"))
	res, preview, rErr := svc.Transcript(c.Request.Context(), req, charge)
	writeResearchOutcome(c, res, preview, rErr)
}

// ResearchSearch POST /api/research/v1/search
func ResearchSearch(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var req research.SearchRequest
	if !decodeResearchJSON(c, &req) {
		return
	}
	svc := researchServiceFactory()
	charge := makeResearchChargeCallback(c, c.GetInt("id"))
	res, preview, rErr := svc.Search(c.Request.Context(), req, charge)
	writeResearchOutcome(c, res, preview, rErr)
}

// ResearchChannel POST /api/research/v1/channel
func ResearchChannel(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var req research.ChannelRequest
	if !decodeResearchJSON(c, &req) {
		return
	}
	svc := researchServiceFactory()
	charge := makeResearchChargeCallback(c, c.GetInt("id"))
	res, preview, rErr := svc.Channel(c.Request.Context(), req, charge)
	writeResearchOutcome(c, res, preview, rErr)
}

// ResearchComments POST /api/research/v1/comments
func ResearchComments(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var req research.CommentsRequest
	if !decodeResearchJSON(c, &req) {
		return
	}
	svc := researchServiceFactory()
	charge := makeResearchChargeCallback(c, c.GetInt("id"))
	res, preview, rErr := svc.Comments(c.Request.Context(), req, charge)
	writeResearchOutcome(c, res, preview, rErr)
}

func decodeResearchJSON(c *gin.Context, dst any) bool {
	if err := common.DecodeJson(io.LimitReader(c.Request.Body, maxResearchRequestBodyBytes), dst); err != nil {
		writeResearchError(c, &research.ResearchError{
			Code:       research.ErrCodeInvalidRequest,
			HTTPStatus: http.StatusBadRequest,
			Message:    "invalid JSON request body",
			Retryable:  false,
		})
		return false
	}
	return true
}

func writeResearchOutcome(c *gin.Context, data any, preview *research.DryRunPreview, rErr *research.ResearchError) {
	if rErr != nil {
		writeResearchError(c, rErr)
		return
	}
	if preview != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": preview})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

func writeResearchError(c *gin.Context, rErr *research.ResearchError) {
	if rErr == nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success":   false,
			"code":      research.ErrCodeUpstreamUnavailable,
			"message":   "research request failed",
			"retryable": false,
		})
		return
	}
	if rErr.RetryAfterSec > 0 {
		c.Header("Retry-After", strconv.Itoa(rErr.RetryAfterSec))
	}
	payload := gin.H{
		"success":   false,
		"code":      rErr.Code,
		"message":   research.SanitizeText(rErr.Message),
		"retryable": rErr.Retryable,
	}
	if rErr.RetryAfterSec > 0 {
		payload["retry_after_sec"] = rErr.RetryAfterSec
	}
	c.JSON(rErr.HTTPStatus, payload)
}

func makeResearchChargeCallback(c *gin.Context, userID int) research.ChargeCallback {
	chargeSeq := 0
	return func(_ context.Context, modelLabel string, estimatedUSD float64) (research.ChargeCommitFunc, research.ChargeRefundFunc, error) {
		if estimatedUSD <= 0 {
			return func(float64) error { return nil }, func() {}, nil
		}
		if userID <= 0 {
			return nil, nil, &research.ResearchError{
				Code:       research.ErrCodeInsufficientBalance,
				HTTPStatus: http.StatusUnauthorized,
				Message:    "user authentication required",
				Retryable:  false,
			}
		}

		chargeSeq++
		sessionReqID := strings.TrimSpace(c.GetString(common.RequestIdKey))
		if sessionReqID == "" {
			sessionReqID = common.GetUUID()
		}
		if len(sessionReqID) > 64 {
			sessionReqID = sessionReqID[:64]
		}
		if chargeSeq > 1 {
			suffix := fmt.Sprintf("#%d", chargeSeq)
			if len(sessionReqID)+len(suffix) > 64 {
				sessionReqID = sessionReqID[:64-len(suffix)]
			}
			sessionReqID += suffix
		}

		preQuota, clamp := common.QuotaRoundChecked(estimatedUSD * common.QuotaPerUnit)
		if clamp != nil || preQuota < 0 {
			return nil, nil, &research.ResearchError{
				Code:       research.ErrCodeInvalidRequest,
				HTTPStatus: http.StatusBadRequest,
				Message:    "invalid research billing estimate",
				Retryable:  false,
			}
		}
		if preQuota == 0 {
			preQuota = 1
		}

		user, err := model.GetUserCache(userID)
		if err != nil {
			return nil, nil, &research.ResearchError{
				Code:       research.ErrCodeUpstreamUnavailable,
				HTTPStatus: http.StatusServiceUnavailable,
				Message:    "failed to load account billing profile",
				Retryable:  true,
			}
		}

		relayInfo := &relaycommon.RelayInfo{
			UserId:          userID,
			IsPlayground:    true,
			ForcePreConsume: true,
			OriginModelName: modelLabel,
			UserEmail:       user.Email,
			UserGroup:       user.Group,
			UsingGroup:      user.Group,
			UserSetting:     user.GetSetting(),
			RequestId:       sessionReqID,
			StartTime:       time.Now(),
			QuotaClamp:      clamp,
		}

		if apiErr := service.PreConsumeBilling(c, preQuota, relayInfo); apiErr != nil {
			if apiErr.GetErrorCode() == relaytypes.ErrorCodeInsufficientUserQuota {
				return nil, nil, &research.ResearchError{
					Code:       research.ErrCodeInsufficientBalance,
					HTTPStatus: http.StatusPaymentRequired,
					Message:    "insufficient account balance",
					Retryable:  false,
				}
			}
			return nil, nil, &research.ResearchError{
				Code:       research.ErrCodeUpstreamUnavailable,
				HTTPStatus: http.StatusServiceUnavailable,
				Message:    "billing pre-consume failed",
				Retryable:  true,
			}
		}

		commit := func(actualUSD float64) error {
			actualQuota := 0
			var settleClamp *common.QuotaClamp
			if actualUSD > 0 {
				actualQuota, settleClamp = common.QuotaRoundChecked(actualUSD * common.QuotaPerUnit)
				if settleClamp == nil && actualQuota == 0 {
					actualQuota = 1
				}
			}
			if settleClamp != nil {
				relayInfo.QuotaClamp = settleClamp
			}
			if err := service.SettleBilling(c, relayInfo, actualQuota); err != nil {
				return err
			}
			if actualQuota > 0 {
				model.UpdateUserUsedQuotaAndRequestCount(userID, actualQuota)
			}
			other := model.NewLogOther()
			service.AppendBillingInfo(relayInfo, other)
			if c.Request != nil && c.Request.URL != nil && c.Request.URL.Path != "" {
				other.SetPublic("request_path", c.Request.URL.Path)
			}
			if activeClamp := relayInfo.QuotaClamp; activeClamp != nil {
				other.SetAdmin("quota_saturation", activeClamp.AuditMap())
				logger.LogWarn(c, common.LogText("quota saturation on research log: op=%s kind=%s original=%g clamped=%d user=%d model=%s",
					activeClamp.Op, activeClamp.Kind, activeClamp.Original, activeClamp.Clamped, userID, modelLabel))
			}
			_ = model.RecordConsumeLog(c, userID, model.RecordConsumeLogParams{
				ModelName: modelLabel,
				Quota:     actualQuota,
				Group:     relayInfo.UsingGroup,
				Other:     other,
				Content: []*common.Message{
					common.NewMessage("research query ({{model}})", map[string]any{"model": modelLabel}),
				},
			})
			return nil
		}

		refund := func() {
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
		}

		return commit, refund, nil
	}
}
