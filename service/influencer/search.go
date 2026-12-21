package influencer

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Search & search-driven supply-loop constants aligned with the women-only catalog contract.
const (
	SearchCrawlPriorityP0ZeroResult = "P0_ZERO_RESULT"
	SearchCrawlPriorityP1HighDemand = "P1_HIGH_DEMAND"
	SearchCrawlPriorityP2UserSearch = "P2_USER_SEARCH"

	SearchCrawlStatusPending   = "pending"
	SearchCrawlStatusFulfilled = "fulfilled"
	SearchCrawlStatusExpired   = "expired"

	DefaultSearchQueryDailyActorCap = 5
	DefaultSearchQueryTTLHours      = 14 * 24
	DefaultSearchLowResultThreshold = 4
	DefaultSearchCrawlTargetCount   = 4
	DefaultSearchCrawlMaxTargets    = 20
	DefaultHotSearchLimit           = 10
	MaxSearchQueryRunes             = 24
	MinSearchCrawlQueryRunes        = 2
	MaxSearchTargetUserIDs          = 50
)

var (
	// DefaultCuratedWomenHotQueries seeds "大家在搜" strictly with women-only styles
	// before sufficient organic demand accumulates.
	DefaultCuratedWomenHotQueries = []string{
		"手势舞",
		"清冷国风",
		"财阀千金",
		"韩系女团",
		"纯欲针织",
		"落日海岛",
		"松弛街拍",
		"氛围变装",
	}

	extraDisallowedSearchCNTerms = []string{
		"男团",
		"男主",
		"猛男",
		"少爷",
		"男神",
		"小哥",
	}

	nonFemaleExtraWordPattern = regexp.MustCompile(`\b(?:mens|menswear|men['’]s|m\s+e\s+n(?:\s+s)?(?:\s+w\s+e\s+a\s+r)?)\b`)

	searchSepReplacer = strings.NewReplacer("-", " ", "_", " ", ".", " ", "/", " ")

	searchURLIndicators = []string{
		"http://",
		"https://",
		"www.",
		"douyin.com",
		"xiaohongshu.com",
		"tiktok.com",
		"xhslink.com",
		"b23.tv",
		"youtu.be",
		"youtube.com",
		"instagram.com",
	}
)

// SearchHotCandidate represents aggregated women-only search demand for one normalized keyword.
type SearchHotCandidate struct {
	NormalizedQuery string
	DisplayQuery    string
	SearchCount     int
	UniqueActors    int
	LastSearchedAt  int64
}

// SearchHotItem is the public payload item returned by GET /api/influencer/v1/explore/search/hot.
type SearchHotItem struct {
	Query       string `json:"query"`
	SearchCount int    `json:"search_count"`
	Source      string `json:"source"`
}

// NormalizeSearchQuery strips control characters and middle-dot separators, trims
// surrounding decorative punctuation, collapses whitespace, and caps length at 24 runes.
func NormalizeSearchQuery(raw string) (display string, normalized string) {
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := true
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == '·' || r == '・' || r == '•' || r == '\u200b' || r == '\ufeff' {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		if unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	cleaned := strings.TrimSpace(b.String())
	cleaned = strings.Trim(cleaned, "#@\"'“”‘’`")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", ""
	}
	cleaned = truncateRunesMax(cleaned, MaxSearchQueryRunes)
	cleaned = strings.TrimSpace(cleaned)
	return cleaned, strings.ToLower(cleaned)
}

// EvaluateSearchQuerySafety verifies whether a search term is suitable for hot-search
// aggregation and scheduled women-only template collection.
func EvaluateSearchQuerySafety(raw string) (display string, normalized string, safeForDemand bool, reason string) {
	display, normalized = NormalizeSearchQuery(raw)
	if normalized == "" {
		return "", "", false, "empty_query"
	}
	for _, indicator := range searchURLIndicators {
		if strings.Contains(normalized, indicator) {
			return display, normalized, false, "url_not_allowed"
		}
	}
	if utf8.RuneCountInString(normalized) < MinSearchCrawlQueryRunes {
		return display, normalized, false, "too_short"
	}
	hasLetter := false
	for _, r := range normalized {
		if unicode.IsLetter(r) {
			hasLetter = true
			break
		}
	}
	if !hasLetter {
		return display, normalized, false, "no_letters"
	}
	sepAsSpace := searchSepReplacer.Replace(normalized)
	compactCN := strings.ReplaceAll(sepAsSpace, " ", "")
	for _, term := range nonFemaleCNTerms {
		if strings.Contains(normalized, term) || strings.Contains(compactCN, term) {
			return display, normalized, false, "non_female_term"
		}
	}
	for _, term := range extraDisallowedSearchCNTerms {
		if strings.Contains(normalized, term) || strings.Contains(compactCN, term) {
			return display, normalized, false, "non_female_term"
		}
	}
	if nonFemaleWordPattern.MatchString(normalized) || nonFemaleExtraWordPattern.MatchString(sepAsSpace) {
		return display, normalized, false, "non_female_term"
	}
	return display, normalized, true, ""
}

// ComputeSearchCrawlQueryID computes a deterministic target ID per (surface, normalizedQuery).
func ComputeSearchCrawlQueryID(surface, normalized string) string {
	s := strings.ToLower(strings.TrimSpace(surface))
	if s == "" {
		s = FeedSurfaceApp
	}
	sum := sha256.Sum256([]byte(s + ":" + strings.ToLower(strings.TrimSpace(normalized))))
	return "sq_" + s + "_" + hex.EncodeToString(sum[:6])
}

// ClassifySearchCrawlPriority ranks search demand for scheduled collection.
// Queries with fewer than DefaultSearchLowResultThreshold results (including zero) enter P0 immediately.
func ClassifySearchCrawlPriority(uniqueActors, searchCount, minResultCount int) (priority string, score float64) {
	u := float64(max(0, uniqueActors))
	c := float64(max(0, searchCount))
	zeroBoost := 0.0
	if minResultCount <= 0 {
		zeroBoost = 5.0
	} else if minResultCount < DefaultSearchLowResultThreshold {
		zeroBoost = 2.5
	}
	score = u*3.0 + c*0.8 + zeroBoost
	switch {
	case minResultCount < DefaultSearchLowResultThreshold:
		return SearchCrawlPriorityP0ZeroResult, score
	case uniqueActors >= 2:
		return SearchCrawlPriorityP1HighDemand, score
	default:
		return SearchCrawlPriorityP2UserSearch, score
	}
}

// DefaultSearchTargetPlatforms selects platform targets based on query script.
func DefaultSearchTargetPlatforms(normalized string) []string {
	for _, r := range normalized {
		if r > 0x7f {
			return []string{"douyin", "xiaohongshu"}
		}
	}
	return []string{"tiktok", "douyin", "xiaohongshu"}
}

func inferSearchQueryKeywords(displayQuery, normalizedQuery string) (inferredTags []string, tokens []string) {
	l1 := ClassifyImportVideoL1(displayQuery, "", 12)
	if l1.IsFemaleSolo {
		inferredTags = append(inferredTags, l1.ActionTypes...)
		inferredTags = append(inferredTags, l1.AestheticStyles...)
		inferredTags = append(inferredTags, l1.OutfitTags...)
		inferredTags = append(inferredTags, l1.SceneTags...)
	}
	for catID, label := range HomeFeedCategoryLabels {
		if catID == FeedCategoryRecommended || catID == FeedCategoryFavorites {
			continue
		}
		if label != "" && strings.Contains(normalizedQuery, strings.ToLower(label)) {
			inferredTags = appendUnique(inferredTags, catID)
		}
	}
	for part := range strings.FieldsSeq(normalizedQuery) {
		if part != "" && !slices.Contains(tokens, part) {
			tokens = append(tokens, part)
		}
	}
	return inferredTags, tokens
}

func expandCandidateSearchTerms(cand FeedCandidate) (tagSet map[string]bool, aliasText string) {
	tagSet = make(map[string]bool, len(cand.Tags)+len(cand.ActionTypes)+len(cand.AestheticStyles)+len(cand.OutfitTags)+len(cand.SceneTags)+2)
	addTag := func(raw string) {
		key := strings.ToLower(strings.TrimSpace(raw))
		if key != "" {
			tagSet[key] = true
		}
	}
	addTag(cand.Category)
	for _, list := range [][]string{cand.Tags, cand.ActionTypes, cand.AestheticStyles, cand.OutfitTags, cand.SceneTags} {
		for _, item := range list {
			addTag(item)
		}
	}

	var b strings.Builder
	writePart := func(part string) {
		if part == "" {
			return
		}
		b.WriteByte(' ')
		b.WriteString(strings.ToLower(part))
	}
	if label := HomeFeedCategoryLabels[cand.Category]; label != "" {
		writePart(label)
	}
	for _, kwsMap := range []map[string][]string{actionKeywordMap, aestheticKeywordMap, outfitKeywordMap, sceneKeywordMap} {
		for tagKey, kws := range kwsMap {
			if !tagSet[tagKey] {
				continue
			}
			for _, kw := range kws {
				writePart(kw)
			}
		}
	}
	return tagSet, b.String()
}

// ScoreExploreSearchCandidate scores a women-only template candidate against a normalized query.
func ScoreExploreSearchCandidate(cand FeedCandidate, displayQuery, normalizedQuery string) (score float64, matched bool) {
	if !cand.IsFemaleSolo || cand.PoolStage == PoolStageDemoted {
		return 0, false
	}
	if normalizedQuery == "" {
		return 0, false
	}

	titleLower := strings.ToLower(strings.TrimSpace(cand.Title))
	descLower := strings.ToLower(strings.TrimSpace(cand.Description))
	promptLower := strings.ToLower(strings.TrimSpace(cand.Prompt))
	catLower := strings.ToLower(strings.TrimSpace(cand.Category))
	catLabelLower := strings.ToLower(strings.TrimSpace(HomeFeedCategoryLabels[cand.Category]))
	tagSet, aliasText := expandCandidateSearchTerms(cand)
	inferredTags, tokens := inferSearchQueryKeywords(displayQuery, normalizedQuery)

	switch {
	case titleLower == normalizedQuery:
		score += 120
	case strings.HasPrefix(titleLower, normalizedQuery):
		score += 95
	case strings.Contains(titleLower, normalizedQuery):
		score += 80
	}

	if catLower == normalizedQuery || (catLabelLower != "" && catLabelLower == normalizedQuery) {
		score += 65
	} else if catLabelLower != "" && strings.Contains(catLabelLower, normalizedQuery) {
		score += 45
	}

	if tagSet[normalizedQuery] {
		score += 60
	}
	if descLower != "" && strings.Contains(descLower, normalizedQuery) {
		score += 36
	}
	if promptLower != "" && strings.Contains(promptLower, normalizedQuery) {
		score += 24
	}
	if aliasText != "" && strings.Contains(aliasText, normalizedQuery) {
		score += 32
	}

	for _, tag := range inferredTags {
		if tagSet[strings.ToLower(tag)] {
			score += 26
		}
	}

	if len(tokens) > 1 {
		allMatched := true
		combined := titleLower + " " + catLower + " " + catLabelLower + " " + descLower + " " + promptLower + aliasText
		tokenHits := 0
		for _, tok := range tokens {
			if strings.Contains(combined, tok) || tagSet[tok] {
				tokenHits++
			} else {
				allMatched = false
			}
		}
		if allMatched {
			score += 48
		} else if tokenHits > 0 {
			score += float64(tokenHits) * 14
		}
	}

	if score <= 0 {
		return 0, false
	}
	score += min(10.0, max(0.0, cand.BayesianCVR*100.0))
	return score, true
}

// BuildExploreSearchHotList merges qualified real women-only search demand with curated defaults.
func BuildExploreSearchHotList(aggregated []SearchHotCandidate, limit int) []SearchHotItem {
	if limit <= 0 {
		limit = DefaultHotSearchLimit
	}
	limit = min(20, limit)

	qualified := make([]SearchHotCandidate, 0, len(aggregated))
	for _, item := range aggregated {
		display, norm, safe, _ := EvaluateSearchQuerySafety(item.DisplayQuery)
		if !safe || norm == "" {
			continue
		}
		if item.UniqueActors < 2 {
			continue
		}
		qualified = append(qualified, SearchHotCandidate{
			NormalizedQuery: norm,
			DisplayQuery:    display,
			SearchCount:     item.SearchCount,
			UniqueActors:    item.UniqueActors,
			LastSearchedAt:  item.LastSearchedAt,
		})
	}
	sort.SliceStable(qualified, func(i, j int) bool {
		si := float64(qualified[i].UniqueActors)*3.0 + float64(qualified[i].SearchCount)*0.8
		sj := float64(qualified[j].UniqueActors)*3.0 + float64(qualified[j].SearchCount)*0.8
		if si != sj {
			return si > sj
		}
		if qualified[i].LastSearchedAt != qualified[j].LastSearchedAt {
			return qualified[i].LastSearchedAt > qualified[j].LastSearchedAt
		}
		return qualified[i].NormalizedQuery < qualified[j].NormalizedQuery
	})

	out := make([]SearchHotItem, 0, limit)
	seen := make(map[string]bool, limit)
	for _, item := range qualified {
		if len(out) >= limit {
			break
		}
		if seen[item.NormalizedQuery] {
			continue
		}
		seen[item.NormalizedQuery] = true
		out = append(out, SearchHotItem{
			Query:       item.DisplayQuery,
			SearchCount: item.SearchCount,
			Source:      "trending",
		})
	}
	for _, curated := range DefaultCuratedWomenHotQueries {
		if len(out) >= limit {
			break
		}
		display, norm := NormalizeSearchQuery(curated)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, SearchHotItem{
			Query:       display,
			SearchCount: 0,
			Source:      "curated",
		})
	}
	return out
}
