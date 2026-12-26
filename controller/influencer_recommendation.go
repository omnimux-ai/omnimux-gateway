package controller

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	influencerFeedCursorRedisPrefix = "influencer:rec:cursor:"
	influencerFeedCursorMaxEntries  = 2000
	influencerFeedMaxTraceLen       = 64
	influencerFeedMaxTemplateIDLen  = 96
	influencerFeedMaxSessionIDLen   = 128
	influencerFeedMaxCategoryLen    = 64
	influencerEventMaxPastSkewSec   = 24 * 3600
	influencerEventMaxFutureSkewSec = 5 * 60
)

type influencerFeedCursorState struct {
	UserID    int      `json:"user_id"`
	Surface   string   `json:"surface"`
	SessionID string   `json:"session_id"`
	Category  string   `json:"category"`
	SeenIDs   []string `json:"seen_ids"`
	ExpiresAt int64    `json:"expires_at"`
}

var (
	influencerFeedCursorMu    sync.Mutex
	influencerFeedCursorStore = map[string]influencerFeedCursorState{}

	influencerSyncedETagMu sync.RWMutex
	influencerSyncedETag   = map[string]string{}
)

func newOpaqueRecID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s_%s_%s", prefix, strconv.FormatInt(time.Now().UnixMilli(), 36), hex.EncodeToString(b[:]))
}

func saveInfluencerFeedCursor(state influencerFeedCursorState) string {
	nowSec := time.Now().Unix()
	state.ExpiresAt = nowSec + 30*60
	token := newOpaqueRecID("cur")
	if common.RedisEnabled && common.RDB != nil {
		if raw, err := common.Marshal(state); err == nil {
			if err := common.RedisSet(influencerFeedCursorRedisPrefix+token, string(raw), 30*time.Minute); err == nil {
				return token
			}
		}
	}
	influencerFeedCursorMu.Lock()
	// Hard-cap the in-memory cursor map to prevent OOM when Redis is unavailable.
	if len(influencerFeedCursorStore) >= influencerFeedCursorMaxEntries {
		for k, v := range influencerFeedCursorStore {
			if v.ExpiresAt < nowSec {
				delete(influencerFeedCursorStore, k)
			}
		}
		for len(influencerFeedCursorStore) >= influencerFeedCursorMaxEntries {
			oldestKey := ""
			var oldestExp int64
			for k, v := range influencerFeedCursorStore {
				if oldestKey == "" || v.ExpiresAt < oldestExp {
					oldestKey = k
					oldestExp = v.ExpiresAt
				}
			}
			if oldestKey == "" {
				break
			}
			delete(influencerFeedCursorStore, oldestKey)
		}
	}
	influencerFeedCursorStore[token] = state
	influencerFeedCursorMu.Unlock()
	return token
}

func loadInfluencerFeedCursor(token string, userID int, surface, category string) (influencerFeedCursorState, bool) {
	if token == "" {
		return influencerFeedCursorState{}, false
	}
	nowSec := time.Now().Unix()
	var state influencerFeedCursorState
	found := false
	if common.RedisEnabled && common.RDB != nil {
		if raw, err := common.RedisGet(influencerFeedCursorRedisPrefix + token); err == nil && raw != "" {
			if uErr := common.UnmarshalJsonStr(raw, &state); uErr == nil {
				found = true
			}
		}
	}
	if !found {
		influencerFeedCursorMu.Lock()
		state, found = influencerFeedCursorStore[token]
		influencerFeedCursorMu.Unlock()
	}
	if !found || state.ExpiresAt < nowSec {
		return influencerFeedCursorState{}, false
	}
	if state.Surface != surface || state.Category != category {
		return influencerFeedCursorState{}, false
	}
	if state.UserID != 0 && state.UserID != userID {
		return influencerFeedCursorState{}, false
	}
	return state, true
}

func decayProfileTagWeightsInPlace(profile *model.InfluencerUserProfile, shortW, longW map[string]float64, nowSec int64) {
	if profile == nil || profile.UpdatedAt <= 0 || nowSec <= profile.UpdatedAt {
		return
	}
	deltaDays := float64(nowSec-profile.UpdatedAt) / 86400.0
	influencer.DecayTagWeights(shortW, deltaDays, influencer.ShortDecayTauDays)
	influencer.DecayTagWeights(longW, deltaDays, influencer.LongDecayTauDays)
}

func resolveInfluencerFeedEnvInt(key string, fallback int) int {
	v := common.GetEnvOrDefault(key, fallback)
	if v <= 0 {
		return fallback
	}
	return v
}

func buildTemplateSeedsFromSnapshot(snapshot InfluencerExploreSnapshot) []model.InfluencerTemplateSeed {
	total := len(snapshot.Presets) + len(snapshot.Community)
	seeds := make([]model.InfluencerTemplateSeed, 0, total)
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			if !isClientRenderableMotionTemplate(item) {
				continue
			}
			w, h := 0, 0
			if item.VideoMetadata != nil {
				w = item.VideoMetadata.Width
				h = item.VideoMetadata.Height
			}
			seeds = append(seeds, model.InfluencerTemplateSeed{
				TemplateID: item.ID,
				Category:   item.Category,
				Tags:       item.Tags,
				Duration:   resolveExploreItemDurationInt(item),
				Width:      w,
				Height:     h,
			})
		}
	}
	return seeds
}

func resolveExploreItemDurationInt(item InfluencerExploreItem) int {
	sec := float64(item.DurationSec)
	if item.VideoMetadata != nil {
		if item.VideoMetadata.VideoDuration > 0 {
			sec = item.VideoMetadata.VideoDuration
		} else if item.VideoMetadata.Duration > 0 {
			sec = item.VideoMetadata.Duration
		}
	}
	if sec <= 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return 0
	}
	return int(math.Round(sec))
}

func isClientRenderableMotionTemplate(item InfluencerExploreItem) bool {
	if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Title) == "" {
		return false
	}
	if item.Mode != "motion" {
		return false
	}
	dur := resolveExploreItemDurationInt(item)
	if dur < influencer.MinTemplateDurationSec || dur > influencer.MaxTemplateDurationSec {
		return false
	}
	vURL := strings.TrimSpace(item.VideoURL)
	tURL := strings.TrimSpace(item.ThumbPath)
	if vURL == "" || tURL == "" {
		return false
	}
	validRef := func(ref string) bool {
		if strings.HasPrefix(ref, "https://") {
			return true
		}
		return strings.HasPrefix(ref, "/") && !strings.HasPrefix(ref, "//")
	}
	return validRef(vURL) && validRef(tURL)
}

func syncInfluencerExploreFeatures(ctx context.Context, surface string, snapshot InfluencerExploreSnapshot) error {
	if model.DB == nil {
		return nil
	}
	seeds := buildTemplateSeedsFromSnapshot(snapshot)
	return model.UpsertInfluencerTemplateFeatures(ctx, surface, seeds)
}

func syncInfluencerExploreFeaturesIfChanged(ctx context.Context, surface, etag string, snapshot InfluencerExploreSnapshot) {
	if etag == "" {
		return
	}
	influencerSyncedETagMu.RLock()
	prev := influencerSyncedETag[surface]
	influencerSyncedETagMu.RUnlock()
	if prev == etag {
		return
	}
	if err := syncInfluencerExploreFeatures(ctx, surface, snapshot); err != nil {
		common.SysError("sync influencer template features failed: " + err.Error())
		return
	}
	influencerSyncedETagMu.Lock()
	influencerSyncedETag[surface] = etag
	influencerSyncedETagMu.Unlock()
}

func inferUserIdentityKind(ctx context.Context, userID int) string {
	if userID <= 0 {
		return influencer.IdentityKindNone
	}
	var tasks []model.Task
	err := model.DB.WithContext(ctx).
		Select("action", "properties").
		Where("user_id = ? AND status = ? AND action = ?", userID, model.TaskStatusSuccess, ActionInfluencerSheet).
		Order("id DESC").
		Limit(20).
		Find(&tasks).Error
	if err != nil {
		return influencer.IdentityKindNone
	}
	hasCharacter := false
	for _, t := range tasks {
		meta, _ := parseInfluencerTaskMeta(t.Properties.Input)
		if meta.Kind == influencerTaskKindMultiView {
			return influencer.IdentityKindModule
		}
		if meta.Kind == "" || meta.Kind == "sheet" || meta.Kind == "character" {
			hasCharacter = true
		}
	}
	if hasCharacter {
		return influencer.IdentityKindSinglePhoto
	}
	return influencer.IdentityKindNone
}

func buildCombinedTagWeights(profile *model.InfluencerUserProfile, now time.Time) map[string]float64 {
	shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
	longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
	deltaDays := 0.0
	if profile.UpdatedAt > 0 && now.Unix() > profile.UpdatedAt {
		deltaDays = float64(now.Unix()-profile.UpdatedAt) / 86400.0
	}
	if deltaDays > 0 {
		influencer.DecayTagWeights(shortW, deltaDays, influencer.ShortDecayTauDays)
		influencer.DecayTagWeights(longW, deltaDays, influencer.LongDecayTauDays)
	}
	combined := make(map[string]float64, len(shortW)+len(longW))
	for k, sv := range shortW {
		combined[k] = influencer.CombineDoubleTrackWeight(sv, longW[k])
	}
	for k, lv := range longW {
		if _, exists := combined[k]; !exists {
			combined[k] = influencer.CombineDoubleTrackWeight(0, lv)
		}
	}
	return combined
}

func buildFeedCategoriesResponse(available map[string]bool) []gin.H {
	cats := make([]gin.H, 0, len(influencer.HomeFeedCategoryOrder))
	for _, id := range influencer.HomeFeedCategoryOrder {
		if id == influencer.FeedCategoryRecommended || available[id] {
			cats = append(cats, gin.H{
				"id":    id,
				"label": influencer.HomeFeedCategoryLabels[id],
			})
		}
	}
	return cats
}

func parseDislikedTemplatesActive(raw string, nowSec int64) map[string]bool {
	m := model.DecodeInt64MapJSON(raw)
	out := make(map[string]bool, len(m))
	for id, exp := range m {
		if exp == 0 || exp > nowSec {
			out[id] = true
		}
	}
	return out
}

func parseDislikedTagsActive(raw string) map[string]bool {
	m := model.DecodeFloatMapJSON(raw)
	out := make(map[string]bool, len(m))
	for k, v := range m {
		if v < 0 {
			out[k] = true
		}
	}
	return out
}

// resolveSharedInfluencerExplorePool maps consumer product surfaces (web and app)
// onto the single canonical live explore/recommendation/favorites/search pool
// so favorites, search queries, editorial campaigns, and template features stay
// unified across App and Web without altering DB schemas.
func resolveSharedInfluencerExplorePool(requestedSurface string) string {
	if requestedSurface == influencerExploreSurfaceWeb || requestedSurface == influencerExploreSurfaceApp {
		return influencerExploreSurfaceApp
	}
	return requestedSurface
}

// GetInfluencerExploreFeed handles GET /api/influencer/v1/explore/feed with optional auth (TryUserAuth).
func GetInfluencerExploreFeed(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.DefaultQuery("surface", influencerExploreSurfaceApp), true)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	poolSurface := resolveSharedInfluencerExplorePool(surface)
	category := strings.ToLower(strings.TrimSpace(c.DefaultQuery("category", influencer.FeedCategoryRecommended)))
	if category == "" || category == "all" {
		category = influencer.FeedCategoryRecommended
	}
	if len(category) > influencerFeedMaxCategoryLen {
		influencerError(c, http.StatusBadRequest, "invalid_request", "category is too long")
		return
	}
	if category != influencer.FeedCategoryRecommended && category != influencer.FeedCategoryFavorites {
		category = influencer.NormalizeHomeFeedCategory(category, nil)
	}
	pageSize := influencer.DefaultExplorePageSize
	if rawSize := strings.TrimSpace(c.Query("page_size")); rawSize != "" {
		parsed, err := strconv.Atoi(rawSize)
		if err != nil || parsed < 1 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "page_size must be a positive integer")
			return
		}
		pageSize = max(influencer.MinExplorePageSize, min(influencer.MaxExplorePageSize, parsed))
	}

	sessionID := strings.TrimSpace(c.Query("session_id"))
	if sessionID == "" || len(sessionID) > influencerFeedMaxSessionIDLen {
		sessionID = newOpaqueRecID("ses")
	}
	refresh := c.Query("refresh") == "1"

	var sessionSignals []influencer.SessionRealtimeSignal
	if rawSig := strings.TrimSpace(c.Query("session_signals")); rawSig != "" && len(rawSig) <= 8192 {
		_ = common.UnmarshalJsonStr(rawSig, &sessionSignals)
		if len(sessionSignals) > influencer.MaxSessionSignals {
			sessionSignals = sessionSignals[len(sessionSignals)-influencer.MaxSessionSignals:]
		}
	}

	userID := c.GetInt("id")
	seenIDs := map[string]bool{}
	if cursorToken := strings.TrimSpace(c.Query("cursor")); cursorToken != "" && !refresh {
		if state, found := loadInfluencerFeedCursor(cursorToken, userID, surface, category); found {
			for _, id := range state.SeenIDs {
				seenIDs[id] = true
			}
		}
	}

	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}
	ctx := c.Request.Context()
	snapshot, etag, err := loadInfluencerExploreSnapshot(ctx, driver, poolSurface)
	if err != nil {
		common.SysError("load influencer explore feed manifest failed (" + poolSurface + "): " + err.Error())
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "failed to read explore catalog")
		return
	}

	// Sync only when the snapshot ETag changes so anonymous GET traffic never amplifies DB writes.
	syncInfluencerExploreFeaturesIfChanged(ctx, poolSurface, etag, snapshot)

	featureMap, err := model.ListInfluencerTemplateFeatures(ctx, poolSurface)
	if err != nil {
		common.SysError("load influencer template features failed: " + err.Error())
		featureMap = map[string]model.InfluencerTemplateFeature{}
	}

	now := time.Now()
	nowSec := now.Unix()
	editorialCampaigns, err := model.ListActiveEditorialCampaigns(ctx, poolSurface, nowSec)
	if err != nil {
		common.SysError("load influencer editorial campaigns failed: " + err.Error())
	}
	editorialByTemplate := map[string]int{}
	for _, camp := range editorialCampaigns {
		if existing, ok := editorialByTemplate[camp.TemplateID]; !ok || camp.Priority > existing {
			editorialByTemplate[camp.TemplateID] = camp.Priority
		}
	}

	seenCatalog := map[string]bool{}
	availableCats := map[string]bool{}
	candidates := make([]influencer.FeedCandidate, 0, len(snapshot.Presets)+len(snapshot.Community))
	itemByID := map[string]InfluencerExploreItem{}
	var totalImps, totalSubs int64

	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			if !isClientRenderableMotionTemplate(item) || seenCatalog[item.ID] {
				continue
			}
			seenCatalog[item.ID] = true
			itemByID[item.ID] = item
			dur := resolveExploreItemDurationInt(item)
			w, h := 0, 0
			metaJSON := ""
			if item.VideoMetadata != nil {
				w = item.VideoMetadata.Width
				h = item.VideoMetadata.Height
				if rawMeta, mErr := common.Marshal(item.VideoMetadata); mErr == nil {
					metaJSON = string(rawMeta)
				}
			}

			var cand influencer.FeedCandidate
			if feat, ok := featureMap[item.ID]; ok {
				cand = influencer.FeedCandidate{
					ID:                     item.ID,
					Title:                  item.Title,
					Description:            item.Description,
					Prompt:                 item.Prompt,
					Mode:                   item.Mode,
					VideoURL:               item.VideoURL,
					ThumbPath:              item.ThumbPath,
					ThumbKey:               item.ThumbKey,
					DurationSec:            dur,
					Category:               feat.Category,
					Tags:                   model.DecodeStringSliceJSON(feat.TagsJSON),
					ActionTypes:            model.DecodeStringSliceJSON(feat.ActionTypesJSON),
					AestheticStyles:        model.DecodeStringSliceJSON(feat.AestheticStylesJSON),
					OutfitTags:             model.DecodeStringSliceJSON(feat.OutfitTagsJSON),
					SceneTags:              model.DecodeStringSliceJSON(feat.SceneTagsJSON),
					UseCases:               model.DecodeStringSliceJSON(feat.UseCasesJSON),
					Framing:                feat.Framing,
					MotionIntensity:        feat.MotionIntensity,
					DurationBucket:         feat.DurationBucket,
					IsFemaleSolo:           feat.IsFemaleSolo,
					RemakeFeasibility:      feat.RemakeFeasibility,
					SourceCreatorKey:       feat.SourceCreatorKey,
					PoolStage:              feat.PoolStage,
					ColdStartScopeType:     feat.ColdStartScopeType,
					ColdStartTargetUserIDs: model.DecodeIntSliceJSON(feat.ColdStartTargetUsersJSON),
					ColdStartTargetTags:    model.DecodeStringSliceJSON(feat.ColdStartTargetTagsJSON),
					BayesianCVR:            feat.BayesianCVR,
					Impressions7d:          feat.Impressions7d,
					RemakeSubmits7d:        feat.RemakeSubmits7d,
					CreatedAt:              feat.CreatedAt,
					UpdatedAt:              feat.UpdatedAt,
					VideoMetaJSON:          metaJSON,
				}
				totalImps += feat.Impressions7d
				totalSubs += feat.RemakeSubmits7d
			} else {
				inf := influencer.InferExploreFeatureMetadata(item.Category, item.Tags, dur, w, h)
				cand = influencer.FeedCandidate{
					ID:                item.ID,
					Title:             item.Title,
					Description:       item.Description,
					Prompt:            item.Prompt,
					Mode:              item.Mode,
					VideoURL:          item.VideoURL,
					ThumbPath:         item.ThumbPath,
					ThumbKey:          item.ThumbKey,
					DurationSec:       dur,
					Category:          inf.Category,
					Tags:              influencer.NormalizeExploreTags(item.Tags),
					ActionTypes:       inf.ActionTypes,
					AestheticStyles:   inf.AestheticStyles,
					OutfitTags:        inf.OutfitTags,
					SceneTags:         inf.SceneTags,
					UseCases:          inf.UseCases,
					Framing:           inf.Framing,
					MotionIntensity:   inf.MotionIntensity,
					DurationBucket:    inf.DurationBucket,
					IsFemaleSolo:      inf.IsFemaleSolo,
					RemakeFeasibility: inf.RemakeFeasibility,
					PoolStage:         influencer.PoolStageActive,
					BayesianCVR:       influencer.DefaultBayesianBaseP0,
					CreatedAt:         nowSec,
					VideoMetaJSON:     metaJSON,
				}
			}
			if prio, isEd := editorialByTemplate[item.ID]; isEd {
				cand.IsEditorial = true
				cand.EditorialPriority = prio
			}
			if cand.Category != "" {
				cand.Category = influencer.NormalizeHomeFeedCategory(cand.Category, cand.ActionTypes)
			}
			if cand.IsFemaleSolo && cand.PoolStage != influencer.PoolStageDemoted && cand.Category != "" {
				availableCats[cand.Category] = true
			}
			candidates = append(candidates, cand)
		}
	}

	baselineCVR := influencer.DefaultBayesianBaseP0
	if totalImps >= 100 && totalSubs > 0 {
		baselineCVR = float64(totalSubs) / float64(totalImps)
	}

	assemblyInput := influencer.FeedAssemblyInput{
		UserID:                   userID,
		IsGuest:                  userID <= 0,
		Category:                 category,
		PageSize:                 pageSize,
		SeenIDs:                  seenIDs,
		SessionSignals:           sessionSignals,
		Candidates:               candidates,
		BaselineCVR:              baselineCVR,
		EditorialMaxPerPage:      resolveInfluencerFeedEnvInt("INFLUENCER_REC_EDITORIAL_MAX_PER_PAGE", influencer.DefaultEditorialMaxPage),
		EditorialMatureTargetPct: resolveInfluencerFeedEnvInt("INFLUENCER_REC_EDITORIAL_MATURE_PCT", 10),
		Now:                      now,
	}

	var profile *model.InfluencerUserProfile
	if userID > 0 {
		loaded, pErr := model.GetOrInitInfluencerUserProfile(ctx, userID)
		if pErr != nil {
			common.SysError("load influencer user profile failed: " + pErr.Error())
		} else if loaded != nil {
			profile = loaded
			assemblyInput.CreatorRole = profile.CreatorRole
			assemblyInput.CreatorTrack = profile.CreatorTrack
			assemblyInput.BodyPresetID = profile.BodyPresetID
			assemblyInput.DetectedFraming = influencer.NormalizeTemplateFraming(profile.DetectedFraming)
			assemblyInput.OnboardingTags = model.DecodeStringSliceJSON(profile.OnboardingTagsJSON)
			assemblyInput.InferredStyleTags = influencer.NormalizeInferredStyleTags(model.DecodeStringSliceJSON(profile.InferredStyleTagsJSON))
			assemblyInput.CombinedTagWeights = buildCombinedTagWeights(profile, now)
			assemblyInput.ImportTagBoost = model.DecodeFloatMapJSON(profile.ImportTagBoostJSON)
			assemblyInput.StylingPrefTags = model.DecodeStringSliceJSON(profile.StylingPrefTagsJSON)
			assemblyInput.DislikedTemplateIDs = parseDislikedTemplatesActive(profile.DislikedTemplatesJSON, nowSec)
			assemblyInput.DislikedTags = parseDislikedTagsActive(profile.DislikedTagsJSON)
			assemblyInput.PendingPushbackIDs = model.DecodeStringSliceJSON(profile.PendingPushbackJSON)
			assemblyInput.TotalRemakeSubmits = profile.TotalRemakeSubmits
			assemblyInput.ActiveInteractions30d = profile.ActiveInteractions30d
		}
		if favs, fErr := model.ListInfluencerUserFavorites(ctx, userID, poolSurface, influencer.DefaultFavoriteLimit); fErr == nil {
			favMap := make(map[string]bool, len(favs))
			for _, f := range favs {
				favMap[f.TemplateID] = true
			}
			assemblyInput.FavoriteTemplateIDs = favMap
		} else {
			common.SysError("load influencer user favorites failed: " + fErr.Error())
		}
		if remade, rErr := model.ListUserRemadeTemplateIDs7d(ctx, userID, nowSec); rErr == nil {
			assemblyInput.Remade7dTemplateIDs = remade
		} else {
			common.SysError("load influencer remade templates 7d failed: " + rErr.Error())
		}
		if fatigued, gErr := model.ListUserFatiguedTemplateIDs72h(ctx, userID, nowSec); gErr == nil {
			assemblyInput.Fatigued72hTemplateIDs = fatigued
		} else {
			common.SysError("load influencer fatigued templates 72h failed: " + gErr.Error())
		}
		if exhausted, eErr := model.GetExhaustedEditorialTemplateIDs(ctx, userID, poolSurface, resolveInfluencerFeedEnvInt("INFLUENCER_REC_EDITORIAL_MAX_UNCLICKED", influencer.DefaultEditorialMaxUnck)); eErr == nil {
			assemblyInput.ExhaustedEditorialIDs = exhausted
		} else {
			common.SysError("load exhausted editorial templates failed: " + eErr.Error())
		}
		assemblyInput.IdentityKind = inferUserIdentityKind(ctx, userID)
	}

	if qBody := influencer.NormalizeFemaleBodyPresetID(c.Query("body_preset_id")); qBody != "" {
		assemblyInput.BodyPresetID = qBody
	}
	if qKind := influencer.NormalizeIdentityKind(c.Query("identity_kind")); qKind != "" {
		assemblyInput.IdentityKind = qKind
	}

	result := influencer.AssembleExploreFeedPage(assemblyInput)
	recTraceID := newOpaqueRecID("rec")

	// Update only pending_pushback_json so UpdatedAt and decayed tag weights remain untouched.
	if profile != nil && len(result.ConsumedPushbackIDs) > 0 {
		remaining := make([]string, 0)
		for _, id := range model.DecodeStringSliceJSON(profile.PendingPushbackJSON) {
			if !slices.Contains(result.ConsumedPushbackIDs, id) {
				remaining = append(remaining, id)
			}
		}
		if err := model.UpdateInfluencerUserPushback(ctx, userID, remaining); err != nil {
			common.SysError("consume pending pushback ids failed: " + err.Error())
		}
	}

	items := make([]InfluencerExploreItem, 0, len(result.Items))
	attributions := make([]model.InfluencerRecAttribution, 0, len(result.Items))
	nextSeen := make([]string, 0, len(seenIDs)+len(result.Items))
	for id := range seenIDs {
		nextSeen = append(nextSeen, id)
	}

	for idx, entry := range result.Items {
		src := itemByID[entry.Candidate.ID]
		firstAction := ""
		if len(entry.Candidate.ActionTypes) > 0 {
			firstAction = entry.Candidate.ActionTypes[0]
		}
		firstAesthetic := ""
		if len(entry.Candidate.AestheticStyles) > 0 {
			firstAesthetic = entry.Candidate.AestheticStyles[0]
		}
		src.ActionType = firstAction
		src.AestheticStyle = firstAesthetic
		src.Framing = entry.Candidate.Framing
		src.UseCases = entry.Candidate.UseCases
		src.RecTraceID = recTraceID
		src.Category = entry.Candidate.Category
		src.PoolStage = entry.Candidate.PoolStage
		src.SourceChannel = entry.SourceChannel
		items = append(items, src)
		nextSeen = append(nextSeen, src.ID)
		if userID > 0 {
			attributions = append(attributions, model.InfluencerRecAttribution{
				RecTraceID:    recTraceID,
				TemplateID:    src.ID,
				UserID:        userID,
				Surface:       surface,
				SourceChannel: entry.SourceChannel,
				Position:      idx,
				CreatedAt:     nowSec,
			})
		}
	}

	if len(attributions) > 0 {
		if err := model.RecordInfluencerRecAttributions(ctx, attributions); err != nil {
			common.SysError("record influencer rec attributions failed: " + err.Error())
		}
	}

	var nextCursor any = nil
	hasMore := result.HasMore && len(items) > 0
	if hasMore {
		nextCursor = saveInfluencerFeedCursor(influencerFeedCursorState{
			UserID:    userID,
			Surface:   surface,
			SessionID: sessionID,
			Category:  category,
			SeenIDs:   nextSeen,
		})
	}

	hero := snapshot.Hero
	if hero == nil {
		hero = []string{}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"version":      snapshot.Version,
			"surface":      surface,
			"feed_mode":    result.FeedMode,
			"rec_trace_id": recTraceID,
			"updated_at":   snapshot.UpdatedAt,
			"hero":         hero,
			"categories":   buildFeedCategoriesResponse(availableCats),
			"items":        items,
			"next_cursor":  nextCursor,
			"has_more":     hasMore,
		},
	})
}

type influencerPreferencesDTO struct {
	CreatorRole       *string  `json:"creator_role"`
	CreatorTrack      *string  `json:"creator_track,omitempty"`
	StyleTags         []string `json:"style_tags"`
	InferredStyleTags []string `json:"inferred_style_tags,omitempty"`
	DetectedFraming   *string  `json:"detected_framing,omitempty"`
	BodyPresetID      *string  `json:"body_preset_id"`
	OnboardingStatus  string   `json:"onboarding_status"`
	UpdatedAt         string   `json:"updated_at"`
}

func formatPreferencesDTO(p *model.InfluencerUserProfile) influencerPreferencesDTO {
	var role *string
	if r := influencer.NormalizeCreatorRole(p.CreatorRole); r != "" {
		role = &r
	}
	var track *string
	if t := influencer.NormalizeCreatorTrack(p.CreatorTrack); t != "" {
		track = &t
	}
	var framing *string
	if f := influencer.NormalizeTemplateFraming(p.DetectedFraming); f != "" {
		framing = &f
	}
	var body *string
	if b := influencer.NormalizeFemaleBodyPresetID(p.BodyPresetID); b != "" {
		body = &b
	}
	tags := influencer.NormalizeAestheticStyleTags(model.DecodeStringSliceJSON(p.OnboardingTagsJSON))
	if tags == nil {
		tags = []string{}
	}
	inferredTags := influencer.NormalizeInferredStyleTags(model.DecodeStringSliceJSON(p.InferredStyleTagsJSON))
	updated := p.UpdatedAt
	if updated <= 0 {
		updated = time.Now().Unix()
	}
	return influencerPreferencesDTO{
		CreatorRole:       role,
		CreatorTrack:      track,
		StyleTags:         tags,
		InferredStyleTags: inferredTags,
		DetectedFraming:   framing,
		BodyPresetID:      body,
		OnboardingStatus:  influencer.NormalizeOnboardingStatus(p.OnboardingStatus),
		UpdatedAt:         time.Unix(updated, 0).UTC().Format(time.RFC3339),
	}
}

// GetInfluencerProfilePreferences handles GET /api/influencer/v1/profile/preferences.
func GetInfluencerProfilePreferences(c *gin.Context) {
	userID := c.GetInt("id")
	profile, err := model.GetOrInitInfluencerUserProfile(c.Request.Context(), userID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "preferences_read_failed", "failed to load preferences")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": formatPreferencesDTO(profile)})
}

// PutInfluencerProfilePreferences handles PUT /api/influencer/v1/profile/preferences.
func PutInfluencerProfilePreferences(c *gin.Context) {
	userID := c.GetInt("id")
	var req struct {
		CreatorRole       *string   `json:"creator_role"`
		CreatorTrack      *string   `json:"creator_track"`
		StyleTags         []string  `json:"style_tags"`
		InferredStyleTags *[]string `json:"inferred_style_tags"`
		DetectedFraming   *string   `json:"detected_framing"`
		BodyPresetID      *string   `json:"body_preset_id"`
		OnboardingStatus  string    `json:"onboarding_status"`
		UpdatedAt         string    `json:"updated_at"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	nowSec := time.Now().Unix()
	cleanStyles := influencer.NormalizeAestheticStyleTags(req.StyleTags)
	nextStatus := influencer.NormalizeOnboardingStatus(req.OnboardingStatus)

	var saved influencerPreferencesDTO
	err := model.MutateInfluencerUserProfile(c.Request.Context(), userID, func(profile *model.InfluencerUserProfile) error {
		if req.CreatorTrack != nil {
			profile.CreatorTrack = influencer.NormalizeCreatorTrack(*req.CreatorTrack)
		} else if req.CreatorRole == nil {
			profile.CreatorTrack = ""
		} else if profile.CreatorTrack != "" {
			normRole := influencer.NormalizeCreatorRole(*req.CreatorRole)
			if influencer.ToGatewayCreatorRole(profile.CreatorTrack) != normRole {
				profile.CreatorTrack = ""
			}
		}
		if req.CreatorRole != nil {
			profile.CreatorRole = influencer.NormalizeCreatorRole(*req.CreatorRole)
			if profile.CreatorRole == "" && profile.CreatorTrack != "" {
				profile.CreatorRole = influencer.ToGatewayCreatorRole(profile.CreatorTrack)
			}
		} else if profile.CreatorTrack != "" {
			profile.CreatorRole = influencer.ToGatewayCreatorRole(profile.CreatorTrack)
		} else {
			profile.CreatorRole = ""
		}
		if req.BodyPresetID != nil {
			profile.BodyPresetID = influencer.NormalizeFemaleBodyPresetID(*req.BodyPresetID)
		} else {
			profile.BodyPresetID = ""
		}
		if req.InferredStyleTags != nil {
			cleanInferred := influencer.NormalizeInferredStyleTags(*req.InferredStyleTags)
			profile.InferredStyleTagsJSON = model.EncodeStringSliceJSON(cleanInferred)
		}
		if req.DetectedFraming != nil {
			profile.DetectedFraming = influencer.NormalizeTemplateFraming(*req.DetectedFraming)
		}
		firstCompletion := profile.OnboardingCompletedAt == 0 && len(cleanStyles) > 0 && nextStatus == influencer.OnboardingStatusCompleted
		profile.OnboardingTagsJSON = model.EncodeStringSliceJSON(cleanStyles)
		profile.OnboardingStatus = nextStatus

		shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
		longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
		decayProfileTagWeightsInPlace(profile, shortW, longW, nowSec)
		// Grant +6 onboarding_prior strictly once on initial onboarding completion to prevent repeat farming.
		if firstCompletion {
			profile.OnboardingCompletedAt = nowSec
			for _, st := range cleanStyles {
				shortW[st] += influencer.FeedEventWeight("onboarding_prior")
				longW[st] += influencer.FeedEventWeight("onboarding_prior")
			}
		} else if profile.OnboardingStatus == influencer.OnboardingStatusCompleted && profile.OnboardingCompletedAt == 0 {
			profile.OnboardingCompletedAt = nowSec
		}
		profile.ShortTagWeightsJSON = model.EncodeFloatMapJSON(shortW)
		profile.LongTagWeightsJSON = model.EncodeFloatMapJSON(longW)
		saved = formatPreferencesDTO(profile)
		return nil
	})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "preferences_save_failed", "failed to save preferences")
		return
	}
	saved.UpdatedAt = time.Unix(nowSec, 0).UTC().Format(time.RFC3339)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": saved})
}

func influencerScreenshotDailyLimit() int {
	return max(1, common.GetEnvOrDefault("INFLUENCER_SCREENSHOT_DAILY_LIMIT", 5))
}

func influencerScreenshotGlobalDailyLimit() int {
	return max(1, common.GetEnvOrDefault("INFLUENCER_SCREENSHOT_GLOBAL_DAILY_LIMIT", 50))
}

// PostInfluencerAnalyzeScreenshot handles POST /api/influencer/v1/profile/analyze-screenshot.
func PostInfluencerAnalyzeScreenshot(c *gin.Context) {
	var req struct {
		ImageURL     string  `json:"image_url"`
		CreatorRole  *string `json:"creator_role"`
		CreatorTrack *string `json:"creator_track"`
		Surface      string  `json:"surface"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	imageURL := strings.TrimSpace(req.ImageURL)
	if imageURL == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "image_url is required")
		return
	}
	if _, ok := parseInfluencerExploreSurface(req.Surface, false); strings.TrimSpace(req.Surface) != "" && !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	userID := c.GetInt("id")
	if _, err := service.ResolveInfluencerImageSourceExpiry(c.Request.Context(), userID, imageURL); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
		return
	}
	// fork: free-tool daily anti-abuse caps (per-user and platform-wide).
	now := time.Now()
	day := tiktokToolDay(now)
	userKey := "influencer:screenshot:user:" + strconv.Itoa(userID) + ":" + day
	globalKey := "influencer:screenshot:global:" + day
	userUsed, err := tiktokToolCounters.get(c.Request.Context(), userKey)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "screenshot_analysis_unavailable", "screenshot analysis is temporarily unavailable")
		return
	}
	globalUsed, err := tiktokToolCounters.get(c.Request.Context(), globalKey)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "screenshot_analysis_unavailable", "screenshot analysis is temporarily unavailable")
		return
	}
	if userUsed >= int64(influencerScreenshotDailyLimit()) || globalUsed >= int64(influencerScreenshotGlobalDailyLimit()) {
		c.Header("Retry-After", strconv.Itoa(int(tiktokToolSecondsToMidnight(now).Seconds())))
		influencerError(c, http.StatusTooManyRequests, "screenshot_analysis_limit", "今天的截图分析次数已用完，请明天再试")
		return
	}
	normTrack := ""
	if req.CreatorTrack != nil {
		normTrack = influencer.NormalizeCreatorTrack(*req.CreatorTrack)
	}
	normRole := ""
	if req.CreatorRole != nil {
		normRole = influencer.NormalizeCreatorRole(*req.CreatorRole)
	}
	if normRole == "" && normTrack != "" {
		normRole = influencer.ToGatewayCreatorRole(normTrack)
	}
	result, err := service.InfluencerAnalyzeScreenshot(c.Request.Context(), service.InfluencerScreenshotAnalysisInput{
		ImageURL:     imageURL,
		CreatorRole:  normRole,
		CreatorTrack: normTrack,
	})
	if err != nil {
		common.SysError("analyze profile screenshot failed: " + err.Error())
		influencerError(c, http.StatusServiceUnavailable, "screenshot_analysis_unavailable", "screenshot analysis is temporarily unavailable")
		return
	}
	ttl := tiktokToolSecondsToMidnight(now)
	if _, incrErr := tiktokToolCounters.incr(c.Request.Context(), userKey, ttl); incrErr != nil {
		common.SysError("screenshot analyze user counter error: " + incrErr.Error())
	}
	if _, incrErr := tiktokToolCounters.incr(c.Request.Context(), globalKey, ttl); incrErr != nil {
		common.SysError("screenshot analyze global counter error: " + incrErr.Error())
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": result})
}

func resolveTemplateTagsForSurface(ctx context.Context, surface, templateID string) []string {
	featureMap, err := model.ListInfluencerTemplateFeatures(ctx, surface)
	if err == nil {
		if feat, ok := featureMap[templateID]; ok {
			combined := make([]string, 0)
			combined = append(combined, model.DecodeStringSliceJSON(feat.AestheticStylesJSON)...)
			combined = append(combined, model.DecodeStringSliceJSON(feat.ActionTypesJSON)...)
			combined = append(combined, model.DecodeStringSliceJSON(feat.TagsJSON)...)
			return influencer.NormalizeExploreTags(combined)
		}
	}
	return nil
}

// GetInfluencerExploreFavorites handles GET /api/influencer/v1/explore/favorites?surface=app|web.
func GetInfluencerExploreFavorites(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.DefaultQuery("surface", influencerExploreSurfaceApp), true)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	poolSurface := resolveSharedInfluencerExplorePool(surface)
	userID := c.GetInt("id")
	ctx := c.Request.Context()
	favs, err := model.ListInfluencerUserFavorites(ctx, userID, poolSurface, influencer.DefaultFavoriteLimit)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "favorites_read_failed", "failed to load favorites")
		return
	}
	if len(favs) == 0 {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": []gin.H{}}})
		return
	}

	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}
	snapshot, _, sErr := loadInfluencerExploreSnapshot(ctx, driver, poolSurface)
	if sErr != nil {
		common.SysError("load influencer explore favorites manifest failed (" + poolSurface + "): " + sErr.Error())
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "failed to read explore catalog")
		return
	}
	itemByID := map[string]InfluencerExploreItem{}
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			itemByID[item.ID] = item
		}
	}
	features, _ := model.ListInfluencerTemplateFeatures(ctx, poolSurface)

	out := make([]gin.H, 0, len(favs))
	for _, fav := range favs {
		src, exists := itemByID[fav.TemplateID]
		if !exists {
			continue
		}
		entry := gin.H{
			"id":          src.ID,
			"title":       src.Title,
			"mode":        src.Mode,
			"videoUrl":    src.VideoURL,
			"thumbPath":   src.ThumbPath,
			"durationSec": resolveExploreItemDurationInt(src),
			"saved_at":    fav.SavedAt,
		}
		if src.Category != "" {
			entry["category"] = src.Category
		}
		if len(src.Tags) > 0 {
			entry["tags"] = src.Tags
		}
		if src.VideoMetadata != nil {
			entry["videoMetadata"] = src.VideoMetadata
		}
		if feat, hasFeat := features[fav.TemplateID]; hasFeat {
			if acts := model.DecodeStringSliceJSON(feat.ActionTypesJSON); len(acts) > 0 {
				entry["actionType"] = acts[0]
			}
			if aesthetics := model.DecodeStringSliceJSON(feat.AestheticStylesJSON); len(aesthetics) > 0 {
				entry["aestheticStyle"] = aesthetics[0]
			}
			if ucs := model.DecodeStringSliceJSON(feat.UseCasesJSON); len(ucs) > 0 {
				entry["useCases"] = ucs
			}
			if feat.Framing != "" {
				entry["framing"] = feat.Framing
			}
		}
		out = append(out, entry)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": out}})
}

// PutInfluencerExploreFavorite handles PUT /api/influencer/v1/explore/favorites/:templateId.
func PutInfluencerExploreFavorite(c *gin.Context) {
	templateID := strings.TrimSpace(c.Param("templateId"))
	if !influencerExploreItemIDPattern.MatchString(templateID) || len(templateID) > influencerFeedMaxTemplateIDLen {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid templateId")
		return
	}
	var body struct {
		Surface string `json:"surface"`
	}
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := common.DecodeJson(c.Request.Body, &body); err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
			return
		}
	}
	rawSurface := body.Surface
	if strings.TrimSpace(rawSurface) == "" {
		rawSurface = c.DefaultQuery("surface", influencerExploreSurfaceApp)
	}
	surface, ok := parseInfluencerExploreSurface(rawSurface, true)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	poolSurface := resolveSharedInfluencerExplorePool(surface)
	userID := c.GetInt("id")
	ctx := c.Request.Context()
	existing, err := model.ListInfluencerUserFavorites(ctx, userID, poolSurface, influencer.DefaultFavoriteLimit)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "favorite_save_failed", "failed to check favorites limit")
		return
	}
	alreadySaved := false
	for _, f := range existing {
		if f.TemplateID == templateID {
			alreadySaved = true
			break
		}
	}
	if !alreadySaved && len(existing) >= influencer.DefaultFavoriteLimit {
		influencerError(c, http.StatusBadRequest, "favorite_limit_reached", "favorites limit of 200 reached")
		return
	}

	tags := resolveTemplateTagsForSurface(ctx, poolSurface, templateID)
	created, err := model.UpsertInfluencerUserFavorite(ctx, userID, poolSurface, templateID, tags, time.Now().UnixMilli())
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "favorite_save_failed", "failed to save favorite")
		return
	}
	if created && len(tags) > 0 {
		nowSec := time.Now().Unix()
		if mErr := model.MutateInfluencerUserProfile(ctx, userID, func(profile *model.InfluencerUserProfile) error {
			shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
			longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
			decayProfileTagWeightsInPlace(profile, shortW, longW, nowSec)
			w := influencer.FeedEventWeight("template_favorite")
			for _, t := range tags {
				shortW[t] += w
				longW[t] += w
			}
			profile.ShortTagWeightsJSON = model.EncodeFloatMapJSON(shortW)
			profile.LongTagWeightsJSON = model.EncodeFloatMapJSON(longW)
			return nil
		}); mErr != nil {
			common.SysError("credit favorite tag weights failed: " + mErr.Error())
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"template_id": templateID, "favorited": true}})
}

// DeleteInfluencerExploreFavorite handles DELETE /api/influencer/v1/explore/favorites/:templateId?surface=app|web.
func DeleteInfluencerExploreFavorite(c *gin.Context) {
	templateID := strings.TrimSpace(c.Param("templateId"))
	if !influencerExploreItemIDPattern.MatchString(templateID) || len(templateID) > influencerFeedMaxTemplateIDLen {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid templateId")
		return
	}
	surface, ok := parseInfluencerExploreSurface(c.DefaultQuery("surface", influencerExploreSurfaceApp), true)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	poolSurface := resolveSharedInfluencerExplorePool(surface)
	userID := c.GetInt("id")
	ctx := c.Request.Context()
	deleted, snapshotTags, err := model.DeleteInfluencerUserFavorite(ctx, userID, poolSurface, templateID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "favorite_delete_failed", "failed to remove favorite")
		return
	}
	if deleted && len(snapshotTags) > 0 {
		nowSec := time.Now().Unix()
		if mErr := model.MutateInfluencerUserProfile(ctx, userID, func(profile *model.InfluencerUserProfile) error {
			shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
			longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
			decayProfileTagWeightsInPlace(profile, shortW, longW, nowSec)
			w := influencer.FeedEventWeight("template_favorite")
			for _, t := range snapshotTags {
				shortW[t] = max(0.0, shortW[t]-w)
				longW[t] = max(0.0, longW[t]-w)
			}
			profile.ShortTagWeightsJSON = model.EncodeFloatMapJSON(shortW)
			profile.LongTagWeightsJSON = model.EncodeFloatMapJSON(longW)
			return nil
		}); mErr != nil {
			common.SysError("rollback favorite tag weights failed: " + mErr.Error())
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"template_id": templateID, "favorited": false}})
}

func clampClientEventTimestamp(tsMs, nowSec int64) int64 {
	if tsMs <= 0 {
		return nowSec
	}
	sec := tsMs / 1000
	if sec < nowSec-influencerEventMaxPastSkewSec {
		return nowSec - influencerEventMaxPastSkewSec
	}
	if sec > nowSec+influencerEventMaxFutureSkewSec {
		return nowSec + influencerEventMaxFutureSkewSec
	}
	return sec
}

// PostInfluencerFeedEventsBatch handles POST /api/influencer/v1/events/batch.
func PostInfluencerFeedEventsBatch(c *gin.Context) {
	if strings.TrimSpace(c.GetHeader("X-Telemetry-Opt-Out")) == "1" {
		c.Status(http.StatusNoContent)
		return
	}
	var req struct {
		Surface   string `json:"surface"`
		SessionID string `json:"session_id"`
		Events    []struct {
			EventID    string   `json:"event_id"`
			EventType  string   `json:"event_type"`
			TsMs       int64    `json:"ts_ms"`
			TemplateID string   `json:"template_id"`
			RecTraceID string   `json:"rec_trace_id"`
			Category   string   `json:"category"`
			Tags       []string `json:"tags"`
			Position   int      `json:"position"`
			WatchMs    int64    `json:"watch_ms"`
			DurationMs int64    `json:"duration_ms"`
			LoopCount  int      `json:"loop_count"`
		} `json:"events"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	if len(req.Events) > influencer.MaxFeedEventBatchSize {
		influencerError(c, http.StatusBadRequest, "invalid_request", "events batch exceeds limit of 30")
		return
	}
	if len(req.Events) == 0 {
		c.Status(http.StatusNoContent)
		return
	}
	defaultSurface := influencerExploreSurfaceApp
	if strings.TrimSpace(req.Surface) != "" {
		parsedSurf, ok := parseInfluencerExploreSurface(req.Surface, false)
		if !ok {
			influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
			return
		}
		defaultSurface = parsedSurf
	}

	userID := c.GetInt("id")
	ctx := c.Request.Context()
	now := time.Now()
	nowSec := now.Unix()
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" || len(sessionID) > influencerFeedMaxSessionIDLen {
		sessionID = newOpaqueRecID("ses")
	}

	rows := make([]model.InfluencerFeedEvent, 0, len(req.Events))

	for _, ev := range req.Events {
		eventID := strings.TrimSpace(ev.EventID)
		eventType := strings.TrimSpace(ev.EventType)
		if eventID == "" || len(eventID) > 128 || !influencer.IsValidFeedEventType(eventType) {
			continue
		}
		tplID := strings.TrimSpace(ev.TemplateID)
		traceID := strings.TrimSpace(ev.RecTraceID)
		cat := strings.ToLower(strings.TrimSpace(ev.Category))
		if len(tplID) > influencerFeedMaxTemplateIDLen || len(traceID) > influencerFeedMaxTraceLen || len(cat) > influencerFeedMaxCategoryLen {
			continue
		}

		sourceChannel := ""
		evSurface := defaultSurface
		if traceID != "" && tplID != "" {
			if attr, aErr := model.LookupInfluencerRecAttribution(ctx, userID, traceID, tplID); aErr == nil && attr != nil {
				sourceChannel = attr.SourceChannel
				if attr.Surface != "" {
					evSurface = attr.Surface
				}
			}
		}

		row := model.InfluencerFeedEvent{
			EventID:       eventID,
			UserID:        userID,
			Surface:       evSurface,
			SessionID:     sessionID,
			RecTraceID:    traceID,
			TemplateID:    tplID,
			SourceChannel: sourceChannel,
			EventType:     eventType,
			Category:      cat,
			TagsJSON:      model.EncodeStringSliceJSON(influencer.NormalizeExploreTags(ev.Tags)),
			Position:      max(0, ev.Position),
			WatchMs:       max(int64(0), ev.WatchMs),
			DurationMs:    max(int64(0), ev.DurationMs),
			LoopCount:     max(0, ev.LoopCount),
			CreatedAt:     clampClientEventTimestamp(ev.TsMs, nowSec),
		}
		rows = append(rows, row)
	}

	inserted, err := model.RecordInfluencerFeedEventsBatch(ctx, rows)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "events_save_failed", "failed to record events")
		return
	}
	if len(inserted) == 0 {
		c.Status(http.StatusNoContent)
		return
	}

	// Atomically claim the first editorial impression per (user_id, rec_trace_id, template_id) outside any transaction.
	seenTraceEdImp := map[string]bool{}
	for _, edRow := range inserted {
		if edRow.SourceChannel != influencer.SourceChannelEditorial || edRow.EventType != "template_impression" || edRow.TemplateID == "" || edRow.RecTraceID == "" {
			continue
		}
		dedupeKey := edRow.RecTraceID + ":" + edRow.TemplateID
		if seenTraceEdImp[dedupeKey] {
			continue
		}
		seenTraceEdImp[dedupeKey] = true
		claimed, cErr := model.ClaimEditorialImpression(ctx, userID, edRow.RecTraceID, edRow.TemplateID)
		if cErr != nil {
			common.SysError("claim editorial impression failed: " + cErr.Error())
			continue
		}
		if !claimed {
			continue
		}
		edPoolSurface := resolveSharedInfluencerExplorePool(edRow.Surface)
		if eErr := model.RecordEditorialExposureEvent(ctx, userID, edPoolSurface, edRow.TemplateID, false); eErr != nil {
			common.SysError("record editorial impression exposure failed: " + eErr.Error())
		}
		if uErr := model.DB.WithContext(ctx).Model(&model.InfluencerEditorialCampaign{}).
			Where("surface = ? AND template_id = ? AND status = ?", edPoolSurface, edRow.TemplateID, "active").
			UpdateColumn("impressions_total", gorm.Expr("impressions_total + ?", 1)).Error; uErr != nil {
			common.SysError("increment editorial impressions_total failed: " + uErr.Error())
		}
	}

	// Lazily load template features per surface and pre-fetch daily category_select counts before
	// entering MutateInfluencerUserProfile so no nested DB queries run inside the profile lock transaction.
	featureMapsBySurface := map[string]map[string]model.InfluencerTemplateFeature{}
	getFeaturesForSurface := func(surface string) map[string]model.InfluencerTemplateFeature {
		if surface == "" {
			surface = influencerExploreSurfaceApp
		}
		surface = resolveSharedInfluencerExplorePool(surface)
		if fm, ok := featureMapsBySurface[surface]; ok {
			return fm
		}
		fm, fErr := model.ListInfluencerTemplateFeatures(ctx, surface)
		if fErr != nil {
			common.SysError("load influencer template features failed (" + surface + "): " + fErr.Error())
			fm = map[string]model.InfluencerTemplateFeature{}
		}
		featureMapsBySurface[surface] = fm
		return fm
	}

	dayStart := model.InfluencerDayStartUTC8(now)
	resolvedTags := make([][]string, len(inserted))
	catSelectKeys := make([][]string, len(inserted))
	batchCatSelectCounts := map[string]int{}
	distinctCatKeys := map[string]bool{}
	for idx, ev := range inserted {
		if ev.EventType == "template_favorite" || ev.EventType == "template_unfavorite" || ev.EventType == "template_impression" {
			continue
		}
		tags := model.DecodeStringSliceJSON(ev.TagsJSON)
		if len(tags) == 0 && ev.TemplateID != "" && ev.EventType != "category_select" {
			if feat, ok := getFeaturesForSurface(ev.Surface)[ev.TemplateID]; ok {
				tags = append(tags, model.DecodeStringSliceJSON(feat.AestheticStylesJSON)...)
				tags = append(tags, model.DecodeStringSliceJSON(feat.ActionTypesJSON)...)
				tags = append(tags, model.DecodeStringSliceJSON(feat.TagsJSON)...)
				tags = influencer.NormalizeExploreTags(tags)
			}
		}
		if ev.EventType == "category_select" && ev.Category != "" && len(tags) == 0 {
			tags = []string{ev.Category}
		}
		resolvedTags[idx] = tags

		if ev.EventType == "category_select" && ev.CreatedAt >= dayStart {
			seenKeys := map[string]bool{}
			keys := make([]string, 0, len(tags)+1)
			if ev.Category != "" {
				seenKeys[ev.Category] = true
				keys = append(keys, ev.Category)
			}
			for _, t := range tags {
				if !seenKeys[t] {
					seenKeys[t] = true
					keys = append(keys, t)
				}
			}
			for _, k := range keys {
				batchCatSelectCounts[k]++
				distinctCatKeys[k] = true
			}
			catSelectKeys[idx] = keys
		}
	}

	catSelectUsed := make(map[string]int, len(distinctCatKeys))
	catSelectFailed := map[string]bool{}
	if len(distinctCatKeys) > 0 {
		keys := make([]string, 0, len(distinctCatKeys))
		for k := range distinctCatKeys {
			keys = append(keys, k)
		}
		counts, cErr := model.CountUserTagCategorySelectsTodayBatch(ctx, userID, keys, now)
		if cErr != nil {
			// Fail closed on cap query error so unverified boosts are never credited.
			common.SysError("count category_select cap batch failed: " + cErr.Error())
			for _, key := range keys {
				catSelectFailed[key] = true
			}
		} else {
			for _, key := range keys {
				catSelectUsed[key] = max(0, counts[key]-batchCatSelectCounts[key])
			}
		}
	}

	if mErr := model.MutateInfluencerUserProfile(ctx, userID, func(profile *model.InfluencerUserProfile) error {
		shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
		longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
		decayProfileTagWeightsInPlace(profile, shortW, longW, nowSec)
		dislikedTpls := model.DecodeInt64MapJSON(profile.DislikedTemplatesJSON)
		dislikedTags := model.DecodeFloatMapJSON(profile.DislikedTagsJSON)

		for idx, ev := range inserted {
			if ev.EventType == "template_favorite" || ev.EventType == "template_unfavorite" || ev.EventType == "template_impression" {
				continue
			}
			if ev.EventType == "dislike_template" && ev.TemplateID != "" {
				dislikedTpls[ev.TemplateID] = nowSec + model.InfluencerDislikeTTLSeconds
			}

			weight := influencer.FeedEventWeight(ev.EventType)
			if weight == 0 {
				profile.ActiveInteractions30d++
				continue
			}

			if ev.EventType == "category_select" {
				// Reject backdated or keyless category_select weighting so clients cannot bypass today's cap.
				if ev.CreatedAt < dayStart || len(catSelectKeys[idx]) == 0 {
					continue
				}
				blocked := false
				for _, key := range catSelectKeys[idx] {
					if catSelectFailed[key] || catSelectUsed[key] >= 2 {
						blocked = true
						break
					}
				}
				if blocked {
					continue
				}
				for _, key := range catSelectKeys[idx] {
					catSelectUsed[key]++
				}
			}
			profile.ActiveInteractions30d++

			for _, tag := range resolvedTags[idx] {
				if ev.EventType == "dislike_tag" {
					dislikedTags[tag] += weight
				}
				shortW[tag] += weight
				if ev.EventType == "work_save" || ev.EventType == "upscale" || ev.EventType == "dislike_tag" || ev.EventType == "dislike_template" {
					longW[tag] += weight
				}
			}
		}

		profile.ShortTagWeightsJSON = model.EncodeFloatMapJSON(shortW)
		profile.LongTagWeightsJSON = model.EncodeFloatMapJSON(longW)
		profile.DislikedTemplatesJSON = model.EncodeInt64MapJSON(dislikedTpls)
		profile.DislikedTagsJSON = model.EncodeFloatMapJSON(dislikedTags)
		return nil
	}); mErr != nil {
		common.SysError("update influencer user profile from events failed: " + mErr.Error())
	}

	// Reset unclicked editorial counts outside the profile transaction to avoid SQLite locks and pool deadlocks.
	type editorialClickKey struct {
		surface    string
		templateID string
	}
	clickedEditorial := map[editorialClickKey]bool{}
	for _, ev := range inserted {
		if ev.SourceChannel == influencer.SourceChannelEditorial && ev.TemplateID != "" {
			if ev.EventType == "template_open" || ev.EventType == "remake_click" {
				clickedEditorial[editorialClickKey{surface: resolveSharedInfluencerExplorePool(ev.Surface), templateID: ev.TemplateID}] = true
			}
		}
	}
	for key := range clickedEditorial {
		if eErr := model.RecordEditorialExposureEvent(ctx, userID, key.surface, key.templateID, true); eErr != nil {
			common.SysError("reset editorial exposure on click failed: " + eErr.Error())
		}
	}

	c.Status(http.StatusNoContent)
}

// recordInfluencerRemakeSubmitAttribution records a server-side remake_submit event once per taskID.
func recordInfluencerRemakeSubmitAttribution(ctx context.Context, userID int, recTraceID, templateID, taskID, fallbackSurface string) {
	if userID <= 0 {
		return
	}
	nowSec := time.Now().Unix()
	sourceChannel := ""
	attrSurface := influencerExploreSurfaceApp
	if fallbackSurface == influencerExploreSurfaceWeb || fallbackSurface == influencerExploreSurfaceApp {
		attrSurface = fallbackSurface
	}
	resolvedTemplateID := strings.TrimSpace(templateID)
	traceID := strings.TrimSpace(recTraceID)
	if len(traceID) > influencerFeedMaxTraceLen {
		traceID = ""
	}
	if len(resolvedTemplateID) > influencerFeedMaxTemplateIDLen {
		resolvedTemplateID = ""
	}
	if traceID != "" && resolvedTemplateID != "" {
		if attr, err := model.LookupInfluencerRecAttribution(ctx, userID, traceID, resolvedTemplateID); err == nil && attr != nil {
			sourceChannel = attr.SourceChannel
			if attr.Surface != "" {
				attrSurface = attr.Surface
			}
		}
	}
	poolSurface := resolveSharedInfluencerExplorePool(attrSurface)
	eventID := "remake_" + strings.TrimSpace(taskID)
	if strings.TrimSpace(taskID) == "" {
		eventID = newOpaqueRecID("remake")
	}
	tags := resolveTemplateTagsForSurface(ctx, poolSurface, resolvedTemplateID)
	inserted, err := model.RecordInfluencerFeedEventsBatch(ctx, []model.InfluencerFeedEvent{{
		EventID:       eventID,
		UserID:        userID,
		Surface:       attrSurface,
		SessionID:     "server",
		RecTraceID:    traceID,
		TemplateID:    resolvedTemplateID,
		SourceChannel: sourceChannel,
		EventType:     "remake_submit",
		TagsJSON:      model.EncodeStringSliceJSON(tags),
		CreatedAt:     nowSec,
	}})
	if err != nil {
		common.SysError("record remake_submit event failed: " + err.Error())
		return
	}
	// Early exit on duplicate taskID to keep conversion counters and weights strictly idempotent.
	if len(inserted) == 0 {
		return
	}

	if sourceChannel == influencer.SourceChannelEditorial && resolvedTemplateID != "" {
		_ = model.DB.WithContext(ctx).Model(&model.InfluencerEditorialCampaign{}).
			Where("surface = ? AND template_id = ? AND status = ?", poolSurface, resolvedTemplateID, "active").
			UpdateColumn("remake_submits_total", gorm.Expr("remake_submits_total + ?", 1)).Error
	}

	if mErr := model.MutateInfluencerUserProfile(ctx, userID, func(profile *model.InfluencerUserProfile) error {
		profile.TotalRemakeSubmits++
		profile.ActiveInteractions30d++
		shortW := model.DecodeFloatMapJSON(profile.ShortTagWeightsJSON)
		longW := model.DecodeFloatMapJSON(profile.LongTagWeightsJSON)
		decayProfileTagWeightsInPlace(profile, shortW, longW, nowSec)
		w := influencer.FeedEventWeight("remake_submit")
		for _, t := range tags {
			shortW[t] += w
			longW[t] += w
		}
		profile.ShortTagWeightsJSON = model.EncodeFloatMapJSON(shortW)
		profile.LongTagWeightsJSON = model.EncodeFloatMapJSON(longW)
		return nil
	}); mErr != nil {
		common.SysError("update profile on remake_submit failed: " + mErr.Error())
	}
}

// AdminListInfluencerEditorialCampaigns handles GET /api/influencer/admin/explore/:surface/editorial.
func AdminListInfluencerEditorialCampaigns(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	rows, err := model.ListAllEditorialCampaigns(c.Request.Context(), surface)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "editorial_read_failed", "failed to list editorial campaigns")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": rows}})
}

// AdminUpsertInfluencerEditorialCampaign handles PUT /api/influencer/admin/explore/:surface/editorial.
func AdminUpsertInfluencerEditorialCampaign(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	var req struct {
		CampaignID string `json:"campaign_id"`
		TemplateID string `json:"template_id"`
		Title      string `json:"title"`
		StartAt    int64  `json:"start_at"`
		EndAt      int64  `json:"end_at"`
		Priority   int    `json:"priority"`
		Status     string `json:"status"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	req.CampaignID = strings.TrimSpace(req.CampaignID)
	req.TemplateID = strings.TrimSpace(req.TemplateID)
	req.Title = strings.TrimSpace(req.Title)
	if req.CampaignID == "" || req.TemplateID == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "campaign_id and template_id are required")
		return
	}
	if len(req.CampaignID) > 64 || len(req.TemplateID) > influencerFeedMaxTemplateIDLen || utf8.RuneCountInString(req.Title) > 128 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "campaign field exceeds maximum length")
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "active"
	}
	if !slices.Contains([]string{"active", "paused", "ended", "auto_paused"}, status) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid status")
		return
	}
	if req.StartAt > 0 && req.EndAt > 0 && req.EndAt < req.StartAt {
		influencerError(c, http.StatusBadRequest, "invalid_request", "end_at must be greater than or equal to start_at")
		return
	}
	camp := &model.InfluencerEditorialCampaign{
		CampaignID: req.CampaignID,
		Surface:    surface,
		TemplateID: req.TemplateID,
		Title:      req.Title,
		StartAt:    req.StartAt,
		EndAt:      req.EndAt,
		Priority:   req.Priority,
		Status:     status,
	}
	if err := model.UpsertInfluencerEditorialCampaign(c.Request.Context(), camp); err != nil {
		if errors.Is(err, model.ErrInfluencerEditorialSurfaceConflict) {
			influencerError(c, http.StatusConflict, "surface_conflict", err.Error())
			return
		}
		influencerError(c, http.StatusInternalServerError, "editorial_save_failed", "failed to save editorial campaign")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": camp})
}

// influencerRecMaintenanceHandler runs hourly Bayesian CVR recomputation, cold-start horse-racing,
// 72h narrow-tag widening, and editorial low-CVR auto-pause checks across app and web surfaces.
type influencerRecMaintenanceHandler struct{}

func (influencerRecMaintenanceHandler) Type() string {
	return model.SystemTaskTypeInfluencerRecMaintenance
}

func (influencerRecMaintenanceHandler) Enabled() bool {
	return common.GetEnvOrDefaultBool("INFLUENCER_REC_MAINTENANCE_ENABLED", true)
}

func (influencerRecMaintenanceHandler) Interval() time.Duration {
	minutes := common.GetEnvOrDefault("INFLUENCER_REC_MAINTENANCE_INTERVAL_MINUTES", 60)
	if minutes < 5 {
		minutes = 60
	}
	return time.Duration(minutes) * time.Minute
}

func (influencerRecMaintenanceHandler) NewPayload() any { return nil }

func (influencerRecMaintenanceHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	nowSec := time.Now().Unix()
	results := make(map[string]model.InfluencerRecMaintenanceSummary, 2)
	for _, surface := range []string{influencerExploreSurfaceApp, influencerExploreSurfaceWeb} {
		opts := model.InfluencerRecMaintenanceOptions{
			Surface:               surface,
			ColdStartTargetImps:   int64(resolveInfluencerFeedEnvInt("INFLUENCER_REC_COLD_START_IMPS", influencer.DefaultColdStartImps)),
			ColdStartWidenSeconds: int64(resolveInfluencerFeedEnvInt("INFLUENCER_REC_COLD_START_WIDEN_HOURS", influencer.DefaultColdStartWidenH)) * 3600,
			EditorialMinImps:      int64(resolveInfluencerFeedEnvInt("INFLUENCER_REC_EDITORIAL_MIN_IMPS", influencer.DefaultEditorialMinImps)),
			AdaptiveColdStart:     common.GetEnvOrDefaultBool("INFLUENCER_REC_COLD_START_ADAPTIVE", true),
		}
		summary, err := model.RunInfluencerRecMaintenancePass(ctx, nowSec, opts)
		if err != nil {
			finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
			return
		}
		results[surface] = summary
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, results, nil)
}
