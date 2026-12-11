package research

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/tidwall/gjson"
)

var tiktokRehydrationScriptPattern = regexp.MustCompile(`(?is)<script[^>]*\bid=["']__UNIVERSAL_DATA_FOR_REHYDRATION__["'][^>]*>(.*?)</script>`)

// Transcript extracts opening captions (L1 web_direct -> L2 upstream_caption -> L3 optional asr_head).
func (s *Service) Transcript(ctx context.Context, req TranscriptRequest, charge ChargeCallback) (*TranscriptResponse, *DryRunPreview, *ResearchError) {
	if err := req.NormalizeAndValidate(); err != nil {
		if rErr, ok := err.(*ResearchError); ok {
			return nil, nil, rErr
		}
		return nil, nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, err.Error(), false)
	}

	parsedTarget, pErr := ParseTargetURL(req.URL)
	if pErr != nil {
		return nil, nil, pErr
	}
	if parsedTarget.Platform != PlatformTikTok && parsedTarget.Platform != PlatformYouTube {
		return nil, nil, newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "transcript supports TikTok and YouTube URLs", false)
	}

	if req.DryRun {
		preview := &DryRunPreview{
			DryRun:         true,
			Action:         "research.transcript",
			Platform:       parsedTarget.Platform,
			PlannedChannel: PlannedChannelWebDirect,
			CostUSD:        0,
		}
		if parsedTarget.Platform == PlatformTikTok && req.ASRFallback {
			clipSec := min(req.HeadSec+5, maxASRClipSeconds)
			l2Max := s.unitPriceUSD("tiktok-video")
			asrMax := s.asrEstimatedCostUSD(clipSec)
			preview.PlannedChannel = PlannedChannelWebDirect + " -> " + PlannedChannelManagedDataAPI + " -> " + PlannedChannelGatewayASR
			preview.RequiresPayment = true
			preview.EstimatedMaxCostUSD = roundUSD(l2Max + asrMax)
			preview.Notes = []string{
				fmt.Sprintf("L1 direct caption extraction is free ($0); L2 fallback ceiling is $%.6f and L3 ASR clips at most the first %ds ($%.6f)", l2Max, clipSec, asrMax),
			}
		} else if parsedTarget.Platform == PlatformYouTube && req.ASRFallback {
			preview.PlannedChannel = PlannedChannelWebDirect + " -> " + PlannedChannelManagedDataAPI
			preview.RequiresPayment = false
			preview.EstimatedMaxCostUSD = 0
			preview.Notes = []string{
				fmt.Sprintf("L1 direct caption extraction is free ($0); L2 managed fallback ceiling is $%.6f only if L1 is blocked; YouTube head audio ASR clipping is unavailable in this endpoint", s.unitPriceUSD("youtube-video")),
			}
		} else {
			l2Model := "tiktok-video"
			if parsedTarget.Platform == PlatformYouTube {
				l2Model = "youtube-video"
			}
			preview.RequiresPayment = false
			preview.EstimatedMaxCostUSD = 0
			preview.Notes = []string{
				fmt.Sprintf("L1 direct caption extraction is free ($0); L2 managed fallback ceiling is $%.6f only if L1 is blocked; ASR fallback is disabled", s.unitPriceUSD(l2Model)),
			}
		}
		return nil, preview, nil
	}

	target, rErr := s.ResolveTargetURL(ctx, req.URL)
	if rErr != nil {
		return nil, nil, rErr
	}

	switch target.Platform {
	case PlatformTikTok:
		res, err := s.transcriptTikTok(ctx, target, req, charge)
		return res, nil, err
	case PlatformYouTube:
		res, err := s.transcriptYouTube(ctx, target, req, charge)
		return res, nil, err
	default:
		return nil, nil, newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "transcript supports TikTok and YouTube URLs", false)
	}
}

type captionExtractionProbe struct {
	tracks            []CaptionTrack
	playableMediaURL  string
	metadataConfirmed bool
	blocked           bool
	lastErr           *ResearchError
}

func (s *Service) transcriptTikTok(ctx context.Context, target TargetURL, req TranscriptRequest, charge ChargeCallback) (*TranscriptResponse, *ResearchError) {
	if target.Kind == "photo" {
		reason := ReasonNoPlatformCaptions
		return &TranscriptResponse{
			Platform:      PlatformTikTok,
			VideoID:       target.VideoID,
			URL:           target.URL,
			HasCaptions:   false,
			Reason:        &reason,
			Language:      "",
			SourceTier:    SourceTierNone,
			OpeningText:   "",
			Segments:      []TranscriptSegment{},
			FullTextChars: 0,
			CostUSD:       0,
		}, nil
	}

	// L1a: Zero-cost cached caption URL from prior search/channel call.
	if s.Cache != nil {
		if cachedTracks, hit := s.Cache.Get(ctx, PlatformTikTok, target.VideoID); hit && len(cachedTracks) > 0 {
			if segs, track, err := s.fetchBestVTTFromTracks(ctx, cachedTracks, req.Lang, IsTikTokCaptionHostAllowed, "https://www.tiktok.com/"); err == nil && len(segs) > 0 {
				return buildTranscriptSuccess(PlatformTikTok, target, track.LanguageCode, SourceTierWebDirect, segs, req, 0), nil
			}
		}
	}

	// L1b: Zero-cost direct TikTok public HTML (__UNIVERSAL_DATA_FOR_REHYDRATION__).
	probe := s.probeTikTokWebDirect(ctx, target)
	if len(probe.tracks) > 0 {
		s.Cache.Set(ctx, PlatformTikTok, target.VideoID, probe.tracks)
		segs, track, fetchErr := s.fetchBestVTTFromTracks(ctx, probe.tracks, req.Lang, IsTikTokCaptionHostAllowed, "https://www.tiktok.com/")
		if fetchErr == nil && len(segs) > 0 {
			return buildTranscriptSuccess(PlatformTikTok, target, track.LanguageCode, SourceTierWebDirect, segs, req, 0), nil
		}
		if fetchErr != nil && fetchErr.Code == ErrCodeUpstreamBlocked {
			probe.blocked = true
			probe.lastErr = fetchErr
		}
	}

	totalCost := 0.0
	playableURL := probe.playableMediaURL

	var l2CaptionBlockErr *ResearchError

	// L2: Managed upstream caption fallback only when L1 was blocked, geo-restricted, or incomplete.
	if !probe.metadataConfirmed || probe.blocked {
		l2Probe, l2Cost, l2Err := s.probeTikTokUpstreamL2(ctx, target.VideoID, charge)
		totalCost += l2Cost
		if l2Err != nil {
			if probe.blocked && probe.lastErr != nil && l2Err.Code == ErrCodeUpstreamUnavailable {
				return nil, probe.lastErr
			}
			return nil, l2Err
		}
		if playableURL == "" {
			playableURL = l2Probe.playableMediaURL
		}
		if len(l2Probe.tracks) > 0 {
			s.Cache.Set(ctx, PlatformTikTok, target.VideoID, l2Probe.tracks)
			segs, track, fetchErr := s.fetchBestVTTFromTracks(ctx, l2Probe.tracks, req.Lang, IsTikTokCaptionHostAllowed, "https://www.tiktok.com/")
			if fetchErr == nil && len(segs) > 0 {
				return buildTranscriptSuccess(PlatformTikTok, target, track.LanguageCode, SourceTierUpstreamCaption, segs, req, totalCost), nil
			}
			if fetchErr != nil && fetchErr.Code == ErrCodeUpstreamBlocked {
				l2CaptionBlockErr = fetchErr
			}
		}
	}

	// L3: Opt-in head audio ASR (never triggered or billed silently when asr_fallback is false).
	if !req.ASRFallback {
		if l2CaptionBlockErr != nil {
			return nil, l2CaptionBlockErr
		}
		return buildNoCaptionsResponse(PlatformTikTok, target, totalCost), nil
	}
	if playableURL == "" {
		l2Probe, l2Cost, l2Err := s.probeTikTokUpstreamL2(ctx, target.VideoID, charge)
		totalCost += l2Cost
		if l2Err != nil {
			return nil, l2Err
		}
		playableURL = l2Probe.playableMediaURL
	}
	if playableURL == "" {
		if l2CaptionBlockErr != nil {
			return nil, l2CaptionBlockErr
		}
		return buildNoCaptionsResponse(PlatformTikTok, target, totalCost), nil
	}

	asrSegs, asrLang, asrCost, asrErr := s.runHeadASR(ctx, playableURL, req, charge)
	if asrErr != nil {
		return nil, asrErr
	}
	totalCost += asrCost
	if len(asrSegs) == 0 {
		return buildNoCaptionsResponse(PlatformTikTok, target, totalCost), nil
	}
	return buildTranscriptSuccess(PlatformTikTok, target, asrLang, SourceTierASRHead, asrSegs, req, totalCost), nil
}

func (s *Service) probeTikTokWebDirect(ctx context.Context, target TargetURL) captionExtractionProbe {
	var probe captionExtractionProbe
	rawHTML, status, blocked, rErr := s.fetchPublicHTML(ctx, target.URL, "https://www.tiktok.com/", IsTikTokHost)
	if rErr != nil {
		probe.blocked = blocked || status == http.StatusForbidden || status == http.StatusTooManyRequests
		probe.lastErr = rErr
		return probe
	}

	var item gjson.Result
	parsedValidDetail := false
	if matches := tiktokRehydrationScriptPattern.FindStringSubmatch(rawHTML); len(matches) >= 2 {
		if scriptJSON := strings.TrimSpace(matches[1]); scriptJSON != "" {
			var root struct {
				DefaultScope map[string]common.RawMessage `json:"__DEFAULT_SCOPE__"`
			}
			if err := common.UnmarshalJsonStr(scriptJSON, &root); err == nil {
				if detailRaw := root.DefaultScope["webapp.video-detail"]; len(detailRaw) > 0 {
					detail := gjson.ParseBytes(detailRaw)
					if detail.Get("statusCode").Exists() && detail.Get("statusCode").Int() != 0 {
						return probe
					}
					item = detail.Get("itemInfo.itemStruct")
					parsedValidDetail = item.IsObject()
				}
			}
		}
	}
	if !parsedValidDetail {
		if blocked || looksBlockedText(rawHTML) {
			probe.blocked = true
			probe.lastErr = newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "TikTok public page triggered verification", false)
		}
		return probe
	}
	itemID := strings.TrimSpace(item.Get("id").String())
	if itemID != "" && target.VideoID != "" && itemID != target.VideoID {
		return probe
	}

	probe.metadataConfirmed = itemID != "" || item.Get("video").IsObject()
	probe.tracks = extractTikTokTracksFromItemStruct(item)
	probe.playableMediaURL = firstAllowedTikTokMediaURL(
		item.Get("video.playAddr"),
		item.Get("video.downloadAddr"),
		item.Get("video.play_addr.url_list"),
		item.Get("video.download_addr.url_list"),
	)
	return probe
}

func (s *Service) probeTikTokUpstreamL2(ctx context.Context, videoID string, charge ChargeCallback) (captionExtractionProbe, float64, *ResearchError) {
	var probe captionExtractionProbe
	unitUSD := s.unitPriceUSD("tiktok-video")
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, "tiktok-video", unitUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return probe, 0, rErr
			}
			return probe, 0, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	raw, rErr := s.doManagedGET(ctx, "tiktok-video", s.Config.PathTikTokVideo, map[string]string{
		"aweme_id": videoID,
	})
	if rErr != nil {
		if refund != nil {
			refund()
		}
		return probe, 0, rErr
	}

	parsed := gjson.ParseBytes(raw)
	detail := parsed.Get("data.aweme_detail")
	if !detail.IsObject() {
		detail = parsed.Get("data.aweme_details.0")
	}
	if !detail.IsObject() {
		if refund != nil {
			refund()
		}
		return probe, 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream TikTok video detail missing", false)
	}
	if commit != nil {
		if cErr := commit(unitUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return probe, 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}

	probe.metadataConfirmed = true
	probe.tracks = extractTikTokTracksFromItemStruct(detail)
	probe.playableMediaURL = firstAllowedTikTokMediaURL(
		detail.Get("video.play_addr.url_list"),
		detail.Get("video.bit_rate.0.play_addr.url_list"),
		detail.Get("video.download_addr.url_list"),
	)
	return probe, unitUSD, nil
}

func extractTikTokTracksFromItemStruct(item gjson.Result) []CaptionTrack {
	if !item.IsObject() {
		return nil
	}
	var candidates []gjson.Result
	for _, path := range []string{
		"video.claInfo.captionInfos",
		"video.cla_info.caption_infos",
		"video.subtitleInfos",
		"video.subtitle_infos",
	} {
		arr := item.Get(path)
		if arr.IsArray() && len(arr.Array()) > 0 {
			candidates = append(candidates, arr.Array()...)
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, maxCaptionTrackCap)
	tracks := make([]CaptionTrack, 0, min(len(candidates), maxCaptionTrackCap))
	for _, entry := range candidates {
		if len(tracks) >= maxCaptionTrackCap {
			break
		}
		format := strings.ToLower(strings.TrimSpace(firstNonEmpty(
			entry.Get("captionFormat").String(),
			entry.Get("caption_format").String(),
			entry.Get("Format").String(),
		)))
		if format != "" && format != "webvtt" && format != "vtt" {
			continue
		}
		captionURL := firstAllowedCaptionURL(entry, IsTikTokCaptionHostAllowed)
		if captionURL == "" {
			continue
		}
		lang := firstNonEmpty(
			entry.Get("language").String(),
			entry.Get("lang").String(),
			entry.Get("languageCodeName").String(),
			entry.Get("language_code_name").String(),
			entry.Get("LanguageCodeName").String(),
			entry.Get("languageCode").String(),
			entry.Get("language_code").String(),
		)
		langCode := firstNonEmpty(
			entry.Get("languageCode").String(),
			entry.Get("language_code").String(),
			entry.Get("languageCodeName").String(),
			entry.Get("language_code_name").String(),
			entry.Get("LanguageCodeName").String(),
			lang,
		)
		if lang == "" {
			lang = "und"
			langCode = "und"
		}
		isAuto := entry.Get("isAutoGen").Bool() ||
			entry.Get("is_auto_generated").Bool() ||
			strings.EqualFold(strings.TrimSpace(entry.Get("caption_type").String()), "asr") ||
			strings.EqualFold(strings.TrimSpace(entry.Get("Source").String()), "asr")
		dedup := strings.ToLower(langCode) + ":" + fmt.Sprint(isAuto)
		if _, exists := seen[dedup]; exists {
			continue
		}
		seen[dedup] = struct{}{}
		tracks = append(tracks, CaptionTrack{
			Lang:            lang,
			LanguageCode:    langCode,
			Format:          firstNonEmpty(format, "webvtt"),
			IsAutoGenerated: isAuto,
			URL:             captionURL,
		})
	}
	return tracks
}

func firstAllowedCaptionURL(entry gjson.Result, hostCheck func(string) bool) string {
	for _, key := range []string{"urlList", "url_list", "UrlList"} {
		for _, item := range entry.Get(key).Array() {
			raw := strings.TrimSpace(item.String())
			if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "https" && hostCheck(parsed.Hostname()) {
				return raw
			}
		}
	}
	for _, key := range []string{"url", "Url", "baseUrl"} {
		raw := strings.TrimSpace(entry.Get(key).String())
		if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "https" && hostCheck(parsed.Hostname()) {
			return raw
		}
	}
	return ""
}

func firstAllowedTikTokMediaURL(fields ...gjson.Result) string {
	for _, field := range fields {
		if field.IsArray() {
			for _, item := range field.Array() {
				raw := strings.TrimSpace(item.String())
				if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "https" && IsTikTokMediaHostAllowed(parsed.Hostname()) {
					return raw
				}
			}
		} else {
			raw := strings.TrimSpace(field.String())
			if parsed, err := url.Parse(raw); err == nil && parsed.Scheme == "https" && IsTikTokMediaHostAllowed(parsed.Hostname()) {
				return raw
			}
		}
	}
	return ""
}

func (s *Service) transcriptYouTube(ctx context.Context, target TargetURL, req TranscriptRequest, charge ChargeCallback) (*TranscriptResponse, *ResearchError) {
	probe := s.probeYouTubeWebDirect(ctx, target)
	if len(probe.tracks) > 0 {
		segs, track, fetchErr := s.fetchBestYouTubeCaption(ctx, probe.tracks, req.Lang)
		if fetchErr == nil && len(segs) > 0 {
			return buildTranscriptSuccess(PlatformYouTube, target, track.LanguageCode, SourceTierWebDirect, segs, req, 0), nil
		}
		if fetchErr != nil && fetchErr.Code == ErrCodeUpstreamBlocked {
			probe.blocked = true
			probe.lastErr = fetchErr
		}
	}

	totalCost := 0.0
	if !probe.metadataConfirmed || probe.blocked {
		// L2 managed fallback when direct watch page or timedtext was blocked or unparseable.
		tracks, segs, lang, cost, l2Err := s.probeYouTubeUpstreamL2(ctx, target.VideoID, req.Lang, charge)
		totalCost += cost
		if l2Err != nil {
			if probe.blocked && l2Err.Code == ErrCodeUpstreamUnavailable {
				if probe.lastErr != nil {
					return nil, probe.lastErr
				}
				return nil, newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "YouTube page blocked automated access", false)
			}
			return nil, l2Err
		}
		if len(segs) > 0 {
			return buildTranscriptSuccess(PlatformYouTube, target, lang, SourceTierUpstreamCaption, segs, req, totalCost), nil
		}
		if len(tracks) > 0 {
			fetched, tr, fetchErr := s.fetchBestYouTubeCaption(ctx, tracks, req.Lang)
			if fetchErr == nil && len(fetched) > 0 {
				return buildTranscriptSuccess(PlatformYouTube, target, tr.LanguageCode, SourceTierUpstreamCaption, fetched, req, totalCost), nil
			}
			if fetchErr != nil && fetchErr.Code == ErrCodeUpstreamBlocked && (!req.ASRFallback || probe.playableMediaURL == "") {
				return nil, fetchErr
			}
		}
	}

	if !req.ASRFallback || probe.playableMediaURL == "" {
		return buildNoCaptionsResponse(PlatformYouTube, target, totalCost), nil
	}

	asrSegs, asrLang, asrCost, asrErr := s.runHeadASR(ctx, probe.playableMediaURL, req, charge)
	if asrErr != nil {
		return nil, asrErr
	}
	totalCost += asrCost
	if len(asrSegs) == 0 {
		return buildNoCaptionsResponse(PlatformYouTube, target, totalCost), nil
	}
	return buildTranscriptSuccess(PlatformYouTube, target, asrLang, SourceTierASRHead, asrSegs, req, totalCost), nil
}

func (s *Service) probeYouTubeWebDirect(ctx context.Context, target TargetURL) captionExtractionProbe {
	var probe captionExtractionProbe
	rawHTML, status, blocked, rErr := s.fetchPublicHTML(ctx, target.URL, "https://www.youtube.com/", IsYouTubeHost)
	if rErr != nil {
		probe.blocked = blocked || status == http.StatusForbidden || status == http.StatusTooManyRequests
		probe.lastErr = rErr
		return probe
	}

	playerJSON, ok := extractBalancedJSONAssignment(rawHTML, "ytInitialPlayerResponse")
	if !ok {
		if blocked || looksBlockedText(rawHTML) {
			probe.blocked = true
			probe.lastErr = newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "YouTube watch page triggered anti-bot check", false)
		}
		return probe
	}
	player := gjson.Parse(playerJSON)
	playStatus := strings.ToUpper(strings.TrimSpace(player.Get("playabilityStatus.status").String()))
	if playStatus == "LOGIN_REQUIRED" || playStatus == "ERROR" {
		reason := strings.ToLower(player.Get("playabilityStatus.reason").String())
		if strings.Contains(reason, "bot") || strings.Contains(reason, "sign in") {
			probe.blocked = true
			return probe
		}
	}
	vid := strings.TrimSpace(player.Get("videoDetails.videoId").String())
	if vid != "" && vid == target.VideoID {
		probe.metadataConfirmed = true
	}

	rawTracks := player.Get("captions.playerCaptionsTracklistRenderer.captionTracks")
	if rawTracks.IsArray() {
		for _, item := range rawTracks.Array() {
			baseURL := strings.TrimSpace(item.Get("baseUrl").String())
			if parsed, err := url.Parse(baseURL); err != nil || parsed.Scheme != "https" || !IsYouTubeCaptionHostAllowed(parsed.Hostname()) {
				continue
			}
			langCode := firstNonEmpty(item.Get("languageCode").String(), "und")
			langName := firstNonEmpty(item.Get("name.simpleText").String(), item.Get("name.runs.0.text").String(), langCode)
			isAuto := strings.EqualFold(strings.TrimSpace(item.Get("kind").String()), "asr")
			probe.tracks = append(probe.tracks, CaptionTrack{
				Lang:            langName,
				LanguageCode:    langCode,
				Format:          "vtt",
				IsAutoGenerated: isAuto,
				URL:             baseURL,
			})
		}
	}
	return probe
}

func (s *Service) probeYouTubeUpstreamL2(ctx context.Context, videoID, reqLang string, charge ChargeCallback) ([]CaptionTrack, []TranscriptSegment, string, float64, *ResearchError) {
	unitUSD := s.unitPriceUSD("youtube-video")
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, "youtube-video", unitUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, "", 0, rErr
			}
			return nil, nil, "", 0, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	raw, rErr := s.doManagedGET(ctx, "youtube-video", s.Config.PathYouTubeVideoInfo, map[string]string{
		"video_id": videoID,
	})
	if rErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, "", 0, rErr
	}
	if commit != nil {
		if cErr := commit(unitUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, "", 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}

	parsed := gjson.ParseBytes(raw)
	var tracks []CaptionTrack
	for _, path := range []string{
		"data.captions.playerCaptionsTracklistRenderer.captionTracks",
		"data.subtitles",
		"data.caption_tracks",
	} {
		arr := parsed.Get(path)
		if !arr.IsArray() || len(arr.Array()) == 0 {
			continue
		}
		for _, item := range arr.Array() {
			u := firstNonEmpty(item.Get("baseUrl").String(), item.Get("url").String())
			if parsedURL, err := url.Parse(u); err != nil || parsedURL.Scheme != "https" || !IsYouTubeCaptionHostAllowed(parsedURL.Hostname()) {
				continue
			}
			code := firstNonEmpty(item.Get("languageCode").String(), item.Get("language_code").String(), item.Get("lang").String(), "und")
			tracks = append(tracks, CaptionTrack{
				Lang:            firstNonEmpty(item.Get("name.simpleText").String(), item.Get("lang").String(), code),
				LanguageCode:    code,
				Format:          "vtt",
				IsAutoGenerated: strings.EqualFold(item.Get("kind").String(), "asr") || item.Get("is_auto_generated").Bool(),
				URL:             u,
			})
		}
	}
	if len(tracks) > 0 {
		return tracks, nil, "", unitUSD, nil
	}

	// Optional subtitles endpoint when video info omitted tracks.
	subRaw, subErr := s.doManagedGET(ctx, "youtube-subtitles", s.Config.PathYouTubeSubtitles, map[string]string{
		"video_id": videoID,
		"lang":     reqLang,
	})
	if subErr != nil {
		return nil, nil, "", unitUSD, nil
	}
	subParsed := gjson.ParseBytes(subRaw)
	if vttStr := strings.TrimSpace(subParsed.Get("data.vtt").String()); vttStr != "" {
		if segs := ParseWebVTT(vttStr); len(segs) > 0 {
			return nil, segs, firstNonEmpty(subParsed.Get("data.language").String(), reqLang), unitUSD, nil
		}
	}
	if segArr := subParsed.Get("data.segments"); segArr.IsArray() && len(segArr.Array()) > 0 {
		segs := make([]TranscriptSegment, 0, len(segArr.Array()))
		for _, item := range segArr.Array() {
			text := strings.TrimSpace(whitespacePattern.ReplaceAllString(item.Get("text").String(), " "))
			if text == "" {
				continue
			}
			startMs := int(item.Get("start_ms").Int())
			endMs := int(item.Get("end_ms").Int())
			if startMs == 0 && item.Get("start").Exists() {
				startMs = int(item.Get("start").Float() * 1000)
				endMs = startMs + int(item.Get("dur").Float()*1000)
			}
			segs = append(segs, TranscriptSegment{StartMs: max(0, startMs), EndMs: max(startMs, endMs), Text: text})
		}
		if len(segs) > 0 {
			return nil, segs, firstNonEmpty(subParsed.Get("data.language").String(), reqLang), unitUSD, nil
		}
	}
	return nil, nil, "", unitUSD, nil
}

func (s *Service) runHeadASR(ctx context.Context, mediaURL string, req TranscriptRequest, charge ChargeCallback) ([]TranscriptSegment, string, float64, *ResearchError) {
	clipSec := min(req.HeadSec+5, maxASRClipSeconds)
	estUSD := s.asrEstimatedCostUSD(clipSec)
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && estUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, s.Config.ASRModel, estUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, "", 0, rErr
			}
			return nil, "", 0, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	audioBytes, clipErr := s.AudioClipper(ctx, mediaURL, clipSec)
	if clipErr != nil {
		if refund != nil {
			refund()
		}
		if rErr, ok := clipErr.(*ResearchError); ok {
			return nil, "", 0, rErr
		}
		return nil, "", 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, clipErr.Error(), false)
	}

	segs, lang, asrErr := s.transcribeAudioHead(ctx, audioBytes, req.Lang)
	if asrErr != nil {
		if refund != nil {
			refund()
		}
		return nil, "", 0, asrErr
	}
	if commit != nil {
		if cErr := commit(estUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, "", 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle ASR billing", false)
		}
	}
	return segs, lang, estUSD, nil
}

func (s *Service) fetchBestVTTFromTracks(ctx context.Context, tracks []CaptionTrack, reqLang string, hostCheck func(string) bool, referer string) ([]TranscriptSegment, CaptionTrack, *ResearchError) {
	selected, ok := SelectCaptionTrack(tracks, reqLang)
	if !ok {
		return nil, CaptionTrack{}, nil
	}
	ordered := make([]CaptionTrack, 0, len(tracks))
	ordered = append(ordered, selected)
	for _, tr := range tracks {
		if tr.URL != selected.URL {
			ordered = append(ordered, tr)
		}
	}
	for _, tr := range ordered {
		raw, status, err := s.fetchAllowedText(ctx, tr.URL, hostCheck, referer, maxCaptionBytes)
		if err != nil {
			if status == http.StatusForbidden || status == http.StatusTooManyRequests {
				return nil, tr, newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "caption CDN rejected access", false)
			}
			continue
		}
		if cues := ParseWebVTT(raw); len(cues) > 0 {
			return cues, tr, nil
		}
	}
	return nil, selected, nil
}

func (s *Service) fetchBestYouTubeCaption(ctx context.Context, tracks []CaptionTrack, reqLang string) ([]TranscriptSegment, CaptionTrack, *ResearchError) {
	selected, ok := SelectCaptionTrack(tracks, reqLang)
	if !ok {
		return nil, CaptionTrack{}, nil
	}
	for _, fmtName := range []string{"vtt", "json3", ""} {
		fetchURL := withQueryParam(selected.URL, "fmt", fmtName)
		raw, status, err := s.fetchAllowedText(ctx, fetchURL, IsYouTubeCaptionHostAllowed, "https://www.youtube.com/", maxCaptionBytes)
		if err != nil {
			if status == http.StatusForbidden || status == http.StatusTooManyRequests {
				return nil, selected, newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "YouTube timedtext rejected access", false)
			}
			continue
		}
		if strings.TrimSpace(raw) == "" {
			continue
		}
		switch fmtName {
		case "vtt":
			if cues := ParseWebVTT(raw); len(cues) > 0 {
				return cues, selected, nil
			}
		case "json3":
			if cues := ParseYouTubeJSON3([]byte(raw)); len(cues) > 0 {
				return cues, selected, nil
			}
		default:
			if cues := ParseTimedTextXML([]byte(raw)); len(cues) > 0 {
				return cues, selected, nil
			}
		}
	}
	return nil, selected, nil
}

func withQueryParam(rawURL, key, value string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := parsed.Query()
	if value == "" {
		q.Del(key)
	} else {
		q.Set(key, value)
	}
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

func (s *Service) fetchPublicHTML(ctx context.Context, targetURL, referer string, hostCheck func(string) bool) (string, int, bool, *ResearchError) {
	var body string
	var status int
	var blocked bool
	rErr := s.doWithSingleRetry(ctx, func(attemptCtx context.Context) (bool, *ResearchError) {
		raw, code, err := s.fetchAllowedText(attemptCtx, targetURL, hostCheck, referer, maxHTMLResponseBody)
		status = code
		if err != nil {
			if code == http.StatusForbidden || code == http.StatusTooManyRequests {
				blocked = true
				return false, newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "public page blocked access", false)
			}
			if isTransientNetErr(err) || isRetryableHTTPStatus(code) {
				return true, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "public page request timed out", true)
			}
			return false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to load public page", false)
		}
		body = raw
		return false, nil
	})
	return body, status, blocked, rErr
}

func (s *Service) fetchAllowedText(ctx context.Context, rawURL string, hostCheck func(string) bool, referer string, maxBytes int64) (string, int, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || !hostCheck(parsed.Hostname()) {
		return "", 0, fmt.Errorf("host not allowed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,text/vtt,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	if IsYouTubeHost(parsed.Hostname()) {
		req.Header.Set("Cookie", "CONSENT=YES+cb")
	}

	baseClient := s.publicHTTPClient()
	client := *baseClient
	baseRedirect := client.CheckRedirect
	client.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
		if (nextReq.URL.Scheme != "http" && nextReq.URL.Scheme != "https") || !hostCheck(nextReq.URL.Hostname()) {
			return fmt.Errorf("redirect host not allowed")
		}
		if len(via) >= 5 {
			return fmt.Errorf("too many redirects")
		}
		if baseRedirect != nil {
			return baseRedirect(nextReq, via)
		}
		return nil
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return "", resp.StatusCode, fmt.Errorf("response exceeds limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", resp.StatusCode, err
	}
	if int64(len(data)) > maxBytes {
		return "", resp.StatusCode, fmt.Errorf("response exceeds limit")
	}
	return string(data), resp.StatusCode, nil
}

// extractBalancedJSONAssignment locates `<varName> = { ... }` in HTML script blocks
// and returns the balanced JSON object literal.
func extractBalancedJSONAssignment(htmlBody, varName string) (string, bool) {
	idx := strings.Index(htmlBody, varName)
	if idx < 0 {
		return "", false
	}
	rest := htmlBody[idx+len(varName):]
	braceStart := strings.IndexByte(rest, '{')
	if braceStart < 0 {
		return "", false
	}
	// Guard against unrelated code far away from the assignment.
	if braceStart > 64 {
		return "", false
	}
	s := rest[braceStart:]
	depth := 0
	inString := false
	escaped := false
	for i := range len(s) {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1], true
			}
		}
	}
	return "", false
}

func buildTranscriptSuccess(platform string, target TargetURL, lang, tier string, segs []TranscriptSegment, req TranscriptRequest, costUSD float64) *TranscriptResponse {
	opening, headSegs, fullChars := TruncateOpening(segs, req.HeadSec, req.HeadChars)
	if headSegs == nil {
		headSegs = []TranscriptSegment{}
	}
	opening = SanitizeText(opening)
	for i := range headSegs {
		headSegs[i].Text = SanitizeText(headSegs[i].Text)
	}
	return &TranscriptResponse{
		Platform:      platform,
		VideoID:       target.VideoID,
		URL:           SanitizeText(target.URL),
		HasCaptions:   true,
		Reason:        nil,
		Language:      lang,
		SourceTier:    tier,
		OpeningText:   opening,
		Segments:      headSegs,
		FullTextChars: fullChars,
		CostUSD:       roundUSD(costUSD),
	}
}

func buildNoCaptionsResponse(platform string, target TargetURL, costUSD float64) *TranscriptResponse {
	reason := ReasonNoPlatformCaptions
	return &TranscriptResponse{
		Platform:      platform,
		VideoID:       target.VideoID,
		URL:           SanitizeText(target.URL),
		HasCaptions:   false,
		Reason:        &reason,
		Language:      "",
		SourceTier:    SourceTierNone,
		OpeningText:   "",
		Segments:      []TranscriptSegment{},
		FullTextChars: 0,
		CostUSD:       roundUSD(costUSD),
	}
}

func roundUSD(v float64) float64 {
	if v <= 0 {
		return 0
	}
	return math.Round(v*1e6) / 1e6
}
