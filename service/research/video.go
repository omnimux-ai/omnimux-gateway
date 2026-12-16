package research

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

var weChatChannelsBypassSizePattern = regexp.MustCompile(`"size_ps"\s*:\s*(\d+)`)

// Video extracts playable/downloadable video metadata and quality variants across
// supported platforms after reserving and settling per-call billing.
func (s *Service) Video(ctx context.Context, req VideoRequest, charge ChargeCallback) (*ResolvedVideo, *DryRunPreview, *ResearchError) {
	if err := req.NormalizeAndValidate(); err != nil {
		if rErr, ok := err.(*ResearchError); ok {
			return nil, nil, rErr
		}
		return nil, nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, err.Error(), false)
	}

	target, pErr := ParseTargetURL(req.URL)
	if pErr != nil {
		return nil, nil, pErr
	}
	if !IsVideoPlatformSupported(target.Platform) {
		return nil, nil, newResearchError(
			ErrCodeUnsupportedPlatform,
			http.StatusBadRequest,
			"video extraction supports wechat_channels, tiktok, douyin, xiaohongshu, kuaishou, instagram, x, and bilibili URLs",
			false,
		)
	}
	if target.Platform == PlatformTikTok && target.Kind == "photo" {
		return nil, nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only video posts are supported; TikTok photo posts cannot be extracted as MP4", false)
	}

	modelHint, maxCalls := videoBillingSpec(target.Platform)
	unitUSD := s.unitPriceUSD(modelHint)
	estMax := roundUSD(unitUSD * float64(maxCalls))

	if req.DryRun {
		return nil, buildVideoDryRunPreview(target.Platform, unitUSD, estMax, maxCalls), nil
	}

	resolvedTarget, resolveErr := s.prepareVideoTarget(ctx, target)
	if resolveErr != nil {
		return nil, nil, resolveErr
	}
	target = resolvedTarget

	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && estMax > 0 {
		var err error
		commit, refund, err = charge(ctx, modelHint, estMax)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, rErr
			}
			return nil, nil, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	var resolved *ResolvedVideo
	var extractErr *ResearchError
	managedCallsUsed := maxCalls
	switch target.Platform {
	case PlatformWeChatChannels:
		resolved, extractErr = s.extractWeChatChannelsVideo(ctx, target, req.Quality)
	case PlatformTikTok:
		resolved, extractErr = s.extractTikTokVideo(ctx, target, req.Quality)
	case PlatformDouyin:
		resolved, extractErr = s.extractDouyinVideo(ctx, target, req.Quality)
	case PlatformXiaohongshu:
		resolved, extractErr = s.extractXiaohongshuVideo(ctx, target, req.Quality)
	case PlatformKuaishou:
		resolved, extractErr = s.extractKuaishouVideo(ctx, target, req.Quality)
	case PlatformInstagram:
		resolved, extractErr = s.extractInstagramVideo(ctx, target, req.Quality)
	case PlatformX:
		resolved, extractErr = s.extractXVideo(ctx, target, req.Quality)
	case PlatformBilibili:
		resolved, managedCallsUsed, extractErr = s.extractBilibiliVideo(ctx, target, req.Quality)
	default:
		extractErr = newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported platform for video extraction", false)
	}
	if extractErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, extractErr
	}

	actualUSD := estMax
	if managedCallsUsed > 0 && managedCallsUsed < maxCalls {
		actualUSD = min(estMax, roundUSD(unitUSD*float64(managedCallsUsed)))
	}
	if commit != nil {
		if cErr := commit(actualUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}
	resolved.CostUSD = roundUSD(actualUSD)
	return resolved, nil, nil
}

func videoBillingSpec(platform string) (modelHint string, maxCalls int) {
	switch platform {
	case PlatformWeChatChannels:
		return modelHintWeChatChannelsVideo, 1
	case PlatformTikTok:
		return modelHintTikTokVideo, 1
	case PlatformDouyin:
		return modelHintDouyinVideo, 1
	case PlatformXiaohongshu:
		return modelHintXHSVideo, 1
	case PlatformKuaishou:
		return modelHintKuaishouVideo, 1
	case PlatformInstagram:
		return modelHintInstagramVideo, 1
	case PlatformX:
		return modelHintXVideo, 1
	case PlatformBilibili:
		return modelHintBilibiliVideo, 2
	default:
		return "", 1
	}
}

func buildVideoDryRunPreview(platform string, unitUSD, estMax float64, maxCalls int) *DryRunPreview {
	notes := []string{}
	switch platform {
	case PlatformWeChatChannels:
		notes = append(notes, fmt.Sprintf("Managed WeChat Channels extraction costs $%.6f/call; gateway streams decrypted MP4 via signed proxy links", estMax))
	case PlatformBilibili:
		notes = append(notes, fmt.Sprintf("Managed Bilibili progressive extraction costs $%.6f when the public HTML5 stream succeeds, or up to $%.6f (%d managed lookups at $%.6f each) on fallback; DASH-only streams fail closed and refund", unitUSD, estMax, maxCalls, unitUSD))
	default:
		notes = append(notes, fmt.Sprintf("Managed %s video extraction costs $%.6f/call; gateway streams MP4 via signed proxy links", platform, estMax))
	}
	return &DryRunPreview{
		DryRun:              true,
		Action:              "research.video",
		Platform:            platform,
		PlannedChannel:      PlannedChannelManagedDataAPI,
		RequiresPayment:     estMax > 0,
		EstimatedMaxCostUSD: estMax,
		CostUSD:             0,
		Notes:               notes,
	}
}

func (s *Service) prepareVideoTarget(ctx context.Context, target TargetURL) (TargetURL, *ResearchError) {
	if !target.IsShort {
		return target, nil
	}
	switch target.Platform {
	case PlatformTikTok:
		resolved, rErr := s.ResolveTargetURL(ctx, target.URL)
		if rErr != nil {
			return TargetURL{}, rErr
		}
		if resolved.Platform != PlatformTikTok || resolved.VideoID == "" {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "failed to resolve TikTok video ID", false)
		}
		if resolved.Kind == "photo" {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only video posts are supported; TikTok photo posts cannot be extracted as MP4", false)
		}
		return resolved, nil
	case PlatformBilibili:
		resolved, rErr := s.ResolveTargetURL(ctx, target.URL)
		if rErr != nil {
			return TargetURL{}, rErr
		}
		if resolved.Platform != PlatformBilibili || resolved.VideoID == "" {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "failed to resolve Bilibili video ID", false)
		}
		return resolved, nil
	case PlatformDouyin:
		if resolved, rErr := s.ResolveTargetURL(ctx, target.URL); rErr == nil && resolved.Platform == PlatformDouyin && resolved.VideoID != "" {
			return resolved, nil
		}
		// Fall back to upstream share-URL lookup when local HEAD resolution fails.
		return target, nil
	default:
		return target, nil
	}
}

func (s *Service) extractWeChatChannelsVideo(ctx context.Context, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	raw, callErr := s.doManagedPOST(ctx, modelHintWeChatChannelsVideo, s.Config.PathWeChatChannelsVideo, map[string]any{
		"share_url": target.URL,
		"raw":       true,
	}, minWeChatChannelsTimeout)
	if callErr != nil {
		return nil, callErr
	}
	return parseWeChatChannelsVideo(raw, target, requestedQuality)
}

func parseWeChatChannelsVideo(raw []byte, target TargetURL, requestedQuality string) (*ResolvedVideo, *ResearchError) {
	root := gjson.ParseBytes(raw)
	if !root.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned non-object payload", false)
	}

	obj, media := locateWeChatChannelsVideoObject(root)
	if !media.IsObject() {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response missing WeChat Channels media", false)
	}

	if mt, ok := firstExistingInt64(obj.Get("objectDesc.mediaType"), media.Get("mediaType"), media.Get("media_type")); ok && mt != 0 && mt != 4 {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "only WeChat Channels video posts are supported", false)
	}

	baseFullURL := strings.TrimSpace(media.Get("full_url").String())
	if baseFullURL == "" {
		baseFullURL = strings.TrimSpace(media.Get("url").String()) + firstNonEmpty(
			strings.TrimSpace(media.Get("urlToken").String()),
			strings.TrimSpace(media.Get("url_token").String()),
		)
	}
	parsedBase, err := validatePlatformMediaURL(PlatformWeChatChannels, baseFullURL)
	if err != nil {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned invalid or disallowed media url", false)
	}

	decodeKey := strings.TrimSpace(firstNonEmpty(media.Get("decodeKey").String(), media.Get("decode_key").String()))
	if decodeKey != "" {
		if _, parseErr := strconv.ParseUint(decodeKey, 10, 64); parseErr != nil {
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream returned invalid decode key", false)
		}
	}

	coverRaw := firstNonEmpty(
		strings.TrimSpace(media.Get("coverUrl").String())+strings.TrimSpace(media.Get("coverUrlToken").String()),
		strings.TrimSpace(media.Get("cover_url").String())+strings.TrimSpace(media.Get("cover_url_token").String()),
		strings.TrimSpace(obj.Get("cover_img_url").String()),
	)
	coverURL := ""
	if _, coverErr := validatePlatformMediaURL(PlatformWeChatChannels, coverRaw); coverErr == nil {
		coverURL = coverRaw
	}

	variants, warnings := buildWeChatChannelsVariants(parsedBase, media)
	selected, selectedQuality, selectWarnings := selectVideoVariant(variants, requestedQuality)
	warnings = append(warnings, selectWarnings...)
	if warnings == nil {
		warnings = []string{}
	}

	description := SanitizeText(strings.TrimSpace(firstNonEmpty(
		obj.Get("objectDesc.description").String(),
		obj.Get("description").String(),
		obj.Get("title").String(),
	)))
	title := SanitizeText(strings.TrimSpace(firstNonEmpty(
		obj.Get("title").String(),
		obj.Get("shortTitle.0.shortTitle").String(),
		description,
	)))

	durationSec := parseOptionalPositiveInt(media.Get("videoPlayLen"), media.Get("duration"))
	if durationSec == nil {
		if ms, ok := firstExistingInt64(media.Get("videoPlayLenMs"), media.Get("durationMs")); ok && ms > 0 {
			secs := int((ms + 500) / 1000)
			if secs > 0 {
				durationSec = &secs
			}
		}
	}

	return &ResolvedVideo{
		Platform:         PlatformWeChatChannels,
		ID:               firstNonEmpty(strings.TrimSpace(obj.Get("id").String()), target.VideoID),
		URL:              target.URL,
		Title:            title,
		Description:      description,
		AuthorHandle:     SanitizeText(strings.TrimSpace(obj.Get("username").String())),
		AuthorName:       SanitizeText(strings.TrimSpace(obj.Get("nickname").String())),
		PublishedAt:      unixToRFC3339Ptr(firstNonZeroUnix(obj.Get("createtime"), obj.Get("create_time"))),
		DurationSec:      durationSec,
		Likes:            parseOptionalNonNegInt64(obj.Get("likeCount"), obj.Get("like_count")),
		Comments:         parseOptionalNonNegInt64(obj.Get("commentCount"), obj.Get("comment_count")),
		Shares:           parseOptionalNonNegInt64(obj.Get("forwardCount"), obj.Get("forward_count")),
		Collects:         parseOptionalNonNegInt64(obj.Get("favCount"), obj.Get("fav_count")),
		CoverUpstreamURL: coverURL,
		DecodeKey:        decodeKey,
		SelectedQuality:  selectedQuality,
		Selected:         selected,
		Variants:         variants,
		Warnings:         warnings,
	}, nil
}

func locateWeChatChannelsVideoObject(root gjson.Result) (gjson.Result, gjson.Result) {
	data := root.Get("data")
	if !data.IsObject() {
		return gjson.Result{}, gjson.Result{}
	}
	if data.Get("objectDesc").IsObject() {
		return data, data.Get("objectDesc.media.0")
	}
	if first := data.Get("objects.0"); first.IsObject() && first.Get("objectDesc").IsObject() {
		return first, first.Get("objectDesc.media.0")
	}
	if data.Get("media").IsObject() {
		return data, data.Get("media")
	}
	return gjson.Result{}, gjson.Result{}
}

func validatePlatformMediaURL(platform, raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("empty url")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid url")
	}
	if port := parsed.Port(); port != "" && port != "80" && port != "443" {
		return nil, fmt.Errorf("disallowed port")
	}
	if !IsVideoMediaHostAllowed(platform, parsed.Hostname()) {
		return nil, fmt.Errorf("disallowed host")
	}
	return parsed, nil
}

func pickValidPlatformURL(platform string, urls ...string) string {
	for _, raw := range urls {
		if _, err := validatePlatformMediaURL(platform, raw); err == nil {
			return strings.TrimSpace(raw)
		}
	}
	return ""
}

func pickValidPlatformURLFromArrays(platform string, lists ...gjson.Result) string {
	for _, list := range lists {
		if list.Type == gjson.String {
			if _, err := validatePlatformMediaURL(platform, list.String()); err == nil {
				return strings.TrimSpace(list.String())
			}
			continue
		}
		if !list.IsArray() {
			continue
		}
		for _, item := range list.Array() {
			raw := item.String()
			if _, err := validatePlatformMediaURL(platform, raw); err == nil {
				return strings.TrimSpace(raw)
			}
		}
	}
	return ""
}

func normalizeHTTPSURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "//") {
		return "https:" + trimmed
	}
	if rest, ok := strings.CutPrefix(trimmed, "http://"); ok {
		return "https://" + rest
	}
	if rest, ok := strings.CutPrefix(trimmed, "HTTP://"); ok {
		return "https://" + rest
	}
	return trimmed
}

type rankedVideoVariant struct {
	variant    ResolvedVideoVariant
	levelOrder int
}

func buildWeChatChannelsVariants(parsedBase *url.URL, media gjson.Result) ([]ResolvedVideoVariant, []string) {
	specs := media.Get("spec")
	ranked := make([]rankedVideoVariant, 0, 4)
	seen := make(map[string]struct{})
	if specs.IsArray() {
		for _, sp := range specs.Array() {
			fileFormat := strings.TrimSpace(sp.Get("fileFormat").String())
			if fileFormat == "" || strings.EqualFold(fileFormat, "default") || strings.EqualFold(fileFormat, "highest") {
				continue
			}
			if _, dup := seen[fileFormat]; dup {
				continue
			}
			seen[fileFormat] = struct{}{}

			variantURL := *parsedBase
			q := variantURL.Query()
			q.Set("X-snsvideoflag", fileFormat)
			variantURL.RawQuery = q.Encode()

			ranked = append(ranked, rankedVideoVariant{
				variant: ResolvedVideoVariant{
					Spec:          fileFormat,
					UpstreamURL:   variantURL.String(),
					Width:         parseOptionalPositiveInt(sp.Get("width")),
					Height:        parseOptionalPositiveInt(sp.Get("height")),
					Codec:         normalizeCodecLabel(sp.Get("codingFormat").String()),
					BitrateKbps:   parseOptionalPositiveInt(sp.Get("videoBitrate"), sp.Get("bitRate")),
					FileSizeBytes: extractWeChatSpecSizeBytes(sp.Get("bypass").String()),
				},
				levelOrder: int(sp.Get("levelOrder").Int()),
			})
		}
	}

	variants := rankAndDedupeVideoVariants(ranked)

	defaultURL := *parsedBase
	dq := defaultURL.Query()
	dq.Del("X-snsvideoflag")
	defaultURL.RawQuery = dq.Encode()
	defaultVariant := ResolvedVideoVariant{
		Spec:        "default",
		UpstreamURL: defaultURL.String(),
	}
	if len(variants) == 0 {
		defaultVariant.Width = parseOptionalPositiveInt(media.Get("width"))
		defaultVariant.Height = parseOptionalPositiveInt(media.Get("height"))
		defaultVariant.FileSizeBytes = parseOptionalPositiveInt64(media.Get("fileSize"), media.Get("file_size"))
	}
	variants = append(variants, defaultVariant)
	return variants, nil
}

func isCompatibleVideoCodec(codec string) bool {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "", "h264", "avc", "h265", "hevc":
		return true
	default:
		return false
	}
}

func sortRankedVideoVariants(ranked []rankedVideoVariant) {
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		compatA := isCompatibleVideoCodec(a.variant.Codec)
		compatB := isCompatibleVideoCodec(b.variant.Codec)
		if compatA != compatB {
			return compatA
		}
		areaA := rectArea(a.variant.Width, a.variant.Height)
		areaB := rectArea(b.variant.Width, b.variant.Height)
		if areaA != areaB {
			return areaA > areaB
		}
		h264A := strings.EqualFold(a.variant.Codec, "h264")
		h264B := strings.EqualFold(b.variant.Codec, "h264")
		if h264A != h264B {
			return h264A
		}
		brA := optIntVal(a.variant.BitrateKbps)
		brB := optIntVal(b.variant.BitrateKbps)
		if brA != brB {
			return brA > brB
		}
		if a.levelOrder > 0 && b.levelOrder > 0 && a.levelOrder != b.levelOrder {
			return a.levelOrder < b.levelOrder
		}
		return false
	})
}

func sanitizeVideoSpec(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	var b strings.Builder
	for i := range len(raw) {
		ch := raw[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
			if b.Len() >= MaxVideoQualityLen {
				break
			}
		} else if ch == ' ' || ch == '.' || ch == '/' {
			if b.Len() > 0 && b.Len() < MaxVideoQualityLen {
				b.WriteByte('_')
			}
		}
	}
	cleaned := strings.Trim(b.String(), "_-")
	if cleaned == "" || strings.EqualFold(cleaned, "highest") || (strings.EqualFold(cleaned, "default") && !strings.EqualFold(fallback, "default")) {
		return fallback
	}
	return cleaned
}

func rankAndDedupeVideoVariants(ranked []rankedVideoVariant) []ResolvedVideoVariant {
	if len(ranked) == 0 {
		return nil
	}
	sortRankedVideoVariants(ranked)
	seenURLs := make(map[string]struct{}, len(ranked))
	usedSpecs := make(map[string]int, len(ranked))
	variants := make([]ResolvedVideoVariant, 0, len(ranked))
	for _, item := range ranked {
		v := item.variant
		trimmedURL := strings.TrimSpace(v.UpstreamURL)
		if trimmedURL != "" {
			if _, dup := seenURLs[trimmedURL]; dup {
				continue
			}
			seenURLs[trimmedURL] = struct{}{}
		}
		fallback := "stream_" + strconv.Itoa(len(variants)+1)
		base := sanitizeVideoSpec(v.Spec, fallback)
		spec := base
		lower := strings.ToLower(spec)
		if count, exists := usedSpecs[lower]; exists {
			suffixNum := count + 1
			for {
				suffix := "_" + strconv.Itoa(suffixNum)
				prefixMax := max(1, MaxVideoQualityLen-len(suffix))
				prefix := base
				if len(prefix) > prefixMax {
					prefix = strings.TrimRight(prefix[:prefixMax], "_-")
					if prefix == "" {
						prefix = "v"
					}
				}
				candidate := prefix + suffix
				if _, dup := usedSpecs[strings.ToLower(candidate)]; !dup {
					usedSpecs[lower] = suffixNum
					usedSpecs[strings.ToLower(candidate)] = 1
					spec = candidate
					break
				}
				suffixNum++
			}
		} else {
			usedSpecs[lower] = 1
		}
		v.Spec = spec
		variants = append(variants, v)
	}
	return variants
}

func selectVideoVariant(variants []ResolvedVideoVariant, requested string) (ResolvedVideoVariant, string, []string) {
	if requested == "" || requested == "highest" {
		for _, v := range variants {
			if isCompatibleVideoCodec(v.Codec) {
				return v, v.Spec, nil
			}
		}
		return variants[0], variants[0].Spec, nil
	}
	if requested == "default" {
		for _, v := range variants {
			if v.Spec == "default" {
				return v, v.Spec, nil
			}
		}
		last := variants[len(variants)-1]
		return last, last.Spec, nil
	}
	for _, v := range variants {
		if v.Spec == requested {
			return v, v.Spec, nil
		}
	}
	available := make([]string, 0, len(variants))
	for _, v := range variants {
		available = append(available, v.Spec)
	}
	return variants[0], variants[0].Spec, []string{
		fmt.Sprintf("requested quality %q unavailable; selected %q (available: %s)", requested, variants[0].Spec, strings.Join(available, ", ")),
	}
}

func extractWeChatSpecSizeBytes(bypass string) *int64 {
	bypass = strings.TrimSpace(bypass)
	if bypass == "" {
		return nil
	}
	if parsed := gjson.Get(bypass, "size_ps"); parsed.Exists() {
		val := parsed.Int()
		if val > 0 {
			return &val
		}
	}
	if m := weChatChannelsBypassSizePattern.FindStringSubmatch(bypass); len(m) == 2 {
		if val, err := strconv.ParseInt(m[1], 10, 64); err == nil && val > 0 {
			return &val
		}
	}
	return nil
}

func rectArea(w, h *int) int64 {
	if w == nil || h == nil || *w <= 0 || *h <= 0 {
		return 0
	}
	return int64(*w) * int64(*h)
}

func optIntVal(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}

func firstExistingInt64(results ...gjson.Result) (int64, bool) {
	for _, res := range results {
		if res.Exists() && res.Type != gjson.Null {
			return res.Int(), true
		}
	}
	return 0, false
}

func firstNonZeroUnix(results ...gjson.Result) int64 {
	for _, res := range results {
		if res.Exists() && res.Int() > 0 {
			return res.Int()
		}
	}
	return 0
}

func parseOptionalPositiveInt(results ...gjson.Result) *int {
	for _, res := range results {
		if res.Exists() && res.Int() > 0 {
			v := int(res.Int())
			return &v
		}
	}
	return nil
}

func parseOptionalPositiveInt64(results ...gjson.Result) *int64 {
	for _, res := range results {
		if res.Exists() && res.Int() > 0 {
			v := res.Int()
			return &v
		}
	}
	return nil
}

func parseOptionalNonNegInt64(results ...gjson.Result) *int64 {
	for _, res := range results {
		if res.Exists() && res.Type != gjson.Null {
			if res.Type == gjson.String {
				if parsed := parseCompactCount(res.String()); parsed != nil && *parsed >= 0 {
					return parsed
				}
				continue
			}
			v := res.Int()
			if v >= 0 {
				return &v
			}
		}
	}
	return nil
}
