package research

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var (
	tiktokPostPathPattern        = regexp.MustCompile(`^/@[^/]+/(video|photo)/(\d{8,24})/?$`)
	tiktokBareVideoPattern       = regexp.MustCompile(`^/(?:video|v)/(\d{8,24})/?$`)
	youtubeVideoIDPattern        = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	redditCommentURLPattern      = regexp.MustCompile(`^/r/[^/]+/comments/([A-Za-z0-9]{4,16})(?:/|$)`)
	weChatChannelsSharePathRegex = regexp.MustCompile(`^/sph/([A-Za-z0-9_-]{4,64})/?$`)
)

// TargetURL describes a validated and platform-classified URL.
type TargetURL struct {
	Platform string
	Kind     string // video | photo | post
	VideoID  string
	URL      string
	IsShort  bool
}

// ParseTargetURL parses a user-supplied URL without performing network I/O.
func ParseTargetURL(raw string) (TargetURL, *ResearchError) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > MaxURLLength {
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "a valid target url is required", false)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "url must be a valid http or https address", false)
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))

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

// ResolveTargetURL resolves short TikTok links across at most 5 TikTok-hosted redirects.
func (s *Service) ResolveTargetURL(ctx context.Context, raw string) (TargetURL, *ResearchError) {
	target, rErr := ParseTargetURL(raw)
	if rErr != nil {
		return TargetURL{}, rErr
	}
	if !target.IsShort || target.Platform != PlatformTikTok {
		return target, nil
	}
	current := target.URL
	baseClient := s.publicHTTPClient()
	for range 5 {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, current, nil)
		if err != nil {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "invalid short TikTok URL", false)
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		noFollow := *baseClient
		noFollow.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := noFollow.Do(req)
		if err != nil {
			if isTransientNetErr(err) {
				return TargetURL{}, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "failed to resolve TikTok short link", true)
			}
			return TargetURL{}, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to resolve TikTok short link", false)
		}
		_ = resp.Body.Close()
		location := resp.Header.Get("Location")
		if resp.StatusCode < 300 || resp.StatusCode >= 400 || location == "" {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "TikTok short link did not redirect", false)
		}
		currParsed, err := url.Parse(current)
		if err != nil {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "invalid TikTok short link", false)
		}
		nextURL, err := currParsed.Parse(location)
		if err != nil || (nextURL.Scheme != "http" && nextURL.Scheme != "https") || !IsTikTokHost(nextURL.Hostname()) {
			return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "TikTok short link redirected off-domain", false)
		}
		if resolved, parseErr := ParseTargetURL(nextURL.String()); parseErr == nil && !resolved.IsShort {
			return resolved, nil
		}
		current = nextURL.String()
	}
	return TargetURL{}, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "TikTok short link exceeded redirect limit", false)
}

// IsTikTokHost reports whether host is tiktok.com or one of its subdomains.
func IsTikTokHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return host == "tiktok.com" || strings.HasSuffix(host, ".tiktok.com")
}

// IsYouTubeHost reports whether host is a standard YouTube web domain.
func IsYouTubeHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return host == "youtube.com" || host == "youtu.be" || strings.HasSuffix(host, ".youtube.com")
}

// IsRedditHost reports whether host is reddit.com or a Reddit subdomain.
func IsRedditHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return host == "reddit.com" || strings.HasSuffix(host, ".reddit.com")
}

// IsWeChatChannelsShareHost reports whether host is the official WeChat Channels share domain.
func IsWeChatChannelsShareHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return host == "weixin.qq.com"
}

// IsWeChatChannelsMediaHostAllowed restricts CDN proxying to verified WeChat Channels media hosts.
func IsWeChatChannelsMediaHostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return host == "wxapp.tc.qq.com" || host == "finder.video.qq.com" || strings.HasSuffix(host, ".video.qq.com")
}

func queryEscapePair(key, value string) string {
	return url.QueryEscape(key) + "=" + url.QueryEscape(value)
}
