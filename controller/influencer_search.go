package controller

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/gin-gonic/gin"
)

const (
	influencerSearchTagBoostWeight = 1.5
)

func buildSearchActorHash(c *gin.Context, userID int) string {
	var raw string
	if userID > 0 {
		raw = "u:" + strconv.Itoa(userID)
	} else if deviceID := strings.TrimSpace(c.GetHeader("X-Starmiro-Device-Id")); deviceID != "" && len(deviceID) <= 128 {
		raw = "d:" + deviceID
	} else {
		raw = "ip:" + strings.TrimSpace(c.ClientIP())
	}
	return service.HashAppDeviceID(raw)
}

func parseExploreSearchSurface(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return influencerExploreSurfaceApp, true
	}
	return parseInfluencerExploreSurface(trimmed, false)
}

func searchExploreSnapshotCandidates(
	ctx context.Context,
	surface string,
	displayQuery string,
	normalizedQuery string,
	dislikedIDs map[string]bool,
) (matches []InfluencerExploreItem, err error) {
	driver := storage.GetStorageDriver()
	if driver == nil {
		return nil, errExploreStorageUnavailable
	}
	snapshot, etag, err := loadInfluencerExploreSnapshot(ctx, driver, surface)
	if err != nil {
		return nil, err
	}
	syncInfluencerExploreFeaturesIfChanged(ctx, surface, etag, snapshot)

	featureMap, err := model.ListInfluencerTemplateFeatures(ctx, surface)
	if err != nil {
		common.SysError("load influencer template features failed: " + err.Error())
		featureMap = map[string]model.InfluencerTemplateFeature{}
	}

	type scoredItem struct {
		item  InfluencerExploreItem
		score float64
	}
	seenCatalog := map[string]bool{}
	scored := make([]scoredItem, 0)
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			if !isClientRenderableMotionTemplate(item) || seenCatalog[item.ID] || dislikedIDs[item.ID] {
				continue
			}
			seenCatalog[item.ID] = true
			dur := resolveExploreItemDurationInt(item)
			w, h := 0, 0
			if item.VideoMetadata != nil {
				w = item.VideoMetadata.Width
				h = item.VideoMetadata.Height
			}
			var cand influencer.FeedCandidate
			if feat, ok := featureMap[item.ID]; ok {
				cand = influencer.FeedCandidate{
					ID:              item.ID,
					Title:           item.Title,
					Description:     item.Description,
					Prompt:          item.Prompt,
					Mode:            item.Mode,
					Category:        feat.Category,
					Tags:            model.DecodeStringSliceJSON(feat.TagsJSON),
					ActionTypes:     model.DecodeStringSliceJSON(feat.ActionTypesJSON),
					AestheticStyles: model.DecodeStringSliceJSON(feat.AestheticStylesJSON),
					OutfitTags:      model.DecodeStringSliceJSON(feat.OutfitTagsJSON),
					SceneTags:       model.DecodeStringSliceJSON(feat.SceneTagsJSON),
					UseCases:        model.DecodeStringSliceJSON(feat.UseCasesJSON),
					IsFemaleSolo:    feat.IsFemaleSolo,
					PoolStage:       feat.PoolStage,
					BayesianCVR:     feat.BayesianCVR,
				}
			} else {
				inf := influencer.InferExploreFeatureMetadata(item.Category, item.Tags, dur, w, h)
				cand = influencer.FeedCandidate{
					ID:              item.ID,
					Title:           item.Title,
					Description:     item.Description,
					Prompt:          item.Prompt,
					Mode:            item.Mode,
					Category:        inf.Category,
					Tags:            influencer.NormalizeExploreTags(item.Tags),
					ActionTypes:     inf.ActionTypes,
					AestheticStyles: inf.AestheticStyles,
					OutfitTags:      inf.OutfitTags,
					SceneTags:       inf.SceneTags,
					UseCases:        inf.UseCases,
					IsFemaleSolo:    inf.IsFemaleSolo,
					PoolStage:       influencer.PoolStageActive,
					BayesianCVR:     influencer.DefaultBayesianBaseP0,
				}
			}
			if len(cand.ActionTypes) > 0 && item.ActionType == "" {
				item.ActionType = cand.ActionTypes[0]
			}
			if len(cand.AestheticStyles) > 0 && item.AestheticStyle == "" {
				item.AestheticStyle = cand.AestheticStyles[0]
			}
			if len(cand.UseCases) > 0 && len(item.UseCases) == 0 {
				item.UseCases = cand.UseCases
			}
			if cand.Category != "" && item.Category == "" {
				item.Category = cand.Category
			}
			item.PoolStage = cand.PoolStage

			score, matched := influencer.ScoreExploreSearchCandidate(cand, displayQuery, normalizedQuery)
			if !matched {
				continue
			}
			scored = append(scored, scoredItem{item: item, score: score})
		}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].item.ID < scored[j].item.ID
	})
	matches = make([]InfluencerExploreItem, 0, len(scored))
	for _, entry := range scored {
		matches = append(matches, entry.item)
	}
	return matches, nil
}

var errExploreStorageUnavailable = errString("storage backend is unavailable")

type errString string

func (e errString) Error() string { return string(e) }

// GetInfluencerExploreSearch handles GET /api/influencer/v1/explore/search with optional auth.
func GetInfluencerExploreSearch(c *gin.Context) {
	surface, ok := parseExploreSearchSurface(c.Query("surface"))
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	displayQuery, normalizedQuery := influencer.NormalizeSearchQuery(c.Query("q"))
	pageSize := influencer.DefaultExplorePageSize
	if rawSize := strings.TrimSpace(c.Query("page_size")); rawSize != "" {
		parsed, err := strconv.Atoi(rawSize)
		if err != nil || parsed < 1 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "page_size must be a positive integer")
			return
		}
		pageSize = max(1, min(influencer.MaxExplorePageSize, parsed))
	}
	offset := 0
	if rawCursor := strings.TrimSpace(c.Query("cursor")); rawCursor != "" {
		parsed, err := strconv.Atoi(rawCursor)
		if err != nil || parsed < 0 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "invalid cursor")
			return
		}
		offset = parsed
	}
	if normalizedQuery == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"surface":     surface,
				"query":       "",
				"total":       0,
				"items":       []InfluencerExploreItem{},
				"next_cursor": nil,
				"has_more":    false,
			},
		})
		return
	}

	ctx := c.Request.Context()
	userID := c.GetInt("id")
	dislikedIDs := map[string]bool{}
	if userID > 0 {
		if profile, pErr := model.GetOrInitInfluencerUserProfile(ctx, userID); pErr == nil && profile != nil {
			dislikedIDs = parseDislikedTemplatesActive(profile.DislikedTemplatesJSON, time.Now().Unix())
		}
	}

	poolSurface := resolveSharedInfluencerExplorePool(surface)
	matches, err := searchExploreSnapshotCandidates(ctx, poolSurface, displayQuery, normalizedQuery, dislikedIDs)
	if err != nil {
		if err == errExploreStorageUnavailable {
			influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", err.Error())
			return
		}
		common.SysError("load influencer explore search manifest failed (" + poolSurface + "): " + err.Error())
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "failed to read explore catalog")
		return
	}

	total := len(matches)
	if offset > total {
		offset = total
	}
	end := min(total, offset+pageSize)
	pageItems := matches[offset:end]
	hasMore := end < total
	var nextCursor any = nil
	if hasMore {
		nextCursor = strconv.Itoa(end)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":     surface,
			"query":       displayQuery,
			"total":       total,
			"items":       pageItems,
			"next_cursor": nextCursor,
			"has_more":    hasMore,
		},
	})
}

// GetInfluencerExploreSearchHot handles GET /api/influencer/v1/explore/search/hot with optional auth.
func GetInfluencerExploreSearchHot(c *gin.Context) {
	surface, ok := parseExploreSearchSurface(c.Query("surface"))
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	limit := influencer.DefaultHotSearchLimit
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "limit must be a positive integer")
			return
		}
		limit = min(20, parsed)
	}
	poolSurface := resolveSharedInfluencerExplorePool(surface)
	aggregated, err := model.ListHotInfluencerSearchQueries(c.Request.Context(), poolSurface, time.Now().Unix(), limit*3)
	if err != nil {
		common.SysError("load hot search queries failed: " + err.Error())
		aggregated = nil
	}
	items := influencer.BuildExploreSearchHotList(aggregated, limit)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface": surface,
			"items":   items,
		},
	})
}

// PostInfluencerExploreSearchQuery handles POST /api/influencer/v1/explore/search/queries.
func PostInfluencerExploreSearchQuery(c *gin.Context) {
	if isTelemetryOptOutHeader(c.GetHeader("X-Telemetry-Opt-Out")) {
		c.Status(http.StatusNoContent)
		return
	}
	var req struct {
		Surface     string `json:"surface"`
		Query       string `json:"query"`
		ResultCount int    `json:"result_count"`
		Source      string `json:"source"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	surface, ok := parseExploreSearchSurface(req.Surface)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	displayQuery, normalizedQuery, safeForDemand, reason := influencer.EvaluateSearchQuerySafety(req.Query)
	if !safeForDemand || normalizedQuery == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"recorded":         false,
				"queued_for_crawl": false,
				"capped":           false,
				"reason":           reason,
			},
		})
		return
	}

	ctx := c.Request.Context()
	poolSurface := resolveSharedInfluencerExplorePool(surface)
	// Compute authoritative result_count from the live explore catalog so callers cannot
	// spoof result_count=0 to force arbitrary queries into P0 or reopen fulfilled targets.
	verifiedCount := max(0, req.ResultCount)
	allowReopen := false
	if matches, sErr := searchExploreSnapshotCandidates(ctx, poolSurface, displayQuery, normalizedQuery, map[string]bool{}); sErr == nil {
		verifiedCount = len(matches)
		allowReopen = true
	}

	userID := c.GetInt("id")
	actorHash := buildSearchActorHash(c, userID)
	now := time.Now()
	recRes, err := model.RecordInfluencerSearchQuery(ctx, model.InfluencerSearchRecordInput{
		Surface:           poolSurface,
		EventSurface:      surface,
		UserID:            userID,
		ActorHash:         actorHash,
		DisplayQuery:      displayQuery,
		NormalizedQuery:   normalizedQuery,
		Source:            req.Source,
		ResultCount:       verifiedCount,
		AllowReopenOnZero: allowReopen,
		WomenOnlySafe:     true,
		Now:               now,
	})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "search_query_save_failed", "failed to record search query")
		return
	}

	if userID > 0 && recRes.Recorded && !recRes.DuplicateToday {
		l1 := influencer.ClassifyImportVideoL1(displayQuery, "", 12)
		if l1.IsFemaleSolo {
			tags := l1.AllImportTagStrings()
			if len(tags) > 0 {
				nowSec := now.Unix()
				if mErr := model.MutateInfluencerUserProfile(ctx, userID, func(profile *model.InfluencerUserProfile) error {
					shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
					longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
					decayProfileTagWeightsInPlace(profile, shortW, longW, nowSec)
					for _, t := range tags {
						shortW[t] += influencerSearchTagBoostWeight
					}
					profile.ShortTagWeightsJSON = model.EncodeFloatMapJSON(shortW)
					profile.LongTagWeightsJSON = model.EncodeFloatMapJSON(longW)
					return nil
				}); mErr != nil {
					common.SysError("boost user profile from search query failed: " + mErr.Error())
				}
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"recorded":         recRes.Recorded,
			"duplicate_today":  recRes.DuplicateToday,
			"queued_for_crawl": recRes.QueuedForCrawl,
			"capped":           recRes.Capped,
			"query_id":         recRes.QueryID,
			"priority":         recRes.Priority,
			"display_query":    recRes.DisplayQuery,
			"normalized_query": recRes.NormalizedQuery,
		},
	})
}
