package research

import (
	"net/http"
	"strings"
)

const (
	PlatformTikTok         = "tiktok"
	PlatformYouTube        = "youtube"
	PlatformReddit         = "reddit"
	PlatformX              = "x"
	PlatformXiaohongshu    = "xiaohongshu"
	PlatformDouyin         = "douyin"
	PlatformInstagram      = "instagram"
	PlatformWeChatChannels = "wechat_channels"
	PlatformKuaishou       = "kuaishou"
	PlatformBilibili       = "bilibili"
)

// IsVideoPlatformSupported reports whether platform is supported for unified video extraction.
func IsVideoPlatformSupported(platform string) bool {
	switch platform {
	case PlatformWeChatChannels,
		PlatformTikTok,
		PlatformDouyin,
		PlatformXiaohongshu,
		PlatformKuaishou,
		PlatformInstagram,
		PlatformX,
		PlatformBilibili:
		return true
	default:
		return false
	}
}

const (
	SourceTierWebDirect       = "web_direct"
	SourceTierUpstreamCaption = "upstream_caption"
	SourceTierASRHead         = "asr_head"
	SourceTierNone            = "none"
)

const (
	PlannedChannelWebDirect      = "web_direct"
	PlannedChannelManagedDataAPI = "managed_data_api"
	PlannedChannelGatewayASR     = "gateway_asr"
)

const (
	ReasonNoPlatformCaptions = "no_platform_captions"
)

const (
	ErrCodeInvalidRequest      = "invalid_request"
	ErrCodeUnsupportedPlatform = "unsupported_platform"
	ErrCodeInsufficientBalance = "insufficient_balance"
	ErrCodeRateLimited         = "rate_limited"
	ErrCodeUpstreamBlocked     = "upstream_blocked"
	ErrCodeUpstreamUnavailable = "upstream_unavailable"
)

const (
	DefaultHeadSec     = 15
	MinHeadSec         = 1
	MaxHeadSec         = 120
	DefaultHeadChars   = 240
	MinHeadChars       = 20
	MaxHeadChars       = 4000
	DefaultLimit       = 20
	MaxSearchLimit     = 50
	MaxCommentsLimit   = 100
	DefaultTop         = 6
	MaxTop             = 50
	MaxCommentRunes    = 300
	MaxQueryRunes      = 256
	MaxHandleRunes     = 128
	MaxURLLength       = 2048
	MaxVideoQualityLen = 32
)

// ResearchError represents a structured, wire-safe error from the research service.
type ResearchError struct {
	Code          string
	HTTPStatus    int
	Message       string
	Retryable     bool
	RetryAfterSec int
}

func (e *ResearchError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func newResearchError(code string, status int, msg string, retryable bool) *ResearchError {
	return &ResearchError{
		Code:       code,
		HTTPStatus: status,
		Message:    SanitizeText(msg),
		Retryable:  retryable,
	}
}

func newRateLimitError(msg string, retryAfterSec int) *ResearchError {
	if retryAfterSec <= 0 {
		retryAfterSec = 30
	}
	return &ResearchError{
		Code:          ErrCodeRateLimited,
		HTTPStatus:    http.StatusTooManyRequests,
		Message:       SanitizeText(msg),
		Retryable:     true,
		RetryAfterSec: retryAfterSec,
	}
}

// TranscriptRequest defines parameters for extracting opening captions or head ASR.
type TranscriptRequest struct {
	URL         string `json:"url"`
	HeadSec     int    `json:"head_sec"`
	HeadChars   int    `json:"head_chars"`
	Lang        string `json:"lang"`
	ASRFallback bool   `json:"asr_fallback"`
	DryRun      bool   `json:"dry_run"`
}

// NormalizeAndValidate applies defaults and validates bounds for TranscriptRequest.
func (r *TranscriptRequest) NormalizeAndValidate() error {
	r.URL = strings.TrimSpace(r.URL)
	if r.URL == "" || len(r.URL) > MaxURLLength {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "a valid target url is required", false)
	}
	if r.HeadSec == 0 {
		r.HeadSec = DefaultHeadSec
	}
	if r.HeadSec < MinHeadSec || r.HeadSec > MaxHeadSec {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "head_sec must be between 1 and 120", false)
	}
	if r.HeadChars == 0 {
		r.HeadChars = DefaultHeadChars
	}
	if r.HeadChars < MinHeadChars || r.HeadChars > MaxHeadChars {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "head_chars must be between 20 and 4000", false)
	}
	r.Lang = strings.TrimSpace(r.Lang)
	if r.Lang == "" {
		r.Lang = "auto"
	}
	if len(r.Lang) > 32 {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "lang is too long", false)
	}
	return nil
}

// TranscriptSegment represents one timed subtitle cue.
type TranscriptSegment struct {
	StartMs int    `json:"start_ms"`
	EndMs   int    `json:"end_ms"`
	Text    string `json:"text"`
}

// TranscriptResponse holds extracted opening transcript data and billing cost.
type TranscriptResponse struct {
	Platform      string              `json:"platform"`
	VideoID       string              `json:"video_id"`
	URL           string              `json:"url"`
	HasCaptions   bool                `json:"has_captions"`
	Reason        *string             `json:"reason"`
	Language      string              `json:"language"`
	SourceTier    string              `json:"source_tier"`
	OpeningText   string              `json:"opening_text"`
	Segments      []TranscriptSegment `json:"segments"`
	FullTextChars int                 `json:"full_text_chars"`
	CostUSD       float64             `json:"cost_usd"`
}

// SearchRequest defines parameters for multi-platform keyword discovery.
type SearchRequest struct {
	Platform  string `json:"platform"`
	Query     string `json:"query"`
	Range     string `json:"range"`
	Sort      string `json:"sort"`
	MediaType string `json:"media_type,omitempty"`
	Limit     int    `json:"limit"`
	DryRun    bool   `json:"dry_run"`
}

// NormalizeAndValidate normalizes platform aliases and validates SearchRequest.
func (r *SearchRequest) NormalizeAndValidate() error {
	p, ok := NormalizeSearchPlatform(r.Platform)
	if !ok {
		return newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported platform for search; expected yt, tt, rd, x, xhs, dy, or ig", false)
	}
	r.Platform = p
	r.Query = strings.TrimSpace(r.Query)
	if r.Query == "" || len([]rune(r.Query)) > MaxQueryRunes {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "query must be between 1 and 256 characters", false)
	}
	r.Range = strings.ToLower(strings.TrimSpace(r.Range))
	if r.Range == "" {
		r.Range = "7d"
	}
	switch r.Range {
	case "7d", "30d", "all":
	default:
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "range must be one of 7d, 30d, all", false)
	}
	r.Sort = strings.ToLower(strings.TrimSpace(r.Sort))
	if r.Sort == "" {
		r.Sort = "views"
	}
	switch r.Sort {
	case "views", "likes", "recent":
	default:
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "sort must be one of views, likes, recent", false)
	}
	r.MediaType = strings.ToLower(strings.TrimSpace(r.MediaType))
	switch r.MediaType {
	case "", "all", "video":
	default:
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "media_type must be one of all, video", false)
	}
	if r.Limit == 0 {
		r.Limit = DefaultLimit
	}
	if r.Limit < 1 || r.Limit > MaxSearchLimit {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "limit must be between 1 and 50", false)
	}
	return nil
}

// ChannelRequest defines parameters for fetching recent creator posts.
type ChannelRequest struct {
	Platform        string `json:"platform"`
	Handle          string `json:"handle"`
	Limit           int    `json:"limit"`
	IncludeRetweets bool   `json:"include_retweets"`
	DryRun          bool   `json:"dry_run"`
}

// NormalizeAndValidate validates ChannelRequest fields.
func (r *ChannelRequest) NormalizeAndValidate() error {
	p, ok := NormalizeChannelPlatform(r.Platform)
	if !ok {
		return newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported platform for channel; expected yt, tt, x, dy, xhs, or ig", false)
	}
	r.Platform = p
	r.Handle = strings.TrimSpace(r.Handle)
	if r.Handle == "" || len([]rune(r.Handle)) > MaxHandleRunes {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "handle must be between 1 and 128 characters", false)
	}
	if r.Limit == 0 {
		r.Limit = DefaultLimit
	}
	if r.Limit < 1 || r.Limit > MaxSearchLimit {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "limit must be between 1 and 50", false)
	}
	return nil
}

// CommentsRequest defines parameters for fetching top liked comments for a post URL.
type CommentsRequest struct {
	URL    string `json:"url"`
	Limit  int    `json:"limit"`
	Top    int    `json:"top"`
	DryRun bool   `json:"dry_run"`
}

// NormalizeAndValidate validates CommentsRequest fields.
func (r *CommentsRequest) NormalizeAndValidate() error {
	r.URL = strings.TrimSpace(r.URL)
	if r.URL == "" || len(r.URL) > MaxURLLength {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "a valid target url is required", false)
	}
	if r.Limit == 0 {
		r.Limit = DefaultLimit
	}
	if r.Limit < 1 || r.Limit > MaxCommentsLimit {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "limit must be between 1 and 100", false)
	}
	if r.Top == 0 {
		r.Top = DefaultTop
	}
	if r.Top < 1 || r.Top > MaxTop {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "top must be between 1 and 50", false)
	}
	return nil
}

// ResearchItem is the canonical cross-platform content schema.
// Nullable numeric/string fields deliberately omit omitempty so missing values
// encode as JSON null rather than synthetic zeros.
type ResearchItem struct {
	Platform     string   `json:"platform"`
	ID           string   `json:"id"`
	URL          string   `json:"url"`
	Title        string   `json:"title"`
	AuthorHandle string   `json:"author_handle"`
	AuthorName   string   `json:"author_name"`
	PublishedAt  *string  `json:"published_at"`
	DurationSec  *int     `json:"duration_sec"`
	Views        *int64   `json:"views"`
	Likes        *int64   `json:"likes"`
	Comments     *int64   `json:"comments"`
	Shares       *int64   `json:"shares"`
	Collects     *int64   `json:"collects"`
	ThumbnailURL *string  `json:"thumbnail_url"`
	Signals      []string `json:"signals"`
	OutlierRatio *float64 `json:"outlier_ratio,omitempty"`
}

// SearchResponse holds normalized search items and honest platform warnings.
type SearchResponse struct {
	Platform string         `json:"platform"`
	Query    string         `json:"query"`
	Range    string         `json:"range"`
	Sort     string         `json:"sort"`
	Items    []ResearchItem `json:"items"`
	Warnings []string       `json:"warnings"`
	CostUSD  float64        `json:"cost_usd"`
}

// DurationBucket summarizes primary metric distribution for short vs long items.
type DurationBucket struct {
	Count  int      `json:"count"`
	Median *float64 `json:"median"`
}

// DurationSplit compares <400s vs >=400s items.
type DurationSplit struct {
	Short DurationBucket `json:"short"`
	Long  DurationBucket `json:"long"`
}

// ChannelStats summarizes engagement metrics for a channel response.
type ChannelStats struct {
	Count         int            `json:"count"`
	PrimaryMetric string         `json:"primary_metric"`
	MaxMetric     *int64         `json:"max_metric"`
	MedianMetric  *float64       `json:"median_metric"`
	DurationSplit *DurationSplit `json:"duration_split,omitempty"`
}

// ChannelResponse holds channel works, fallback indicator, and derived stats.
type ChannelResponse struct {
	Platform     string         `json:"platform"`
	Handle       string         `json:"handle"`
	FallbackUsed bool           `json:"fallback_used"`
	Items        []ResearchItem `json:"items"`
	Stats        ChannelStats   `json:"stats"`
	Warnings     []string       `json:"warnings"`
	CostUSD      float64        `json:"cost_usd"`
}

// CommentItem represents one normalized high-signal comment.
type CommentItem struct {
	CommentID   string  `json:"comment_id"`
	Author      string  `json:"author"`
	Text        string  `json:"text"`
	Likes       int64   `json:"likes"`
	ReplyCount  *int64  `json:"reply_count"`
	PublishedAt *string `json:"published_at"`
}

// CommentsResponse holds sorted top comments for a post.
type CommentsResponse struct {
	Platform string        `json:"platform"`
	TargetID string        `json:"target_id"`
	URL      string        `json:"url"`
	Comments []CommentItem `json:"comments"`
	CostUSD  float64       `json:"cost_usd"`
}

// DryRunPreview reports planned route and cost ceiling without executing external requests.
type DryRunPreview struct {
	DryRun              bool     `json:"dry_run"`
	Action              string   `json:"action"`
	Platform            string   `json:"platform"`
	PlannedChannel      string   `json:"planned_channel"`
	RequiresPayment     bool     `json:"requires_payment"`
	EstimatedMaxCostUSD float64  `json:"estimated_max_cost_usd"`
	CostUSD             float64  `json:"cost_usd"`
	Notes               []string `json:"notes,omitempty"`
}

// NormalizeSearchPlatform maps short codes and full names to canonical platform names.
func NormalizeSearchPlatform(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yt", "youtube":
		return PlatformYouTube, true
	case "tt", "tiktok":
		return PlatformTikTok, true
	case "rd", "reddit":
		return PlatformReddit, true
	case "x", "twitter":
		return PlatformX, true
	case "xhs", "xiaohongshu", "rednote":
		return PlatformXiaohongshu, true
	case "dy", "douyin":
		return PlatformDouyin, true
	case "ig", "instagram":
		return PlatformInstagram, true
	default:
		return "", false
	}
}

// NormalizeChannelPlatform maps short codes and full names for channel lookups.
func NormalizeChannelPlatform(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yt", "youtube":
		return PlatformYouTube, true
	case "tt", "tiktok":
		return PlatformTikTok, true
	case "x", "twitter":
		return PlatformX, true
	case "dy", "douyin":
		return PlatformDouyin, true
	case "xhs", "xiaohongshu", "rednote":
		return PlatformXiaohongshu, true
	case "ig", "instagram":
		return PlatformInstagram, true
	default:
		return "", false
	}
}

// VideoRequest defines parameters for extracting a supported platform video by URL.
type VideoRequest struct {
	URL             string `json:"url"`
	Quality         string `json:"quality"`
	DryRun          bool   `json:"dry_run"`
	TelemetryOptOut bool   `json:"telemetry_opt_out,omitempty"`
}

// NormalizeAndValidate trims and checks VideoRequest fields.
func (r *VideoRequest) NormalizeAndValidate() error {
	r.URL = strings.TrimSpace(r.URL)
	if r.URL == "" || len(r.URL) > MaxURLLength {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "a valid target url is required", false)
	}
	quality := strings.TrimSpace(r.Quality)
	if quality == "" {
		r.Quality = "highest"
		return nil
	}
	lower := strings.ToLower(quality)
	if lower == "highest" || lower == "default" {
		r.Quality = lower
		return nil
	}
	if len(quality) > MaxVideoQualityLen {
		return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "quality must be highest, default, or a valid spec token", false)
	}
	for i := range len(quality) {
		ch := quality[i]
		isValid := (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-'
		if !isValid {
			return newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "quality must be highest, default, or a valid spec token", false)
		}
	}
	r.Quality = quality
	return nil
}

// VideoVariant describes one available playable/downloadable video quality stream.
type VideoVariant struct {
	Spec          string `json:"spec"`
	Width         *int   `json:"width"`
	Height        *int   `json:"height"`
	Codec         string `json:"codec,omitempty"`
	BitrateKbps   *int   `json:"bitrate_kbps"`
	FileSizeBytes *int64 `json:"file_size_bytes"`
	StreamURL     string `json:"stream_url"`
	DownloadURL   string `json:"download_url"`
}

// VideoResponse holds normalized video metadata and signed gateway proxy media URLs.
type VideoResponse struct {
	Platform        string         `json:"platform"`
	ID              string         `json:"id"`
	URL             string         `json:"url"`
	Title           string         `json:"title"`
	Description     string         `json:"description"`
	AuthorHandle    string         `json:"author_handle"`
	AuthorName      string         `json:"author_name"`
	PublishedAt     *string        `json:"published_at"`
	DurationSec     *int           `json:"duration_sec"`
	Likes           *int64         `json:"likes"`
	Comments        *int64         `json:"comments"`
	Shares          *int64         `json:"shares"`
	Collects        *int64         `json:"collects"`
	CoverURL        *string        `json:"cover_url"`
	SelectedQuality string         `json:"selected_quality"`
	Width           *int           `json:"width"`
	Height          *int           `json:"height"`
	Codec           string         `json:"codec,omitempty"`
	BitrateKbps     *int           `json:"bitrate_kbps"`
	FileSizeBytes   *int64         `json:"file_size_bytes"`
	StreamURL       string         `json:"stream_url"`
	DownloadURL     string         `json:"download_url"`
	ExpiresAt       string         `json:"expires_at"`
	Variants        []VideoVariant `json:"variants"`
	Warnings        []string       `json:"warnings"`
	CostUSD         float64        `json:"cost_usd"`
	ImportID        string         `json:"import_id,omitempty"`
}

// ResolvedVideoVariant keeps upstream media URL details internal until signed by the HTTP layer.
type ResolvedVideoVariant struct {
	Spec          string
	UpstreamURL   string
	Width         *int
	Height        *int
	Codec         string
	BitrateKbps   *int
	FileSizeBytes *int64
}

// ResolvedVideo holds extracted video metadata and internal upstream CDN fields for server-side signing.
type ResolvedVideo struct {
	Platform         string
	ID               string
	URL              string
	Title            string
	Description      string
	AuthorHandle     string
	AuthorChannelID  string
	AuthorName       string
	PublishedAt      *string
	DurationSec      *int
	Likes            *int64
	Comments         *int64
	Shares           *int64
	Collects         *int64
	CoverUpstreamURL string
	DecodeKey        string
	SelectedQuality  string
	Selected         ResolvedVideoVariant
	Variants         []ResolvedVideoVariant
	Warnings         []string
	CostUSD          float64
}
