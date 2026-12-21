package research

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	tiktokPostPathPattern        = regexp.MustCompile(`^/@[^/]+/(video|photo)/(\d{8,24})/?$`)
	tiktokBareVideoPattern       = regexp.MustCompile(`^/(?:video|v)/(\d{8,24})/?$`)
	youtubeVideoIDPattern        = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	redditCommentURLPattern      = regexp.MustCompile(`^/r/[^/]+/comments/([A-Za-z0-9]{4,16})(?:/|$)`)
	weChatChannelsSharePathRegex = regexp.MustCompile(`^/sph/([A-Za-z0-9_-]{4,64})/?$`)
	douyinVideoPathPattern       = regexp.MustCompile(`^/(?:video|note|share/video|share/note)/(\d{8,24})(?:/|$)`)
	douyinShortPathPattern       = regexp.MustCompile(`^/[A-Za-z0-9_-]{4,32}/?$`)
	douyinIDPattern              = regexp.MustCompile(`^\d{8,24}$`)
	xhsExplorePathPattern        = regexp.MustCompile(`^/(?:explore|discovery/item)/([0-9A-Za-z]{16,32})(?:/|$)`)
	xhsProfileNotePathPattern    = regexp.MustCompile(`^/user/profile/[^/]+/([0-9A-Za-z]{16,32})(?:/|$)`)
	kuaishouVideoPathPattern     = regexp.MustCompile(`^/(?:short-video|fw/photo|photo)/([A-Za-z0-9_-]{6,32})(?:/|$)`)
	instagramPostPathPattern     = regexp.MustCompile(`^/(?:[^/]+/)?(reel|reels|p|tv)/([A-Za-z0-9_-]{5,32})(?:/|$)`)
	xStatusPathPattern           = regexp.MustCompile(`^/(?:[^/]+|i|i/web)/status(?:es)?/(\d{5,25})(?:/|$)`)
	bilibiliBVPathPattern        = regexp.MustCompile(`^/video/(BV[A-Za-z0-9]{10})(?:/|$)`)
	bilibiliAVPathPattern        = regexp.MustCompile(`^/video/(?i:av)(\d{1,16})(?:/|$)`)
	bilibiliShortPathPattern     = regexp.MustCompile(`^/[A-Za-z0-9_-]{4,32}/?$`)
)

// TargetURL describes a validated and platform-classified URL.
type TargetURL struct {
	Platform  string
	Kind      string // video | photo | post
	VideoID   string
	URL       string
	XsecToken string // Optional Xiaohongshu xsec_token forwarded upstream without polluting canonical URL.
	IsShort   bool
	Page      int // Optional 1-based part number for multi-part Bilibili videos (?p=<n>)
}

// ParseTargetURL parses a user-supplied URL without performing network I/O.
func ParseTargetURL(raw string) (TargetURL, *ResearchError) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > MaxURLLength {
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "a valid target url is required", false)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "url must be a valid http or https address", false)
	}
	host := normalizeHost(parsed.Hostname())

	if IsTikTokHost(host) {
		if groups := tiktokPostPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
			canonical := "https://www.tiktok.com" + strings.TrimSuffix(parsed.Path, "/")
			return TargetURL{
				Platform: PlatformTikTok,
				Kind:     groups[1],
				VideoID:  groups[2],
				URL:      canonical,
			}, nil
		}
		if groups := tiktokBareVideoPattern.FindStringSubmatch(parsed.Path); groups != nil {
			return TargetURL{
				Platform: PlatformTikTok,
				Kind:     "video",
				VideoID:  groups[1],
				URL:      "https://www.tiktok.com/video/" + groups[1],
			}, nil
		}
		if host == "vm.tiktok.com" || host == "vt.tiktok.com" || (host == "www.tiktok.com" && strings.HasPrefix(parsed.Path, "/t/")) {
			return TargetURL{
				Platform: PlatformTikTok,
				Kind:     "video",
				URL:      "https://" + host + parsed.EscapedPath(),
				IsShort:  true,
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized TikTok post URL", false)
	}

	if IsDouyinHost(host) {
		return parseDouyinTargetURL(parsed, host)
	}

	if IsXiaohongshuHost(host) {
		return parseXiaohongshuTargetURL(parsed, host)
	}

	if IsKuaishouHost(host) {
		return parseKuaishouTargetURL(parsed, host)
	}

	if IsInstagramHost(host) {
		if groups := instagramPostPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
			return TargetURL{
				Platform: PlatformInstagram,
				Kind:     "video",
				VideoID:  groups[2],
				URL:      "https://www.instagram.com/" + groups[1] + "/" + groups[2] + "/",
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Instagram post URL", false)
	}

	if IsXHost(host) {
		if groups := xStatusPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
			return TargetURL{
				Platform: PlatformX,
				Kind:     "video",
				VideoID:  groups[1],
				URL:      "https://x.com/i/status/" + groups[1],
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized X post URL", false)
	}

	if IsBilibiliHost(host) {
		return parseBilibiliTargetURL(parsed, host)
	}

	if IsYouTubeHost(host) {
		id := extractYouTubeVideoID(parsed, host)
		if id == "" {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized YouTube video URL", false)
		}
		return TargetURL{
			Platform: PlatformYouTube,
			Kind:     "video",
			VideoID:  id,
			URL:      "https://www.youtube.com/watch?v=" + id,
		}, nil
	}

	if IsRedditHost(host) {
		if groups := redditCommentURLPattern.FindStringSubmatch(parsed.Path); groups != nil {
			return TargetURL{
				Platform: PlatformReddit,
				Kind:     "post",
				VideoID:  "t3_" + groups[1],
				URL:      "https://www.reddit.com" + strings.TrimSuffix(parsed.Path, "/"),
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Reddit post URL", false)
	}

	if IsWeChatChannelsShareHost(host) {
		if groups := weChatChannelsSharePathRegex.FindStringSubmatch(parsed.Path); groups != nil {
			code := groups[1]
			return TargetURL{
				Platform: PlatformWeChatChannels,
				Kind:     "video",
				VideoID:  code,
				URL:      "https://weixin.qq.com/sph/" + code,
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized WeChat Channels share URL", false)
	}

	return TargetURL{}, newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported platform URL", false)
}

func parseDouyinTargetURL(parsed *url.URL, host string) (TargetURL, *ResearchError) {
	if groups := douyinVideoPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
		id := groups[1]
		return TargetURL{
			Platform: PlatformDouyin,
			Kind:     "video",
			VideoID:  id,
			URL:      "https://www.douyin.com/video/" + id,
		}, nil
	}
	if modalID := strings.TrimSpace(parsed.Query().Get("modal_id")); douyinIDPattern.MatchString(modalID) {
		return TargetURL{
			Platform: PlatformDouyin,
			Kind:     "video",
			VideoID:  modalID,
			URL:      "https://www.douyin.com/video/" + modalID,
		}, nil
	}
	if host == "v.douyin.com" && douyinShortPathPattern.MatchString(parsed.Path) {
		return TargetURL{
			Platform: PlatformDouyin,
			Kind:     "video",
			URL:      "https://v.douyin.com" + parsed.EscapedPath(),
			IsShort:  true,
		}, nil
	}
	return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Douyin video URL", false)
}

func sanitizeXiaohongshuXsecToken(raw string) string {
	token := strings.TrimSpace(raw)
	if token == "" || len(token) > 256 || strings.ContainsFunc(token, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) {
		return ""
	}
	return token
}

func parseXiaohongshuTargetURL(parsed *url.URL, host string) (TargetURL, *ResearchError) {
	if host == "xhslink.com" || host == "xhslink.cn" {
		if strings.Trim(parsed.Path, "/") != "" {
			return TargetURL{
				Platform: PlatformXiaohongshu,
				Kind:     "video",
				URL:      "https://" + host + parsed.EscapedPath(),
				IsShort:  true,
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Xiaohongshu note URL", false)
	}
	for _, re := range []*regexp.Regexp{xhsExplorePathPattern, xhsProfileNotePathPattern} {
		if groups := re.FindStringSubmatch(parsed.Path); groups != nil {
			id := groups[1]
			xsecToken := sanitizeXiaohongshuXsecToken(parsed.Query().Get("xsec_token"))
			return TargetURL{
				Platform:  PlatformXiaohongshu,
				Kind:      "video",
				VideoID:   id,
				URL:       "https://www.xiaohongshu.com/explore/" + id,
				XsecToken: xsecToken,
			}, nil
		}
	}
	return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Xiaohongshu note URL", false)
}

func parseKuaishouTargetURL(parsed *url.URL, host string) (TargetURL, *ResearchError) {
	if groups := kuaishouVideoPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
		id := groups[1]
		return TargetURL{
			Platform: PlatformKuaishou,
			Kind:     "video",
			VideoID:  id,
			URL:      "https://www.kuaishou.com/short-video/" + id,
		}, nil
	}
	trimmedPath := strings.Trim(parsed.Path, "/")
	if (host == "v.kuaishou.com" && trimmedPath != "") || (strings.HasPrefix(parsed.Path, "/f/") && len(trimmedPath) > 2) {
		return TargetURL{
			Platform: PlatformKuaishou,
			Kind:     "video",
			URL:      "https://" + host + parsed.EscapedPath(),
			IsShort:  true,
		}, nil
	}
	return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Kuaishou video URL", false)
}

func parseBilibiliTargetURL(parsed *url.URL, host string) (TargetURL, *ResearchError) {
	if host == "b23.tv" {
		if bilibiliShortPathPattern.MatchString(parsed.Path) {
			return TargetURL{
				Platform: PlatformBilibili,
				Kind:     "video",
				URL:      "https://b23.tv" + parsed.EscapedPath(),
				IsShort:  true,
			}, nil
		}
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Bilibili short URL", false)
	}
	videoID := ""
	if groups := bilibiliBVPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
		videoID = groups[1]
	} else if groups := bilibiliAVPathPattern.FindStringSubmatch(parsed.Path); groups != nil {
		videoID = "av" + groups[1]
	}
	if videoID == "" {
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "unrecognized Bilibili video URL", false)
	}
	page, ok := parseOptionalBilibiliPage(parsed.Query().Get("p"))
	if !ok {
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "Bilibili page parameter p must be between 1 and 999", false)
	}
	canonical := "https://www.bilibili.com/video/" + videoID
	if page > 1 {
		canonical += "?p=" + strconv.Itoa(page)
	}
	return TargetURL{
		Platform: PlatformBilibili,
		Kind:     "video",
		VideoID:  videoID,
		URL:      canonical,
		Page:     page,
	}, nil
}

func parseOptionalBilibiliPage(raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 1, true
	}
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 1 || n > 999 {
		return 0, false
	}
	return n, true
}

func extractYouTubeVideoID(parsed *url.URL, host string) string {
	if host == "youtu.be" {
		seg := strings.Trim(parsed.Path, "/")
		if before, _, found := strings.Cut(seg, "/"); found {
			seg = before
		}
		if youtubeVideoIDPattern.MatchString(seg) {
			return seg
		}
		return ""
	}
	if v := strings.TrimSpace(parsed.Query().Get("v")); youtubeVideoIDPattern.MatchString(v) {
		return v
	}
	for _, prefix := range []string{"/shorts/", "/embed/", "/live/"} {
		if rest, ok := strings.CutPrefix(parsed.Path, prefix); ok {
			seg := strings.Trim(rest, "/")
			if before, _, found := strings.Cut(seg, "/"); found {
				seg = before
			}
			if youtubeVideoIDPattern.MatchString(seg) {
				return seg
			}
		}
	}
	return ""
}

// ResolveTargetURL resolves short links across at most 5 same-platform redirects.
func (s *Service) ResolveTargetURL(ctx context.Context, raw string) (TargetURL, *ResearchError) {
	target, rErr := ParseTargetURL(raw)
	if rErr != nil {
		return TargetURL{}, rErr
	}
	if !target.IsShort {
		return target, nil
	}
	switch target.Platform {
	case PlatformTikTok:
		return s.resolveShortLink(ctx, target.URL, "TikTok", IsTikTokHost, 5)
	case PlatformDouyin:
		return s.resolveShortLink(ctx, target.URL, "Douyin", IsDouyinHost, 5)
	case PlatformBilibili:
		return s.resolveShortLink(ctx, target.URL, "Bilibili", IsBilibiliHost, 5)
	default:
		return target, nil
	}
}

func (s *Service) resolveShortLink(ctx context.Context, startURL, label string, allowHost func(string) bool, maxHops int) (TargetURL, *ResearchError) {
	current := startURL
	baseClient := s.publicHTTPClient()
	for range maxHops {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, current, nil)
		if err != nil {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "invalid short "+label+" URL", false)
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		noFollow := *baseClient
		noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := noFollow.Do(req)
		if err != nil {
			if isTransientNetErr(err) {
				return TargetURL{}, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "failed to resolve "+label+" short link", true)
			}
			return TargetURL{}, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to resolve "+label+" short link", false)
		}
		_ = resp.Body.Close()
		location := resp.Header.Get("Location")
		if resp.StatusCode < 300 || resp.StatusCode >= 400 || location == "" {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, label+" short link did not redirect", false)
		}
		currParsed, err := url.Parse(current)
		if err != nil {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "invalid "+label+" short link", false)
		}
		nextURL, err := currParsed.Parse(location)
		if err != nil || nextURL.User != nil || (nextURL.Scheme != "http" && nextURL.Scheme != "https") || !allowHost(nextURL.Hostname()) {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, label+" short link redirected off-domain", false)
		}
		if resolved, parseErr := ParseTargetURL(nextURL.String()); parseErr == nil && !resolved.IsShort {
			return resolved, nil
		}
		current = nextURL.String()
	}
	return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, label+" short link exceeded redirect limit", false)
}

func normalizeHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

func matchesHostOrSubdomain(host string, apexDomains ...string) bool {
	if host == "" || strings.HasPrefix(host, ".") {
		return false
	}
	for _, d := range apexDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func matchesStrictSubdomain(host string, suffixes ...string) bool {
	if host == "" || strings.HasPrefix(host, ".") {
		return false
	}
	for _, suffix := range suffixes {
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return true
		}
	}
	return false
}

// IsTikTokHost reports whether host is tiktok.com or one of its subdomains.
func IsTikTokHost(host string) bool {
	return matchesHostOrSubdomain(normalizeHost(host), "tiktok.com")
}

// IsDouyinHost reports whether host is a standard Douyin or iesdouyin domain.
func IsDouyinHost(host string) bool {
	return matchesHostOrSubdomain(normalizeHost(host), "douyin.com", "iesdouyin.com")
}

// IsXiaohongshuHost reports whether host is a standard Xiaohongshu share or web domain.
func IsXiaohongshuHost(host string) bool {
	h := normalizeHost(host)
	return h == "xhslink.com" || h == "xhslink.cn" || matchesHostOrSubdomain(h, "xiaohongshu.com")
}

// IsKuaishouHost reports whether host is a standard Kuaishou domain.
func IsKuaishouHost(host string) bool {
	return matchesHostOrSubdomain(normalizeHost(host), "kuaishou.com", "chenzhongtech.com", "gifshow.com")
}

// IsInstagramHost reports whether host is Instagram's domain or instagr.am.
func IsInstagramHost(host string) bool {
	h := normalizeHost(host)
	return h == "instagr.am" || matchesHostOrSubdomain(h, "instagram.com")
}

// IsXHost reports whether host is X or Twitter web host.
func IsXHost(host string) bool {
	switch normalizeHost(host) {
	case "x.com", "www.x.com", "mobile.x.com", "twitter.com", "www.twitter.com", "mobile.twitter.com":
		return true
	default:
		return false
	}
}

// IsBilibiliHost reports whether host is a Bilibili web or short-link domain.
func IsBilibiliHost(host string) bool {
	h := normalizeHost(host)
	return h == "b23.tv" || matchesHostOrSubdomain(h, "bilibili.com")
}

// IsYouTubeHost reports whether host is a standard YouTube web domain.
func IsYouTubeHost(host string) bool {
	h := normalizeHost(host)
	return h == "youtu.be" || matchesHostOrSubdomain(h, "youtube.com")
}

// IsRedditHost reports whether host is reddit.com or a Reddit subdomain.
func IsRedditHost(host string) bool {
	return matchesHostOrSubdomain(normalizeHost(host), "reddit.com")
}

// IsWeChatChannelsShareHost reports whether host is the official WeChat Channels share domain.
func IsWeChatChannelsShareHost(host string) bool {
	return normalizeHost(host) == "weixin.qq.com"
}

// IsWeChatChannelsMediaHostAllowed restricts CDN proxying to verified WeChat Channels media hosts.
func IsWeChatChannelsMediaHostAllowed(host string) bool {
	h := normalizeHost(host)
	return h == "wxapp.tc.qq.com" || h == "finder.video.qq.com" || matchesStrictSubdomain(h, ".video.qq.com")
}

// IsVideoMediaHostAllowed restricts CDN proxying to verified media hosts scoped to a single platform.
func IsVideoMediaHostAllowed(platform, host string) bool {
	h := normalizeHost(host)
	if h == "" || strings.HasPrefix(h, ".") {
		return false
	}
	switch platform {
	case PlatformWeChatChannels:
		return IsWeChatChannelsMediaHostAllowed(h)
	case PlatformTikTok:
		return IsTikTokMediaHostAllowed(h)
	case PlatformDouyin:
		return matchesStrictSubdomain(h,
			".douyinvod.com", ".douyinpic.com", ".douyin.com", ".iesdouyin.com",
			".snssdk.com", ".amemv.com", ".bytedance.com", ".bytevcloud.com",
			".byteimg.com", ".zjcdn.com", ".pstatp.com", ".ixigua.com",
			".toutiaovod.com", ".volccdn.com", ".bdxiguaimg.com", ".bdxiguavod.com",
		)
	case PlatformXiaohongshu:
		return matchesStrictSubdomain(h, ".xhscdn.com", ".xhscdn.net", ".rednotecdn.com", ".xiaohongshu.com")
	case PlatformKuaishou:
		return matchesStrictSubdomain(h, ".kwaicdn.com", ".kwimgs.com", ".yximgs.com", ".ksapisrv.com", ".kuaishou.com", ".kuaishouzt.com")
	case PlatformInstagram:
		return matchesStrictSubdomain(h, ".cdninstagram.com", ".fbcdn.net")
	case PlatformX:
		return h == "video.twimg.com" || h == "pbs.twimg.com" || matchesStrictSubdomain(h, ".twimg.com")
	case PlatformBilibili:
		if matchesStrictSubdomain(h, ".bilivideo.com", ".bilivideo.cn", ".hdslb.com", ".biliapi.net", ".szbdyd.com") {
			return true
		}
		return strings.HasPrefix(h, "upos-") && strings.HasSuffix(h, ".akamaized.net") && len(h) > len("upos-.akamaized.net")
	default:
		return false
	}
}

// VideoMediaReferer returns the Referer header required by a platform's media CDN, or "".
func VideoMediaReferer(platform string) string {
	switch platform {
	case PlatformBilibili:
		return "https://www.bilibili.com/"
	case PlatformDouyin:
		return "https://www.douyin.com/"
	case PlatformXiaohongshu:
		return "https://www.xiaohongshu.com/"
	case PlatformKuaishou:
		return "https://www.kuaishou.com/"
	case PlatformTikTok:
		return "https://www.tiktok.com/"
	case PlatformInstagram:
		return "https://www.instagram.com/"
	default:
		return ""
	}
}

func queryEscapePair(key, value string) string {
	return url.QueryEscape(key) + "=" + url.QueryEscape(value)
}
