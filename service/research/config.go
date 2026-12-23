package research

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/tidwall/gjson"
)

const (
	defaultDataGroup             = "social-data-tikhub"
	defaultUpstreamUnitUSD       = 0.002857
	defaultWeChatChannelsUnitUSD = 0.01
	defaultASRModel              = "whisper-1"
	defaultASRGroup              = "default"
	defaultASRPerMinUSD          = 0.006
	defaultRequestTimeout        = 20 * time.Second
	minWeChatChannelsTimeout     = 35 * time.Second
	defaultRetryBackoff          = 300 * time.Millisecond
	maxUpstreamResponseBody      = 8 << 20
	maxHTMLResponseBody          = 4 << 20
	modelHintTikTokVideo         = "tiktok-video"
	modelHintDouyinVideo         = "douyin-video"
	modelHintDouyinVideoShare    = "douyin-video-share"
	modelHintXHSVideo            = "xiaohongshu-video"
	modelHintKuaishouVideo       = "kuaishou-video"
	modelHintKuaishouVideoURL    = "kuaishou-video-url"
	modelHintInstagramVideo      = "instagram-video"
	modelHintXVideo              = "x-video"
	modelHintBilibiliVideo       = "bilibili-video"
	modelHintBilibiliPlayURL     = "bilibili-playurl"
	modelHintWeChatChannelsVideo = "wechat-channels-video"
)

// ChargeCommitFunc settles the actual cost (in USD) and logs consumption.
type ChargeCommitFunc func(actualUSD float64) error

// ChargeRefundFunc releases a pre-consumed reservation upon upstream failure.
type ChargeRefundFunc func()

// ChargeCallback reserves estimatedUSD before calling a paid path.
type ChargeCallback func(ctx context.Context, modelLabel string, estimatedUSD float64) (commit ChargeCommitFunc, refund ChargeRefundFunc, err error)

// Config holds runtime settings for the research service.
type Config struct {
	DataChannelID              int
	DataGroup                  string
	UpstreamBaseURL            string
	UpstreamAPIKey             string
	UpstreamUnitPriceUSD       float64
	WeChatChannelsUnitPriceUSD float64
	ASRModel                   string
	ASRGroup                   string
	ASRBaseURL                 string
	ASRAPIKey                  string
	ASRPerMinUSD               float64
	RequestTimeout             time.Duration
	RetryBackoff               time.Duration

	PathTikTokVideo         string
	PathTikTokSearch        string
	PathTikTokUserPosts     string
	PathTikTokComments      string
	PathTikTokCommentsWeb   string
	PathYouTubeSearch       string
	PathYouTubeChannelID    string
	PathYouTubeChannelPosts string
	PathYouTubeVideoInfo    string
	PathYouTubeSubtitles    string
	PathYouTubeComments     string
	PathXSearch             string
	PathXUserPosts          string
	PathXVideo              string
	PathDouyinSearch        string
	PathDouyinUserPosts     string
	PathDouyinVideo         string
	PathDouyinVideoByShare  string
	PathXHSSearch           string
	PathXHSUserNotes        string
	PathXHSVideo            string
	PathKuaishouVideo       string
	PathKuaishouVideoByURL  string
	PathInstagramSearch     string
	PathInstagramUserPosts  string
	PathInstagramVideo      string
	PathBilibiliVideo       string
	PathBilibiliPlayURL     string
	BilibiliPublicPlayURL   string
	PathRedditSearch        string
	PathRedditSubredditFeed string
	PathWeChatChannelsVideo string
}

// LoadConfig reads environment-driven configuration with safe defaults.
func LoadConfig() Config {
	unitPrice := defaultUpstreamUnitUSD
	if raw := strings.TrimSpace(os.Getenv("RESEARCH_UPSTREAM_UNIT_PRICE_USD")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			unitPrice = parsed
		}
	}
	wcUnitPrice := defaultWeChatChannelsUnitUSD
	if raw := strings.TrimSpace(os.Getenv("RESEARCH_WECHAT_CHANNELS_UNIT_PRICE_USD")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			wcUnitPrice = parsed
		}
	}
	asrPerMin := defaultASRPerMinUSD
	if raw := strings.TrimSpace(os.Getenv("RESEARCH_ASR_PER_MIN_USD")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed >= 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			asrPerMin = parsed
		}
	}
	timeoutSec := max(3, min(120, common.GetEnvOrDefault("RESEARCH_TIMEOUT_SECONDS", int(defaultRequestTimeout.Seconds()))))
	return Config{
		DataChannelID:              common.GetEnvOrDefault("RESEARCH_DATA_CHANNEL_ID", 0),
		DataGroup:                  strings.TrimSpace(common.GetEnvOrDefaultString("RESEARCH_DATA_GROUP", defaultDataGroup)),
		UpstreamBaseURL:            strings.TrimRight(strings.TrimSpace(os.Getenv("RESEARCH_UPSTREAM_BASE_URL")), "/"),
		UpstreamAPIKey:             strings.TrimSpace(os.Getenv("RESEARCH_UPSTREAM_API_KEY")),
		UpstreamUnitPriceUSD:       unitPrice,
		WeChatChannelsUnitPriceUSD: wcUnitPrice,
		ASRModel:                   strings.TrimSpace(common.GetEnvOrDefaultString("RESEARCH_ASR_MODEL", defaultASRModel)),
		ASRGroup:                   strings.TrimSpace(common.GetEnvOrDefaultString("RESEARCH_ASR_GROUP", defaultASRGroup)),
		ASRBaseURL:                 strings.TrimRight(strings.TrimSpace(os.Getenv("RESEARCH_ASR_BASE_URL")), "/"),
		ASRAPIKey:                  strings.TrimSpace(os.Getenv("RESEARCH_ASR_API_KEY")),
		ASRPerMinUSD:               asrPerMin,
		RequestTimeout:             time.Duration(timeoutSec) * time.Second,
		RetryBackoff:               defaultRetryBackoff,
		PathTikTokVideo:            common.GetEnvOrDefaultString("RESEARCH_PATH_TIKTOK_VIDEO", "/api/v1/tiktok/app/v3/fetch_one_video"),
		PathTikTokSearch:           common.GetEnvOrDefaultString("RESEARCH_PATH_TIKTOK_SEARCH", "/api/v1/tiktok/app/v3/fetch_video_search_result"),
		PathTikTokUserPosts:        common.GetEnvOrDefaultString("RESEARCH_PATH_TIKTOK_USER_POSTS", "/api/v1/tiktok/app/v3/fetch_user_post_videos"),
		PathTikTokComments:         common.GetEnvOrDefaultString("RESEARCH_PATH_TIKTOK_COMMENTS", "/api/v1/tiktok/app/v3/fetch_video_comments"),
		PathTikTokCommentsWeb:      common.GetEnvOrDefaultString("RESEARCH_PATH_TIKTOK_COMMENTS_WEB", "/api/v1/tiktok/web/fetch_post_comment"),
		PathYouTubeSearch:          common.GetEnvOrDefaultString("RESEARCH_PATH_YOUTUBE_SEARCH", "/api/v1/youtube/web/search_video"),
		PathYouTubeChannelID:       common.GetEnvOrDefaultString("RESEARCH_PATH_YOUTUBE_CHANNEL_ID", "/api/v1/youtube/web/get_channel_id_v2"),
		PathYouTubeChannelPosts:    common.GetEnvOrDefaultString("RESEARCH_PATH_YOUTUBE_CHANNEL_POSTS", "/api/v1/youtube/web_v2/get_channel_videos"),
		PathYouTubeVideoInfo:       common.GetEnvOrDefaultString("RESEARCH_PATH_YOUTUBE_VIDEO_INFO", "/api/v1/youtube/web/get_video_info"),
		PathYouTubeSubtitles:       common.GetEnvOrDefaultString("RESEARCH_PATH_YOUTUBE_SUBTITLES", "/api/v1/youtube/web/get_video_subtitles"),
		PathYouTubeComments:        common.GetEnvOrDefaultString("RESEARCH_PATH_YOUTUBE_COMMENTS", "/api/v1/youtube/web/get_video_comments"),
		PathXSearch:                common.GetEnvOrDefaultString("RESEARCH_PATH_X_SEARCH", "/api/v1/twitter/web/fetch_search_timeline"),
		PathXUserPosts:             common.GetEnvOrDefaultString("RESEARCH_PATH_X_USER_POSTS", "/api/v1/twitter/web/fetch_user_post_tweet"),
		PathXVideo:                 common.GetEnvOrDefaultString("RESEARCH_PATH_X_VIDEO", "/api/v1/twitter/web/fetch_tweet_detail"),
		PathDouyinSearch:           common.GetEnvOrDefaultString("RESEARCH_PATH_DOUYIN_SEARCH", "/api/v1/douyin/search/fetch_video_search_v1"),
		PathDouyinUserPosts:        common.GetEnvOrDefaultString("RESEARCH_PATH_DOUYIN_USER_POSTS", "/api/v1/douyin/app/v3/fetch_user_post_videos"),
		PathDouyinVideo:            common.GetEnvOrDefaultString("RESEARCH_PATH_DOUYIN_VIDEO", "/api/v1/douyin/app/v3/fetch_one_video_v3"),
		PathDouyinVideoByShare:     common.GetEnvOrDefaultString("RESEARCH_PATH_DOUYIN_VIDEO_BY_SHARE", "/api/v1/douyin/app/v3/fetch_one_video_by_share_url"),
		PathXHSSearch:              common.GetEnvOrDefaultString("RESEARCH_PATH_XHS_SEARCH", "/api/v1/xiaohongshu/app_v2/search_notes"),
		PathXHSUserNotes:           common.GetEnvOrDefaultString("RESEARCH_PATH_XHS_USER_NOTES", "/api/v1/xiaohongshu/app_v2/get_user_posted_notes"),
		PathXHSVideo:               common.GetEnvOrDefaultString("RESEARCH_PATH_XHS_VIDEO", "/api/v1/xiaohongshu/web_v3/fetch_note_detail"),
		PathKuaishouVideo:          common.GetEnvOrDefaultString("RESEARCH_PATH_KUAISHOU_VIDEO", "/api/v1/kuaishou/app/fetch_one_video"),
		PathKuaishouVideoByURL:     common.GetEnvOrDefaultString("RESEARCH_PATH_KUAISHOU_VIDEO_BY_URL", "/api/v1/kuaishou/app/fetch_one_video_by_url"),
		PathInstagramSearch:        common.GetEnvOrDefaultString("RESEARCH_PATH_INSTAGRAM_SEARCH", "/api/v1/instagram/v3/general_search"),
		PathInstagramUserPosts:     common.GetEnvOrDefaultString("RESEARCH_PATH_INSTAGRAM_USER_POSTS", "/api/v1/instagram/v3/get_user_posts"),
		PathInstagramVideo:         common.GetEnvOrDefaultString("RESEARCH_PATH_INSTAGRAM_VIDEO", "/api/v1/instagram/v1/fetch_post_by_url"),
		PathBilibiliVideo:          common.GetEnvOrDefaultString("RESEARCH_PATH_BILIBILI_VIDEO", "/api/v1/bilibili/web/fetch_one_video"),
		PathBilibiliPlayURL:        common.GetEnvOrDefaultString("RESEARCH_PATH_BILIBILI_PLAYURL", "/api/v1/bilibili/web/fetch_video_playurl"),
		BilibiliPublicPlayURL:      strings.TrimSpace(common.GetEnvOrDefaultString("RESEARCH_BILIBILI_PUBLIC_PLAYURL", "https://api.bilibili.com/x/player/playurl")),
		PathRedditSearch:           common.GetEnvOrDefaultString("RESEARCH_PATH_REDDIT_SEARCH", "/api/v1/reddit/app/fetch_dynamic_search"),
		PathRedditSubredditFeed:    common.GetEnvOrDefaultString("RESEARCH_PATH_REDDIT_SUBREDDIT", "/api/v1/reddit/app/fetch_subreddit_feed"),
		PathWeChatChannelsVideo:    common.GetEnvOrDefaultString("RESEARCH_PATH_WECHAT_CHANNELS_VIDEO", "/api/v1/wechat_channels/v2/fetch_video_detail"),
	}
}

// ManagedUpstream describes one resolved server-side data upstream endpoint and auth pair.
type ManagedUpstream struct {
	BaseURL      string
	APIKey       string
	AuthName     string
	AuthTemplate string
	PathOverride string
	ChannelID    int
}

// Service executes read-only multi-platform research and transcript extraction.
type Service struct {
	Config             Config
	Cache              *CaptionCache
	PublicHTTPClient   func() *http.Client
	UpstreamHTTPClient func() *http.Client
	ResolveUpstream    func(modelHint string) (*ManagedUpstream, error)
	ResolveASRChannel  func(modelName, group string) (baseURL, apiKey string, channelID int, err error)
	AudioClipper       func(ctx context.Context, mediaURL string, clipSec int) ([]byte, error)
	Now                func() time.Time
}

// NewService constructs a Service using default gateway HTTP clients, cache, and config.
func NewService() *Service {
	cfg := LoadConfig()
	s := &Service{
		Config:             cfg,
		Cache:              DefaultCaptionCache(),
		PublicHTTPClient:   service.GetSSRFProtectedHTTPClient,
		UpstreamHTTPClient: service.GetHttpClient,
		Now:                time.Now,
	}
	s.ResolveUpstream = s.defaultResolveUpstream
	s.ResolveASRChannel = s.defaultResolveASRChannel
	s.AudioClipper = s.defaultClipAudioHead
	return s
}

func (s *Service) publicHTTPClient() *http.Client {
	if s != nil && s.PublicHTTPClient != nil {
		if c := s.PublicHTTPClient(); c != nil {
			return c
		}
	}
	return http.DefaultClient
}

func (s *Service) upstreamHTTPClient() *http.Client {
	if s != nil && s.UpstreamHTTPClient != nil {
		if c := s.UpstreamHTTPClient(); c != nil {
			return c
		}
	}
	return http.DefaultClient
}

func (s *Service) unitPriceUSD(modelName string) float64 {
	if modelName != "" {
		if price, ok := ratio_setting.GetModelPrice(modelName, false); ok && price >= 0 && !math.IsNaN(price) && !math.IsInf(price, 0) {
			return price
		}
	}
	if modelName == modelHintWeChatChannelsVideo {
		if s.Config.WeChatChannelsUnitPriceUSD >= 0 && !math.IsNaN(s.Config.WeChatChannelsUnitPriceUSD) && !math.IsInf(s.Config.WeChatChannelsUnitPriceUSD, 0) {
			return s.Config.WeChatChannelsUnitPriceUSD
		}
		return defaultWeChatChannelsUnitUSD
	}
	if s.Config.UpstreamUnitPriceUSD >= 0 {
		return s.Config.UpstreamUnitPriceUSD
	}
	return defaultUpstreamUnitUSD
}

func (s *Service) asrEstimatedCostUSD(clipSec int) float64 {
	perMin := s.Config.ASRPerMinUSD
	if perMin < 0 {
		perMin = defaultASRPerMinUSD
	}
	mins := float64(max(1, clipSec)) / 60.0
	cost := mins * perMin
	return math.Round(cost*1e6) / 1e6
}

func (s *Service) defaultResolveUpstream(modelHint string) (*ManagedUpstream, error) {
	if s.Config.DataChannelID > 0 && model.DB != nil {
		if ch, err := model.CacheGetChannel(s.Config.DataChannelID); err == nil && ch != nil && ch.Status == common.ChannelStatusEnabled {
			if resolved := buildManagedUpstreamFromChannel(ch, modelHint); resolved != nil {
				return resolved, nil
			}
		}
	}

	if model.DB != nil {
		var candidateGroups []string
		for _, g := range []string{s.Config.DataGroup, "default", "auto"} {
			g = strings.TrimSpace(g)
			if g != "" && !slices.Contains(candidateGroups, g) {
				candidateGroups = append(candidateGroups, g)
			}
		}
		var channels []*model.Channel
		loadedChannels := false
		for _, groupName := range candidateGroups {
			if groupName != s.Config.DataGroup && modelHint == "" {
				continue
			}
			if modelHint != "" {
				if ch, err := model.GetRandomSatisfiedChannel(groupName, modelHint, 0, nil); err == nil && ch != nil && ch.Status == common.ChannelStatusEnabled {
					if resolved := buildManagedUpstreamFromChannel(ch, modelHint); resolved != nil {
						return resolved, nil
					}
				}
			}
			if !loadedChannels {
				if list, err := model.GetChannelsByType(0, 50, false, constant.ChannelTypeAdvancedCustom); err == nil {
					channels = list
				}
				loadedChannels = true
			}
			for _, candidate := range channels {
				if candidate == nil || candidate.Status != common.ChannelStatusEnabled {
					continue
				}
				if !slices.Contains(candidate.GetGroups(), groupName) {
					continue
				}
				full, fullErr := model.GetChannelById(candidate.Id, true)
				if fullErr != nil || full == nil || full.Status != common.ChannelStatusEnabled {
					continue
				}
				if !channelSupportsModelHint(full.GetModels(), modelHint) {
					continue
				}
				if resolved := buildManagedUpstreamFromChannel(full, modelHint); resolved != nil {
					return resolved, nil
				}
			}
		}
	}

	if modelHint == "tiktok-video" {
		if ttChID := common.GetEnvOrDefault("TIKTOK_TOOL_CHANNEL_ID", 0); ttChID > 0 && model.DB != nil {
			if ch, err := model.CacheGetChannel(ttChID); err == nil && ch != nil && ch.Status == common.ChannelStatusEnabled && slices.Contains(ch.GetModels(), "tiktok-video") {
				if resolved := buildManagedUpstreamFromChannel(ch, modelHint); resolved != nil {
					return resolved, nil
				}
			}
		}
	}

	if s.Config.UpstreamBaseURL != "" && s.Config.UpstreamAPIKey != "" {
		return &ManagedUpstream{
			BaseURL:      s.Config.UpstreamBaseURL,
			APIKey:       s.Config.UpstreamAPIKey,
			AuthName:     "Authorization",
			AuthTemplate: "Bearer {api_key}",
		}, nil
	}
	return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "managed research data channel is not configured", false)
}

func channelSupportsModelHint(models []string, modelHint string) bool {
	if modelHint == "" || slices.Contains(models, modelHint) {
		return true
	}
	switch modelHint {
	case "youtube-channel-id":
		return slices.Contains(models, "youtube-user") || slices.Contains(models, "youtube-posts")
	case "youtube-subtitles", "youtube-comments":
		return slices.Contains(models, "youtube-video") || slices.Contains(models, "youtube-posts")
	case "tiktok-comments", "tiktok-comments-web":
		return slices.Contains(models, "tiktok-comments") || slices.Contains(models, "tiktok-video") || slices.Contains(models, "tiktok-posts")
	case "instagram-posts":
		return slices.Contains(models, "instagram-user")
	case modelHintDouyinVideoShare:
		return slices.Contains(models, modelHintDouyinVideo)
	case modelHintKuaishouVideoURL:
		return slices.Contains(models, modelHintKuaishouVideo)
	case modelHintInstagramVideo:
		return slices.Contains(models, "instagram-post")
	case modelHintXVideo:
		return slices.Contains(models, "x-tweet")
	case modelHintBilibiliPlayURL:
		return slices.Contains(models, modelHintBilibiliVideo)
	default:
		return false
	}
}

func buildManagedUpstreamFromChannel(ch *model.Channel, modelHint string) *ManagedUpstream {
	if ch == nil {
		return nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(ch.GetBaseURL()), "/")
	if baseURL == "" {
		return nil
	}
	key, _, keyErr := ch.GetNextEnabledKey()
	if keyErr != nil || strings.TrimSpace(key) == "" {
		return nil
	}
	up := &ManagedUpstream{
		BaseURL:      baseURL,
		APIKey:       strings.TrimSpace(key),
		AuthName:     "Authorization",
		AuthTemplate: "Bearer {api_key}",
		ChannelID:    ch.Id,
	}
	settings := ch.GetOtherSettings()
	if settings.AdvancedCustom != nil && modelHint != "" {
		for _, route := range settings.AdvancedCustom.Routes {
			if slices.Contains(route.Models, modelHint) {
				if p := strings.TrimSpace(route.UpstreamPath); p != "" {
					up.PathOverride = p
				}
				if route.Auth != nil && strings.TrimSpace(route.Auth.Name) != "" {
					up.AuthName = strings.TrimSpace(route.Auth.Name)
					up.AuthTemplate = route.Auth.Value
				}
				break
			}
		}
	}
	return up
}

func (s *Service) defaultResolveASRChannel(modelName, group string) (string, string, int, error) {
	if s.Config.ASRBaseURL != "" && s.Config.ASRAPIKey != "" {
		return s.Config.ASRBaseURL, s.Config.ASRAPIKey, 0, nil
	}
	if model.DB == nil {
		return "", "", 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "speech-to-text channel is unavailable", false)
	}
	if group == "" {
		group = defaultASRGroup
	}
	if modelName == "" {
		modelName = defaultASRModel
	}
	ch, err := model.GetRandomSatisfiedChannel(group, modelName, 0, nil)
	if err != nil || ch == nil {
		return "", "", 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "no available speech-to-text channel", false)
	}
	key, _, keyErr := ch.GetNextEnabledKey()
	if keyErr != nil || strings.TrimSpace(key) == "" {
		return "", "", 0, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "speech-to-text channel key unavailable", false)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(ch.GetBaseURL()), "/")
	if baseURL == "" && ch.Type >= 0 && ch.Type < len(constant.ChannelBaseURLs) {
		baseURL = strings.TrimRight(constant.ChannelBaseURLs[ch.Type], "/")
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com"
	}
	return baseURL, strings.TrimSpace(key), ch.Id, nil
}

func (s *Service) managedPath(up *ManagedUpstream, fallbackPath string) string {
	if up != nil && up.PathOverride != "" {
		return up.PathOverride
	}
	return fallbackPath
}

func (s *Service) doManagedGET(ctx context.Context, modelHint, path string, query map[string]string) ([]byte, *ResearchError) {
	up, err := s.ResolveUpstream(modelHint)
	if err != nil {
		if rErr, ok := err.(*ResearchError); ok {
			return nil, rErr
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, err.Error(), false)
	}
	targetPath := s.managedPath(up, path)
	endpoint := strings.TrimRight(up.BaseURL, "/") + "/" + strings.TrimLeft(targetPath, "/")
	if len(query) > 0 {
		pairs := make([]string, 0, len(query))
		keys := make([]string, 0, len(query))
		for k, v := range query {
			if strings.TrimSpace(v) != "" {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		for _, k := range keys {
			pairs = append(pairs, queryEscapePair(k, query[k]))
		}
		if len(pairs) > 0 {
			sep := "?"
			if strings.Contains(endpoint, "?") {
				sep = "&"
			}
			endpoint += sep + strings.Join(pairs, "&")
		}
	}

	var bodyBytes []byte
	callErr := s.doWithSingleRetry(ctx, func(attemptCtx context.Context) (bool, *ResearchError) {
		raw, retryable, rErr := s.executeManagedRequest(attemptCtx, up, modelHint, http.MethodGet, endpoint, nil)
		if rErr != nil {
			return retryable, rErr
		}
		bodyBytes = raw
		return false, nil
	})
	if callErr != nil {
		return nil, callErr
	}
	return bodyBytes, nil
}

// doManagedPOST sends a single non-retried JSON POST request to the managed data upstream
// so slow paid endpoints cannot trigger duplicate upstream charges on timeout.
func (s *Service) doManagedPOST(ctx context.Context, modelHint, path string, payload any, minTimeout time.Duration) ([]byte, *ResearchError) {
	encoded, err := common.Marshal(payload)
	if err != nil {
		return nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "failed to encode upstream request body", false)
	}
	up, rErr := s.ResolveUpstream(modelHint)
	if rErr != nil {
		if typed, ok := rErr.(*ResearchError); ok {
			return nil, typed
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, rErr.Error(), false)
	}
	targetPath := s.managedPath(up, path)
	endpoint := strings.TrimRight(up.BaseURL, "/") + "/" + strings.TrimLeft(targetPath, "/")

	timeout := s.Config.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	if minTimeout > timeout {
		timeout = minTimeout
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	raw, _, reqErr := s.executeManagedRequest(attemptCtx, up, modelHint, http.MethodPost, endpoint, encoded)
	if reqErr != nil {
		return nil, reqErr
	}
	return raw, nil
}

func (s *Service) executeManagedRequest(ctx context.Context, up *ManagedUpstream, modelHint, method, endpoint string, body []byte) ([]byte, bool, *ResearchError) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, reqErr := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if reqErr != nil {
		return nil, false, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "invalid upstream request url", false)
	}
	authName := up.AuthName
	if authName == "" {
		authName = "Authorization"
	}
	authVal := up.AuthTemplate
	if authVal == "" {
		authVal = "Bearer {api_key}"
	}
	req.Header.Set(authName, strings.ReplaceAll(authVal, "{api_key}", up.APIKey))
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, doErr := s.upstreamHTTPClient().Do(req)
	if doErr != nil {
		if isTransientNetErr(doErr) {
			return nil, true, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "upstream data request timed out", true)
		}
		return nil, false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream data request failed", true)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamResponseBody+1))
	if readErr != nil {
		if isTransientNetErr(readErr) {
			return nil, true, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "upstream response read timed out", true)
		}
		return nil, false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to read upstream response", true)
	}
	if len(raw) > maxUpstreamResponseBody {
		return nil, false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "upstream response exceeded size limit", false)
	}
	if rErr := classifyManagedResponseStatus(resp.StatusCode, resp.Header, raw); rErr != nil {
		common.SysError(common.LogText("research upstream error: model=%s path=%s status=%d code=%s summary=%s",
			modelHint, req.URL.Path, resp.StatusCode, rErr.Code, summarizeUpstreamErrorBody(raw, up.APIKey)))
		return nil, rErr.Code == ErrCodeUpstreamUnavailable && isRetryableHTTPStatus(resp.StatusCode), rErr
	}
	return raw, false, nil
}

const maxUpstreamErrorSummaryScanBytes = 4096

var (
	researchLogURLPattern      = regexp.MustCompile(`https?://[^\s"'<>]+`)
	researchLogRelQueryPattern = regexp.MustCompile(`(^|[\s"'(\[=:])(/[^\s"'<>?]+\?[^\s"'<>]+)`)
	researchLogBasicPattern    = regexp.MustCompile(`(?i)\bBasic\s+[A-Za-z0-9._\-+/=]+`)
	researchLogSecretKVPattern = regexp.MustCompile(`(?i)("?(?:access_token|refresh_token|id_token|x[_-]?api[_-]?key|api[_-]?key|authorization|signature|password|secret|cookie|token|sign|sig|key)"?\s*[:=]\s*)(?:\[redacted\]|<REDACTED>|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s&"',;}\]]+)`)
)

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func summarizeUpstreamErrorBody(raw []byte, apiKey string) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "empty body"
	}
	summary := ""
	if gjson.ValidBytes(raw) {
		parsed := gjson.ParseBytes(raw)
		if parsed.IsObject() {
			var parts []string
			for _, field := range []string{"code", "status", "message", "msg", "detail", "error.code", "error.message"} {
				res := parsed.Get(field)
				if !res.Exists() || res.IsObject() || res.IsArray() {
					continue
				}
				val := strings.TrimSpace(res.String())
				if val != "" {
					parts = append(parts, field+"="+val)
				}
			}
			if errVal := parsed.Get("error"); errVal.Exists() && !errVal.IsObject() && !errVal.IsArray() {
				if val := strings.TrimSpace(errVal.String()); val != "" {
					parts = append(parts, "error="+val)
				}
			}
			if len(parts) > 0 {
				summary = strings.Join(parts, " ")
			}
		}
	}
	if summary == "" {
		summary = trimmed
	}
	// Cap raw/extracted text before whitespace normalization and regex scans so large HTML errors do not allocate megabytes.
	summary = truncateUTF8Bytes(summary, maxUpstreamErrorSummaryScanBytes)
	summary = strings.Join(strings.Fields(summary), " ")
	if trimmedKey := strings.TrimSpace(apiKey); len(trimmedKey) >= 4 {
		summary = strings.ReplaceAll(summary, trimmedKey, "[redacted]")
	}
	summary = SanitizeText(summary)
	summary = researchLogURLPattern.ReplaceAllStringFunc(summary, func(match string) string {
		if base, _, hasQuery := strings.Cut(match, "?"); hasQuery {
			return base + "?[redacted]"
		}
		return match
	})
	summary = researchLogRelQueryPattern.ReplaceAllStringFunc(summary, func(match string) string {
		if base, _, hasQuery := strings.Cut(match, "?"); hasQuery {
			return base + "?[redacted]"
		}
		return match
	})
	summary = researchLogBasicPattern.ReplaceAllString(summary, "Basic [redacted]")
	summary = researchLogSecretKVPattern.ReplaceAllString(summary, "${1}[redacted]")
	if utf8.RuneCountInString(summary) > 200 {
		runes := []rune(summary)
		summary = string(runes[:200]) + "..."
	}
	return summary
}

func classifyManagedResponseStatus(statusCode int, headers http.Header, raw []byte) *ResearchError {
	if statusCode == http.StatusTooManyRequests {
		return newRateLimitError("upstream rate limit exceeded", parseRetryAfterSeconds(headers.Get("Retry-After")))
	}
	if statusCode == http.StatusForbidden {
		return newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "upstream rejected request or triggered access control", false)
	}
	if statusCode == http.StatusBadGateway || statusCode == http.StatusServiceUnavailable || statusCode == http.StatusGatewayTimeout {
		return newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, fmt.Sprintf("upstream returned status %d", statusCode), true)
	}
	if statusCode < 200 || statusCode >= 300 {
		if looksBlockedText(string(raw)) {
			return newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "upstream access blocked by anti-bot verification", false)
		}
		return newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, fmt.Sprintf("upstream returned status %d", statusCode), false)
	}

	// Some managed data envelopes return HTTP 200 with nested status/code errors.
	parsed := gjson.ParseBytes(raw)
	if parsed.IsObject() {
		codeVal := parsed.Get("code")
		if codeVal.Exists() && codeVal.Int() != 0 && codeVal.Int() != 200 {
			c := int(codeVal.Int())
			msg := strings.TrimSpace(firstNonEmpty(parsed.Get("message").String(), parsed.Get("msg").String(), parsed.Get("detail").String()))
			lower := strings.ToLower(msg)
			switch {
			case c == 429 || strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many"):
				return newRateLimitError("upstream rate limit exceeded", parseRetryAfterSeconds(headers.Get("Retry-After")))
			case c == 403 || looksBlockedText(msg):
				return newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "upstream blocked request", false)
			case c >= 500:
				return newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "upstream service temporarily unavailable", true)
			}
		}
	}
	return nil
}

func isRetryableHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusBadGateway || statusCode == http.StatusServiceUnavailable || statusCode == http.StatusGatewayTimeout
}

func isTransientNetErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary()) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "timeout") ||
		strings.Contains(lower, "connection reset") ||
		strings.Contains(lower, "eof") ||
		strings.Contains(lower, "temporary failure")
}

func (s *Service) doWithSingleRetry(ctx context.Context, fn func(attemptCtx context.Context) (shouldRetry bool, err *ResearchError)) *ResearchError {
	timeout := s.Config.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	var lastErr *ResearchError
	for attempt := range 2 {
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		shouldRetry, rErr := fn(attemptCtx)
		cancel()
		if rErr == nil {
			return nil
		}
		lastErr = rErr
		if !shouldRetry || attempt == 1 || ctx.Err() != nil {
			break
		}
		if s.Config.RetryBackoff > 0 {
			timer := time.NewTimer(s.Config.RetryBackoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return lastErr
			case <-timer.C:
			}
		}
	}
	return lastErr
}

func parseRetryAfterSeconds(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 30
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return min(secs, 3600)
	}
	if t, err := http.ParseTime(raw); err == nil {
		diff := int(math.Ceil(time.Until(t).Seconds()))
		if diff > 0 {
			return min(diff, 3600)
		}
	}
	return 30
}

func looksBlockedText(body string) bool {
	if body == "" {
		return false
	}
	lower := strings.ToLower(body)
	for _, marker := range []string{
		"captcha",
		"verify you are human",
		"cf-chl-bypass",
		"turnstile",
		"please complete the security check",
		"access denied",
		"unusual traffic",
		"robot check",
		"sign in to confirm you're not a bot",
		"sign in to confirm you’re not a bot",
		"slardarwaf",
		"slardar_us_waf",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
