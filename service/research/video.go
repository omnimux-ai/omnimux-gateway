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

// Video extracts WeChat Channels share-link video metadata, variants, and internal
// CDN/decryption details after reserving and settling per-call billing.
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
	if target.Platform != PlatformWeChatChannels {
		return nil, nil, newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "video extraction currently supports WeChat Channels share URLs", false)
	}

	unitUSD := s.unitPriceUSD(modelHintWeChatChannelsVideo)
	if req.DryRun {
		return nil, &DryRunPreview{
			DryRun:              true,
			Action:              "research.video",
			Platform:            PlatformWeChatChannels,
			PlannedChannel:      PlannedChannelManagedDataAPI,
			RequiresPayment:     unitUSD > 0,
			EstimatedMaxCostUSD: roundUSD(unitUSD),
			CostUSD:             0,
			Notes: []string{
				fmt.Sprintf("Managed WeChat Channels extraction costs $%.6f/call; gateway streams decrypted MP4 via signed proxy links", unitUSD),
			},
		}, nil
	}

	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, modelHintWeChatChannelsVideo, unitUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, rErr
			}
			return nil, nil, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	raw, callErr := s.doManagedPOST(ctx, modelHintWeChatChannelsVideo, s.Config.PathWeChatChannelsVideo, map[string]any{
		"share_url": target.URL,
		"raw":       true,
	}, minWeChatChannelsTimeout)
	if callErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, callErr
	}

	resolved, parseErr := parseWeChatChannelsVideo(raw, target, req.Quality)
	if parseErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, parseErr
	}

	if commit != nil {
		if cErr := commit(unitUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}
	resolved.CostUSD = roundUSD(unitUSD)
	return resolved, nil, nil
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
	parsedBase, err := validateWeChatChannelsMediaURL(baseFullURL)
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
	if _, coverErr := validateWeChatChannelsMediaURL(coverRaw); coverErr == nil {
		coverURL = coverRaw
	}

	variants, warnings := buildWeChatChannelsVariants(parsedBase, media)
	selected, selectedQuality, selectWarnings := selectWeChatChannelsVariant(variants, requestedQuality)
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

func validateWeChatChannelsMediaURL(raw string) (*url.URL, error) {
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
	if !IsWeChatChannelsMediaHostAllowed(parsed.Hostname()) {
		return nil, fmt.Errorf("disallowed host")
	}
	return parsed, nil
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
					Codec:         strings.TrimSpace(sp.Get("codingFormat").String()),
					BitrateKbps:   parseOptionalPositiveInt(sp.Get("videoBitrate"), sp.Get("bitRate")),
					FileSizeBytes: extractWeChatSpecSizeBytes(sp.Get("bypass").String()),
				},
				levelOrder: int(sp.Get("levelOrder").Int()),
			})
		}
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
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

	variants := make([]ResolvedVideoVariant, 0, len(ranked)+1)
	for _, item := range ranked {
		variants = append(variants, item.variant)
	}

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

func selectWeChatChannelsVariant(variants []ResolvedVideoVariant, requested string) (ResolvedVideoVariant, string, []string) {
	if requested == "" || requested == "highest" {
		return variants[0], variants[0].Spec, nil
	}
	if requested == "default" {
		return variants[len(variants)-1], "default", nil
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
			v := res.Int()
			if v >= 0 {
				return &v
			}
		}
	}
	return nil
}
