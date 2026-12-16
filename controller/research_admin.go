package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	researchAdminDryRunMaxBatch = 50
	researchAdminProbeMaxBatch  = 10
)

func parseResearchAdminDays(raw string) int {
	switch strings.TrimSpace(raw) {
	case "7":
		return 7
	case "30":
		return 30
	default:
		return 1
	}
}

func parseResearchAdminPageParams(c *gin.Context) (page, pageSize int, ok bool) {
	page, pageSize = 1, 20
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100000 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "page must be a positive integer"})
			return 0, 0, false
		}
		page = v
	}
	if raw := strings.TrimSpace(c.Query("page_size")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 100 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "page_size must be between 1 and 100"})
			return 0, 0, false
		}
		pageSize = v
	}
	return page, pageSize, true
}

// GetResearchAdminOverview handles GET /api/research/admin/v1/overview.
func GetResearchAdminOverview(c *gin.Context) {
	days := parseResearchAdminDays(c.Query("days"))
	now := time.Now()
	sinceTs := now.Add(-time.Duration(days) * 24 * time.Hour).Unix()
	overview, err := model.GetResearchVideoOverview(c.Request.Context(), sinceTs, now)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "internal_error", "message": "failed to load research link overview"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": overview})
}

// ListResearchAdminLinks handles GET /api/research/admin/v1/links.
func ListResearchAdminLinks(c *gin.Context) {
	page, pageSize, ok := parseResearchAdminPageParams(c)
	if !ok {
		return
	}
	days := parseResearchAdminDays(c.Query("days"))
	sinceTs := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	items, total, err := model.ListResearchVideoLinks(c.Request.Context(), model.ResearchVideoLinksFilter{
		Platform:  strings.TrimSpace(c.Query("platform")),
		OpsStatus: strings.TrimSpace(c.Query("ops_status")),
		Query:     strings.TrimSpace(c.Query("q")),
		Sort:      strings.TrimSpace(c.Query("sort")),
		SinceTs:   sinceTs,
		Page:      page,
		PageSize:  pageSize,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "internal_error", "message": "failed to list imported video links"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"items":     items,
			"total":     total,
			"page":      page,
			"page_size": pageSize,
		},
	})
}

// PatchResearchAdminLink handles PATCH /api/research/admin/v1/links/:id.
func PatchResearchAdminLink(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "invalid link id"})
		return
	}
	var body struct {
		OpsStatus            *string `json:"ops_status"`
		OpsNote              *string `json:"ops_note"`
		LinkedExploreSurface *string `json:"linked_explore_surface"`
		LinkedExploreID      *string `json:"linked_explore_id"`
	}
	if err := common.DecodeJson(io.LimitReader(c.Request.Body, maxResearchRequestBodyBytes), &body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "invalid JSON request body"})
		return
	}
	if body.OpsStatus == nil && body.OpsNote == nil && body.LinkedExploreSurface == nil && body.LinkedExploreID == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "at least one field must be updated"})
		return
	}

	updated, err := model.UpdateResearchVideoLinkOps(c.Request.Context(), id, model.ResearchVideoLinkOpsPatch{
		OpsStatus:            body.OpsStatus,
		OpsNote:              body.OpsNote,
		LinkedExploreSurface: body.LinkedExploreSurface,
		LinkedExploreID:      body.LinkedExploreID,
	})
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "not_found", "message": "imported link not found"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": updated})
}

// ListResearchAdminEvents handles GET /api/research/admin/v1/events.
func ListResearchAdminEvents(c *gin.Context) {
	page, pageSize, ok := parseResearchAdminPageParams(c)
	if !ok {
		return
	}
	var linkID int64
	if raw := strings.TrimSpace(c.Query("link_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "link_id must be a positive integer"})
			return
		}
		linkID = parsed
	}
	days := parseResearchAdminDays(c.Query("days"))
	sinceTs := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()

	items, total, err := model.ListResearchVideoImportEvents(c.Request.Context(), model.ResearchVideoImportEventsFilter{
		Platform:   strings.TrimSpace(c.Query("platform")),
		Status:     strings.TrimSpace(c.Query("status")),
		ErrorCode:  strings.TrimSpace(c.Query("error_code")),
		EntryPoint: strings.TrimSpace(c.Query("entry_point")),
		LinkID:     linkID,
		Query:      strings.TrimSpace(c.Query("q")),
		SinceTs:    sinceTs,
		Page:       page,
		PageSize:   pageSize,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "internal_error", "message": "failed to list research link import events"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"items":     items,
			"total":     total,
			"page":      page,
			"page_size": pageSize,
		},
	})
}

// GetResearchAdminExploreTemplates handles GET /api/research/admin/v1/explore-templates.
func GetResearchAdminExploreTemplates(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.DefaultQuery("surface", influencerExploreSurfaceApp), false)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "surface must be web or app"})
		return
	}
	type exploreOption struct {
		ID       string `json:"id"`
		Title    string `json:"title"`
		Category string `json:"category,omitempty"`
		Mode     string `json:"mode,omitempty"`
	}
	driver := storage.GetStorageDriver()
	if driver == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"surface": surface, "items": []exploreOption{}}})
		return
	}
	snapshot, _, err := loadInfluencerExploreSnapshot(c.Request.Context(), driver, surface)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"surface": surface, "items": []exploreOption{}}})
		return
	}
	seen := make(map[string]struct{}, len(snapshot.Presets)+len(snapshot.Community))
	items := make([]exploreOption, 0, len(snapshot.Presets)+len(snapshot.Community))
	for _, list := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range list {
			if item.ID == "" {
				continue
			}
			if _, exists := seen[item.ID]; exists {
				continue
			}
			seen[item.ID] = struct{}{}
			items = append(items, exploreOption{
				ID:       item.ID,
				Title:    item.Title,
				Category: item.Category,
				Mode:     item.Mode,
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"surface": surface, "items": items}})
}

// PostResearchAdminRegression handles POST /api/research/admin/v1/regression.
func PostResearchAdminRegression(c *gin.Context) {
	var body struct {
		Mode         string  `json:"mode"`
		ConfirmProbe bool    `json:"confirm_probe"`
		EventIDs     []int64 `json:"event_ids"`
	}
	if err := common.DecodeJson(io.LimitReader(c.Request.Body, maxResearchRequestBodyBytes), &body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "invalid JSON request body"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "dry_run"
	}
	if mode != "dry_run" && mode != "probe" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "mode must be dry_run or probe"})
		return
	}
	if mode == "probe" && !body.ConfirmProbe {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "probe_confirmation_required",
			"message": "live probe requires explicit administrator confirmation",
		})
		return
	}
	maxBatch := researchAdminDryRunMaxBatch
	if mode == "probe" {
		maxBatch = researchAdminProbeMaxBatch
	}
	if len(body.EventIDs) == 0 || len(body.EventIDs) > maxBatch {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "invalid_request",
			"message": "event_ids count exceeds batch limit",
		})
		return
	}

	events, err := model.GetResearchVideoImportEventsByIDs(c.Request.Context(), body.EventIDs, maxBatch)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "internal_error", "message": "failed to load selected import events"})
		return
	}

	type regressionResultItem struct {
		EventID       int64  `json:"event_id"`
		Platform      string `json:"platform"`
		CanonicalURL  string `json:"canonical_url"`
		PrevErrorCode string `json:"prev_error_code"`
		Passed        bool   `json:"passed"`
		ErrorCode     string `json:"error_code,omitempty"`
		Message       string `json:"message"`
		LatencyMs     int64  `json:"latency_ms"`
	}

	svc := researchServiceFactory()
	results := make([]regressionResultItem, 0, len(events))
	passed := 0
	for _, evt := range events {
		itemStart := time.Now()
		if !strings.HasPrefix(evt.CanonicalURL, "http://") && !strings.HasPrefix(evt.CanonicalURL, "https://") {
			results = append(results, regressionResultItem{
				EventID:       evt.Id,
				Platform:      evt.Platform,
				CanonicalURL:  evt.CanonicalURL,
				PrevErrorCode: evt.ErrorCode,
				Passed:        false,
				ErrorCode:     research.ErrCodeInvalidRequest,
				Message:       "non-http intake cannot be re-evaluated",
				LatencyMs:     0,
			})
			continue
		}

		timeout := 5 * time.Second
		if mode == "probe" {
			timeout = 30 * time.Second
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		resolved, preview, rErr := svc.Video(ctx, research.VideoRequest{
			URL:     evt.CanonicalURL,
			Quality: "default",
			DryRun:  mode == "dry_run",
		}, nil)
		cancel()

		latencyMs := max(0, time.Since(itemStart).Milliseconds())
		if rErr != nil {
			results = append(results, regressionResultItem{
				EventID:       evt.Id,
				Platform:      evt.Platform,
				CanonicalURL:  evt.CanonicalURL,
				PrevErrorCode: evt.ErrorCode,
				Passed:        false,
				ErrorCode:     rErr.Code,
				Message:       research.SanitizeText(rErr.Message),
				LatencyMs:     latencyMs,
			})
			continue
		}

		msg := "rule validation passed"
		if mode == "dry_run" && preview != nil {
			msg = "ParseTargetURL and platform rules passed"
		} else if mode == "probe" && resolved != nil {
			msg = "upstream extraction succeeded"
		}
		passed++
		results = append(results, regressionResultItem{
			EventID:       evt.Id,
			Platform:      evt.Platform,
			CanonicalURL:  evt.CanonicalURL,
			PrevErrorCode: evt.ErrorCode,
			Passed:        true,
			Message:       msg,
			LatencyMs:     latencyMs,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"mode":   mode,
			"total":  len(results),
			"passed": passed,
			"failed": len(results) - passed,
			"items":  results,
		},
	})
}

// GetResearchAdminAlertConfig handles GET /api/research/admin/v1/alert-config.
func GetResearchAdminAlertConfig(c *gin.Context) {
	cfg, err := model.GetResearchLinkAlertConfig()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "internal_error", "message": "failed to load alert configuration"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": cfg})
}

// PutResearchAdminAlertConfig handles PUT /api/research/admin/v1/alert-config.
func PutResearchAdminAlertConfig(c *gin.Context) {
	var body model.ResearchLinkAlertConfig
	if err := common.DecodeJson(io.LimitReader(c.Request.Body, maxResearchRequestBodyBytes), &body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "invalid_request", "message": "invalid JSON request body"})
		return
	}
	saved, err := model.SaveResearchLinkAlertConfig(body)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "internal_error", "message": "failed to save alert configuration"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": saved})
}
