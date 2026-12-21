package research

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

// Search executes multi-platform keyword discovery across yt/tt/rd/x/xhs/dy.
func (s *Service) Search(ctx context.Context, req SearchRequest, charge ChargeCallback) (*SearchResponse, *DryRunPreview, *ResearchError) {
	if err := req.NormalizeAndValidate(); err != nil {
		if rErr, ok := err.(*ResearchError); ok {
			return nil, nil, rErr
		}
		return nil, nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, err.Error(), false)
	}

	if req.DryRun {
		return nil, s.dryRunSearchPreview(req), nil
	}

	if req.Platform == PlatformReddit {
		return s.searchReddit(ctx, req, charge)
	}

	modelHint := searchModelHint(req.Platform)
	unitUSD := s.unitPriceUSD(modelHint)
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, modelHint, unitUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, rErr
			}
			return nil, nil, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	var items []ResearchItem
	var warnings []string
	var rErr *ResearchError

	switch req.Platform {
	case PlatformTikTok:
		items, warnings, rErr = s.searchTikTok(ctx, req)
	case PlatformDouyin:
		items, warnings, rErr = s.searchDouyin(ctx, req)
	case PlatformYouTube:
		items, warnings, rErr = s.searchYouTube(ctx, req)
	case PlatformX:
		items, warnings, rErr = s.searchX(ctx, req)
	case PlatformXiaohongshu:
		items, warnings, rErr = s.searchXiaohongshu(ctx, req)
	case PlatformInstagram:
		items, warnings, rErr = s.searchInstagram(ctx, req)
	default:
		rErr = newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported search platform", false)
	}

	if rErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, rErr
	}
	if commit != nil {
		if cErr := commit(unitUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}

	EnrichItemSignals(items)
	SortResearchItems(items, req.Sort)
	if len(items) > req.Limit {
		items = items[:req.Limit]
	}
	if warnings == nil {
		warnings = []string{}
	}
	if items == nil {
		items = []ResearchItem{}
	}

	return &SearchResponse{
		Platform: req.Platform,
		Query:    req.Query,
		Range:    req.Range,
		Sort:     req.Sort,
		Items:    items,
		Warnings: warnings,
		CostUSD:  roundUSD(unitUSD),
	}, nil, nil
}

func (s *Service) dryRunSearchPreview(req SearchRequest) *DryRunPreview {
	if req.Platform == PlatformReddit {
		return &DryRunPreview{
			DryRun:              true,
			Action:              "research.search",
			Platform:            req.Platform,
			PlannedChannel:      PlannedChannelWebDirect,
			RequiresPayment:     false,
			EstimatedMaxCostUSD: 0,
			CostUSD:             0,
			Notes: []string{
				fmt.Sprintf("Direct public Reddit JSON is free ($0); managed fallback ceiling is $%.6f if direct access is rate-limited or blocked", s.unitPriceUSD("reddit-search")),
			},
		}
	}
	unitUSD := s.unitPriceUSD(searchModelHint(req.Platform))
	return &DryRunPreview{
		DryRun:              true,
		Action:              "research.search",
		Platform:            req.Platform,
		PlannedChannel:      PlannedChannelManagedDataAPI,
		RequiresPayment:     unitUSD > 0,
		EstimatedMaxCostUSD: roundUSD(unitUSD),
		CostUSD:             0,
	}
}

func searchModelHint(platform string) string {
	switch platform {
	case PlatformTikTok:
		return "tiktok-search"
	case PlatformYouTube:
		return "youtube-search"
	case PlatformX:
		return "x-search"
	case PlatformDouyin:
		return "douyin-search"
	case PlatformXiaohongshu:
		return "xiaohongshu-search"
	case PlatformInstagram:
		return "instagram-search"
	case PlatformReddit:
		return "reddit-search"
	default:
		return ""
	}
}

func (s *Service) searchTikTok(ctx context.Context, req SearchRequest) ([]ResearchItem, []string, *ResearchError) {
	sortType := "0"
	switch req.Sort {
	case "likes":
		sortType = "1"
	case "recent":
		sortType = "2"
	}
	publishTime := "0"
	switch req.Range {
	case "7d":
		publishTime = "7"
	case "30d":
		publishTime = "30"
	}
	raw, rErr := s.doManagedGET(ctx, "tiktok-search", s.Config.PathTikTokSearch, map[string]string{
		"keyword":      req.Query,
		"sort_type":    sortType,
		"publish_time": publishTime,
		"offset":       "0",
		"count":        strconv.Itoa(req.Limit),
	})
	if rErr != nil {
		return nil, nil, rErr
	}

	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.search_item_list", "data.data", "data.aweme_list", "data.list", "data.items")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		aweme := entry.Get("aweme_info")
		if !aweme.IsObject() {
			aweme = entry
		}
		if !aweme.IsObject() {
			continue
		}
		item, ok := s.mapTikTokAwemeItem(ctx, aweme)
		if ok {
			items = append(items, item)
		}
	}
	return items, nil, nil
}

func (s *Service) mapTikTokAwemeItem(ctx context.Context, aweme gjson.Result) (ResearchItem, bool) {
	id := strings.TrimSpace(firstNonEmpty(aweme.Get("aweme_id").String(), aweme.Get("id").String()))
	if id == "" {
		return ResearchItem{}, false
	}
	authorHandle := strings.TrimSpace(firstNonEmpty(aweme.Get("author.unique_id").String(), aweme.Get("author.uniqueId").String()))
	authorName := strings.TrimSpace(aweme.Get("author.nickname").String())
	itemURL := strings.TrimSpace(firstNonEmpty(aweme.Get("share_url").String(), aweme.Get("share_info.share_url").String()))
	if itemURL == "" {
		if authorHandle != "" {
			itemURL = fmt.Sprintf("https://www.tiktok.com/@%s/video/%s", authorHandle, id)
		} else {
			itemURL = fmt.Sprintf("https://www.tiktok.com/video/%s", id)
		}
	}

	// Warm server-side caption URL cache silently (never exposed to clients).
	if s.Cache != nil {
		if tracks := extractTikTokTracksFromItemStruct(aweme); len(tracks) > 0 {
			s.Cache.Set(ctx, PlatformTikTok, id, tracks)
		}
	}

	var durationSec *int
	if ms := aweme.Get("video.duration").Int(); ms > 0 {
		sec := int(math.Round(float64(ms) / 1000.0))
		if ms < 1000 {
			sec = 1
		}
		durationSec = &sec
	}

	stats := aweme.Get("statistics")
	if !stats.IsObject() {
		stats = aweme.Get("stats")
	}

	thumb := firstStringPtr(
		aweme.Get("video.origin_cover.url_list.0"),
		aweme.Get("video.cover.url_list.0"),
		aweme.Get("video.cover"),
	)

	return ResearchItem{
		Platform:     PlatformTikTok,
		ID:           id,
		URL:          itemURL,
		Title:        strings.TrimSpace(aweme.Get("desc").String()),
		AuthorHandle: authorHandle,
		AuthorName:   authorName,
		PublishedAt:  unixToRFC3339Ptr(aweme.Get("create_time").Int()),
		DurationSec:  durationSec,
		Views:        optInt64(stats, "play_count", "playCount"),
		Likes:        optInt64(stats, "digg_count", "diggCount"),
		Comments:     optInt64(stats, "comment_count", "commentCount"),
		Shares:       optInt64(stats, "share_count", "shareCount"),
		Collects:     optInt64(stats, "collect_count", "collectCount"),
		ThumbnailURL: thumb,
		Signals:      []string{},
	}, true
}

func (s *Service) searchDouyin(ctx context.Context, req SearchRequest) ([]ResearchItem, []string, *ResearchError) {
	sortType := "0"
	switch req.Sort {
	case "likes":
		sortType = "1"
	case "recent":
		sortType = "2"
	}
	publishTime := "0"
	var warnings []string
	switch req.Range {
	case "7d":
		publishTime = "7"
	case "30d":
		publishTime = "180"
		warnings = append(warnings, "douyin upstream supports 1d, 7d, and 180d windows; 30d uses 180d upstream window with server-side date filtering when publish time is present")
	}
	body := map[string]any{
		"keyword":         req.Query,
		"cursor":          0,
		"sort_type":       sortType,
		"publish_time":    publishTime,
		"filter_duration": "0",
		"content_type":    "1",
		"search_id":       "",
		"backtrace":       "",
	}
	raw, rErr := s.doManagedPOST(ctx, "douyin-search", s.Config.PathDouyinSearch, body, 0)
	if rErr != nil {
		return nil, nil, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.data", "data.aweme_list", "data.search_item_list", "data.list", "data.business_data")
	cutoff := s.Now().UTC().AddDate(0, 0, -30)
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		aweme := entry.Get("aweme_info")
		if !aweme.IsObject() {
			aweme = entry
		}
		if !aweme.IsObject() {
			continue
		}
		item, ok := mapDouyinAwemeItem(aweme)
		if !ok {
			continue
		}
		if req.Range == "30d" && item.PublishedAt != nil {
			if t, err := time.Parse(time.RFC3339, *item.PublishedAt); err == nil && t.Before(cutoff) {
				continue
			}
		}
		items = append(items, item)
	}
	return items, warnings, nil
}

func mapDouyinAwemeItem(aweme gjson.Result) (ResearchItem, bool) {
	id := strings.TrimSpace(firstNonEmpty(aweme.Get("aweme_id").String(), aweme.Get("id").String()))
	if id == "" {
		return ResearchItem{}, false
	}
	authorHandle := strings.TrimSpace(firstNonEmpty(
		aweme.Get("author.sec_uid").String(),
		aweme.Get("author.short_id").String(),
		aweme.Get("author.unique_id").String(),
	))
	authorName := strings.TrimSpace(aweme.Get("author.nickname").String())
	itemURL := fmt.Sprintf("https://www.douyin.com/video/%s", id)

	var durationSec *int
	if ms := aweme.Get("video.duration").Int(); ms > 0 {
		sec := int(math.Round(float64(ms) / 1000.0))
		if ms < 1000 {
			sec = 1
		}
		durationSec = &sec
	}

	stats := aweme.Get("statistics")
	if !stats.IsObject() {
		stats = aweme.Get("stats")
	}

	// Douyin public search/feed payloads omit view counts or return 0 as a placeholder.
	// Never fabricate 0 for missing Douyin views: keep nil (JSON null) unless > 0.
	var views *int64
	if v := optInt64(stats, "play_count", "playCount"); v != nil && *v > 0 {
		views = v
	}

	thumb := firstStringPtr(
		aweme.Get("video.origin_cover.url_list.0"),
		aweme.Get("video.cover.url_list.0"),
		aweme.Get("video.cover"),
	)

	return ResearchItem{
		Platform:     PlatformDouyin,
		ID:           id,
		URL:          itemURL,
		Title:        strings.TrimSpace(aweme.Get("desc").String()),
		AuthorHandle: authorHandle,
		AuthorName:   authorName,
		PublishedAt:  unixToRFC3339Ptr(aweme.Get("create_time").Int()),
		DurationSec:  durationSec,
		Views:        views,
		Likes:        optInt64(stats, "digg_count", "diggCount"),
		Comments:     optInt64(stats, "comment_count", "commentCount"),
		Shares:       optInt64(stats, "share_count", "shareCount"),
		Collects:     optInt64(stats, "collect_count", "collectCount"),
		ThumbnailURL: thumb,
		Signals:      []string{},
	}, true
}

func (s *Service) searchYouTube(ctx context.Context, req SearchRequest) ([]ResearchItem, []string, *ResearchError) {
	queryParams := map[string]string{
		"search_query": req.Query,
	}
	if req.Sort == "recent" {
		queryParams["order_by"] = "upload_date"
	} else if req.Sort == "views" {
		queryParams["order_by"] = "view_count"
	}
	raw, rErr := s.doManagedGET(ctx, "youtube-search", s.Config.PathYouTubeSearch, queryParams)
	if rErr != nil {
		return nil, nil, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.videos", "data.items", "data.contents", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		if item, ok := mapYouTubeItem(entry); ok {
			items = append(items, item)
		}
	}
	var warnings []string
	if req.Range != "all" {
		warnings = append(warnings, fmt.Sprintf("youtube search upstream does not guarantee exact %s date filtering; results reflect upstream ordering", req.Range))
	}
	return items, warnings, nil
}

func mapYouTubeItem(entry gjson.Result) (ResearchItem, bool) {
	id := strings.TrimSpace(firstNonEmpty(entry.Get("video_id").String(), entry.Get("videoId").String(), entry.Get("id").String()))
	if id == "" {
		return ResearchItem{}, false
	}
	title := firstStringField(entry, "title.runs.0.text", "title.simpleText", "title")
	authorName := firstStringField(
		entry,
		"ownerText.runs.0.text",
		"author.name",
		"author",
		"channel_name",
		"channelTitle",
	)
	authorHandle := firstStringField(
		entry,
		"author_handle",
		"channel_handle",
		"channel_id",
		"channelId",
	)
	if authorHandle == "" {
		authorHandle = authorName
	}

	var durSec *int
	for _, key := range []string{"length_seconds", "lengthSeconds", "duration_sec", "duration"} {
		v := entry.Get(key)
		if !v.Exists() {
			continue
		}
		if v.Type == gjson.Number {
			sec := int(v.Int())
			if sec >= 0 {
				durSec = &sec
				break
			}
		} else if parsed := parseDurationText(v.String()); parsed != nil {
			durSec = parsed
			break
		}
	}
	if durSec == nil {
		if text := entry.Get("video_length").String(); text != "" {
			durSec = parseDurationText(text)
		} else if text := entry.Get("lengthText.simpleText").String(); text != "" {
			durSec = parseDurationText(text)
		}
	}

	views := optInt64(entry, "view_count", "viewCount", "views", "number_of_views")
	if views == nil {
		if vText := firstNonEmpty(entry.Get("viewCountText.simpleText").String(), entry.Get("views_text").String()); vText != "" {
			views = parseCompactCount(vText)
		}
	}

	published := parseTimeStringToRFC3339Ptr(firstNonEmpty(entry.Get("published_time").String(), entry.Get("publishedAt").String(), entry.Get("publish_date").String()))
	if published == nil && entry.Get("published_timestamp").Int() > 0 {
		published = unixToRFC3339Ptr(entry.Get("published_timestamp").Int())
	}

	thumb := firstStringPtr(
		entry.Get("thumbnails.0.url"),
		entry.Get("thumbnail.thumbnails.0.url"),
		entry.Get("thumbnail"),
		entry.Get("thumbnail_url"),
	)

	return ResearchItem{
		Platform:     PlatformYouTube,
		ID:           id,
		URL:          "https://www.youtube.com/watch?v=" + id,
		Title:        title,
		AuthorHandle: authorHandle,
		AuthorName:   authorName,
		PublishedAt:  published,
		DurationSec:  durSec,
		Views:        views,
		Likes:        optInt64(entry, "like_count", "likeCount", "likes"),
		Comments:     optInt64(entry, "comment_count", "commentCount", "comments"),
		Shares:       nil,
		Collects:     nil,
		ThumbnailURL: thumb,
		Signals:      []string{},
	}, true
}

func (s *Service) searchX(ctx context.Context, req SearchRequest) ([]ResearchItem, []string, *ResearchError) {
	query := req.Query
	if req.Range == "7d" {
		query += " since:" + s.Now().UTC().AddDate(0, 0, -7).Format("2006-01-02")
	} else if req.Range == "30d" {
		query += " since:" + s.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02")
	}
	searchType := "Top"
	if req.Sort == "recent" {
		searchType = "Latest"
	}
	raw, rErr := s.doManagedGET(ctx, "x-search", s.Config.PathXSearch, map[string]string{
		"keyword":     query,
		"search_type": searchType,
	})
	if rErr != nil {
		return nil, nil, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.timeline", "data.tweets", "data.items", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		if item, _, ok := mapXTweetItem(entry, ""); ok {
			items = append(items, item)
		}
	}
	return items, nil, nil
}

func mapXTweetItem(entry gjson.Result, fallbackHandle string) (item ResearchItem, isRetweet bool, ok bool) {
	id := strings.TrimSpace(firstNonEmpty(entry.Get("tweet_id").String(), entry.Get("rest_id").String(), entry.Get("id_str").String(), entry.Get("id").String()))
	if id == "" {
		return ResearchItem{}, false, false
	}
	text := strings.TrimSpace(firstNonEmpty(entry.Get("text").String(), entry.Get("full_text").String()))
	isRetweet = entry.Get("retweeted_status_result").IsObject() ||
		entry.Get("retweeted_status").IsObject() ||
		entry.Get("is_retweet").Bool() ||
		strings.HasPrefix(text, "RT @")

	handle := strings.TrimSpace(firstNonEmpty(
		entry.Get("author.screen_name").String(),
		entry.Get("user_info.screen_name").String(),
		entry.Get("screen_name").String(),
		fallbackHandle,
	))
	name := strings.TrimSpace(firstNonEmpty(
		entry.Get("author.name").String(),
		entry.Get("user_info.name").String(),
		entry.Get("name").String(),
	))
	itemURL := fmt.Sprintf("https://x.com/i/status/%s", id)
	if handle != "" {
		itemURL = fmt.Sprintf("https://x.com/%s/status/%s", strings.TrimPrefix(handle, "@"), id)
	}

	var views *int64
	if v := optInt64(entry, "views", "view_count"); v != nil {
		views = v
	} else if vStr := strings.TrimSpace(entry.Get("views.count").String()); vStr != "" {
		views = parseCompactCount(vStr)
	}

	return ResearchItem{
		Platform:     PlatformX,
		ID:           id,
		URL:          itemURL,
		Title:        text,
		AuthorHandle: handle,
		AuthorName:   name,
		PublishedAt:  parseTimeStringToRFC3339Ptr(firstNonEmpty(entry.Get("created_at").String(), entry.Get("published_at").String())),
		DurationSec:  optInt(entry, "duration_sec", "duration"),
		Views:        views,
		Likes:        optInt64(entry, "favorites", "favorite_count", "likes"),
		Comments:     optInt64(entry, "replies", "reply_count", "comments"),
		Shares:       optInt64(entry, "retweets", "retweet_count", "shares"),
		Collects:     optInt64(entry, "bookmarks", "bookmark_count", "collects"),
		ThumbnailURL: firstStringPtr(entry.Get("media.photo.0.media_url_https"), entry.Get("thumbnail_url")),
		Signals:      []string{},
	}, isRetweet, true
}

func (s *Service) searchXiaohongshu(ctx context.Context, req SearchRequest) ([]ResearchItem, []string, *ResearchError) {
	sortType := "general"
	switch req.Sort {
	case "likes":
		sortType = "popularity_descending"
	case "recent":
		sortType = "time_descending"
	}
	timeFilter := "不限"
	var warnings []string
	switch req.Range {
	case "7d":
		timeFilter = "一周内"
	case "30d":
		timeFilter = "半年内"
		warnings = append(warnings, "xiaohongshu upstream supports 7d and 180d windows; 30d uses 180d upstream window with server-side date filtering when publish time is present")
	}

	noteType := "不限"
	if req.MediaType == "video" {
		noteType = "视频笔记"
	}
	raw, rErr := s.doManagedGET(ctx, "xiaohongshu-search", s.Config.PathXHSSearch, map[string]string{
		"keyword":     req.Query,
		"page":        "1",
		"sort_type":   sortType,
		"time_filter": timeFilter,
		"note_type":   noteType,
	})
	if rErr != nil {
		return nil, nil, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.data.items", "data.items", "data.notes", "data.data.notes")
	cutoff := s.Now().UTC().AddDate(0, 0, -30)
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		note := entry.Get("note")
		if !note.IsObject() {
			note = entry
		}
		item, ok := mapXHSNoteItem(note, entry.Get("xsec_token").String())
		if !ok {
			continue
		}
		if req.Range == "30d" && item.PublishedAt != nil {
			if t, err := time.Parse(time.RFC3339, *item.PublishedAt); err == nil && t.Before(cutoff) {
				continue
			}
		}
		items = append(items, item)
	}
	return items, warnings, nil
}

func mapXHSNoteItem(note gjson.Result, fallbackXsecToken string) (ResearchItem, bool) {
	id := strings.TrimSpace(firstNonEmpty(note.Get("id").String(), note.Get("note_id").String()))
	if id == "" {
		return ResearchItem{}, false
	}
	title := strings.TrimSpace(firstNonEmpty(note.Get("title").String(), note.Get("display_title").String(), note.Get("desc").String()))
	authorName := strings.TrimSpace(firstNonEmpty(note.Get("user.nickname").String(), note.Get("nickname").String()))
	authorHandle := strings.TrimSpace(firstNonEmpty(note.Get("user.user_id").String(), note.Get("user.userid").String(), note.Get("user_id").String()))
	noteURL := strings.TrimSpace(note.Get("url").String())
	if noteURL == "" {
		noteURL = "https://www.xiaohongshu.com/explore/" + id
	}
	if xsecToken := sanitizeXiaohongshuXsecToken(firstNonEmpty(note.Get("xsec_token").String(), fallbackXsecToken)); xsecToken != "" {
		if parsedURL, err := url.Parse(noteURL); err == nil {
			q := parsedURL.Query()
			if strings.TrimSpace(q.Get("xsec_token")) == "" {
				q.Set("xsec_token", xsecToken)
				parsedURL.RawQuery = q.Encode()
				noteURL = parsedURL.String()
			}
		}
	}

	interact := note.Get("interact_info")
	if !interact.IsObject() {
		interact = note
	}
	likes := optInt64(interact, "liked_count", "likes")
	if likes == nil {
		likes = parseCompactCount(interact.Get("liked_count").String())
	}
	collects := optInt64(interact, "collected_count", "collects")
	if collects == nil {
		collects = parseCompactCount(interact.Get("collected_count").String())
	}
	comments := optInt64(interact, "comment_count", "comments_count", "comments")
	if comments == nil {
		comments = parseCompactCount(firstNonEmpty(interact.Get("comment_count").String(), interact.Get("comments_count").String()))
	}
	shares := optInt64(interact, "share_count", "shared_count", "shares")
	if shares == nil {
		shares = parseCompactCount(firstNonEmpty(interact.Get("share_count").String(), interact.Get("shared_count").String()))
	}

	var views *int64
	if v := optInt64(interact, "view_count", "views"); v != nil && *v > 0 {
		views = v
	}

	var published *string
	for _, tsKey := range []string{"time", "timestamp", "create_time"} {
		if ts := note.Get(tsKey).Int(); ts > 0 {
			published = unixToRFC3339Ptr(ts)
			break
		}
	}
	if published == nil {
		published = parseTimeStringToRFC3339Ptr(firstNonEmpty(note.Get("create_time").String(), note.Get("published_at").String()))
	}

	return ResearchItem{
		Platform:     PlatformXiaohongshu,
		ID:           id,
		URL:          noteURL,
		Title:        title,
		AuthorHandle: authorHandle,
		AuthorName:   authorName,
		PublishedAt:  published,
		DurationSec:  optInt(note, "video.duration", "video_duration", "video_info_v2.media.video.duration", "video_info_v2.capa.duration", "duration"),
		Views:        views,
		Likes:        likes,
		Comments:     comments,
		Shares:       shares,
		Collects:     collects,
		ThumbnailURL: firstStringPtr(note.Get("cover.url_default"), note.Get("cover.url"), note.Get("images_list.0.url")),
		Signals:      []string{},
	}, true
}

func (s *Service) searchInstagram(ctx context.Context, req SearchRequest) ([]ResearchItem, []string, *ResearchError) {
	warnings := []string{}
	if req.Range != "all" {
		warnings = append(warnings, "Instagram search upstream does not natively filter by time window; returned items reflect top upstream ranking")
	}
	raw, rErr := s.doManagedGET(ctx, "instagram-search", s.Config.PathInstagramSearch, map[string]string{
		"query": req.Query,
	})
	if rErr != nil {
		return nil, nil, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.items", "data.medias", "data.media", "data.data.items", "data.posts", "items")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		media := entry.Get("media")
		if !media.IsObject() {
			media = entry
		}
		if item, ok := mapInstagramMediaItem(media); ok {
			items = append(items, item)
		}
	}
	return items, warnings, nil
}

func mapInstagramMediaItem(media gjson.Result) (ResearchItem, bool) {
	code := firstStringField(media, "code", "shortcode")
	id := firstStringField(media, "pk", "id", "media_id")
	if id == "" {
		id = code
	}
	if id == "" {
		return ResearchItem{}, false
	}
	postURL := firstStringField(media, "url", "permalink")
	if postURL == "" {
		if code != "" {
			postURL = "https://www.instagram.com/p/" + code + "/"
		} else {
			postURL = "https://www.instagram.com/p/" + id + "/"
		}
	}
	title := firstStringField(media, "caption.text", "edge_media_to_caption.edges.0.node.text", "title", "desc")
	authorHandle := firstStringField(media, "user.username", "owner.username", "username")
	authorName := firstStringField(media, "user.full_name", "owner.full_name", "full_name")
	if authorName == "" {
		authorName = authorHandle
	}

	var views *int64
	if v := optInt64(media, "play_count", "video_play_count", "ig_play_count", "view_count", "video_view_count", "views"); v != nil && *v > 0 {
		views = v
	}
	likes := optInt64(media, "like_count", "likes", "edge_liked_by.count", "edge_media_preview_like.count")
	comments := optInt64(media, "comment_count", "comments", "edge_media_to_comment.count")

	published := unixToRFC3339Ptr(media.Get("taken_at").Int())
	if published == nil {
		published = unixToRFC3339Ptr(media.Get("taken_at_timestamp").Int())
	}
	if published == nil {
		published = parseTimeStringToRFC3339Ptr(firstNonEmpty(media.Get("published_at").String(), media.Get("created_at").String()))
	}

	return ResearchItem{
		Platform:     PlatformInstagram,
		ID:           id,
		URL:          postURL,
		Title:        title,
		AuthorHandle: authorHandle,
		AuthorName:   authorName,
		PublishedAt:  published,
		DurationSec:  optInt(media, "video_duration", "duration"),
		Views:        views,
		Likes:        likes,
		Comments:     comments,
		ThumbnailURL: firstStringPtr(media.Get("image_versions2.candidates.0.url"), media.Get("display_url"), media.Get("thumbnail_url"), media.Get("thumbnail_src")),
		Signals:      []string{},
	}, true
}

func (s *Service) searchReddit(ctx context.Context, req SearchRequest, charge ChargeCallback) (*SearchResponse, *DryRunPreview, *ResearchError) {
	sub, isSubreddit := parseSubredditQuery(req.Query)
	directURL := buildRedditDirectURL(sub, isSubreddit, req)

	var directErr *ResearchError
	var directBody []byte
	_ = s.doWithSingleRetry(ctx, func(attemptCtx context.Context) (bool, *ResearchError) {
		raw, status, err := s.fetchAllowedText(attemptCtx, directURL, IsRedditHost, "https://www.reddit.com/", maxUpstreamResponseBody)
		if err != nil {
			if status == http.StatusTooManyRequests {
				directErr = newRateLimitError("Reddit rate limit exceeded", 30)
				return false, directErr
			}
			if status == http.StatusForbidden {
				directErr = newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "Reddit direct JSON blocked", false)
				return false, directErr
			}
			if isTransientNetErr(err) || isRetryableHTTPStatus(status) {
				directErr = newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "Reddit direct request timed out", true)
				return true, directErr
			}
			directErr = newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "Reddit direct request failed", false)
			return false, directErr
		}
		directBody = []byte(raw)
		return false, nil
	})

	if len(directBody) > 0 && (looksBlockedText(string(directBody)) || !gjson.ValidBytes(directBody)) {
		directErr = newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "Reddit direct JSON blocked", false)
		directBody = nil
	}

	if len(directBody) > 0 {
		items := parseRedditListingItems(directBody)
		EnrichItemSignals(items)
		SortResearchItems(items, req.Sort)
		if len(items) > req.Limit {
			items = items[:req.Limit]
		}
		return &SearchResponse{
			Platform: PlatformReddit,
			Query:    req.Query,
			Range:    req.Range,
			Sort:     req.Sort,
			Items:    items,
			Warnings: []string{},
			CostUSD:  0,
		}, nil, nil
	}

	// Fallback to managed upstream when Reddit direct JSON is blocked or unavailable.
	unitUSD := s.unitPriceUSD("reddit-search")
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, "reddit-search", unitUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, rErr
			}
			return nil, nil, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	var raw []byte
	var upErr *ResearchError
	if isSubreddit {
		redditSort := "TOP"
		if req.Sort == "recent" {
			redditSort = "NEW"
		}
		raw, upErr = s.doManagedGET(ctx, "reddit-search", s.Config.PathRedditSubredditFeed, map[string]string{
			"subreddit_name": sub,
			"sort":           redditSort,
		})
	} else {
		tRange := "week"
		if req.Range == "30d" {
			tRange = "month"
		} else if req.Range == "all" {
			tRange = "all"
		}
		redditSort := "TOP"
		if req.Sort == "recent" {
			redditSort = "NEW"
		}
		raw, upErr = s.doManagedGET(ctx, "reddit-search", s.Config.PathRedditSearch, map[string]string{
			"query":       req.Query,
			"search_type": "post",
			"sort":        redditSort,
			"time_range":  tRange,
		})
	}
	if upErr != nil {
		if refund != nil {
			refund()
		}
		if directErr != nil && directErr.Code == ErrCodeUpstreamBlocked {
			return nil, nil, directErr
		}
		return nil, nil, upErr
	}
	if commit != nil {
		if cErr := commit(unitUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}

	items := parseRedditManagedItems(raw)
	EnrichItemSignals(items)
	SortResearchItems(items, req.Sort)
	if len(items) > req.Limit {
		items = items[:req.Limit]
	}
	return &SearchResponse{
		Platform: PlatformReddit,
		Query:    req.Query,
		Range:    req.Range,
		Sort:     req.Sort,
		Items:    items,
		Warnings: []string{},
		CostUSD:  roundUSD(unitUSD),
	}, nil, nil
}

func parseSubredditQuery(q string) (string, bool) {
	trimmed := strings.TrimSpace(q)
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "r/") {
		return "", false
	}
	sub := strings.TrimSpace(trimmed[2:])
	sub = strings.Trim(sub, "/")
	if sub == "" || strings.ContainsAny(sub, " \t/?&") {
		return "", false
	}
	return sub, true
}

func buildRedditDirectURL(sub string, isSub bool, req SearchRequest) string {
	tParam := "week"
	switch req.Range {
	case "30d":
		tParam = "month"
	case "all":
		tParam = "all"
	}
	sortParam := "top"
	if req.Sort == "recent" {
		sortParam = "new"
	}
	if isSub {
		return fmt.Sprintf("https://www.reddit.com/r/%s/%s.json?t=%s&limit=%d&raw_json=1",
			url.PathEscape(sub), sortParam, tParam, req.Limit)
	}
	return fmt.Sprintf("https://www.reddit.com/search.json?q=%s&sort=%s&t=%s&limit=%d&raw_json=1",
		url.QueryEscape(req.Query), sortParam, tParam, req.Limit)
}

func parseRedditListingItems(raw []byte) []ResearchItem {
	parsed := gjson.ParseBytes(raw)
	children := parsed.Get("data.children")
	if !children.IsArray() {
		return []ResearchItem{}
	}
	items := make([]ResearchItem, 0, len(children.Array()))
	for _, child := range children.Array() {
		post := child.Get("data")
		if !post.IsObject() {
			continue
		}
		if item, ok := mapRedditPost(post); ok {
			items = append(items, item)
		}
	}
	return items
}

func parseRedditManagedItems(raw []byte) []ResearchItem {
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.posts", "data.children", "data.items", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		post := entry.Get("data")
		if !post.IsObject() {
			post = entry
		}
		if item, ok := mapRedditPost(post); ok {
			items = append(items, item)
		}
	}
	return items
}

func mapRedditPost(post gjson.Result) (ResearchItem, bool) {
	id := strings.TrimSpace(firstNonEmpty(post.Get("id").String(), strings.TrimPrefix(post.Get("name").String(), "t3_")))
	if id == "" {
		return ResearchItem{}, false
	}
	permalink := strings.TrimSpace(post.Get("permalink").String())
	postURL := strings.TrimSpace(post.Get("url").String())
	if permalink != "" {
		postURL = "https://www.reddit.com" + permalink
	} else if postURL == "" {
		postURL = "https://www.reddit.com/comments/" + id
	}
	author := strings.TrimSpace(post.Get("author").String())

	var views *int64
	if v := optInt64(post, "view_count"); v != nil && *v > 0 {
		views = v
	}
	var thumb *string
	if rawThumb := strings.TrimSpace(post.Get("thumbnail").String()); strings.HasPrefix(rawThumb, "https://") {
		thumb = &rawThumb
	}

	return ResearchItem{
		Platform:     PlatformReddit,
		ID:           id,
		URL:          postURL,
		Title:        strings.TrimSpace(post.Get("title").String()),
		AuthorHandle: author,
		AuthorName:   author,
		PublishedAt:  unixToRFC3339Ptr(post.Get("created_utc").Int()),
		DurationSec:  nil,
		Views:        views,
		Likes:        optInt64(post, "score", "ups"),
		Comments:     optInt64(post, "num_comments"),
		Shares:       optInt64(post, "num_crossposts"),
		Collects:     nil,
		ThumbnailURL: thumb,
		Signals:      []string{},
	}, true
}

// Channel fetches recent posts for a creator handle/ID and computes engagement & duration stats.
func (s *Service) Channel(ctx context.Context, req ChannelRequest, charge ChargeCallback) (*ChannelResponse, *DryRunPreview, *ResearchError) {
	if err := req.NormalizeAndValidate(); err != nil {
		if rErr, ok := err.(*ResearchError); ok {
			return nil, nil, rErr
		}
		return nil, nil, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, err.Error(), false)
	}

	if req.DryRun {
		unitUSD := s.unitPriceUSD(channelModelHint(req.Platform))
		maxCalls := 1.0
		if req.Platform == PlatformYouTube {
			maxCalls = 3.0 // handle->channel_id + channel_videos + possible search fallback
		}
		return nil, &DryRunPreview{
			DryRun:              true,
			Action:              "research.channel",
			Platform:            req.Platform,
			PlannedChannel:      PlannedChannelManagedDataAPI,
			RequiresPayment:     unitUSD > 0,
			EstimatedMaxCostUSD: roundUSD(unitUSD * maxCalls),
			CostUSD:             0,
		}, nil
	}

	unitUSD := s.unitPriceUSD(channelModelHint(req.Platform))
	maxCalls := 1.0
	if req.Platform == PlatformYouTube {
		maxCalls = 3.0
	}
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, channelModelHint(req.Platform), roundUSD(unitUSD*maxCalls))
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, rErr
			}
			return nil, nil, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	var (
		items        []ResearchItem
		warnings     []string
		fallbackUsed bool
		callsMade    int
		rErr         *ResearchError
	)

	switch req.Platform {
	case PlatformYouTube:
		items, fallbackUsed, warnings, callsMade, rErr = s.channelYouTube(ctx, req)
	case PlatformTikTok:
		items, warnings, callsMade, rErr = s.channelTikTok(ctx, req)
	case PlatformX:
		items, warnings, callsMade, rErr = s.channelX(ctx, req)
	case PlatformDouyin:
		items, warnings, callsMade, rErr = s.channelDouyin(ctx, req)
	case PlatformXiaohongshu:
		items, warnings, callsMade, rErr = s.channelXiaohongshu(ctx, req)
	case PlatformInstagram:
		items, warnings, callsMade, rErr = s.channelInstagram(ctx, req)
	default:
		rErr = newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported channel platform", false)
	}

	if rErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, rErr
	}

	actualUSD := roundUSD(unitUSD * float64(max(1, callsMade)))
	if commit != nil {
		if cErr := commit(actualUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}

	if len(items) > req.Limit {
		items = items[:req.Limit]
	}
	if items == nil {
		items = []ResearchItem{}
	}
	if warnings == nil {
		warnings = []string{}
	}

	EnrichItemSignals(items)
	stats := ComputeChannelStats(req.Platform, items)

	return &ChannelResponse{
		Platform:     req.Platform,
		Handle:       req.Handle,
		FallbackUsed: fallbackUsed,
		Items:        items,
		Stats:        stats,
		Warnings:     warnings,
		CostUSD:      actualUSD,
	}, nil, nil
}

func channelModelHint(platform string) string {
	switch platform {
	case PlatformYouTube:
		return "youtube-posts"
	case PlatformTikTok:
		return "tiktok-posts"
	case PlatformX:
		return "x-posts"
	case PlatformDouyin:
		return "douyin-posts"
	case PlatformXiaohongshu:
		return "xiaohongshu-posts"
	case PlatformInstagram:
		return "instagram-posts"
	default:
		return ""
	}
}

func (s *Service) channelYouTube(ctx context.Context, req ChannelRequest) ([]ResearchItem, bool, []string, int, *ResearchError) {
	handle := strings.TrimSpace(req.Handle)
	normTarget := normalizeHandleKey(handle)
	channelID := ""
	calls := 0

	if strings.HasPrefix(handle, "UC") && len(handle) >= 20 {
		channelID = handle
	} else {
		calls++
		idRaw, idErr := s.doManagedGET(ctx, "youtube-channel-id", s.Config.PathYouTubeChannelID, map[string]string{
			"channel_name": handle,
			"channel_url":  "https://www.youtube.com/@" + normTarget,
		})
		if idErr == nil {
			p := gjson.ParseBytes(idRaw)
			channelID = firstStringField(p, "data.channel_id", "data.channelId", "channel_id")
		}
	}

	var lastChannelErr *ResearchError
	if channelID != "" {
		calls++
		postsRaw, postsErr := s.doManagedGET(ctx, "youtube-posts", s.Config.PathYouTubeChannelPosts, map[string]string{
			"channel_id": channelID,
		})
		if postsErr == nil {
			parsed := gjson.ParseBytes(postsRaw)
			entries := firstArrayResult(parsed, "data.videos", "data.items", "data.contents", "data.list")
			items := make([]ResearchItem, 0, len(entries))
			for _, entry := range entries {
				if item, ok := mapYouTubeItem(entry); ok {
					if item.AuthorHandle == "" {
						item.AuthorHandle = handle
					}
					items = append(items, item)
				}
			}
			if len(items) > 0 {
				return items, false, nil, calls, nil
			}
		} else {
			lastChannelErr = postsErr
		}
	}

	// Automatic fallback: search by handle and strictly filter by author_handle / channel_id.
	calls++
	searchRaw, searchErr := s.doManagedGET(ctx, "youtube-search", s.Config.PathYouTubeSearch, map[string]string{
		"search_query": handle,
	})
	if searchErr != nil {
		if lastChannelErr != nil && lastChannelErr.Code == ErrCodeUpstreamBlocked {
			return nil, false, nil, calls, lastChannelErr
		}
		return nil, false, nil, calls, searchErr
	}
	parsed := gjson.ParseBytes(searchRaw)
	entries := firstArrayResult(parsed, "data.videos", "data.items", "data.contents", "data.list")
	filtered := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		item, ok := mapYouTubeItem(entry)
		if !ok {
			continue
		}
		entryChannelID := strings.TrimSpace(firstNonEmpty(entry.Get("channel_id").String(), entry.Get("channelId").String()))
		if matchesYouTubeAuthor(item, entryChannelID, normTarget, channelID) {
			filtered = append(filtered, item)
		}
	}
	warnings := []string{"youtube channel videos endpoint unavailable or empty; used search fallback filtered by author_handle"}
	return filtered, true, warnings, calls, nil
}

func normalizeHandleKey(handle string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@"))
}

func matchesYouTubeAuthor(item ResearchItem, entryChannelID, normHandle, resolvedChannelID string) bool {
	if resolvedChannelID != "" && entryChannelID != "" && strings.EqualFold(entryChannelID, resolvedChannelID) {
		return true
	}
	candidates := []string{
		normalizeHandleKey(item.AuthorHandle),
		normalizeHandleKey(item.AuthorName),
		normalizeHandleKey(entryChannelID),
	}
	for _, c := range candidates {
		if c != "" && c == normHandle {
			return true
		}
	}
	return false
}

func (s *Service) channelTikTok(ctx context.Context, req ChannelRequest) ([]ResearchItem, []string, int, *ResearchError) {
	clean := strings.TrimPrefix(strings.TrimSpace(req.Handle), "@")
	query := map[string]string{
		"count": strconv.Itoa(req.Limit),
	}
	if strings.HasPrefix(clean, "MS4wLjAB") {
		query["sec_user_id"] = clean
	} else {
		query["unique_id"] = clean
	}
	raw, rErr := s.doManagedGET(ctx, "tiktok-posts", s.Config.PathTikTokUserPosts, query)
	if rErr != nil {
		return nil, nil, 1, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.aweme_list", "data.items", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, aweme := range entries {
		if item, ok := s.mapTikTokAwemeItem(ctx, aweme); ok {
			items = append(items, item)
		}
	}
	return items, nil, 1, nil
}

func (s *Service) channelX(ctx context.Context, req ChannelRequest) ([]ResearchItem, []string, int, *ResearchError) {
	clean := strings.TrimPrefix(strings.TrimSpace(req.Handle), "@")
	raw, rErr := s.doManagedGET(ctx, "x-posts", s.Config.PathXUserPosts, map[string]string{
		"screen_name": clean,
	})
	if rErr != nil {
		return nil, nil, 1, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.timeline", "data.tweets", "data.items", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		item, isRT, ok := mapXTweetItem(entry, clean)
		if !ok {
			continue
		}
		if isRT && !req.IncludeRetweets {
			continue
		}
		items = append(items, item)
	}
	return items, nil, 1, nil
}

func (s *Service) channelDouyin(ctx context.Context, req ChannelRequest) ([]ResearchItem, []string, int, *ResearchError) {
	clean := strings.TrimPrefix(strings.TrimSpace(req.Handle), "@")
	raw, rErr := s.doManagedGET(ctx, "douyin-posts", s.Config.PathDouyinUserPosts, map[string]string{
		"sec_user_id": clean,
		"count":       strconv.Itoa(req.Limit),
	})
	if rErr != nil {
		return nil, nil, 1, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.aweme_list", "data.items", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, aweme := range entries {
		if item, ok := mapDouyinAwemeItem(aweme); ok {
			items = append(items, item)
		}
	}
	return items, nil, 1, nil
}

func (s *Service) channelXiaohongshu(ctx context.Context, req ChannelRequest) ([]ResearchItem, []string, int, *ResearchError) {
	clean := strings.TrimPrefix(strings.TrimSpace(req.Handle), "@")
	query := map[string]string{}
	if strings.HasPrefix(clean, "http://") || strings.HasPrefix(clean, "https://") {
		query["share_text"] = clean
	} else {
		query["user_id"] = clean
	}
	raw, rErr := s.doManagedGET(ctx, "xiaohongshu-posts", s.Config.PathXHSUserNotes, query)
	if rErr != nil {
		return nil, nil, 1, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.data.notes", "data.data.items", "data.notes", "data.items", "data.list")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		note := entry.Get("note")
		if !note.IsObject() {
			note = entry
		}
		if item, ok := mapXHSNoteItem(note, entry.Get("xsec_token").String()); ok {
			items = append(items, item)
		}
	}
	return items, nil, 1, nil
}

func (s *Service) channelInstagram(ctx context.Context, req ChannelRequest) ([]ResearchItem, []string, int, *ResearchError) {
	clean := strings.TrimPrefix(strings.TrimSpace(req.Handle), "@")
	raw, rErr := s.doManagedGET(ctx, "instagram-posts", s.Config.PathInstagramUserPosts, map[string]string{
		"username": clean,
		"count":    strconv.Itoa(req.Limit),
	})
	if rErr != nil {
		return nil, nil, 1, rErr
	}
	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.items", "data.medias", "data.posts", "data.data.items", "items")
	items := make([]ResearchItem, 0, len(entries))
	for _, entry := range entries {
		media := entry.Get("media")
		if !media.IsObject() {
			media = entry
		}
		if item, ok := mapInstagramMediaItem(media); ok {
			items = append(items, item)
		}
	}
	return items, nil, 1, nil
}

// Comments fetches top liked comments for a TikTok, YouTube, or Reddit URL.
func (s *Service) Comments(ctx context.Context, req CommentsRequest, charge ChargeCallback) (*CommentsResponse, *DryRunPreview, *ResearchError) {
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
	if parsedTarget.Platform != PlatformTikTok && parsedTarget.Platform != PlatformYouTube && parsedTarget.Platform != PlatformReddit {
		return nil, nil, newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "comments supports TikTok, YouTube, and Reddit URLs", false)
	}

	if req.DryRun {
		if parsedTarget.Platform == PlatformReddit {
			return nil, &DryRunPreview{
				DryRun:              true,
				Action:              "research.comments",
				Platform:            parsedTarget.Platform,
				PlannedChannel:      PlannedChannelWebDirect,
				RequiresPayment:     false,
				EstimatedMaxCostUSD: 0,
				CostUSD:             0,
			}, nil
		}
		unitUSD := s.unitPriceUSD(commentsModelHint(parsedTarget.Platform))
		return nil, &DryRunPreview{
			DryRun:              true,
			Action:              "research.comments",
			Platform:            parsedTarget.Platform,
			PlannedChannel:      PlannedChannelManagedDataAPI,
			RequiresPayment:     unitUSD > 0,
			EstimatedMaxCostUSD: roundUSD(unitUSD),
			CostUSD:             0,
		}, nil
	}

	target, rErr := s.ResolveTargetURL(ctx, req.URL)
	if rErr != nil {
		return nil, nil, rErr
	}

	if target.Platform == PlatformReddit {
		comments, rdErr := s.commentsRedditDirect(ctx, target, req)
		if rdErr != nil {
			return nil, nil, rdErr
		}
		return &CommentsResponse{
			Platform: PlatformReddit,
			TargetID: target.VideoID,
			URL:      SanitizeText(target.URL),
			Comments: comments,
			CostUSD:  0,
		}, nil, nil
	}

	modelHint := commentsModelHint(target.Platform)
	unitUSD := s.unitPriceUSD(modelHint)
	var commit ChargeCommitFunc
	var refund ChargeRefundFunc
	if charge != nil && unitUSD > 0 {
		var err error
		commit, refund, err = charge(ctx, modelHint, unitUSD)
		if err != nil {
			if rErr, ok := err.(*ResearchError); ok {
				return nil, nil, rErr
			}
			return nil, nil, newResearchError(ErrCodeInsufficientBalance, http.StatusPaymentRequired, err.Error(), false)
		}
	}

	var comments []CommentItem
	var fetchErr *ResearchError
	switch target.Platform {
	case PlatformTikTok:
		comments, fetchErr = s.commentsTikTok(ctx, target.VideoID, req)
	case PlatformYouTube:
		comments, fetchErr = s.commentsYouTube(ctx, target.VideoID, req)
	default:
		fetchErr = newResearchError(ErrCodeUnsupportedPlatform, http.StatusBadRequest, "unsupported comments platform", false)
	}

	if fetchErr != nil {
		if refund != nil {
			refund()
		}
		return nil, nil, fetchErr
	}
	if commit != nil {
		if cErr := commit(unitUSD); cErr != nil {
			if refund != nil {
				refund()
			}
			return nil, nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to settle billing", false)
		}
	}
	if comments == nil {
		comments = []CommentItem{}
	}

	return &CommentsResponse{
		Platform: target.Platform,
		TargetID: target.VideoID,
		URL:      SanitizeText(target.URL),
		Comments: comments,
		CostUSD:  roundUSD(unitUSD),
	}, nil, nil
}

func commentsModelHint(platform string) string {
	switch platform {
	case PlatformTikTok:
		return "tiktok-comments"
	case PlatformYouTube:
		return "youtube-comments"
	default:
		return ""
	}
}

func (s *Service) commentsTikTok(ctx context.Context, awemeID string, req CommentsRequest) ([]CommentItem, *ResearchError) {
	raw, rErr := s.doManagedGET(ctx, "tiktok-comments", s.Config.PathTikTokComments, map[string]string{
		"aweme_id": awemeID,
		"cursor":   "0",
		"count":    strconv.Itoa(req.Limit),
	})
	if rErr != nil && rErr.Code != ErrCodeUpstreamBlocked && rErr.Code != ErrCodeRateLimited {
		// Fallback to TikTok web comments endpoint on transient route errors.
		if webRaw, webErr := s.doManagedGET(ctx, "tiktok-comments-web", s.Config.PathTikTokCommentsWeb, map[string]string{
			"aweme_id": awemeID,
			"cursor":   "0",
			"count":    strconv.Itoa(req.Limit),
		}); webErr == nil {
			raw, rErr = webRaw, nil
		}
	}
	if rErr != nil {
		return nil, rErr
	}

	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.comments", "data.comment_list", "data.items")
	items := make([]CommentItem, 0, len(entries))
	for _, entry := range entries {
		cid := strings.TrimSpace(firstNonEmpty(entry.Get("cid").String(), entry.Get("comment_id").String(), entry.Get("id").String()))
		author := firstStringField(entry, "user.nickname", "user.unique_id", "author")
		text := firstStringField(entry, "text", "content", "comment")
		likes := entry.Get("digg_count").Int()
		if likes == 0 && entry.Get("likes").Exists() {
			likes = entry.Get("likes").Int()
		}
		items = append(items, CommentItem{
			CommentID:   cid,
			Author:      author,
			Text:        text,
			Likes:       likes,
			ReplyCount:  optInt64(entry, "reply_comment_total", "reply_count"),
			PublishedAt: unixToRFC3339Ptr(entry.Get("create_time").Int()),
		})
	}
	return FilterAndSortComments(items, req.Top), nil
}

func (s *Service) commentsYouTube(ctx context.Context, videoID string, req CommentsRequest) ([]CommentItem, *ResearchError) {
	raw, rErr := s.doManagedGET(ctx, "youtube-comments", s.Config.PathYouTubeComments, map[string]string{
		"video_id": videoID,
	})
	if rErr != nil {
		return nil, rErr
	}

	parsed := gjson.ParseBytes(raw)
	entries := firstArrayResult(parsed, "data.comments", "data.items", "data.list")
	items := make([]CommentItem, 0, len(entries))
	for _, entry := range entries {
		cid := strings.TrimSpace(firstNonEmpty(entry.Get("comment_id").String(), entry.Get("commentId").String(), entry.Get("id").String()))
		author := firstStringField(entry, "author.name", "author_name", "author")
		text := firstStringField(entry, "content", "text", "comment")

		var likes int64
		if lPtr := optInt64(entry, "like_count", "likes", "vote_count"); lPtr != nil {
			likes = *lPtr
		} else if lStr := firstNonEmpty(entry.Get("likes_text").String(), entry.Get("vote_count").String()); lStr != "" {
			if c := parseCompactCount(lStr); c != nil {
				likes = *c
			}
		}

		items = append(items, CommentItem{
			CommentID:   cid,
			Author:      author,
			Text:        text,
			Likes:       likes,
			ReplyCount:  optInt64(entry, "reply_count", "replies", "replyCount"),
			PublishedAt: parseTimeStringToRFC3339Ptr(firstNonEmpty(entry.Get("published_time").String(), entry.Get("published_at").String())),
		})
	}
	return FilterAndSortComments(items, req.Top), nil
}

func (s *Service) commentsRedditDirect(ctx context.Context, target TargetURL, req CommentsRequest) ([]CommentItem, *ResearchError) {
	jsonURL := strings.TrimRight(target.URL, "/") + ".json?sort=top&limit=" + strconv.Itoa(req.Limit) + "&raw_json=1"
	var raw []byte
	rErr := s.doWithSingleRetry(ctx, func(attemptCtx context.Context) (bool, *ResearchError) {
		body, status, err := s.fetchAllowedText(attemptCtx, jsonURL, IsRedditHost, "https://www.reddit.com/", maxUpstreamResponseBody)
		if err != nil {
			if status == http.StatusTooManyRequests {
				return false, newRateLimitError("Reddit rate limit exceeded", 30)
			}
			if status == http.StatusForbidden {
				return false, newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "Reddit blocked comment access", false)
			}
			if isTransientNetErr(err) || isRetryableHTTPStatus(status) {
				return true, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "Reddit request timed out", true)
			}
			return false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "Reddit comment fetch failed", false)
		}
		raw = []byte(body)
		return false, nil
	})
	if rErr != nil {
		return nil, rErr
	}
	if looksBlockedText(string(raw)) || !gjson.ValidBytes(raw) {
		return nil, newResearchError(ErrCodeUpstreamBlocked, http.StatusBadGateway, "Reddit blocked comment access", false)
	}

	parsed := gjson.ParseBytes(raw)
	children := parsed.Get("1.data.children")
	if !children.IsArray() {
		return []CommentItem{}, nil
	}
	items := make([]CommentItem, 0, len(children.Array()))
	for _, child := range children.Array() {
		if child.Get("kind").String() != "t1" {
			continue
		}
		c := child.Get("data")
		var replyCount *int64
		if replies := c.Get("replies.data.children"); replies.IsArray() {
			n := int64(len(replies.Array()))
			replyCount = &n
		}
		items = append(items, CommentItem{
			CommentID:   firstStringField(c, "id"),
			Author:      firstStringField(c, "author"),
			Text:        firstStringField(c, "body"),
			Likes:       c.Get("score").Int(),
			ReplyCount:  replyCount,
			PublishedAt: unixToRFC3339Ptr(c.Get("created_utc").Int()),
		})
	}
	return FilterAndSortComments(items, req.Top), nil
}

func firstArrayResult(root gjson.Result, paths ...string) []gjson.Result {
	for _, p := range paths {
		res := root.Get(p)
		if res.IsArray() && len(res.Array()) > 0 {
			return res.Array()
		}
	}
	return nil
}

func optInt64(obj gjson.Result, keys ...string) *int64 {
	for _, key := range keys {
		val := obj.Get(key)
		if !val.Exists() || val.Type == gjson.Null {
			continue
		}
		if val.Type == gjson.Number {
			n := val.Int()
			return &n
		}
		if val.Type == gjson.String {
			if c := parseCompactCount(val.String()); c != nil {
				return c
			}
		}
	}
	return nil
}

func optInt(obj gjson.Result, keys ...string) *int {
	for _, key := range keys {
		val := obj.Get(key)
		if !val.Exists() || val.Type == gjson.Null {
			continue
		}
		if val.Type == gjson.Number {
			n := int(val.Int())
			return &n
		}
		if val.Type == gjson.String {
			if parsed := parseDurationText(val.String()); parsed != nil {
				return parsed
			}
		}
	}
	return nil
}

func firstStringField(root gjson.Result, paths ...string) string {
	for _, path := range paths {
		res := root.Get(path)
		if res.Exists() && res.Type == gjson.String {
			if s := strings.TrimSpace(res.String()); s != "" {
				return s
			}
		}
	}
	return ""
}

func firstStringPtr(results ...gjson.Result) *string {
	for _, res := range results {
		if res.Exists() && res.Type == gjson.String {
			if s := strings.TrimSpace(res.String()); s != "" {
				return &s
			}
		}
	}
	return nil
}
