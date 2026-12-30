package controller

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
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

const (
	maxResearchRequestBodyBytes    = 64 << 10
	researchMediaTTL               = 10 * time.Minute
	researchMediaMaxVideoBytes     = 200 << 20
	researchMediaMaxImageBytes     = 30 << 20
	researchMediaMaxConcurrentUser = 2
)

var (
	researchServiceFactory  = research.NewService
	researchMediaHTTPClient = func() *http.Client {
		return service.GetSSRFProtectedHTTPClient()
	}
	researchMediaFilenamePattern = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	researchMediaDownloads       = struct {
		mu     sync.Mutex
		active map[int]int
	}{active: map[int]int{}}
)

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

// ResearchVideo POST /api/research/v1/video
func ResearchVideo(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	var req research.VideoRequest
	if !decodeResearchJSON(c, &req) {
		return
	}
	start := time.Now()
	userID := c.GetInt("id")
	svc := researchServiceFactory()
	charge := makeResearchChargeCallback(c, userID)
	resolved, preview, rErr := svc.Video(c.Request.Context(), req, charge)
	optedOut := req.TelemetryOptOut || isTelemetryOptOutHeader(c.GetHeader("X-Telemetry-Opt-Out"))
	if rErr != nil || preview != nil {
		if rErr != nil && !req.DryRun && !optedOut {
			recordResearchVideoGatewayFailure(c, userID, req, rErr, time.Since(start))
		}
		writeResearchOutcome(c, nil, preview, rErr)
		return
	}
	now := time.Now()
	resp := signResearchVideoResponse(now, userID, resolved)
	if !req.DryRun && !optedOut {
		resp.ImportID = recordResearchVideoGatewaySuccess(c, userID, req, resolved, time.Since(start))
	}
	writeResearchOutcome(c, resp, nil, nil)
}

// ResearchMedia GET/HEAD /api/research/v1/media
func ResearchMedia(c *gin.Context) {
	platform, hasPlatform := c.GetQuery("p")
	kind := c.Query("t")
	encoded := c.Query("u")
	decodeKeyStr := c.Query("k")
	filename := c.Query("n")
	uidStr := c.Query("uid")
	expires := c.Query("e")
	sig := c.Query("s")

	if kind != "video" && kind != "image" {
		c.Status(http.StatusForbidden)
		return
	}
	uid, err := strconv.Atoi(uidStr)
	if err != nil || uid <= 0 {
		c.Status(http.StatusForbidden)
		return
	}
	now := time.Now()
	unix, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || now.Unix() >= unix || unix > now.Add(researchMediaTTL+time.Minute).Unix() {
		c.Status(http.StatusForbidden)
		return
	}
	var expected string
	if !hasPlatform {
		// Legacy pre-multi-platform signed links omitted p and always scoped to WeChat Channels.
		platform = research.PlatformWeChatChannels
		expected = researchMediaSign("media", kind, encoded, decodeKeyStr, filename, uidStr, expires)
	} else {
		if !research.IsVideoPlatformSupported(platform) {
			c.Status(http.StatusForbidden)
			return
		}
		expected = researchMediaSign("media", platform, kind, encoded, decodeKeyStr, filename, uidStr, expires)
	}
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		c.Status(http.StatusForbidden)
		return
	}

	if decodeKeyStr != "" && (platform != research.PlatformWeChatChannels || kind != "video") {
		c.Status(http.StatusBadRequest)
		return
	}

	rawURL, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	target, err := url.Parse(string(rawURL))
	if err != nil || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") || !research.IsVideoMediaHostAllowed(platform, target.Hostname()) {
		c.Status(http.StatusBadRequest)
		return
	}
	if port := target.Port(); port != "" && port != "80" && port != "443" {
		c.Status(http.StatusBadRequest)
		return
	}

	var decodeKey uint64
	if kind == "video" && decodeKeyStr != "" {
		decodeKey, err = strconv.ParseUint(decodeKeyStr, 10, 64)
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
	}

	attachment := c.Query("dl") == "1"
	if attachment {
		if !acquireResearchMediaSlot(uid) {
			c.Header("Retry-After", "5")
			c.Status(http.StatusTooManyRequests)
			return
		}
		defer releaseResearchMediaSlot(uid)
	}

	method := http.MethodGet
	if c.Request.Method == http.MethodHead {
		method = http.MethodHead
	}
	upReq, err := http.NewRequestWithContext(c.Request.Context(), method, target.String(), nil)
	if err != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	upReq.Header.Set("User-Agent", "Mozilla/5.0")
	if referer := research.VideoMediaReferer(platform); referer != "" {
		upReq.Header.Set("Referer", referer)
	}
	var reqStart int64
	rewriteHeadRange := false
	if rangeHeader := strings.TrimSpace(c.GetHeader("Range")); rangeHeader != "" {
		if parsedStart, parsedEnd, hasEnd, ok := research.ParseSingleByteRange(rangeHeader); ok {
			// Rewrite non-zero head ranges to bytes=0-... because WeChat Channels CDN
			// resets its ISAAC-64 keystream to offset 0 on mid-head Range responses.
			if kind == "video" && decodeKey > 0 && method == http.MethodGet &&
				parsedStart > 0 && parsedStart < research.WeChatChannelsEncryptedHeadBytes {
				reqStart = parsedStart
				rewriteHeadRange = true
				if hasEnd {
					upReq.Header.Set("Range", fmt.Sprintf("bytes=0-%d", parsedEnd))
				} else {
					upReq.Header.Set("Range", "bytes=0-")
				}
			} else if hasEnd {
				upReq.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", parsedStart, parsedEnd))
			} else {
				upReq.Header.Set("Range", fmt.Sprintf("bytes=%d-", parsedStart))
			}
		}
	}

	baseClient := researchMediaHTTPClient()
	var client http.Client
	if baseClient != nil {
		client = *baseClient
	}
	baseRedirect := client.CheckRedirect
	client.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		if (nextReq.URL.Scheme != "http" && nextReq.URL.Scheme != "https") || nextReq.URL.User != nil || !research.IsVideoMediaHostAllowed(platform, nextReq.URL.Hostname()) {
			return errors.New("redirect host not allowed")
		}
		if port := nextReq.URL.Port(); port != "" && port != "80" && port != "443" {
			return errors.New("redirect port not allowed")
		}
		if baseRedirect != nil {
			return baseRedirect(nextReq, via)
		}
		return nil
	}

	resp, err := client.Do(upReq)
	if err != nil {
		c.Status(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		c.Status(http.StatusBadGateway)
		return
	}
	limit := int64(researchMediaMaxImageBytes)
	contentType := "image/jpeg"
	if kind == "video" {
		limit = researchMediaMaxVideoBytes
		contentType = "video/mp4"
		if upstreamCT := strings.TrimSpace(resp.Header.Get("Content-Type")); upstreamCT != "" {
			if strings.HasPrefix(strings.ToLower(upstreamCT), "video/") {
				contentType = upstreamCT
			}
		}
	} else if upstreamCT := resp.Header.Get("Content-Type"); strings.HasPrefix(strings.ToLower(upstreamCT), "image/") {
		contentType = upstreamCT
	}
	if resp.ContentLength > limit {
		c.Status(http.StatusRequestEntityTooLarge)
		return
	}

	var (
		startOffset     int64
		outStatus       = resp.StatusCode
		outLength       = resp.ContentLength
		outContentRange = resp.Header.Get("Content-Range")
		bodyReader      io.Reader
		maxCopy         = limit
	)
	if kind == "video" && decodeKey > 0 && resp.StatusCode == http.StatusPartialContent {
		if rewriteHeadRange {
			upStart, upEnd, upTotal, hasTotal, ok := research.ParseContentRange(outContentRange)
			if !ok || upStart != 0 {
				c.Status(http.StatusBadGateway)
				return
			}
			if reqStart > upEnd {
				if hasTotal {
					c.Header("Content-Range", fmt.Sprintf("bytes */%d", upTotal))
				}
				c.Status(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			outLen := upEnd - reqStart + 1
			if outLen <= 0 || upEnd >= limit {
				c.Status(http.StatusRequestEntityTooLarge)
				return
			}
			if resp.ContentLength >= 0 && resp.ContentLength != upEnd+1 {
				c.Status(http.StatusBadGateway)
				return
			}
			decryptReader := research.NewOffsetDecryptReader(io.LimitReader(resp.Body, limit), decodeKey, 0)
			if _, err := io.CopyN(io.Discard, decryptReader, reqStart); err != nil {
				c.Status(http.StatusBadGateway)
				return
			}
			totalStr := "*"
			if hasTotal {
				totalStr = strconv.FormatInt(upTotal, 10)
			}
			outStatus = http.StatusPartialContent
			outLength = outLen
			outContentRange = fmt.Sprintf("bytes %d-%d/%s", reqStart, upEnd, totalStr)
			bodyReader = decryptReader
			maxCopy = outLen
		} else {
			parsedStart, ok := research.ParseContentRangeStart(outContentRange)
			if !ok || (method == http.MethodGet && parsedStart > 0 && parsedStart < research.WeChatChannelsEncryptedHeadBytes) {
				c.Status(http.StatusBadGateway)
				return
			}
			startOffset = parsedStart
		}
	}

	cleanName := sanitizeResearchMediaFilename(filename)
	if cleanName == "" {
		if kind == "video" {
			cleanName = "video.mp4"
		} else {
			cleanName = "cover.jpg"
		}
	}
	disposition := "inline"
	if attachment {
		disposition = "attachment"
	}
	c.Header("Content-Disposition", disposition+`; filename="`+cleanName+`"`)
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	c.Header("Referrer-Policy", "no-referrer")
	if outLength > 0 {
		c.Header("Content-Length", strconv.FormatInt(outLength, 10))
	}
	if kind == "video" {
		c.Header("Accept-Ranges", "bytes")
		if outStatus == http.StatusPartialContent && outContentRange != "" {
			c.Header("Content-Range", outContentRange)
		}
	}
	c.Header("Content-Type", contentType)
	c.Status(outStatus)
	if method == http.MethodHead {
		return
	}

	if bodyReader == nil {
		bodyReader = io.LimitReader(resp.Body, limit)
		if kind == "video" && decodeKey > 0 {
			bodyReader = research.NewOffsetDecryptReader(bodyReader, decodeKey, startOffset)
		}
	}
	_, _ = io.CopyN(c.Writer, bodyReader, maxCopy)
}

func signResearchVideoResponse(now time.Time, userID int, resolved *research.ResolvedVideo) research.VideoResponse {
	defaultSlug := resolved.Platform
	if defaultSlug == "" || defaultSlug == research.PlatformWeChatChannels {
		defaultSlug = "wxchannels"
	}
	baseName := sanitizeResearchMediaSlug(resolved.AuthorHandle, defaultSlug) + "-" + sanitizeResearchMediaSlug(resolved.ID, "video")
	expiresAt := now.Add(researchMediaTTL).UTC().Format(time.RFC3339)

	var coverPtr *string
	if resolved.CoverUpstreamURL != "" {
		coverPath := researchMediaPath(now, userID, resolved.Platform, "image", resolved.CoverUpstreamURL, "", baseName+"-cover.jpg")
		coverPtr = &coverPath
	}

	decodeKey := ""
	if resolved.Platform == research.PlatformWeChatChannels {
		decodeKey = resolved.DecodeKey
	}

	variants := make([]research.VideoVariant, 0, len(resolved.Variants))
	selectedStream := ""
	selectedDownload := ""
	for _, item := range resolved.Variants {
		variantName := baseName + "-" + sanitizeResearchMediaSlug(item.Spec, "video") + ".mp4"
		streamPath := researchMediaPath(now, userID, resolved.Platform, "video", item.UpstreamURL, decodeKey, variantName)
		dlPath := streamPath + "&dl=1"
		variants = append(variants, research.VideoVariant{
			Spec:          item.Spec,
			Width:         item.Width,
			Height:        item.Height,
			Codec:         item.Codec,
			BitrateKbps:   item.BitrateKbps,
			FileSizeBytes: item.FileSizeBytes,
			StreamURL:     streamPath,
			DownloadURL:   dlPath,
		})
		if item.Spec == resolved.Selected.Spec && selectedStream == "" {
			selectedStream = streamPath
			selectedDownload = dlPath
		}
	}
	if selectedStream == "" && len(variants) > 0 {
		selectedStream = variants[0].StreamURL
		selectedDownload = variants[0].DownloadURL
	}

	return research.VideoResponse{
		Platform:        resolved.Platform,
		ID:              resolved.ID,
		URL:             resolved.URL,
		Title:           resolved.Title,
		Description:     resolved.Description,
		AuthorHandle:    resolved.AuthorHandle,
		AuthorName:      resolved.AuthorName,
		PublishedAt:     resolved.PublishedAt,
		DurationSec:     resolved.DurationSec,
		Likes:           resolved.Likes,
		Comments:        resolved.Comments,
		Shares:          resolved.Shares,
		Collects:        resolved.Collects,
		CoverURL:        coverPtr,
		SelectedQuality: resolved.SelectedQuality,
		Width:           resolved.Selected.Width,
		Height:          resolved.Selected.Height,
		Codec:           resolved.Selected.Codec,
		BitrateKbps:     resolved.Selected.BitrateKbps,
		FileSizeBytes:   resolved.Selected.FileSizeBytes,
		StreamURL:       selectedStream,
		DownloadURL:     selectedDownload,
		ExpiresAt:       expiresAt,
		Variants:        variants,
		Warnings:        resolved.Warnings,
		CostUSD:         resolved.CostUSD,
	}
}

func researchMediaSign(parts ...string) string {
	mac := hmac.New(sha256.New, []byte("research-media:"+common.SessionSecret))
	mac.Write([]byte(strings.Join(parts, "\x1f")))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func researchMediaPath(now time.Time, userID int, platform, kind, upstreamURL, decodeKey, filename string) string {
	expires := strconv.FormatInt(now.Add(researchMediaTTL).Unix(), 10)
	encoded := base64.RawURLEncoding.EncodeToString([]byte(upstreamURL))
	uid := strconv.Itoa(userID)
	cleanName := sanitizeResearchMediaFilename(filename)
	sig := researchMediaSign("media", platform, kind, encoded, decodeKey, cleanName, uid, expires)
	q := url.Values{
		"p":   {platform},
		"t":   {kind},
		"u":   {encoded},
		"k":   {decodeKey},
		"n":   {cleanName},
		"uid": {uid},
		"e":   {expires},
		"s":   {sig},
	}
	return "/api/research/v1/media?" + q.Encode()
}

func sanitizeResearchMediaFilename(name string) string {
	cleaned := researchMediaFilenamePattern.ReplaceAllString(strings.TrimSpace(name), "_")
	return strings.Trim(cleaned, "._-")
}

func sanitizeResearchMediaSlug(raw, fallback string) string {
	if s := sanitizeResearchMediaFilename(raw); s != "" {
		if len(s) > 32 {
			return s[:32]
		}
		return s
	}
	return fallback
}

func acquireResearchMediaSlot(uid int) bool {
	researchMediaDownloads.mu.Lock()
	defer researchMediaDownloads.mu.Unlock()
	if researchMediaDownloads.active[uid] >= researchMediaMaxConcurrentUser {
		return false
	}
	researchMediaDownloads.active[uid]++
	return true
}

func releaseResearchMediaSlot(uid int) {
	researchMediaDownloads.mu.Lock()
	defer researchMediaDownloads.mu.Unlock()
	if cur := researchMediaDownloads.active[uid]; cur <= 1 {
		delete(researchMediaDownloads.active, uid)
	} else {
		researchMediaDownloads.active[uid] = cur - 1
	}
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

func resolveResearchBillingSurface(c *gin.Context) string {
	switch strings.ToLower(strings.TrimSpace(c.GetHeader("X-Client-Surface"))) {
	case "ios", "android", "app":
		return "app"
	}
	switch strings.ToLower(strings.TrimSpace(c.GetHeader("X-Starmiro-Edition"))) {
	case "cn", "global":
		return "app"
	}
	return ""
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

		billingSurface := resolveResearchBillingSurface(c)
		relayInfo := &relaycommon.RelayInfo{
			UserId:            userID,
			IsPlayground:      true,
			ForcePreConsume:   true,
			OriginModelName:   modelLabel,
			UserEmail:         user.Email,
			UserGroup:         user.Group,
			UsingGroup:        user.Group,
			UserSetting:       user.GetSetting(),
			RequestId:         sessionReqID,
			StartTime:         time.Now(),
			QuotaClamp:        clamp,
			AppBillingSurface: billingSurface,
		}
		if billingSurface == "app" {
			relayInfo.AppBillingReservationKeySuffix = ":research"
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
			// SettleBilling returns early on delta == 0 so async tasks stay reserved until completion.
			// Research charges are synchronous, so close the :research reservation here on zero delta
			// using context.Background() so client disconnects cannot strand a post-upstream reservation.
			if actualQuota == preQuota && relayInfo.BillingSource == service.BillingSourceApp && relayInfo.AppBillingReservationKey != "" {
				if _, err := model.SettleAppBillingReservation(context.Background(), relayInfo.AppBillingReservationKey, int64(actualQuota), false); err != nil {
					return err
				}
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
