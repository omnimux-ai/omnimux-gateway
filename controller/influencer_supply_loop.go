package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
)

const (
	importResolveHintRedisPrefix = "influencer:import_resolve_url:"
	importResolveHintTTL         = 48 * time.Hour
	importResolveHintMaxMemItems = 1024
	importResolveHintRedisIO     = 500 * time.Millisecond
)

type importResolveHintEntry struct {
	url       string
	expiresAt time.Time
}

var (
	importResolveHintMu  sync.Mutex
	importResolveHintMem = make(map[string]importResolveHintEntry)
)

// buildEphemeralImportResolveURL returns a sanitized short-lived resolution URL
// for Xiaohongshu imports (short link or explore URL carrying only xsec_token).
// Persistent canonical_url columns remain token-free.
func buildEphemeralImportResolveURL(rawURL string, resolved *research.ResolvedVideo) string {
	if resolved == nil || resolved.Platform != research.PlatformXiaohongshu {
		return ""
	}
	target, err := research.ParseTargetURL(strings.TrimSpace(rawURL))
	if err != nil || target.Platform != research.PlatformXiaohongshu {
		return ""
	}
	if target.IsShort && target.URL != "" {
		return target.URL
	}
	if target.XsecToken == "" {
		return ""
	}
	noteID := strings.TrimSpace(resolved.ID)
	if noteID == "" {
		noteID = strings.TrimSpace(target.VideoID)
	}
	if noteID == "" {
		return ""
	}
	q := url.Values{"xsec_token": {target.XsecToken}}
	return "https://www.xiaohongshu.com/explore/" + url.PathEscape(noteID) + "?" + q.Encode()
}

func storeImportResolveURLHint(mediaFingerprint, resolveURL string) {
	fp := strings.TrimSpace(mediaFingerprint)
	hint := strings.TrimSpace(resolveURL)
	if fp == "" || hint == "" {
		return
	}
	if common.RedisEnabled && common.RDB != nil {
		rctx, cancel := context.WithTimeout(context.Background(), importResolveHintRedisIO)
		defer cancel()
		if err := common.RDB.Set(rctx, importResolveHintRedisPrefix+fp, hint, importResolveHintTTL).Err(); err != nil {
			common.SysLog(common.LogText("store import resolve hint failed: %s", err.Error()))
		}
		return
	}
	now := time.Now()
	importResolveHintMu.Lock()
	defer importResolveHintMu.Unlock()
	for k, v := range importResolveHintMem {
		if !now.Before(v.expiresAt) {
			delete(importResolveHintMem, k)
		}
	}
	if _, exists := importResolveHintMem[fp]; !exists && len(importResolveHintMem) >= importResolveHintMaxMemItems {
		oldestKey := ""
		var oldestExp time.Time
		for k, v := range importResolveHintMem {
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(importResolveHintMem, oldestKey)
		}
	}
	importResolveHintMem[fp] = importResolveHintEntry{
		url:       hint,
		expiresAt: now.Add(importResolveHintTTL),
	}
}

func loadImportResolveURLHint(ctx context.Context, mediaFingerprint string) string {
	fp := strings.TrimSpace(mediaFingerprint)
	if fp == "" {
		return ""
	}
	if common.RedisEnabled && common.RDB != nil {
		rctx, cancel := context.WithTimeout(ctx, importResolveHintRedisIO)
		defer cancel()
		val, err := common.RDB.Get(rctx, importResolveHintRedisPrefix+fp).Result()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(val)
	}
	now := time.Now()
	importResolveHintMu.Lock()
	defer importResolveHintMu.Unlock()
	entry, ok := importResolveHintMem[fp]
	if !ok {
		return ""
	}
	if !now.Before(entry.expiresAt) {
		delete(importResolveHintMem, fp)
		return ""
	}
	return entry.url
}

func deleteImportResolveURLHint(ctx context.Context, mediaFingerprint string) {
	fp := strings.TrimSpace(mediaFingerprint)
	if fp == "" {
		return
	}
	importResolveHintMu.Lock()
	delete(importResolveHintMem, fp)
	importResolveHintMu.Unlock()
	if common.RedisEnabled && common.RDB != nil {
		rctx, cancel := context.WithTimeout(ctx, importResolveHintRedisIO)
		defer cancel()
		if err := common.RDB.Del(rctx, importResolveHintRedisPrefix+fp).Err(); err != nil {
			common.SysLog(common.LogText("delete import resolve hint failed: %s", err.Error()))
		}
	}
}

// MediaFingerprintForCanonicalKey hashes a normalized platform:video_id key into a stable DB fingerprint.
func MediaFingerprintForCanonicalKey(canonicalKey string) string {
	norm := strings.ToLower(strings.TrimSpace(canonicalKey))
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return "fp_" + hex.EncodeToString(sum[:16])
}

func privateAlbumFingerprint(videoURL, taskID string) string {
	basis := strings.TrimSpace(taskID)
	if trimmed := strings.TrimSpace(videoURL); trimmed != "" {
		if parsed, err := url.Parse(trimmed); err == nil {
			basis = strings.ToLower(parsed.Host) + parsed.EscapedPath()
		}
	}
	sum := sha256.Sum256([]byte("private:" + basis))
	return "priv_" + hex.EncodeToString(sum[:16])
}

func allowPrivateAlbumSelfTagging() bool {
	return common.GetEnvOrDefaultBool("ENABLE_PRIVATE_ALBUM_SELF_TAGGING", false)
}

func recordPublicImportLinkFromEvent(ctx context.Context, event *model.ResearchVideoImportEvent) {
	if event == nil || event.Status != model.ResearchEventStatusSucceeded || event.UserID <= 0 || event.CanonicalKey == "" {
		return
	}
	fp := MediaFingerprintForCanonicalKey(event.CanonicalKey)
	if fp == "" {
		return
	}
	creatorHandle := strings.TrimSpace(event.CreatorKeyHandle)
	if creatorHandle == "" {
		creatorHandle = event.AuthorHandle
	}
	row := &model.InfluencerUserImportLink{
		UserID:           event.UserID,
		ImportID:         event.ImportID,
		MediaFingerprint: fp,
		SourceChannel:    influencer.ImportChannelPublicLink,
		Platform:         event.Platform,
		CanonicalURL:     event.CanonicalURL,
		SourceCreatorKey: influencer.NormalizeSourceCreatorKey(event.Platform, creatorHandle),
		Title:            event.Title,
		DurationSec:      max(0, event.DurationSec),
		TelemetryOptOut:  false,
		CreatedAt:        event.CreatedAt,
	}
	if err := model.RecordInfluencerUserImportLink(ctx, row); err != nil {
		common.SysLog(common.LogText("record influencer user import link failed: %s", err.Error()))
	}
}

func recordPrivateRemakeImportLink(ctx context.Context, userID int, taskID, videoURL string, durationSec int) {
	if userID <= 0 || strings.TrimSpace(taskID) == "" || !allowPrivateAlbumSelfTagging() {
		return
	}
	row := &model.InfluencerUserImportLink{
		UserID:            userID,
		ImportID:          "prv_" + strings.TrimSpace(taskID),
		TaskID:            strings.TrimSpace(taskID),
		MediaFingerprint:  privateAlbumFingerprint(videoURL, taskID),
		SourceChannel:     influencer.ImportChannelPrivateRemake,
		Platform:          "private",
		DurationSec:       max(0, durationSec),
		ConvertedToRemake: true,
		TelemetryOptOut:   false,
		CreatedAt:         time.Now().Unix(),
	}
	if err := model.RecordInfluencerUserImportLink(ctx, row); err != nil {
		common.SysLog(common.LogText("record private remake import link failed: %s", err.Error()))
	}
}

func creditClaimedLinksWithAnalysis(ctx context.Context, analysis *model.InfluencerImportVideoAnalysis, nowSec int64, allowPrivate bool, consumedUncached bool) (int, error) {
	claimed, err := model.ClaimUnanalyzedImportLinksForFingerprint(ctx, analysis.MediaFingerprint, nowSec, allowPrivate, consumedUncached)
	if err != nil {
		return 0, err
	}
	if !analysis.IsFemaleSolo {
		return 0, nil
	}
	tags := influencer.ImportTaggingResult{
		IsFemaleSolo:    analysis.IsFemaleSolo,
		ActionTypes:     model.DecodeStringSliceJSON(analysis.ActionTypesJSON),
		AestheticStyles: model.DecodeStringSliceJSON(analysis.AestheticStylesJSON),
		OutfitTags:      model.DecodeStringSliceJSON(analysis.OutfitTagsJSON),
		SceneTags:       model.DecodeStringSliceJSON(analysis.SceneTagsJSON),
	}.AllImportTagStrings()
	credited := 0
	for _, row := range claimed {
		if cErr := model.CreditUserImportTagBoost(ctx, row.UserID, tags, row.ConvertedToRemake, nowSec); cErr != nil {
			common.SysError("credit import_tag_boost failed: " + cErr.Error())
			continue
		}
		credited++
	}
	return credited, nil
}

type influencerPendingL2ItemDTO struct {
	MediaFingerprint string `json:"media_fingerprint"`
	SourceChannel    string `json:"source_channel"`
	Platform         string `json:"platform"`
	CanonicalURL     string `json:"canonical_url,omitempty"`
	ResolveURL       string `json:"resolve_url,omitempty"`
	Title            string `json:"title,omitempty"`
	DurationSec      int    `json:"duration_sec"`
	Converted        bool   `json:"converted_to_remake"`
}

func processImportTaggingBatch(ctx context.Context, now time.Time, dailyLimit int, allowPrivate bool) (cachedCredited int, l1Resolved int, pendingL2 []influencerPendingL2ItemDTO, err error) {
	nowSec := now.Unix()
	cached, uncached, err := model.SamplePendingImportLinksForTagging(ctx, now, dailyLimit, allowPrivate)
	if err != nil {
		return 0, 0, nil, err
	}

	seenCachedFP := map[string]bool{}
	for _, item := range cached {
		if seenCachedFP[item.MediaFingerprint] {
			continue
		}
		seenCachedFP[item.MediaFingerprint] = true
		analysis, aErr := model.GetInfluencerImportVideoAnalysis(ctx, item.MediaFingerprint)
		if aErr != nil || analysis == nil {
			continue
		}
		n, cErr := creditClaimedLinksWithAnalysis(ctx, analysis, nowSec, allowPrivate, false)
		if cErr != nil {
			common.SysError("credit cached import links failed: " + cErr.Error())
			continue
		}
		deleteImportResolveURLHint(ctx, item.MediaFingerprint)
		cachedCredited += n
	}

	pendingL2 = make([]influencerPendingL2ItemDTO, 0)
	for _, item := range uncached {
		l1 := influencer.ClassifyImportVideoL1(item.Title, item.Platform, item.DurationSec)
		if l1.L1Sufficient {
			analysis := &model.InfluencerImportVideoAnalysis{
				MediaFingerprint:    item.MediaFingerprint,
				SourceChannel:       item.SourceChannel,
				Platform:            item.Platform,
				CanonicalURL:        item.CanonicalURL,
				SourceCreatorKey:    item.SourceCreatorKey,
				Title:               item.Title,
				AnalysisStage:       influencer.AnalysisStageL1Text,
				IsFemaleSolo:        l1.IsFemaleSolo,
				ActionTypesJSON:     model.EncodeStringSliceJSON(l1.ActionTypes),
				AestheticStylesJSON: model.EncodeStringSliceJSON(l1.AestheticStyles),
				OutfitTagsJSON:      model.EncodeStringSliceJSON(l1.OutfitTags),
				SceneTagsJSON:       model.EncodeStringSliceJSON(l1.SceneTags),
				UseCasesJSON:        model.EncodeStringSliceJSON(l1.UseCases),
				Framing:             l1.Framing,
				MotionIntensity:     l1.MotionIntensity,
				DurationBucket:      l1.DurationBucket,
				DurationSec:         item.DurationSec,
				RemakeFeasibility:   l1.RemakeFeasibility,
				Confidence:          l1.Confidence,
				AnalyzedAt:          nowSec,
			}
			if uErr := model.UpsertInfluencerImportVideoAnalysis(ctx, analysis); uErr != nil {
				common.SysError("upsert L1 import analysis failed: " + uErr.Error())
				continue
			}
			if _, cErr := creditClaimedLinksWithAnalysis(ctx, analysis, nowSec, allowPrivate, true); cErr != nil {
				common.SysError("credit L1 import links failed: " + cErr.Error())
			}
			deleteImportResolveURLHint(ctx, item.MediaFingerprint)
			l1Resolved++
			continue
		}
		dto := influencerPendingL2ItemDTO{
			MediaFingerprint: item.MediaFingerprint,
			SourceChannel:    item.SourceChannel,
			Platform:         item.Platform,
			DurationSec:      item.DurationSec,
			Converted:        item.ConvertedToRemake,
		}
		if item.SourceChannel == influencer.ImportChannelPublicLink {
			dto.CanonicalURL = item.CanonicalURL
			dto.Title = item.Title
			if hint := loadImportResolveURLHint(ctx, item.MediaFingerprint); hint != "" {
				dto.ResolveURL = hint
			}
		}
		pendingL2 = append(pendingL2, dto)
	}
	return cachedCredited, l1Resolved, pendingL2, nil
}

// AdminListInfluencerPendingL2Imports handles GET /api/influencer/admin/explore/:surface/supply/pending-l2.
func AdminListInfluencerPendingL2Imports(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	limit := 20
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = min(100, parsed)
		}
	}
	dailyLimit := resolveInfluencerFeedEnvInt("INFLUENCER_IMPORT_DAILY_SAMPLE_LIMIT", influencer.DefaultDailyImportSampleLimit)
	cachedCredited, l1Resolved, pendingL2, err := processImportTaggingBatch(c.Request.Context(), time.Now(), dailyLimit, allowPrivateAlbumSelfTagging())
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "supply_read_failed", "failed to sample pending imports")
		return
	}
	if len(pendingL2) > limit {
		pendingL2 = pendingL2[:limit]
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":         surface,
			"cached_credited": cachedCredited,
			"l1_resolved":     l1Resolved,
			"items":           pendingL2,
		},
	})
}

// AdminSubmitInfluencerImportAnalysis handles POST /api/influencer/admin/explore/:surface/supply/analysis.
func AdminSubmitInfluencerImportAnalysis(c *gin.Context) {
	if _, ok := parseInfluencerExploreSurface(c.Param("surface"), false); !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	var req struct {
		MediaFingerprint  string   `json:"media_fingerprint"`
		SourceChannel     string   `json:"source_channel"`
		Platform          string   `json:"platform"`
		AnalysisStage     string   `json:"analysis_stage"`
		IsFemaleSolo      bool     `json:"is_female_solo"`
		ActionTypes       []string `json:"action_types"`
		AestheticStyles   []string `json:"aesthetic_styles"`
		OutfitTags        []string `json:"outfit_tags"`
		SceneTags         []string `json:"scene_tags"`
		UseCases          []string `json:"use_cases"`
		Framing           string   `json:"framing"`
		MotionIntensity   string   `json:"motion_intensity"`
		DurationSec       int      `json:"duration_sec"`
		RemakeFeasibility float64  `json:"remake_feasibility"`
		Confidence        float64  `json:"confidence"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	fp := strings.TrimSpace(req.MediaFingerprint)
	if fp == "" || len(fp) > 128 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid media_fingerprint is required")
		return
	}
	stage := strings.TrimSpace(req.AnalysisStage)
	if stage == "" {
		stage = influencer.AnalysisStageL2VLM
	}
	if stage != influencer.AnalysisStageL1Text && stage != influencer.AnalysisStageL2VLM && stage != influencer.AnalysisStageSkipped {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid analysis_stage")
		return
	}
	norm, nErr := influencer.NormalizeImportTaggingResult(influencer.ImportTaggingResult{
		IsFemaleSolo:      req.IsFemaleSolo,
		ActionTypes:       req.ActionTypes,
		AestheticStyles:   req.AestheticStyles,
		OutfitTags:        req.OutfitTags,
		SceneTags:         req.SceneTags,
		UseCases:          req.UseCases,
		Framing:           req.Framing,
		MotionIntensity:   req.MotionIntensity,
		DurationSec:       req.DurationSec,
		RemakeFeasibility: req.RemakeFeasibility,
		Confidence:        req.Confidence,
	})
	if nErr != nil {
		influencerError(c, http.StatusBadRequest, "invalid_schema", nErr.Error())
		return
	}
	nowSec := time.Now().Unix()
	sourceChannel := strings.TrimSpace(req.SourceChannel)
	if sourceChannel != influencer.ImportChannelPrivateRemake {
		sourceChannel = influencer.ImportChannelPublicLink
	}
	analysis := &model.InfluencerImportVideoAnalysis{
		MediaFingerprint:    fp,
		SourceChannel:       sourceChannel,
		Platform:            strings.ToLower(strings.TrimSpace(req.Platform)),
		AnalysisStage:       stage,
		IsFemaleSolo:        norm.IsFemaleSolo,
		ActionTypesJSON:     model.EncodeStringSliceJSON(norm.ActionTypes),
		AestheticStylesJSON: model.EncodeStringSliceJSON(norm.AestheticStyles),
		OutfitTagsJSON:      model.EncodeStringSliceJSON(norm.OutfitTags),
		SceneTagsJSON:       model.EncodeStringSliceJSON(norm.SceneTags),
		UseCasesJSON:        model.EncodeStringSliceJSON(norm.UseCases),
		Framing:             norm.Framing,
		MotionIntensity:     norm.MotionIntensity,
		DurationBucket:      norm.DurationBucket,
		DurationSec:         norm.DurationSec,
		RemakeFeasibility:   norm.RemakeFeasibility,
		Confidence:          norm.Confidence,
		AnalyzedAt:          nowSec,
	}
	ctx := c.Request.Context()
	if err := model.UpsertInfluencerImportVideoAnalysis(ctx, analysis); err != nil {
		influencerError(c, http.StatusInternalServerError, "analysis_save_failed", "failed to save import analysis")
		return
	}
	deleteImportResolveURLHint(ctx, fp)
	credited, err := creditClaimedLinksWithAnalysis(ctx, analysis, nowSec, allowPrivateAlbumSelfTagging(), stage != influencer.AnalysisStageSkipped)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "analysis_credit_failed", "failed to credit matching imports")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"media_fingerprint": fp,
			"analysis_stage":    stage,
			"is_female_solo":    norm.IsFemaleSolo,
			"credited_users":    credited,
		},
	})
}

// AdminRecomputeInfluencerSupplyLoop handles POST /api/influencer/admin/explore/:surface/supply/recompute.
func AdminRecomputeInfluencerSupplyLoop(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	var req struct {
		NowSec          int64 `json:"now_sec"`
		MinUniqueUsers  int   `json:"min_unique_users"`
		MaxDirectives   int   `json:"max_directives"`
		TTLHours        int   `json:"ttl_hours"`
		TargetCount     int   `json:"target_count"`
		P0WeeklyCap     int   `json:"p0_weekly_cap"`
		P1WeeklyCap     int   `json:"p1_weekly_cap"`
		EvictEmptyRound int   `json:"evict_empty_rounds"`
		EvictLowCVR     int   `json:"evict_low_cvr_rounds"`
	}
	if c.Request.Body != nil && c.Request.ContentLength != 0 {
		if err := common.DecodeJson(c.Request.Body, &req); err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
			return
		}
	}
	nowSec := time.Now().Unix()
	if req.NowSec > 0 {
		nowSec = req.NowSec
	}
	ctx := c.Request.Context()
	gapSummary, err := model.RecomputeInfluencerSupplyGaps(ctx, nowSec, model.InfluencerSupplyGapOptions{
		Surface:        surface,
		MinUniqueUsers: req.MinUniqueUsers,
		MaxDirectives:  req.MaxDirectives,
		TTLHours:       req.TTLHours,
		TargetCount:    req.TargetCount,
	})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "gap_recompute_failed", "failed to recompute supply gaps")
		return
	}
	seedSummary, err := model.RecomputeInfluencerSeedCreators(ctx, nowSec, model.InfluencerSeedCreatorOptions{
		Surface:          surface,
		P0WeeklyCap:      req.P0WeeklyCap,
		P1WeeklyCap:      req.P1WeeklyCap,
		EvictEmptyRounds: req.EvictEmptyRound,
		EvictLowCVRRound: req.EvictLowCVR,
	})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "seed_recompute_failed", "failed to recompute seed creators")
		return
	}
	searchSummary, err := model.RecomputeInfluencerSearchCrawlTargets(ctx, surface, nowSec, model.InfluencerSearchCrawlRecomputeOptions{})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "search_recompute_failed", "failed to recompute search crawl targets")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":        surface,
			"gaps":           gapSummary,
			"seed_creators":  seedSummary,
			"search_queries": searchSummary,
		},
	})
}

// AdminGetInfluencerSupplyPlan handles GET /api/influencer/admin/explore/:surface/supply/plan.
func AdminGetInfluencerSupplyPlan(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	budget := 0
	budgetMode := "active_user_dynamic"
	manualBudget := false
	if rawBudget := strings.TrimSpace(c.Query("daily_budget")); rawBudget != "" {
		parsed, err := strconv.Atoi(rawBudget)
		if err != nil || parsed < 1 || parsed > 2000 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "daily_budget must be between 1 and 2000")
			return
		}
		budget = parsed
		budgetMode = "manual_override"
		manualBudget = true
	}
	ctx := c.Request.Context()
	nowSec := time.Now().Unix()
	breakers, err := model.GetInfluencerPlatformCircuitBreakers(ctx, nowSec)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "circuit_read_failed", "failed to read circuit breakers")
		return
	}
	openMap := map[string]bool{}
	openList := make([]string, 0)
	for p, st := range breakers {
		if st.Status == influencer.CircuitOpen {
			openMap[p] = true
			openList = append(openList, p)
		}
	}
	gaps, err := model.ListActiveGapDirectives(ctx, surface, nowSec)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "gap_read_failed", "failed to load gap directives")
		return
	}
	seeds, activePlatforms, err := model.ListEligibleSeedCreators(ctx, openMap)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "seed_read_failed", "failed to load eligible seed creators")
		return
	}
	searchQueries, err := model.ListActiveSearchCrawlTargets(ctx, surface, nowSec, influencer.DefaultSearchCrawlMaxTargets)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "search_read_failed", "failed to load search crawl targets")
		return
	}
	var quotas influencer.DailyCrawlQuotas
	activeUsers := 0
	userDrivenBudget := 0
	baseFloor := resolveInfluencerFeedEnvInt("INFLUENCER_BUDGET_BASE_FLOOR", influencer.DefaultBudgetBaseFloor)
	if manualBudget {
		quotas = influencer.ComputeDailyCrawlQuotas(budget, activePlatforms, openList)
	} else {
		dyn, bErr := model.ComputeInfluencerActiveSupplyBudget(ctx, surface, nowSec, influencer.DynamicBudgetInput{
			BaseFloor:      baseFloor,
			MinFloor:       resolveInfluencerFeedEnvInt("INFLUENCER_BUDGET_MIN_FLOOR", influencer.DefaultBudgetMinFloor),
			MaxCeiling:     resolveInfluencerFeedEnvInt("INFLUENCER_BUDGET_MAX_CEILING", influencer.DefaultBudgetMaxCeiling),
			PerActiveUser:  resolveInfluencerFeedEnvInt("INFLUENCER_BUDGET_PER_ACTIVE_USER", influencer.DefaultBudgetPerActiveUser),
			LinearUserKnee: resolveInfluencerFeedEnvInt("INFLUENCER_BUDGET_LINEAR_USER_KNEE", influencer.DefaultBudgetLinearUserKnee),
		})
		if bErr != nil {
			influencerError(c, http.StatusInternalServerError, "budget_compute_failed", "failed to compute dynamic crawl budget")
			return
		}
		budget = dyn.EffectiveBudget
		activeUsers = dyn.ActiveUsers
		userDrivenBudget = dyn.UserDrivenBudget
		baseFloor = dyn.BaseFloor
		quotas = influencer.ComputeDynamicCrawlQuotas(budget, userDrivenBudget, activePlatforms, openList)
	}
	featureMap, fErr := model.ListInfluencerTemplateFeatures(ctx, surface)
	if fErr != nil {
		common.SysError("load influencer template features for supply plan failed: " + fErr.Error())
		featureMap = map[string]model.InfluencerTemplateFeature{}
	}
	type categoryMetricAgg struct {
		ActiveCount     int     `json:"active_count"`
		Impressions7d   int64   `json:"impressions_7d"`
		RemakeSubmits7d int64   `json:"remake_submits_7d"`
		BayesianCVR     float64 `json:"bayesian_cvr"`
	}
	type templateMetricRow struct {
		Category        string  `json:"category"`
		PoolStage       string  `json:"pool_stage"`
		Impressions7d   int64   `json:"impressions_7d"`
		RemakeSubmits7d int64   `json:"remake_submits_7d"`
		BayesianCVR     float64 `json:"bayesian_cvr"`
		CreatedAt       int64   `json:"created_at"`
	}
	categoryMetrics := map[string]*categoryMetricAgg{}
	templateMetrics := make(map[string]templateMetricRow, len(featureMap))
	var totalPlanImps, totalPlanSubs int64
	for tid, f := range featureMap {
		canonCat := influencer.NormalizeHomeFeedCategory(f.Category, model.DecodeStringSliceJSON(f.ActionTypesJSON))
		templateMetrics[tid] = templateMetricRow{
			Category:        canonCat,
			PoolStage:       f.PoolStage,
			Impressions7d:   f.Impressions7d,
			RemakeSubmits7d: f.RemakeSubmits7d,
			BayesianCVR:     f.BayesianCVR,
			CreatedAt:       f.CreatedAt,
		}
		if f.PoolStage == influencer.PoolStageDemoted || !f.IsFemaleSolo {
			continue
		}
		if canonCat == "" {
			continue
		}
		agg, exists := categoryMetrics[canonCat]
		if !exists {
			agg = &categoryMetricAgg{}
			categoryMetrics[canonCat] = agg
		}
		if f.PoolStage == influencer.PoolStageActive {
			agg.ActiveCount++
		}
		agg.Impressions7d += f.Impressions7d
		agg.RemakeSubmits7d += f.RemakeSubmits7d
		totalPlanImps += f.Impressions7d
		totalPlanSubs += f.RemakeSubmits7d
	}
	planBaselineCVR := influencer.DefaultBayesianBaseP0
	if totalPlanImps >= 100 && totalPlanSubs > 0 {
		planBaselineCVR = float64(totalPlanSubs) / float64(totalPlanImps)
	}
	for _, agg := range categoryMetrics {
		agg.BayesianCVR = influencer.ComputeBayesianCVR(agg.RemakeSubmits7d, agg.Impressions7d, planBaselineCVR)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":            surface,
			"daily_budget":       budget,
			"budget_mode":        budgetMode,
			"active_users":       activeUsers,
			"user_driven_budget": userDrivenBudget,
			"base_floor":         baseFloor,
			"quotas":             quotas,
			"gap_directives":     gaps,
			"seed_creators":      seeds,
			"search_queries":     searchQueries,
			"circuit_breakers":   breakers,
			"category_metrics":   categoryMetrics,
			"template_metrics":   templateMetrics,
		},
	})
}

// AdminReportSeedCreatorRoundResult handles POST /api/influencer/admin/explore/:surface/supply/seed-creators/:seedCreatorId/round-result.
func AdminReportSeedCreatorRoundResult(c *gin.Context) {
	if _, ok := parseInfluencerExploreSurface(c.Param("surface"), false); !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	seedCreatorID := strings.TrimSpace(c.Param("seedCreatorId"))
	if seedCreatorID == "" || len(seedCreatorID) > 64 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid seedCreatorId")
		return
	}
	var req struct {
		IngestedCount  int  `json:"ingested_count"`
		EmptyRound     bool `json:"empty_round"`
		CircuitBreaker *struct {
			Platform          string  `json:"platform"`
			Status            string  `json:"status"`
			CooldownSec       int64   `json:"cooldown_sec"`
			FailureRatePct    float64 `json:"failure_rate_pct"`
			ConsecutiveBlocks int     `json:"consecutive_blocks"`
		} `json:"circuit_breaker"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	ctx := c.Request.Context()
	nowSec := time.Now().Unix()

	var updated *model.InfluencerSeedCreator
	if seedCreatorID == "_circuit" {
		if req.CircuitBreaker == nil {
			influencerError(c, http.StatusBadRequest, "invalid_request", "circuit_breaker is required for _circuit")
			return
		}
	} else {
		maxEmpty := resolveInfluencerFeedEnvInt("INFLUENCER_SEED_EVICT_EMPTY_ROUNDS", influencer.DefaultSeedEvictEmptyRounds)
		maxLowCVR := resolveInfluencerFeedEnvInt("INFLUENCER_SEED_EVICT_LOW_CVR_ROUNDS", influencer.DefaultSeedEvictLowCVRRounds)
		var err error
		updated, err = model.RecordSeedCreatorRoundResult(ctx, seedCreatorID, req.IngestedCount, req.EmptyRound, maxEmpty, maxLowCVR, nowSec)
		if err != nil {
			influencerError(c, http.StatusNotFound, "seed_creator_not_found", "seed creator not found")
			return
		}
	}

	var breakerOut *model.InfluencerPlatformCircuitState
	if req.CircuitBreaker != nil {
		platform := strings.ToLower(strings.TrimSpace(req.CircuitBreaker.Platform))
		if platform == "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "circuit_breaker.platform is required")
			return
		}
		cooldownUntil := int64(0)
		if req.CircuitBreaker.Status == influencer.CircuitOpen && req.CircuitBreaker.CooldownSec > 0 {
			cooldownUntil = nowSec + req.CircuitBreaker.CooldownSec
		}
		state := model.InfluencerPlatformCircuitState{
			Platform:          platform,
			Status:            req.CircuitBreaker.Status,
			CooldownUntil:     cooldownUntil,
			FailureRatePct:    req.CircuitBreaker.FailureRatePct,
			ConsecutiveBlocks: req.CircuitBreaker.ConsecutiveBlocks,
			UpdatedAt:         nowSec,
		}
		if err := model.SetInfluencerPlatformCircuitBreaker(ctx, state); err != nil {
			influencerError(c, http.StatusInternalServerError, "circuit_save_failed", "failed to save circuit breaker")
			return
		}
		breakerOut = &state
	}

	if seedCreatorID == "_circuit" {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"circuit_breaker": breakerOut}})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"seed_creator":    updated,
			"circuit_breaker": breakerOut,
		},
	})
}

// AdminIngestInfluencerSupplyTemplate handles POST /api/influencer/admin/explore/:surface/supply/ingest.
func AdminIngestInfluencerSupplyTemplate(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	var req struct {
		TemplateID               string    `json:"template_id"`
		Category                 string    `json:"category"`
		Tags                     []string  `json:"tags"`
		ActionTypes              []string  `json:"action_types"`
		AestheticStyles          []string  `json:"aesthetic_styles"`
		OutfitTags               []string  `json:"outfit_tags"`
		SceneTags                []string  `json:"scene_tags"`
		UseCases                 []string  `json:"use_cases"`
		Framing                  string    `json:"framing"`
		MotionIntensity          string    `json:"motion_intensity"`
		DurationSec              int       `json:"duration_sec"`
		Width                    int       `json:"width"`
		Height                   int       `json:"height"`
		IsFemaleSolo             bool      `json:"is_female_solo"`
		HeavyFaceOcclusion       bool      `json:"heavy_face_occlusion"`
		ExcessiveCuts            bool      `json:"excessive_cuts"`
		RemakeFeasibility        float64   `json:"remake_feasibility"`
		Embedding                []float64 `json:"embedding"`
		PrecomputedMaxSimilarity float64   `json:"precomputed_max_similarity"`
		SourceCreatorKey         string    `json:"source_creator_key"`
		GapDirectiveID           string    `json:"gap_directive_id"`
		SeedCreatorID            string    `json:"seed_creator_id"`
		SearchQueryID            string    `json:"search_query_id"`
		TargetUserIDs            []int     `json:"target_user_ids"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	req.TemplateID = strings.TrimSpace(req.TemplateID)
	if !influencerExploreItemIDPattern.MatchString(req.TemplateID) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid template_id")
		return
	}
	res, err := model.IngestQualityGatedTemplate(c.Request.Context(), surface, model.InfluencerSupplyIngestRecord{
		TemplateID:               req.TemplateID,
		Category:                 req.Category,
		Tags:                     req.Tags,
		ActionTypes:              req.ActionTypes,
		AestheticStyles:          req.AestheticStyles,
		OutfitTags:               req.OutfitTags,
		SceneTags:                req.SceneTags,
		UseCases:                 req.UseCases,
		Framing:                  req.Framing,
		MotionIntensity:          req.MotionIntensity,
		DurationSec:              req.DurationSec,
		Width:                    req.Width,
		Height:                   req.Height,
		IsFemaleSolo:             req.IsFemaleSolo,
		HeavyFaceOcclusion:       req.HeavyFaceOcclusion,
		ExcessiveCuts:            req.ExcessiveCuts,
		RemakeFeasibility:        req.RemakeFeasibility,
		Embedding:                req.Embedding,
		PrecomputedMaxSimilarity: req.PrecomputedMaxSimilarity,
		SourceCreatorKey:         req.SourceCreatorKey,
		GapDirectiveID:           req.GapDirectiveID,
		SeedCreatorID:            req.SeedCreatorID,
		SearchQueryID:            req.SearchQueryID,
		TargetUserIDs:            req.TargetUserIDs,
	}, time.Now().Unix())
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "ingest_failed", "failed to ingest template")
		return
	}
	if !res.GateResult.Passed {
		c.JSON(http.StatusUnprocessableEntity, gin.H{
			"success": false,
			"error": gin.H{
				"code":           "quality_gate_rejected",
				"gate":           res.GateResult.FailedGate,
				"message":        res.GateResult.Reason,
				"max_cosine_sim": res.GateResult.MaxCosineSim,
			},
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

type influencerImportTaggingHandler struct{}

func (influencerImportTaggingHandler) Type() string {
	return model.SystemTaskTypeInfluencerImportTagging
}

func (influencerImportTaggingHandler) Enabled() bool {
	return common.GetEnvOrDefaultBool("INFLUENCER_IMPORT_TAGGING_ENABLED", true)
}

func (influencerImportTaggingHandler) Interval() time.Duration {
	minutes := common.GetEnvOrDefault("INFLUENCER_IMPORT_TAGGING_INTERVAL_MINUTES", 720)
	if minutes < 5 {
		minutes = 720
	}
	return time.Duration(minutes) * time.Minute
}

func (influencerImportTaggingHandler) NewPayload() any { return nil }

func (influencerImportTaggingHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	dailyLimit := resolveInfluencerFeedEnvInt("INFLUENCER_IMPORT_DAILY_SAMPLE_LIMIT", influencer.DefaultDailyImportSampleLimit)
	cachedCredited, l1Resolved, pendingL2, err := processImportTaggingBatch(ctx, time.Now(), dailyLimit, allowPrivateAlbumSelfTagging())
	if err != nil {
		finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, err)
		return
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, gin.H{
		"cached_credited": cachedCredited,
		"l1_resolved":     l1Resolved,
		"pending_l2":      len(pendingL2),
	}, nil)
}

type influencerSupplyAggregationHandler struct{}

func (influencerSupplyAggregationHandler) Type() string {
	return model.SystemTaskTypeInfluencerSupplyAggregation
}

func (influencerSupplyAggregationHandler) Enabled() bool {
	return common.GetEnvOrDefaultBool("INFLUENCER_SUPPLY_AGGREGATION_ENABLED", true)
}

func (influencerSupplyAggregationHandler) Interval() time.Duration {
	minutes := common.GetEnvOrDefault("INFLUENCER_SUPPLY_AGGREGATION_INTERVAL_MINUTES", 1440)
	if minutes < 15 {
		minutes = 1440
	}
	return time.Duration(minutes) * time.Minute
}

func (influencerSupplyAggregationHandler) NewPayload() any { return nil }

func (influencerSupplyAggregationHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	nowSec := time.Now().Unix()
	results := make(map[string]any, 2)
	for _, surface := range []string{influencerExploreSurfaceApp, influencerExploreSurfaceWeb} {
		gaps, gErr := model.RecomputeInfluencerSupplyGaps(ctx, nowSec, model.InfluencerSupplyGapOptions{
			Surface:        surface,
			MinUniqueUsers: resolveInfluencerFeedEnvInt("INFLUENCER_GAP_MIN_UNIQUE_USERS", influencer.DefaultGapMinUniqueUsers),
		})
		if gErr != nil {
			finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, gErr)
			return
		}
		seeds, sErr := model.RecomputeInfluencerSeedCreators(ctx, nowSec, model.InfluencerSeedCreatorOptions{
			Surface:          surface,
			P0WeeklyCap:      resolveInfluencerFeedEnvInt("INFLUENCER_SEED_P0_WEEKLY_CAP", influencer.DefaultSeedP0WeeklyCap),
			P1WeeklyCap:      resolveInfluencerFeedEnvInt("INFLUENCER_SEED_P1_WEEKLY_CAP", influencer.DefaultSeedP1WeeklyCap),
			EvictEmptyRounds: resolveInfluencerFeedEnvInt("INFLUENCER_SEED_EVICT_EMPTY_ROUNDS", influencer.DefaultSeedEvictEmptyRounds),
			EvictLowCVRRound: resolveInfluencerFeedEnvInt("INFLUENCER_SEED_EVICT_LOW_CVR_ROUNDS", influencer.DefaultSeedEvictLowCVRRounds),
		})
		if sErr != nil {
			finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, sErr)
			return
		}
		searchSummary, qErr := model.RecomputeInfluencerSearchCrawlTargets(ctx, surface, nowSec, model.InfluencerSearchCrawlRecomputeOptions{})
		if qErr != nil {
			finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusFailed, nil, qErr)
			return
		}
		results[surface] = gin.H{"gaps": gaps, "seed_creators": seeds, "search_queries": searchSummary}
	}
	finishSystemTaskHandler(task, runnerID, model.SystemTaskStatusSucceeded, results, nil)
}
