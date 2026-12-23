package controller

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
)

const (
	researchImportAsyncSlots   = 16
	researchImportWriteTimeout = 5 * time.Second
)

var (
	researchImportIDPattern = regexp.MustCompile(`^rvi_[0-9a-f]{16,48}$`)
	researchSlugPattern     = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
	researchImportSem       = make(chan struct{}, researchImportAsyncSlots)

	researchImportRecorder = recordResearchVideoImportAsync
	researchImportTaskLink = linkResearchVideoImportTaskAsync

	researchImportInflightMu sync.Mutex
	researchImportInflight   = make(map[string]chan struct{})
)

func newResearchImportID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		sum := sha256.Sum256([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
		return "rvi_" + hex.EncodeToString(sum[:16])
	}
	return "rvi_" + hex.EncodeToString(raw[:])
}

func isValidResearchImportID(id string) bool {
	return researchImportIDPattern.MatchString(strings.TrimSpace(id))
}

func isTelemetryOptOutHeader(raw string) bool {
	v := strings.ToLower(strings.TrimSpace(raw))
	return v == "1" || v == "true" || v == "yes"
}

func isUnsafeResearchImportHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(host, ".")))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return true
	}
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
	}
	return false
}

func shortHash32(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

func inferResearchHostPlatform(host string) string {
	switch {
	case research.IsDouyinHost(host):
		return research.PlatformDouyin
	case research.IsXiaohongshuHost(host):
		return research.PlatformXiaohongshu
	case research.IsWeChatChannelsShareHost(host) || strings.HasSuffix(host, ".weixin.qq.com"):
		return research.PlatformWeChatChannels
	case research.IsKuaishouHost(host):
		return research.PlatformKuaishou
	case research.IsTikTokHost(host):
		return research.PlatformTikTok
	case research.IsBilibiliHost(host):
		return research.PlatformBilibili
	case research.IsInstagramHost(host):
		return research.PlatformInstagram
	case research.IsXHost(host):
		return research.PlatformX
	case research.IsYouTubeHost(host):
		return research.PlatformYouTube
	default:
		return "other"
	}
}

func sanitizeResearchImportURL(rawInput string) (platform, videoID, canonicalURL, canonicalKey, rawHost string) {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return "other", "", "", "", ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "other", "", "", "", ""
	}
	host := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), "."))
	if isUnsafeResearchImportHost(host) {
		return "other", "", "", "", ""
	}

	if target, pErr := research.ParseTargetURL(trimmed); pErr == nil {
		key := ""
		if target.VideoID != "" {
			key = target.Platform + ":" + target.VideoID
		} else if target.URL != "" {
			key = target.Platform + ":" + shortHash32(target.URL)
		}
		return target.Platform, target.VideoID, target.URL, key, host
	}

	cleanURL := strings.ToLower(parsed.Scheme) + "://" + host + parsed.EscapedPath()
	if len(cleanURL) > 512 {
		cleanURL = cleanURL[:512]
	}
	return inferResearchHostPlatform(host), "", cleanURL, "", host
}

func registerResearchImportInflight(importID string) chan struct{} {
	if importID == "" {
		return nil
	}
	done := make(chan struct{})
	researchImportInflightMu.Lock()
	researchImportInflight[importID] = done
	researchImportInflightMu.Unlock()
	return done
}

func finishResearchImportInflight(importID string, done chan struct{}) {
	if done == nil {
		return
	}
	researchImportInflightMu.Lock()
	if cur, ok := researchImportInflight[importID]; ok && cur == done {
		delete(researchImportInflight, importID)
	}
	researchImportInflightMu.Unlock()
	close(done)
}

func waitResearchImportInflight(ctx context.Context, importID string) {
	if importID == "" {
		return
	}
	researchImportInflightMu.Lock()
	done := researchImportInflight[importID]
	researchImportInflightMu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func recordResearchVideoImportAsync(event *model.ResearchVideoImportEvent, upsertCatalog bool, authorName string) {
	if event == nil || model.DB == nil {
		return
	}
	select {
	case researchImportSem <- struct{}{}:
		done := registerResearchImportInflight(event.ImportID)
		common.RelayCtxGo(context.Background(), func() {
			defer func() {
				finishResearchImportInflight(event.ImportID, done)
				<-researchImportSem
			}()
			ctx, cancel := context.WithTimeout(context.Background(), researchImportWriteTimeout)
			defer cancel()
			if err := model.RecordResearchVideoImport(ctx, event, upsertCatalog, authorName); err != nil {
				common.SysLog(common.LogText("record research video import failed: %s", err.Error()))
				return
			}
			recordPublicImportLinkFromEvent(ctx, event)
		})
	default:
		common.SysLog("record research video import skipped: async queue saturated")
	}
}

func linkResearchVideoImportTaskAsync(userID int, importID, taskID string) {
	if userID <= 0 || importID == "" || taskID == "" || model.DB == nil {
		return
	}
	select {
	case researchImportSem <- struct{}{}:
		common.RelayCtxGo(context.Background(), func() {
			defer func() {
				<-researchImportSem
			}()
			ctx, cancel := context.WithTimeout(context.Background(), researchImportWriteTimeout)
			defer cancel()
			waitResearchImportInflight(ctx, importID)
			backoffs := []time.Duration{0, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond}
			for _, wait := range backoffs {
				if wait > 0 {
					timer := time.NewTimer(wait)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
				}
				linked, err := model.LinkResearchVideoImportTask(ctx, userID, importID, taskID)
				if err != nil {
					common.SysLog(common.LogText("link research video import task failed: %s", err.Error()))
					return
				}
				if linked {
					if mErr := model.MarkInfluencerUserImportConverted(ctx, userID, importID, taskID); mErr != nil {
						common.SysLog(common.LogText("mark influencer user import converted failed: %s", mErr.Error()))
					}
					return
				}
			}
		})
	default:
		common.SysLog("link research video import task skipped: async queue saturated")
	}
}

func recordResearchVideoGatewaySuccess(c *gin.Context, userID int, req research.VideoRequest, resolved *research.ResolvedVideo, latency time.Duration) string {
	importID := newResearchImportID()
	_, _, _, _, rawHost := sanitizeResearchImportURL(req.URL)
	canonicalURL := strings.TrimSpace(resolved.URL)
	if canonicalURL == "" {
		_, _, canonicalURL, _, _ = sanitizeResearchImportURL(req.URL)
	}
	canonicalKey := ""
	if resolved.Platform != "" && resolved.ID != "" {
		canonicalKey = resolved.Platform + ":" + resolved.ID
	} else if resolved.Platform != "" && canonicalURL != "" {
		canonicalKey = resolved.Platform + ":" + shortHash32(canonicalURL)
	}
	dur := 0
	if resolved.DurationSec != nil && *resolved.DurationSec > 0 {
		dur = *resolved.DurationSec
	}
	creatorKeyHandle := strings.TrimSpace(resolved.AuthorChannelID)
	if creatorKeyHandle == "" {
		creatorKeyHandle = resolved.AuthorHandle
	}
	evt := &model.ResearchVideoImportEvent{
		ImportID:         importID,
		UserID:           userID,
		EntryPoint:       model.ResearchEntryGateway,
		Platform:         resolved.Platform,
		CanonicalKey:     canonicalKey,
		VideoID:          resolved.ID,
		CanonicalURL:     canonicalURL,
		RawHost:          rawHost,
		Status:           model.ResearchEventStatusSucceeded,
		HTTPStatus:       http.StatusOK,
		LatencyMs:        max(0, latency.Milliseconds()),
		Title:            resolved.Title,
		AuthorHandle:     resolved.AuthorHandle,
		CreatorKeyHandle: creatorKeyHandle,
		DurationSec:      dur,
		RequestedQuality: req.Quality,
		SelectedQuality:  resolved.SelectedQuality,
		CostUSD:          resolved.CostUSD,
		RequestID:        strings.TrimSpace(c.GetString(common.RequestIdKey)),
		ClientSurface:    strings.TrimSpace(c.GetHeader("X-Client-Surface")),
		AppVersion:       strings.TrimSpace(c.GetHeader("X-App-Version")),
		CreatedAt:        time.Now().Unix(),
	}
	if canonicalKey != "" {
		if hint := buildEphemeralImportResolveURL(req.URL, resolved); hint != "" {
			storeImportResolveURLHint(MediaFingerprintForCanonicalKey(canonicalKey), hint)
		}
	}
	researchImportRecorder(evt, canonicalKey != "", resolved.AuthorName)
	return importID
}

func recordResearchVideoGatewayFailure(c *gin.Context, userID int, req research.VideoRequest, rErr *research.ResearchError, latency time.Duration) {
	platform, videoID, canonicalURL, canonicalKey, rawHost := sanitizeResearchImportURL(req.URL)
	if !research.IsVideoPlatformSupported(platform) {
		canonicalKey = ""
	}
	errCode := research.ErrCodeUpstreamUnavailable
	errMsg := "research request failed"
	httpStatus := http.StatusInternalServerError
	if rErr != nil {
		errCode = rErr.Code
		errMsg = research.SanitizeText(rErr.Message)
		httpStatus = rErr.HTTPStatus
	}
	evt := &model.ResearchVideoImportEvent{
		ImportID:         newResearchImportID(),
		UserID:           userID,
		EntryPoint:       model.ResearchEntryGateway,
		Platform:         platform,
		CanonicalKey:     canonicalKey,
		VideoID:          videoID,
		CanonicalURL:     canonicalURL,
		RawHost:          rawHost,
		Status:           model.ResearchEventStatusFailed,
		ErrorCode:        errCode,
		ErrorMessage:     errMsg,
		HTTPStatus:       httpStatus,
		LatencyMs:        max(0, latency.Milliseconds()),
		RequestedQuality: req.Quality,
		RequestID:        strings.TrimSpace(c.GetString(common.RequestIdKey)),
		ClientSurface:    strings.TrimSpace(c.GetHeader("X-Client-Surface")),
		AppVersion:       strings.TrimSpace(c.GetHeader("X-App-Version")),
		CreatedAt:        time.Now().Unix(),
	}
	upsertCatalog := canonicalKey != "" && research.IsVideoPlatformSupported(platform)
	researchImportRecorder(evt, upsertCatalog, "")
}

// PostInfluencerCLILinkImport handles POST /api/influencer/v1/link-imports for
// authenticated clients reporting local link rejections, direct video URLs, or share intakes.
func PostInfluencerCLILinkImport(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "unauthorized")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	var req struct {
		EntryPoint    string `json:"entry_point"`
		URL           string `json:"url"`
		Platform      string `json:"platform"`
		ErrorCode     string `json:"error_code"`
		ClientSurface string `json:"client_surface"`
		AppVersion    string `json:"app_version"`
		SourceApp     string `json:"source_app"`
	}
	if !decodeInfluencerCLIRequest(c, &req, "entry_point", "url", "platform", "error_code", "client_surface", "app_version", "source_app") {
		return
	}

	req.EntryPoint = strings.TrimSpace(req.EntryPoint)
	if req.EntryPoint != model.ResearchEntryClientRejected &&
		req.EntryPoint != model.ResearchEntryDirectImported &&
		req.EntryPoint != model.ResearchEntryShareExtension {
		influencerError(c, http.StatusBadRequest, "invalid_request", "entry_point must be client_rejected, direct_imported, or share_extension")
		return
	}

	if isTelemetryOptOutHeader(c.GetHeader("X-Telemetry-Opt-Out")) {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"import_id": ""}})
		return
	}

	rawURL := strings.TrimSpace(req.URL)
	if len(rawURL) > research.MaxURLLength {
		rawURL = rawURL[:research.MaxURLLength]
	}

	platform, videoID, canonicalURL, canonicalKey, rawHost := sanitizeResearchImportURL(rawURL)
	reqPlatform := strings.ToLower(strings.TrimSpace(req.Platform))
	if researchSlugPattern.MatchString(reqPlatform) {
		platform = reqPlatform
	}

	status := model.ResearchEventStatusSucceeded
	errCode := ""
	errMsg := ""
	switch req.EntryPoint {
	case model.ResearchEntryClientRejected:
		status = model.ResearchEventStatusFailed
		canonicalKey = ""
		reqErrCode := strings.ToLower(strings.TrimSpace(req.ErrorCode))
		switch reqErrCode {
		case "unsupported_platform", "photo_post", "invalid_url", "invalid_request":
			errCode = reqErrCode
		default:
			errCode = "invalid_request"
		}
		errMsg = "client_rejected: " + errCode
	case model.ResearchEntryDirectImported:
		if canonicalURL == "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "a valid direct video url is required")
			return
		}
		platform = "direct"
		canonicalKey = ""
		errMsg = "direct media clip import"
	case model.ResearchEntryShareExtension:
		canonicalKey = ""
		if canonicalURL == "" {
			canonicalURL = "share_extension://local/video"
			rawHost = "local-share"
		}
		cleanSourceApp := strings.TrimSpace(req.SourceApp)
		if cleanSourceApp != "" && researchSlugPattern.MatchString(strings.ToLower(cleanSourceApp)) {
			errMsg = "source_app=" + strings.ToLower(cleanSourceApp)
		} else {
			errMsg = "share_extension intake"
		}
	}

	importID := newResearchImportID()
	evt := &model.ResearchVideoImportEvent{
		ImportID:      importID,
		UserID:        userID,
		EntryPoint:    req.EntryPoint,
		Platform:      platform,
		CanonicalKey:  canonicalKey,
		VideoID:       videoID,
		CanonicalURL:  canonicalURL,
		RawHost:       rawHost,
		Status:        status,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		HTTPStatus:    http.StatusOK,
		RequestID:     strings.TrimSpace(c.GetString(common.RequestIdKey)),
		ClientSurface: strings.TrimSpace(req.ClientSurface),
		AppVersion:    strings.TrimSpace(req.AppVersion),
		CreatedAt:     time.Now().Unix(),
	}
	researchImportRecorder(evt, false, "")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"import_id": importID}})
}
