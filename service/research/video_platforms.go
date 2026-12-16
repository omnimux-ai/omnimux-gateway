package research

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

var (
	xVideoDimsPattern       = regexp.MustCompile(`/(\d{2,4})x(\d{2,4})/`)
	awemeURLKeyCodecPattern = regexp.MustCompile(`(?i)(?:^|_)(bytevc2|bvc2|bytevc1|bvc1|h266|vvc1?|h265|hevc|hvc1|hev1|h264|avc1|avc3|avc|av01|av1|vp09|vp9|vp08|vp8)(?:_|$)`)
	xhsCodecsOrder          = []string{"h264", "h265", "av1"}
	bilibiliQualityMap      = map[int]string{
		16: "360p",
		32: "480p",
		64: "720p",
		80: "1080p",
	}
)

// ---------------------------------------------------------------------------
// TikTok
// ---------------------------------------------------------------------------

func (s *Service) extractTikTokVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	raw, callErr := s.doManagedGET(ctx, modelHintTikTokVideo, s.Config.PathTikTokVideo, map[string]string{
		"aweme_id": target.VideoID,
	})
	if callErr != nil {
		return nil, callErr
	}
	return parseTikTokVideo(raw, target, requestedQuality)
}

func parseTikTokVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	detail, fromItemStruct := unwrapTikTokDetail(root)
	if !detail.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing TikTok video detail", false)
	}
	if detail.Get("aweme_type").Int() == 150 || (detail.Get("image_post_info.images").IsArray() && len(detail.Get("image_post_info.images").Array()) > 0) {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only video posts are supported; TikTok photo posts cannot be extracted as MP4", false)
	}

	variants, warnings := collectAwemeVideoVariants(detail, PlatformTikTok, false)
	if len(variants) == 0 {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed TikTok video stream", false)
	}
	selected, selectedQuality, selectWarnings := selectVideoVariant(variants, requestedQuality)
	warnings = append(warnings, selectWarnings...)
	if warnings == nil {
		warnings = []string{}
	}

	durationSec := parseOptionalPositiveInt(detail.Get("video.duration"))
	if !fromItemStruct {
		durationSec = msResultToSeconds(detail.Get("video.duration"))
	}

	stats := detail.Get("statistics")
	if !stats.IsObject() {
		stats = detail.Get("stats")
	}

	coverURL := pickValidPlatformURLFromArrays(
		PlatformTikTok,
		detail.Get("video.origin_cover.url_list"),
		detail.Get("video.cover.url_list"),
		detail.Get("video.dynamic_cover.url_list"),
		detail.Get("video.cover"),
	)

	desc := SanitizeText(firstNonEmpty(detail.Get("desc").String(), detail.Get("title").String()))
	handle := SanitizeText(firstNonEmpty(detail.Get("author.unique_id").String(), detail.Get("author.uniqueId").String()))
	authorName := SanitizeText(firstNonEmpty(detail.Get("author.nickname").String(), handle))

	return &ResolvedVideo{
		Platform:         PlatformTikTok,
		ID:               firstNonEmpty(strings.TrimSpace(detail.Get("aweme_id").String()), strings.TrimSpace(detail.Get("id").String()), target.VideoID),
		URL:              target.URL,
		Title:            desc,
		Description:      desc,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(detail.Get("create_time"), detail.Get("createTime"))),
		DurationSec:      durationSec,
		Likes:            parseOptionalNonNegInt64(stats.Get("digg_count"), stats.Get("diggCount")),
		Comments:         parseOptionalNonNegInt64(stats.Get("comment_count"), stats.Get("commentCount")),
		Shares:           parseOptionalNonNegInt64(stats.Get("share_count"), stats.Get("shareCount")),
		Collects:         parseOptionalNonNegInt64(stats.Get("collect_count"), stats.Get("collectCount")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapTikTokDetail(root gjson.Result) (gjson.Result, bool) {
	if obj := firstObject(root.Get("data.aweme_detail"), root.Get("data.aweme_details.0")); obj.IsObject() {
		return obj, false
	}
	if obj := root.Get("data.itemInfo.itemStruct"); obj.IsObject() {
		return obj, true
	}
	if obj := root.Get("data"); obj.IsObject() && (obj.Get("video").IsObject() || obj.Get("aweme_id").Exists() || obj.Get("image_post_info").IsObject()) {
		return obj, false
	}
	return gjson.Result{}, false
}

// ---------------------------------------------------------------------------
// Douyin
// ---------------------------------------------------------------------------

func (s *Service) extractDouyinVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	var raw []byte
	var callErr *ResearchError
	if !target.IsShort && target.VideoID != "" {
		raw, callErr = s.doManagedGET(ctx, modelHintDouyinVideo, s.Config.PathDouyinVideo, map[string]string{
			"aweme_id": target.VideoID,
		})
	} else {
		raw, callErr = s.doManagedGET(ctx, modelHintDouyinVideoShare, s.Config.PathDouyinVideoByShare, map[string]string{
			"share_url": target.URL,
		})
	}
	if callErr != nil {
		return nil, callErr
	}
	return parseDouyinVideo(raw, target, requestedQuality)
}

func parseDouyinVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	aweme := unwrapDouyinAweme(root)
	if !aweme.IsObject() {
		if reason := root.Get("data.filter_list.0.reason"); reason.Exists() {
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, fmt.Sprintf("Douyin video unavailable (filter reason %d)", reason.Int()), false)
		}
		if reason := strings.TrimSpace(root.Get("data.filter_detail.filter_reason").String()); reason != "" {
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, fmt.Sprintf("Douyin video unavailable (filter reason %s)", reason), false)
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing Douyin video detail", false)
	}

	hasImages := (aweme.Get("images").IsArray() && len(aweme.Get("images").Array()) > 0) ||
		(aweme.Get("image_infos").IsArray() && len(aweme.Get("image_infos").Array()) > 0)
	if aweme.Get("aweme_type").Int() == 68 || (hasImages && !aweme.Get("video.play_addr.url_list").IsArray() && !aweme.Get("video.bit_rate").IsArray()) {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Douyin video posts are supported; image posts cannot be extracted as MP4", false)
	}

	variants, warnings := collectAwemeVideoVariants(aweme, PlatformDouyin, true)
	if len(variants) == 0 {
		if hasImages {
			return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Douyin video posts are supported; image posts cannot be extracted as MP4", false)
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed Douyin video stream", false)
	}
	selected, selectedQuality, selectWarnings := selectVideoVariant(variants, requestedQuality)
	warnings = append(warnings, selectWarnings...)
	if warnings == nil {
		warnings = []string{}
	}

	id := firstNonEmpty(strings.TrimSpace(aweme.Get("aweme_id").String()), strings.TrimSpace(aweme.Get("id").String()), target.VideoID)
	canonicalURL := target.URL
	if id != "" {
		canonicalURL = "https://www.douyin.com/video/" + id
	}

	stats := aweme.Get("statistics")
	if !stats.IsObject() {
		stats = aweme.Get("stats")
	}

	desc := SanitizeText(firstNonEmpty(aweme.Get("desc").String(), aweme.Get("title").String()))
	handle := SanitizeText(firstNonEmpty(
		aweme.Get("author.unique_id").String(),
		aweme.Get("author.short_id").String(),
		aweme.Get("author.sec_uid").String(),
	))
	authorName := SanitizeText(firstNonEmpty(aweme.Get("author.nickname").String(), handle))
	coverURL := pickValidPlatformURLFromArrays(
		PlatformDouyin,
		aweme.Get("video.origin_cover.url_list"),
		aweme.Get("video.cover.url_list"),
		aweme.Get("video.dynamic_cover.url_list"),
	)

	return &ResolvedVideo{
		Platform:         PlatformDouyin,
		ID:               id,
		URL:              canonicalURL,
		Title:            desc,
		Description:      desc,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(aweme.Get("create_time"), aweme.Get("createTime"))),
		DurationSec:      msResultToSeconds(aweme.Get("video.duration")),
		Likes:            parseOptionalNonNegInt64(stats.Get("digg_count"), stats.Get("diggCount")),
		Comments:         parseOptionalNonNegInt64(stats.Get("comment_count"), stats.Get("commentCount")),
		Shares:           parseOptionalNonNegInt64(stats.Get("share_count"), stats.Get("shareCount")),
		Collects:         parseOptionalNonNegInt64(stats.Get("collect_count"), stats.Get("collectCount")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapDouyinAweme(root gjson.Result) gjson.Result {
	if obj := firstObject(root.Get("data.aweme_detail"), root.Get("data.aweme_details.0"), root.Get("data.aweme_info")); obj.IsObject() {
		return obj
	}
	if obj := root.Get("data"); obj.IsObject() && (obj.Get("video").IsObject() || obj.Get("aweme_id").Exists() || obj.Get("aweme_type").Exists()) {
		return obj
	}
	return gjson.Result{}
}

// collectAwemeVideoVariants extracts ranked variants from TikTok/Douyin video payloads.
func collectAwemeVideoVariants(detail gjson.Result, platform string, preferNonWatermarkDouyin bool) ([]ResolvedVideoVariant, []string) {
	video := detail.Get("video")
	if !video.IsObject() {
		return nil, nil
	}

	pickURL := func(lists ...gjson.Result) string {
		if preferNonWatermarkDouyin {
			return pickPreferredDouyinURL(lists...)
		}
		return pickValidPlatformURLFromArrays(platform, lists...)
	}

	defaultW := parseOptionalPositiveInt(video.Get("width"))
	defaultH := parseOptionalPositiveInt(video.Get("height"))

	ranked := make([]rankedVideoVariant, 0, 6)
	seenURLs := make(map[string]struct{}, 6)
	if bitRates := video.Get("bit_rate"); bitRates.IsArray() {
		for i, br := range bitRates.Array() {
			streamURL := pickURL(br.Get("play_addr.url_list"), br.Get("play_addr.url"))
			if streamURL == "" {
				continue
			}
			seenURLs[streamURL] = struct{}{}
			w := parseOptionalPositiveInt(br.Get("play_addr.width"), br.Get("width"), video.Get("width"))
			h := parseOptionalPositiveInt(br.Get("play_addr.height"), br.Get("height"), video.Get("height"))
			gear := strings.TrimSpace(br.Get("gear_name").String())
			codec := detectAwemeVariantCodec(br)
			fallbackSpec := resolutionSpecOrFallback(w, h, "stream_"+strconv.Itoa(i+1))
			ranked = append(ranked, rankedVideoVariant{
				variant: ResolvedVideoVariant{
					Spec:          sanitizeVideoSpec(gear, fallbackSpec),
					UpstreamURL:   streamURL,
					Width:         w,
					Height:        h,
					Codec:         codec,
					BitrateKbps:   normalizeBitrateToKbps(br.Get("bit_rate")),
					FileSizeBytes: parseOptionalPositiveInt64(br.Get("play_addr.data_size")),
				},
			})
		}
	}

	variants := rankAndDedupeVideoVariants(ranked)
	var warnings []string

	// Include top-level play_addr as explicit "default" variant when valid and distinct,
	// or as the sole stream when bit_rate[] is absent.
	playURL := pickURL(
		video.Get("play_addr_h264.url_list"),
		video.Get("play_addr.url_list"),
		video.Get("playAddr"),
	)
	if playURL != "" {
		_, alreadyIncluded := seenURLs[playURL]
		if !alreadyIncluded || len(variants) == 0 {
			defaultCodec := ""
			if slices.ContainsFunc(video.Get("play_addr_h264.url_list").Array(), func(item gjson.Result) bool {
				return strings.TrimSpace(item.String()) == playURL
			}) {
				defaultCodec = "h264"
			} else if c := detectCodecFromURLKey(firstNonEmpty(video.Get("play_addr.url_key").String(), video.Get("playAddr.url_key").String())); c != "" {
				defaultCodec = c
			} else if v := video.Get("is_bytevc1").Int(); v == 2 {
				defaultCodec = "bytevc2"
			} else if v > 2 {
				defaultCodec = "bytevc" + strconv.FormatInt(v, 10)
			} else if v == 1 || video.Get("is_h265").Int() > 0 {
				defaultCodec = "h265"
			}
			variants = append(variants, ResolvedVideoVariant{
				Spec:          "default",
				UpstreamURL:   playURL,
				Width:         defaultW,
				Height:        defaultH,
				Codec:         defaultCodec,
				BitrateKbps:   normalizeBitrateToKbps(video.Get("bit_rate.0.bit_rate")),
				FileSizeBytes: parseOptionalPositiveInt64(video.Get("play_addr.data_size"), video.Get("play_addr_h264.data_size")),
			})
		}
	}

	if len(variants) == 0 {
		if dlURL := pickURL(video.Get("download_addr.url_list"), video.Get("downloadAddr")); dlURL != "" {
			variants = append(variants, ResolvedVideoVariant{
				Spec:          "download",
				UpstreamURL:   dlURL,
				Width:         defaultW,
				Height:        defaultH,
				FileSizeBytes: parseOptionalPositiveInt64(video.Get("download_addr.data_size")),
			})
			warnings = append(warnings, "play_addr unavailable; fell back to download_addr (may contain watermark)")
		}
	}

	return variants, warnings
}

func pickPreferredDouyinURL(lists ...gjson.Result) string {
	fallback := ""
	for _, list := range lists {
		var candidates []string
		if list.Type == gjson.String {
			candidates = []string{list.String()}
		} else if list.IsArray() {
			for _, item := range list.Array() {
				candidates = append(candidates, item.String())
			}
		}
		for _, raw := range candidates {
			if _, err := validatePlatformMediaURL(PlatformDouyin, raw); err != nil {
				continue
			}
			trimmed := strings.TrimSpace(raw)
			if !strings.Contains(strings.ToLower(trimmed), "/playwm/") {
				return trimmed
			}
			if fallback == "" {
				fallback = trimmed
			}
		}
	}
	return fallback
}

// ---------------------------------------------------------------------------
// Xiaohongshu
// ---------------------------------------------------------------------------

func (s *Service) extractXiaohongshuVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	query := map[string]string{}
	if !target.IsShort && target.VideoID != "" {
		query["note_id"] = target.VideoID
		if target.XsecToken != "" {
			query["xsec_token"] = target.XsecToken
		}
	} else {
		query["share_text"] = target.URL
	}
	raw, callErr := s.doManagedGET(ctx, modelHintXHSVideo, s.Config.PathXHSVideo, query)
	if callErr != nil {
		return nil, callErr
	}
	return parseXiaohongshuVideo(raw, target, requestedQuality)
}

func parseXiaohongshuVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	note := unwrapXiaohongshuNote(root)
	if !note.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream failed to resolve Xiaohongshu note", false)
	}
	noteType := strings.TrimSpace(note.Get("type").String())
	if strings.EqualFold(noteType, "normal") {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Xiaohongshu video notes are supported; image notes cannot be extracted as MP4", false)
	}

	variants := collectXiaohongshuVariants(note)
	if len(variants) == 0 {
		hasImageList := (note.Get("images_list").IsArray() && len(note.Get("images_list").Array()) > 0) ||
			(note.Get("image_list").IsArray() && len(note.Get("image_list").Array()) > 0)
		if !strings.EqualFold(noteType, "video") && !note.Get("video").IsObject() && hasImageList {
			return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Xiaohongshu video notes are supported; image notes cannot be extracted as MP4", false)
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed Xiaohongshu video stream", false)
	}
	selected, selectedQuality, warnings := selectVideoVariant(variants, requestedQuality)
	if warnings == nil {
		warnings = []string{}
	}

	id := firstNonEmpty(
		strings.TrimSpace(note.Get("note_id").String()),
		strings.TrimSpace(note.Get("id").String()),
		strings.TrimSpace(root.Get("data.data.items.0.id").String()),
		strings.TrimSpace(root.Get("data.items.0.id").String()),
		target.VideoID,
	)
	canonicalURL := target.URL
	if id != "" {
		canonicalURL = "https://www.xiaohongshu.com/explore/" + id
	}

	title := SanitizeText(firstNonEmpty(note.Get("title").String(), note.Get("display_title").String(), note.Get("desc").String()))
	desc := SanitizeText(firstNonEmpty(note.Get("desc").String(), title))
	parentUser := root.Get("data.data.0.user")
	handle := SanitizeText(firstNonEmpty(
		note.Get("user.userid").String(),
		note.Get("user.user_id").String(),
		note.Get("user.red_id").String(),
		parentUser.Get("userid").String(),
		parentUser.Get("user_id").String(),
		parentUser.Get("red_id").String(),
	))
	authorName := SanitizeText(firstNonEmpty(
		note.Get("user.nickname").String(),
		note.Get("nickname").String(),
		parentUser.Get("nickname").String(),
		parentUser.Get("name").String(),
		handle,
	))

	streamObj := firstObject(
		note.Get("video_info_v2.media.stream"),
		note.Get("video.media.stream"),
		note.Get("video.media_str_json.stream"),
	)
	durationSec := parseOptionalPositiveInt(
		note.Get("video_info_v2.media.video.duration"),
		note.Get("video.media.video.duration"),
		note.Get("video.capa.duration"),
		note.Get("video.media_str_json.video.duration"),
	)
	if durationSec == nil {
		rawDur := firstExistingResult(note.Get("video.duration"), note.Get("duration"))
		if rawDur.Exists() && rawDur.Int() > 0 {
			if rawDur.Float() > 1000 {
				durationSec = msResultToSeconds(rawDur)
			} else {
				v := int(rawDur.Int())
				durationSec = &v
			}
		}
	}
	if durationSec == nil {
		durationSec = msResultToSeconds(streamObj.Get("h264.0.duration"))
	}

	interact := note.Get("interact_info")
	if !interact.IsObject() {
		interact = note
	}

	coverURL := pickValidPlatformURL(
		PlatformXiaohongshu,
		normalizeHTTPSURL(note.Get("images_list.0.url").String()),
		normalizeHTTPSURL(note.Get("image_list.0.url_default").String()),
		normalizeHTTPSURL(note.Get("image_list.0.url_pre").String()),
		normalizeHTTPSURL(note.Get("image_list.0.info_list.0.url").String()),
		normalizeHTTPSURL(note.Get("cover.url_default").String()),
		normalizeHTTPSURL(note.Get("cover.url").String()),
		normalizeHTTPSURL(note.Get("video.cover").String()),
	)

	return &ResolvedVideo{
		Platform:         PlatformXiaohongshu,
		ID:               id,
		URL:              canonicalURL,
		Title:            title,
		Description:      desc,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(note.Get("time"), note.Get("create_time"))),
		DurationSec:      durationSec,
		Likes:            parseOptionalNonNegInt64(interact.Get("liked_count"), interact.Get("likes"), note.Get("liked_count")),
		Comments:         parseOptionalNonNegInt64(interact.Get("comment_count"), interact.Get("comments_count"), interact.Get("comments"), note.Get("comments_count")),
		Shares:           parseOptionalNonNegInt64(interact.Get("share_count"), interact.Get("shared_count"), interact.Get("shares"), note.Get("shared_count")),
		Collects:         parseOptionalNonNegInt64(interact.Get("collected_count"), interact.Get("collects"), note.Get("collected_count")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapXiaohongshuNote(root gjson.Result) gjson.Result {
	for _, candidate := range []gjson.Result{
		root.Get("data.data.items.0.note_card"),
		root.Get("data.data.0.note_list.0"),
		root.Get("data.data.0"),
		root.Get("data.items.0.note_card"),
		root.Get("data.note"),
		root.Get("data"),
	} {
		if candidate.IsObject() && (candidate.Get("note_id").Exists() ||
			candidate.Get("id").Exists() ||
			candidate.Get("type").Exists() ||
			candidate.Get("video_info_v2").IsObject() ||
			candidate.Get("video").IsObject() ||
			candidate.Get("images_list").IsArray() ||
			candidate.Get("image_list").IsArray()) {
			return candidate
		}
	}
	return gjson.Result{}
}

func collectXiaohongshuVariants(note gjson.Result) []ResolvedVideoVariant {
	streamObj := firstObject(
		note.Get("video_info_v2.media.stream"),
		note.Get("video.media.stream"),
		note.Get("video.media_str_json.stream"),
	)
	ranked := make([]rankedVideoVariant, 0, 4)
	if streamObj.IsObject() {
		for _, codec := range xhsCodecsOrder {
			list := streamObj.Get(codec)
			if !list.IsArray() {
				continue
			}
			for i, st := range list.Array() {
				streamURL := pickValidPlatformURLFromArrays(
					PlatformXiaohongshu,
					st.Get("master_url"),
					st.Get("backup_urls"),
				)
				if streamURL == "" {
					continue
				}
				w := parseOptionalPositiveInt(st.Get("width"))
				h := parseOptionalPositiveInt(st.Get("height"))
				qType := strings.TrimSpace(st.Get("quality_type").String())
				fallbackSpec := resolutionSpecOrFallback(w, h, codec+"_"+strconv.Itoa(i+1))
				if qType == "" {
					qType = fallbackSpec
				}
				ranked = append(ranked, rankedVideoVariant{
					variant: ResolvedVideoVariant{
						Spec:          sanitizeVideoSpec(qType, fallbackSpec),
						UpstreamURL:   streamURL,
						Width:         w,
						Height:        h,
						Codec:         codec,
						BitrateKbps:   normalizeBitrateToKbps(st.Get("video_bitrate")),
						FileSizeBytes: parseOptionalPositiveInt64(st.Get("size"), st.Get("file_size")),
					},
				})
			}
		}
	}

	variants := rankAndDedupeVideoVariants(ranked)
	if len(variants) == 0 {
		fallbackURL := pickValidPlatformURLFromArrays(
			PlatformXiaohongshu,
			note.Get("video.master_url"),
			note.Get("video.video_url"),
			note.Get("video.backup_urls"),
			note.Get("video_info_v2.media.video.url"),
			note.Get("video.url"),
		)
		if fallbackURL != "" {
			variants = append(variants, ResolvedVideoVariant{
				Spec:        "default",
				UpstreamURL: fallbackURL,
				Width:       parseOptionalPositiveInt(note.Get("video_info_v2.media.video.width"), note.Get("video.width")),
				Height:      parseOptionalPositiveInt(note.Get("video_info_v2.media.video.height"), note.Get("video.height")),
				Codec:       normalizeCodecLabel(note.Get("video.video_codec").String()),
			})
		}
	}
	return variants
}

// ---------------------------------------------------------------------------
// Kuaishou
// ---------------------------------------------------------------------------

func (s *Service) extractKuaishouVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	var raw []byte
	var callErr *ResearchError
	if !target.IsShort && target.VideoID != "" {
		raw, callErr = s.doManagedGET(ctx, modelHintKuaishouVideo, s.Config.PathKuaishouVideo, map[string]string{
			"photo_id": target.VideoID,
		})
	} else {
		raw, callErr = s.doManagedGET(ctx, modelHintKuaishouVideoURL, s.Config.PathKuaishouVideoByURL, map[string]string{
			"share_text": target.URL,
		})
	}
	if callErr != nil {
		return nil, callErr
	}
	return parseKuaishouVideo(raw, target, requestedQuality)
}

func parseKuaishouVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	photo := unwrapKuaishouPhoto(root)
	if !photo.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing Kuaishou video detail", false)
	}

	isAtlas := (photo.Get("ext_params.atlas.list").IsArray() && len(photo.Get("ext_params.atlas.list").Array()) > 0) ||
		strings.EqualFold(strings.TrimSpace(photo.Get("photoType").String()), "PICTURE")
	if isAtlas {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Kuaishou video posts are supported; photo atlas posts cannot be extracted as MP4", false)
	}

	variants := collectKuaishouVariants(photo)
	if len(variants) == 0 {
		if photo.Get("ext_params.atlas").IsObject() {
			return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Kuaishou video posts are supported; photo atlas posts cannot be extracted as MP4", false)
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed Kuaishou video stream", false)
	}
	selected, selectedQuality, warnings := selectVideoVariant(variants, requestedQuality)
	if warnings == nil {
		warnings = []string{}
	}

	id := firstNonEmpty(
		strings.TrimSpace(photo.Get("photoId").String()),
		strings.TrimSpace(photo.Get("photo_id").String()),
		strings.TrimSpace(photo.Get("id").String()),
		target.VideoID,
	)
	canonicalURL := target.URL
	if id != "" {
		canonicalURL = "https://www.kuaishou.com/short-video/" + id
	}

	desc := SanitizeText(firstNonEmpty(photo.Get("caption").String(), photo.Get("title").String()))
	handle := SanitizeText(firstNonEmpty(photo.Get("userEid").String(), photo.Get("userId").String(), photo.Get("author.id").String()))
	authorName := SanitizeText(firstNonEmpty(photo.Get("userName").String(), photo.Get("author.name").String(), handle))

	durationSec := msResultToSeconds(firstExistingResult(photo.Get("durationMs"), photo.Get("duration")))

	coverURL := pickValidPlatformURL(
		PlatformKuaishou,
		photo.Get("coverUrls.0.url").String(),
		photo.Get("coverUrl").String(),
		photo.Get("webpCoverUrls.0.url").String(),
		photo.Get("cover_url").String(),
	)

	return &ResolvedVideo{
		Platform:         PlatformKuaishou,
		ID:               id,
		URL:              canonicalURL,
		Title:            desc,
		Description:      desc,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(photo.Get("timestamp"), photo.Get("createTime"))),
		DurationSec:      durationSec,
		Likes:            parseOptionalNonNegInt64(photo.Get("likeCount"), photo.Get("like_count"), photo.Get("realLikeCount")),
		Comments:         parseOptionalNonNegInt64(photo.Get("commentCount"), photo.Get("comment_count")),
		Shares:           parseOptionalNonNegInt64(photo.Get("shareCount"), photo.Get("share_count")),
		Collects:         parseOptionalNonNegInt64(photo.Get("collectCount"), photo.Get("collect_count")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapKuaishouPhoto(root gjson.Result) gjson.Result {
	for _, candidate := range []gjson.Result{
		root.Get("data.photo"),
		root.Get("data.visionVideoDetail.photo"),
		root.Get("data.photos.0"),
		root.Get("data.data.photo"),
		root.Get("data"),
	} {
		if candidate.IsObject() && (candidate.Get("photoId").Exists() ||
			candidate.Get("photo_id").Exists() ||
			candidate.Get("main_mv_urls").Exists() ||
			candidate.Get("mainMvUrls").Exists() ||
			candidate.Get("photoUrl").Exists() ||
			candidate.Get("manifest").IsObject() ||
			candidate.Get("ext_params.atlas").IsObject()) {
			return candidate
		}
	}
	return gjson.Result{}
}

func collectKuaishouVariants(photo gjson.Result) []ResolvedVideoVariant {
	defaultW := parseOptionalPositiveInt(photo.Get("width"), photo.Get("ext_params.w"))
	defaultH := parseOptionalPositiveInt(photo.Get("height"), photo.Get("ext_params.h"))

	ranked := make([]rankedVideoVariant, 0, 4)
	seenURLs := make(map[string]struct{}, 4)

	addStream := func(specRaw, rawURL, codecRaw string, w, h, bitrateKbps *int, fileSize *int64) {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" || strings.Contains(strings.ToLower(trimmed), ".m3u8") {
			return
		}
		if _, err := validatePlatformMediaURL(PlatformKuaishou, trimmed); err != nil {
			return
		}
		if _, dup := seenURLs[trimmed]; dup {
			return
		}
		seenURLs[trimmed] = struct{}{}
		ranked = append(ranked, rankedVideoVariant{
			variant: ResolvedVideoVariant{
				Spec:          specRaw,
				UpstreamURL:   trimmed,
				Width:         w,
				Height:        h,
				Codec:         normalizeCodecLabel(codecRaw),
				BitrateKbps:   bitrateKbps,
				FileSizeBytes: fileSize,
			},
		})
	}

	if reps := photo.Get("manifest.adaptationSet.0.representation"); reps.IsArray() {
		for i, rep := range reps.Array() {
			chosenURL := pickValidPlatformURLFromArrays(PlatformKuaishou, rep.Get("url"), rep.Get("backupUrl"))
			if chosenURL == "" {
				continue
			}
			w := parseOptionalPositiveInt(rep.Get("width"))
			h := parseOptionalPositiveInt(rep.Get("height"))
			spec := firstNonEmpty(rep.Get("qualityLabel").String(), rep.Get("qualityType").String(), resolutionSpecOrFallback(w, h, "stream_"+strconv.Itoa(i+1)))
			addStream(
				spec,
				chosenURL,
				firstNonEmpty(rep.Get("videoCodec").String(), rep.Get("codec").String()),
				w,
				h,
				normalizeBitrateToKbps(rep.Get("avgBitrate"), rep.Get("maxBitrate")),
				parseOptionalPositiveInt64(rep.Get("fileSize")),
			)
		}
	}

	for _, mvField := range []string{"main_mv_urls", "mainMvUrls"} {
		if arr := photo.Get(mvField); arr.IsArray() {
			for i, item := range arr.Array() {
				addStream("stream_"+strconv.Itoa(i+1), item.Get("url").String(), "", defaultW, defaultH, nil, nil)
			}
		}
	}

	if len(ranked) == 0 {
		if u := pickValidPlatformURL(PlatformKuaishou, photo.Get("photoUrl").String()); u != "" {
			addStream("default", u, "h264", defaultW, defaultH, nil, nil)
		}
		if u := pickValidPlatformURL(PlatformKuaishou, photo.Get("photoH265Url").String()); u != "" {
			addStream("h265", u, "h265", defaultW, defaultH, nil, nil)
		}
	}

	return rankAndDedupeVideoVariants(ranked)
}

// ---------------------------------------------------------------------------
// Instagram
// ---------------------------------------------------------------------------

func (s *Service) extractInstagramVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	raw, callErr := s.doManagedGET(ctx, modelHintInstagramVideo, s.Config.PathInstagramVideo, map[string]string{
		"post_url": target.URL,
	})
	if callErr != nil {
		return nil, callErr
	}
	return parseInstagramVideo(raw, target, requestedQuality)
}

func parseInstagramVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	item := unwrapInstagramItem(root)
	if !item.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing Instagram post detail", false)
	}

	var warnings []string
	videoNode := item
	hasTopVideo := (item.Get("video_versions").IsArray() && len(item.Get("video_versions").Array()) > 0) ||
		strings.TrimSpace(item.Get("video_url").String()) != ""

	if !hasTopVideo {
		videoNodes := collectInstagramCarouselVideos(item)
		if len(videoNodes) > 0 {
			videoNode = videoNodes[0]
			if len(videoNodes) > 1 {
				warnings = append(warnings, "carousel post contains multiple videos; extracted the first video")
			}
		} else {
			if item.Get("media_type").Int() == 1 ||
				item.Get("image_versions2").IsObject() ||
				item.Get("display_url").Exists() ||
				(item.Get("carousel_media").IsArray() && len(item.Get("carousel_media").Array()) > 0) ||
				(item.Get("edge_sidecar_to_children.edges").IsArray() && len(item.Get("edge_sidecar_to_children.edges").Array()) > 0) {
				return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only Instagram video or Reel posts are supported; image posts cannot be extracted as MP4", false)
			}
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing Instagram video streams", false)
		}
	}

	variants := collectInstagramVariants(videoNode)
	if len(variants) == 0 {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed Instagram video stream", false)
	}
	selected, selectedQuality, selectWarnings := selectVideoVariant(variants, requestedQuality)
	warnings = append(warnings, selectWarnings...)
	if warnings == nil {
		warnings = []string{}
	}

	id := firstNonEmpty(
		firstStringField(item, "code", "shortcode", "pk", "id"),
		target.VideoID,
	)
	caption := SanitizeText(firstStringField(item, "caption.text", "edge_media_to_caption.edges.0.node.text", "title"))
	handle := SanitizeText(firstStringField(item, "user.username", "owner.username", "username"))
	authorName := SanitizeText(firstNonEmpty(firstStringField(item, "user.full_name", "owner.full_name", "full_name"), handle))
	coverURL := pickValidPlatformURL(
		PlatformInstagram,
		videoNode.Get("image_versions2.candidates.0.url").String(),
		item.Get("image_versions2.candidates.0.url").String(),
		item.Get("display_url").String(),
		item.Get("thumbnail_url").String(),
	)

	return &ResolvedVideo{
		Platform:         PlatformInstagram,
		ID:               id,
		URL:              target.URL,
		Title:            caption,
		Description:      caption,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(item.Get("taken_at"), item.Get("taken_at_timestamp"))),
		DurationSec:      floatSecondsToPositiveInt(videoNode.Get("video_duration"), item.Get("video_duration")),
		Likes:            parseOptionalNonNegInt64(item.Get("like_count"), item.Get("edge_liked_by.count"), item.Get("edge_media_preview_like.count")),
		Comments:         parseOptionalNonNegInt64(item.Get("comment_count"), item.Get("edge_media_to_comment.count")),
		Shares:           parseOptionalNonNegInt64(item.Get("reshare_count"), item.Get("share_count")),
		Collects:         parseOptionalNonNegInt64(item.Get("save_count")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapInstagramItem(root gjson.Result) gjson.Result {
	for _, candidate := range []gjson.Result{
		root.Get("data.items.0"),
		root.Get("data.xdt_shortcode_media"),
		root.Get("data.graphql.shortcode_media"),
		root.Get("data.media"),
		root.Get("data"),
	} {
		if candidate.IsObject() && (candidate.Get("code").Exists() ||
			candidate.Get("shortcode").Exists() ||
			candidate.Get("pk").Exists() ||
			candidate.Get("id").Exists() ||
			candidate.Get("video_versions").IsArray() ||
			candidate.Get("carousel_media").IsArray() ||
			candidate.Get("edge_sidecar_to_children").IsObject() ||
			candidate.Get("media_type").Exists()) {
			return candidate
		}
	}
	return gjson.Result{}
}

func collectInstagramCarouselVideos(item gjson.Result) []gjson.Result {
	var nodes []gjson.Result
	for _, child := range item.Get("carousel_media").Array() {
		if (child.Get("video_versions").IsArray() && len(child.Get("video_versions").Array()) > 0) || strings.TrimSpace(child.Get("video_url").String()) != "" {
			nodes = append(nodes, child)
		}
	}
	if len(nodes) > 0 {
		return nodes
	}
	for _, edge := range item.Get("edge_sidecar_to_children.edges").Array() {
		node := edge.Get("node")
		if node.IsObject() && ((node.Get("video_versions").IsArray() && len(node.Get("video_versions").Array()) > 0) || strings.TrimSpace(node.Get("video_url").String()) != "") {
			nodes = append(nodes, node)
		}
	}
	return nodes
}

func collectInstagramVariants(node gjson.Result) []ResolvedVideoVariant {
	ranked := make([]rankedVideoVariant, 0, 4)
	if versions := node.Get("video_versions"); versions.IsArray() {
		for i, v := range versions.Array() {
			rawURL := strings.TrimSpace(v.Get("url").String())
			if _, err := validatePlatformMediaURL(PlatformInstagram, rawURL); err != nil {
				continue
			}
			w := parseOptionalPositiveInt(v.Get("width"))
			h := parseOptionalPositiveInt(v.Get("height"))
			spec := resolutionSpecOrFallback(w, h, "stream_"+strconv.Itoa(i+1))
			ranked = append(ranked, rankedVideoVariant{
				variant: ResolvedVideoVariant{
					Spec:        spec,
					UpstreamURL: rawURL,
					Width:       w,
					Height:      h,
				},
			})
		}
	}
	variants := rankAndDedupeVideoVariants(ranked)
	if len(variants) == 0 {
		if rawURL := pickValidPlatformURL(PlatformInstagram, node.Get("video_url").String()); rawURL != "" {
			variants = append(variants, ResolvedVideoVariant{
				Spec:        "default",
				UpstreamURL: rawURL,
				Width:       parseOptionalPositiveInt(node.Get("original_width"), node.Get("dimensions.width")),
				Height:      parseOptionalPositiveInt(node.Get("original_height"), node.Get("dimensions.height")),
			})
		}
	}
	return variants
}

// ---------------------------------------------------------------------------
// X (Twitter)
// ---------------------------------------------------------------------------

func (s *Service) extractXVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	raw, callErr := s.doManagedGET(ctx, modelHintXVideo, s.Config.PathXVideo, map[string]string{
		"tweet_id": target.VideoID,
	})
	if callErr != nil {
		return nil, callErr
	}
	return parseXVideo(raw, target, requestedQuality)
}

func parseXVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	tweet := unwrapXTweet(root)
	if !tweet.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing X tweet detail", false)
	}

	videoMedias := collectXVideoMediaEntries(tweet)
	if len(videoMedias) == 0 {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only X tweets with video are supported; text or image tweets cannot be extracted as MP4", false)
	}

	var warnings []string
	if len(videoMedias) > 1 {
		warnings = append(warnings, "tweet contains multiple videos; extracted the first video")
	}

	primaryMedia := videoMedias[0]
	variants := collectXMP4Variants(primaryMedia)
	if len(variants) == 0 {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed X MP4 video stream", false)
	}
	selected, selectedQuality, selectWarnings := selectVideoVariant(variants, requestedQuality)
	warnings = append(warnings, selectWarnings...)
	if warnings == nil {
		warnings = []string{}
	}

	id := firstNonEmpty(
		tweet.Get("tweet_id").String(),
		tweet.Get("rest_id").String(),
		tweet.Get("id_str").String(),
		target.VideoID,
	)
	text := SanitizeText(firstNonEmpty(
		tweet.Get("text").String(),
		tweet.Get("legacy.full_text").String(),
		tweet.Get("full_text").String(),
	))
	handle := SanitizeText(firstNonEmpty(
		tweet.Get("author.screen_name").String(),
		tweet.Get("user_info.screen_name").String(),
		tweet.Get("core.user_results.result.legacy.screen_name").String(),
		tweet.Get("core.user_results.result.core.screen_name").String(),
	))
	authorName := SanitizeText(firstNonEmpty(
		tweet.Get("author.name").String(),
		tweet.Get("user_info.name").String(),
		tweet.Get("core.user_results.result.legacy.name").String(),
		tweet.Get("core.user_results.result.core.name").String(),
		handle,
	))
	coverURL := pickValidPlatformURL(
		PlatformX,
		primaryMedia.Get("media_url_https").String(),
		tweet.Get("media.photo.0.media_url_https").String(),
	)

	return &ResolvedVideo{
		Platform:         PlatformX,
		ID:               id,
		URL:              target.URL,
		Title:            text,
		Description:      text,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      parseTimeStringToRFC3339Ptr(firstNonEmpty(tweet.Get("created_at").String(), tweet.Get("legacy.created_at").String())),
		DurationSec:      msResultToSeconds(firstExistingResult(primaryMedia.Get("video_info.duration_millis"), primaryMedia.Get("duration_millis"))),
		Likes:            parseOptionalNonNegInt64(tweet.Get("favorites"), tweet.Get("favorite_count"), tweet.Get("likes"), tweet.Get("legacy.favorite_count")),
		Comments:         parseOptionalNonNegInt64(tweet.Get("replies"), tweet.Get("reply_count"), tweet.Get("legacy.reply_count")),
		Shares:           parseOptionalNonNegInt64(tweet.Get("retweets"), tweet.Get("retweet_count"), tweet.Get("legacy.retweet_count")),
		Collects:         parseOptionalNonNegInt64(tweet.Get("bookmarks"), tweet.Get("bookmark_count"), tweet.Get("legacy.bookmark_count")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapXTweet(root gjson.Result) gjson.Result {
	for _, candidate := range []gjson.Result{
		root.Get("data.tweetResult.result.tweet"),
		root.Get("data.tweetResult.result"),
		root.Get("data"),
		root,
	} {
		if candidate.IsObject() && (candidate.Get("tweet_id").Exists() ||
			candidate.Get("rest_id").Exists() ||
			candidate.Get("id_str").Exists() ||
			candidate.Get("legacy").IsObject() ||
			candidate.Get("media").Exists() ||
			candidate.Get("text").Exists()) {
			return candidate
		}
	}
	return gjson.Result{}
}

func collectXVideoMediaEntries(tweet gjson.Result) []gjson.Result {
	if arr := tweet.Get("media.video"); arr.IsArray() && len(arr.Array()) > 0 {
		return arr.Array()
	}
	var out []gjson.Result
	for _, arr := range []gjson.Result{
		tweet.Get("media"),
		tweet.Get("legacy.extended_entities.media"),
		tweet.Get("extended_entities.media"),
	} {
		if !arr.IsArray() {
			continue
		}
		for _, m := range arr.Array() {
			mt := strings.ToLower(strings.TrimSpace(m.Get("type").String()))
			if mt == "video" || mt == "animated_gif" {
				out = append(out, m)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func collectXMP4Variants(mediaEntry gjson.Result) []ResolvedVideoVariant {
	rawVariants := firstArrayResult(mediaEntry, "video_info.variants", "variants")
	ranked := make([]rankedVideoVariant, 0, len(rawVariants))
	for _, v := range rawVariants {
		if !strings.EqualFold(strings.TrimSpace(v.Get("content_type").String()), "video/mp4") {
			continue
		}
		rawURL := strings.TrimSpace(v.Get("url").String())
		if _, err := validatePlatformMediaURL(PlatformX, rawURL); err != nil {
			continue
		}
		var w, h *int
		if dims := xVideoDimsPattern.FindStringSubmatch(rawURL); len(dims) == 3 {
			if pw, err := strconv.Atoi(dims[1]); err == nil && pw > 0 {
				w = &pw
			}
			if ph, err := strconv.Atoi(dims[2]); err == nil && ph > 0 {
				h = &ph
			}
		}
		brKbps := normalizeBitrateToKbps(v.Get("bitrate"))
		spec := resolutionSpecOrFallback(w, h, "default")
		if h == nil && brKbps != nil {
			spec = strconv.Itoa(*brKbps) + "kbps"
		}
		ranked = append(ranked, rankedVideoVariant{
			variant: ResolvedVideoVariant{
				Spec:        spec,
				UpstreamURL: rawURL,
				Width:       w,
				Height:      h,
				BitrateKbps: brKbps,
			},
		})
	}
	return rankAndDedupeVideoVariants(ranked)
}

// ---------------------------------------------------------------------------
// Bilibili (2-step progressive MP4)
// ---------------------------------------------------------------------------

func (s *Service) extractBilibiliVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, int, *ResearchError) {
	infoQuery := map[string]string{}
	if strings.HasPrefix(strings.ToLower(target.VideoID), "av") {
		infoQuery["aid"] = strings.TrimPrefix(strings.ToLower(target.VideoID), "av")
	} else {
		infoQuery["bv_id"] = target.VideoID
	}

	infoRaw, infoErr := s.doManagedGET(ctx, modelHintBilibiliVideo, s.Config.PathBilibiliVideo, infoQuery)
	if infoErr != nil {
		return nil, 1, infoErr
	}

	infoRoot := gjson.ParseBytes(infoRaw)
	if !infoRoot.IsObject() {
		return nil, 1, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object Bilibili video metadata", false)
	}
	info := unwrapBilibiliDataObject(infoRoot)
	if !info.IsObject() {
		return nil, 1, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing Bilibili video metadata", false)
	}

	bvid := strings.TrimSpace(info.Get("bvid").String())
	if bvid == "" && strings.HasPrefix(target.VideoID, "BV") {
		bvid = target.VideoID
	}
	cid, pageDuration, pageErr := selectBilibiliPartCID(info, target.Page)
	if pageErr != nil {
		return nil, 1, pageErr
	}
	if bvid == "" || cid <= 0 {
		return nil, 1, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream Bilibili metadata missing bvid or cid", false)
	}

	if pubRaw, ok := s.fetchBilibiliPublicPlayURL(ctx, bvid, cid); ok {
		if resolved, parseErr := parseBilibiliVideo(info, pageDuration, bvid, pubRaw, target, requestedQuality); parseErr == nil {
			return resolved, 1, nil
		}
	}

	playRaw, playErr := s.doManagedGET(ctx, modelHintBilibiliPlayURL, s.Config.PathBilibiliPlayURL, map[string]string{
		"bv_id": bvid,
		"cid":   strconv.FormatInt(cid, 10),
	})
	if playErr != nil {
		return nil, 2, playErr
	}
	resolved, parseErr := parseBilibiliVideo(info, pageDuration, bvid, playRaw, target, requestedQuality)
	if parseErr != nil {
		return nil, 2, parseErr
	}
	return resolved, 2, nil
}

func (s *Service) fetchBilibiliPublicPlayURL(ctx context.Context, bvid string, cid int64) ([]byte, bool) {
	baseEndpoint := strings.TrimSpace(s.Config.BilibiliPublicPlayURL)
	if baseEndpoint == "" {
		return nil, false
	}
	parsed, err := url.Parse(baseEndpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return nil, false
	}
	q := parsed.Query()
	q.Set("bvid", bvid)
	q.Set("cid", strconv.FormatInt(cid, 10))
	q.Set("qn", "64")
	q.Set("fnval", "1")
	q.Set("platform", "html5")
	q.Set("high_quality", "1")
	parsed.RawQuery = q.Encode()

	timeout := s.Config.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Accept", "application/json")

	resp, err := s.publicHTTPClient().Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamResponseBody+1))
	if err != nil || len(raw) > maxUpstreamResponseBody {
		return nil, false
	}
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, false
	}
	code := root.Get("code")
	if !code.Exists() || code.Int() != 0 {
		return nil, false
	}
	return raw, true
}

func selectBilibiliPartCID(info gjson.Result, requestedPage int) (int64, *int, *ResearchError) {
	pages := info.Get("pages").Array()
	pageNum := max(1, requestedPage)
	if pageNum > 1 {
		for _, p := range pages {
			if int(p.Get("page").Int()) == pageNum && p.Get("cid").Int() > 0 {
				return p.Get("cid").Int(), parseOptionalPositiveInt(p.Get("duration")), nil
			}
		}
		if len(pages) >= pageNum && pages[pageNum-1].Get("cid").Int() > 0 {
			p := pages[pageNum-1]
			return p.Get("cid").Int(), parseOptionalPositiveInt(p.Get("duration")), nil
		}
		return 0, nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, fmt.Sprintf("requested Bilibili part p=%d does not exist", pageNum), false)
	}

	cid := info.Get("cid").Int()
	var partDur *int
	if len(pages) > 0 {
		if cid <= 0 {
			cid = pages[0].Get("cid").Int()
		}
		partDur = parseOptionalPositiveInt(pages[0].Get("duration"))
	}
	return cid, partDur, nil
}

func parseBilibiliVideo(info gjson.Result, partDuration *int, bvid string, playRaw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	playRoot := gjson.ParseBytes(playRaw)
	if !playRoot.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object Bilibili playurl payload", false)
	}
	play := unwrapBilibiliDataObject(playRoot)
	if !play.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing Bilibili playurl data", false)
	}

	durls := play.Get("durl").Array()
	if len(durls) == 0 {
		if play.Get("dash.video").IsArray() && len(play.Get("dash.video").Array()) > 0 {
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "Bilibili returned DASH-only separated streams without a progressive MP4 stream", false)
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream Bilibili playurl response missing progressive durl stream", false)
	}
	if len(durls) > 1 {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "Bilibili returned multi-segment playback; single-file progressive MP4 is required", false)
	}

	seg := durls[0]
	var candidates []string
	if u := strings.TrimSpace(seg.Get("url").String()); u != "" {
		candidates = append(candidates, normalizeProtocolRelative(u))
	}
	for _, field := range []string{"backup_url", "backupUrl"} {
		for _, bu := range seg.Get(field).Array() {
			if trimmed := strings.TrimSpace(bu.String()); trimmed != "" {
				candidates = append(candidates, normalizeProtocolRelative(trimmed))
			}
		}
	}
	streamURL := pickValidPlatformURL(PlatformBilibili, candidates...)
	if streamURL == "" {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned no allowed Bilibili media URL", false)
	}

	qCode := int(play.Get("quality").Int())
	spec, ok := bilibiliQualityMap[qCode]
	if !ok {
		if qCode > 0 {
			spec = "q" + strconv.Itoa(qCode)
		} else {
			spec = "default"
		}
	}

	var warnings []string
	if format := strings.ToLower(strings.TrimSpace(play.Get("format").String())); format != "" && !strings.Contains(format, "mp4") {
		warnings = append(warnings, fmt.Sprintf("Bilibili stream container format is %q rather than mp4", format))
	}

	variants := []ResolvedVideoVariant{
		{
			Spec:          spec,
			UpstreamURL:   streamURL,
			FileSizeBytes: parseOptionalPositiveInt64(seg.Get("size")),
		},
	}
	selected, selectedQuality, selectWarnings := selectVideoVariant(variants, requestedQuality)
	warnings = append(warnings, selectWarnings...)
	if warnings == nil {
		warnings = []string{}
	}

	durationSec := partDuration
	if durationSec == nil {
		durationSec = parseOptionalPositiveInt(info.Get("duration"))
	}
	if durationSec == nil {
		durationSec = msResultToSeconds(seg.Get("length"))
	}

	canonicalURL := "https://www.bilibili.com/video/" + bvid
	if target.Page > 1 {
		canonicalURL += "?p=" + strconv.Itoa(target.Page)
	}

	title := SanitizeText(firstNonEmpty(info.Get("title").String(), info.Get("desc").String()))
	desc := SanitizeText(firstNonEmpty(info.Get("desc").String(), title))
	authorName := SanitizeText(strings.TrimSpace(info.Get("owner.name").String()))
	handle := ""
	if mid := info.Get("owner.mid").Int(); mid > 0 {
		handle = strconv.FormatInt(mid, 10)
	}
	if handle == "" {
		handle = authorName
	}

	coverURL := pickValidPlatformURL(PlatformBilibili, normalizeHTTPSURL(info.Get("pic").String()))
	stat := info.Get("stat")

	return &ResolvedVideo{
		Platform:         PlatformBilibili,
		ID:               bvid,
		URL:              canonicalURL,
		Title:            title,
		Description:      desc,
		AuthorHandle:     handle,
		AuthorName:       authorName,
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(info.Get("pubdate"), info.Get("ctime"))),
		DurationSec:      durationSec,
		Likes:            parseOptionalNonNegInt64(stat.Get("like")),
		Comments:         parseOptionalNonNegInt64(stat.Get("reply")),
		Shares:           parseOptionalNonNegInt64(stat.Get("share")),
		Collects:         parseOptionalNonNegInt64(stat.Get("favorite")),
		CoverUpstreamURL: coverURL,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func unwrapBilibiliDataObject(root gjson.Result) gjson.Result {
	if obj := root.Get("data.data"); obj.IsObject() {
		return obj
	}
	if obj := root.Get("data"); obj.IsObject() {
		return obj
	}
	return root
}

// ---------------------------------------------------------------------------
// Shared parser helpers
// ---------------------------------------------------------------------------

func firstObject(results ...gjson.Result) gjson.Result {
	for _, r := range results {
		if r.IsObject() {
			return r
		}
	}
	return gjson.Result{}
}

func firstExistingResult(results ...gjson.Result) gjson.Result {
	for _, r := range results {
		if r.Exists() && r.Type != gjson.Null {
			return r
		}
	}
	return gjson.Result{}
}

func msResultToSeconds(res gjson.Result) *int {
	if !res.Exists() || res.Type == gjson.Null {
		return nil
	}
	ms := res.Float()
	if ms <= 0 {
		return nil
	}
	secs := max(1, int(math.Round(ms/1000.0)))
	return &secs
}

func floatSecondsToPositiveInt(results ...gjson.Result) *int {
	for _, res := range results {
		if res.Exists() && res.Float() > 0 {
			secs := max(1, int(math.Round(res.Float())))
			return &secs
		}
	}
	return nil
}

func normalizeBitrateToKbps(results ...gjson.Result) *int {
	for _, res := range results {
		if !res.Exists() || res.Int() <= 0 {
			continue
		}
		raw := res.Int()
		if raw > 100000 {
			raw /= 1000
		}
		if raw > 0 {
			v := int(raw)
			return &v
		}
	}
	return nil
}

func detectCodecFromURLKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if m := awemeURLKeyCodecPattern.FindStringSubmatch(trimmed); len(m) == 2 {
		return normalizeCodecLabel(m[1])
	}
	return ""
}

func detectAwemeVariantCodec(br gjson.Result) string {
	for _, key := range []string{
		br.Get("play_addr.url_key").String(),
		br.Get("PlayAddr.UrlKey").String(),
		br.Get("url_key").String(),
	} {
		if c := detectCodecFromURLKey(key); c != "" {
			return c
		}
	}

	if br.Get("is_bytevc2").Int() > 0 || br.Get("bytevc2").Int() > 0 {
		return "bytevc2"
	}
	if br.Get("is_av1").Int() > 0 {
		return "av1"
	}
	if v := br.Get("is_bytevc1").Int(); v == 2 {
		return "bytevc2"
	} else if v > 2 {
		return "bytevc" + strconv.FormatInt(v, 10)
	} else if v == 1 {
		return "h265"
	}
	if br.Get("is_h265").Int() > 0 {
		return "h265"
	}

	candidates := []gjson.Result{
		br.Get("codec_type"),
		br.Get("codec"),
		br.Get("video_codec"),
	}
	if ve := br.Get("video_extra"); ve.Exists() && ve.Type != gjson.Null {
		if ve.Type == gjson.String {
			rawExtra := strings.TrimSpace(ve.String())
			if strings.HasPrefix(rawExtra, "{") {
				parsedExtra := gjson.Parse(rawExtra)
				candidates = append(candidates, parsedExtra.Get("codec_type"), parsedExtra.Get("codec"))
			}
		} else if ve.IsObject() {
			candidates = append(candidates, ve.Get("codec_type"), ve.Get("codec"))
		}
	}
	for _, res := range candidates {
		if !res.Exists() || res.Type == gjson.Null {
			continue
		}
		val := strings.TrimSpace(res.String())
		if val == "" {
			continue
		}
		switch val {
		case "0":
			return "h264"
		case "1":
			return "h265"
		case "2":
			return "bytevc2"
		default:
			return normalizeCodecLabel(val)
		}
	}

	lowerGear := strings.ToLower(strings.TrimSpace(br.Get("gear_name").String()))
	switch {
	case strings.Contains(lowerGear, "bytevc2"), strings.Contains(lowerGear, "bvc2"):
		return "bytevc2"
	case strings.Contains(lowerGear, "h266"), strings.Contains(lowerGear, "vvc"):
		return "vvc"
	case strings.Contains(lowerGear, "av1"), strings.Contains(lowerGear, "av01"):
		return "av1"
	case strings.Contains(lowerGear, "vp9"), strings.Contains(lowerGear, "vp09"):
		return "vp9"
	case strings.Contains(lowerGear, "vp8"), strings.Contains(lowerGear, "vp08"):
		return "vp8"
	case strings.Contains(lowerGear, "bytevc1"), strings.Contains(lowerGear, "bvc1"), strings.Contains(lowerGear, "h265"), strings.Contains(lowerGear, "hevc"):
		return "h265"
	case strings.Contains(lowerGear, "h264"), strings.Contains(lowerGear, "avc"):
		return "h264"
	}

	return "h264"
}

func normalizeCodecLabel(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "bytevc2"), strings.Contains(lower, "bvc2"):
		return "bytevc2"
	case strings.Contains(lower, "266"), strings.Contains(lower, "vvc"):
		return "vvc"
	case strings.Contains(lower, "av1"), strings.Contains(lower, "av01"):
		return "av1"
	case strings.Contains(lower, "vp9"), strings.Contains(lower, "vp09"):
		return "vp9"
	case strings.Contains(lower, "vp8"), strings.Contains(lower, "vp08"):
		return "vp8"
	case strings.Contains(lower, "265"), strings.Contains(lower, "hevc"), strings.Contains(lower, "hvc1"), strings.Contains(lower, "hev1"), strings.Contains(lower, "bytevc1"), strings.Contains(lower, "bvc1"):
		return "h265"
	case strings.Contains(lower, "264"), strings.Contains(lower, "avc"):
		return "h264"
	default:
		return lower
	}
}

func resolutionSpecOrFallback(w, h *int, fallback string) string {
	if w != nil && *w > 0 && h != nil && *h > 0 {
		return strconv.Itoa(min(*w, *h)) + "p"
	}
	if h != nil && *h > 0 {
		return strconv.Itoa(*h) + "p"
	}
	return fallback
}

func normalizeProtocolRelative(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "//") {
		return "https:" + trimmed
	}
	return trimmed
}
