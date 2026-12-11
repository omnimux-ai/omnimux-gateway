package research

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const shortDurationThresholdSec = 400

// EnrichItemSignals computes deterministic content signals on each item.
func EnrichItemSignals(items []ResearchItem) {
	for i := range items {
		items[i].URL = SanitizeText(items[i].URL)
		items[i].Title = SanitizeText(items[i].Title)
		items[i].AuthorHandle = SanitizeText(items[i].AuthorHandle)
		items[i].AuthorName = SanitizeText(items[i].AuthorName)
		if items[i].ThumbnailURL != nil {
			sanitized := SanitizeText(*items[i].ThumbnailURL)
			items[i].ThumbnailURL = &sanitized
		}
		signals := make([]string, 0, 2)
		if items[i].Collects != nil && items[i].Likes != nil && *items[i].Likes > 0 && *items[i].Collects > *items[i].Likes {
			signals = append(signals, "high_save_tutorial")
		}
		if items[i].Comments != nil && items[i].Likes != nil && *items[i].Likes > 0 && *items[i].Comments > *items[i].Likes {
			signals = append(signals, "high_debate")
		}
		items[i].Signals = signals
	}
}

// PrimaryMetricForPlatform selects the canonical engagement metric name per platform.
func PrimaryMetricForPlatform(platform string) string {
	switch platform {
	case PlatformDouyin, PlatformXiaohongshu:
		return "likes"
	default:
		return "views"
	}
}

func itemMetricValue(item ResearchItem, metric string) (int64, bool) {
	var ptr *int64
	if metric == "likes" {
		ptr = item.Likes
	} else {
		ptr = item.Views
	}
	if ptr == nil {
		return 0, false
	}
	return *ptr, true
}

// ComputeChannelStats calculates count, max/median primary metric, <400s vs >=400s
// duration splits, and marks channel_outlier items when sample count >= 5.
func ComputeChannelStats(platform string, items []ResearchItem) ChannelStats {
	primary := PrimaryMetricForPlatform(platform)
	stats := ChannelStats{
		Count:         len(items),
		PrimaryMetric: primary,
	}
	if len(items) == 0 {
		return stats
	}

	values := make([]int64, 0, len(items))
	shortVals := make([]int64, 0, len(items))
	longVals := make([]int64, 0, len(items))
	shortCount := 0
	longCount := 0
	hasDuration := false

	for i := range items {
		val, ok := itemMetricValue(items[i], primary)
		if ok {
			values = append(values, val)
			if stats.MaxMetric == nil || val > *stats.MaxMetric {
				maxCopy := val
				stats.MaxMetric = &maxCopy
			}
		}
		if items[i].DurationSec != nil {
			hasDuration = true
			if *items[i].DurationSec < shortDurationThresholdSec {
				shortCount++
				if ok {
					shortVals = append(shortVals, val)
				}
			} else {
				longCount++
				if ok {
					longVals = append(longVals, val)
				}
			}
		}
	}

	if med, ok := medianInt64(values); ok {
		stats.MedianMetric = &med
		if len(values) >= 5 && med > 0 {
			for i := range items {
				val, valOK := itemMetricValue(items[i], primary)
				if valOK && float64(val) >= 3.0*med {
					if !slices.Contains(items[i].Signals, "channel_outlier") {
						items[i].Signals = append(items[i].Signals, "channel_outlier")
					}
					ratio := math.Round((float64(val)/med)*100) / 100
					items[i].OutlierRatio = &ratio
				}
			}
		}
	}

	if hasDuration {
		var shortMedPtr, longMedPtr *float64
		if m, ok := medianInt64(shortVals); ok {
			shortMedPtr = &m
		}
		if m, ok := medianInt64(longVals); ok {
			longMedPtr = &m
		}
		stats.DurationSplit = &DurationSplit{
			Short: DurationBucket{Count: shortCount, Median: shortMedPtr},
			Long:  DurationBucket{Count: longCount, Median: longMedPtr},
		}
	}
	return stats
}

func medianInt64(values []int64) (float64, bool) {
	if len(values) == 0 {
		return 0, false
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return float64(sorted[mid]), true
	}
	med := float64(sorted[mid-1]+sorted[mid]) / 2.0
	return math.Round(med*100) / 100, true
}

// SortResearchItems sorts items deterministically by views, likes, or recent publish time.
// Missing metrics always sort after populated values.
func SortResearchItems(items []ResearchItem, sortBy string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch sortBy {
		case "likes":
			return compareOptInt64Desc(a.Likes, b.Likes)
		case "recent":
			return compareOptTimeDesc(a.PublishedAt, b.PublishedAt)
		default: // "views" — fall back to likes when views are unavailable on both sides
			if a.Views != nil || b.Views != nil {
				return compareOptInt64Desc(a.Views, b.Views)
			}
			return compareOptInt64Desc(a.Likes, b.Likes)
		}
	})
}

func compareOptInt64Desc(a, b *int64) bool {
	if a == nil && b == nil {
		return false
	}
	if a == nil {
		return false
	}
	if b == nil {
		return true
	}
	return *a > *b
}

func compareOptTimeDesc(a, b *string) bool {
	ta, okA := parseRFC3339Ptr(a)
	tb, okB := parseRFC3339Ptr(b)
	if !okA && !okB {
		return false
	}
	if !okA {
		return false
	}
	if !okB {
		return true
	}
	return ta.After(tb)
}

func parseRFC3339Ptr(s *string) (time.Time, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*s))
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// CleanCommentText collapses newlines and whitespace and truncates cleanly to 300 runes.
func CleanCommentText(raw string) string {
	cleaned := strings.ReplaceAll(raw, "\r\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	cleaned = strings.ReplaceAll(cleaned, "\r", " ")
	cleaned = strings.TrimSpace(whitespacePattern.ReplaceAllString(cleaned, " "))
	return SanitizeText(truncateRunes(cleaned, MaxCommentRunes))
}

// FilterAndSortComments drops blank entries, sorts descending by likes, and keeps top N.
func FilterAndSortComments(comments []CommentItem, top int) []CommentItem {
	out := make([]CommentItem, 0, len(comments))
	for _, item := range comments {
		item.Author = SanitizeText(strings.TrimSpace(item.Author))
		item.Text = CleanCommentText(item.Text)
		if item.Text == "" {
			continue
		}
		out = append(out, item)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Likes > out[j].Likes
	})
	if top > 0 && len(out) > top {
		out = out[:top]
	}
	return out
}

func unixToRFC3339Ptr(ts int64) *string {
	if ts <= 0 {
		return nil
	}
	// Handle millisecond timestamps.
	if ts > 1_000_000_000_000 {
		ts /= 1000
	}
	formatted := time.Unix(ts, 0).UTC().Format(time.RFC3339)
	return &formatted
}

func parseTimeStringToRFC3339Ptr(raw string) *string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if unix, err := strconv.ParseInt(raw, 10, 64); err == nil && unix > 0 {
		return unixToRFC3339Ptr(unix)
	}
	for _, layout := range []string{
		time.RFC3339,
		time.RFC3339Nano,
		time.RubyDate,
		"Mon Jan 02 15:04:05 -0700 2006",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			formatted := t.UTC().Format(time.RFC3339)
			return &formatted
		}
	}
	return nil
}

// parseDurationText parses "3:45", "1:02:03", "PT3M45S", or integer seconds.
func parseDurationText(raw string) *int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs >= 0 {
		return &secs
	}
	if strings.Contains(raw, ":") {
		parts := strings.Split(raw, ":")
		total := 0
		for _, p := range parts {
			v, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil || v < 0 {
				return nil
			}
			total = total*60 + v
		}
		return &total
	}
	return nil
}

// parseCompactCount parses numeric strings like "12.4K", "1.2M", "1.5万", "4,662".
func parseCompactCount(raw string) *int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, ",", "")
	lower := strings.ToLower(s)
	for _, suffix := range []string{" views", " view", " likes", " like"} {
		lower = strings.TrimSuffix(lower, suffix)
	}
	lower = strings.TrimSpace(lower)
	mult := 1.0
	switch {
	case strings.HasSuffix(lower, "万"):
		mult = 10000
		lower = strings.TrimSuffix(lower, "万")
	case strings.HasSuffix(lower, "亿"):
		mult = 100000000
		lower = strings.TrimSuffix(lower, "亿")
	case strings.HasSuffix(lower, "k"):
		mult = 1000
		lower = strings.TrimSuffix(lower, "k")
	case strings.HasSuffix(lower, "m"):
		mult = 1000000
		lower = strings.TrimSuffix(lower, "m")
	case strings.HasSuffix(lower, "b"):
		mult = 1000000000
		lower = strings.TrimSuffix(lower, "b")
	}
	val, err := strconv.ParseFloat(strings.TrimSpace(lower), 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return nil
	}
	n := int64(math.Round(val * mult))
	return &n
}
