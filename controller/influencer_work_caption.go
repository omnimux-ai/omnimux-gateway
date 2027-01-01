package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// The request deadline is shorter than the private task's reservation so a
// stalled provider cannot hold the work indefinitely.
const influencerWorkCaptionModelTimeout = 15 * time.Second

const influencerWorkCaptionMaxSourceHops = 8

var (
	influencerWorkCaptionSource     = loadInfluencerExploreOriginalCaption
	influencerWorkCaptionRewrite    = service.RewriteInfluencerWorkCaption
	influencerWorkCaptionConfigured = service.InfluencerWorkCaptionConfigured
)

type influencerWorkCaptionRequest struct {
	RequestID        string `json:"request_id"`
	PreviousRevision int64  `json:"previous_revision,omitempty"`
}

// GetInfluencerWorkCaption reports whether the owned work has a usable original.
func GetInfluencerWorkCaption(c *gin.Context) {
	task, ok := ownedInfluencerWorkCaptionTask(c)
	if !ok {
		return
	}
	var canGenerate bool
	if service.IsInfluencerSurfaceWriteEnabled(service.InfluencerSurfaceApp) && influencerWorkCaptionConfigured() {
		source, err := resolveInfluencerWorkCaptionSource(c.Request.Context(), task)
		if err != nil {
			writeInfluencerWorkCaptionError(c, err)
			return
		}
		canGenerate = source != ""
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    gin.H{"can_generate": canGenerate},
	})
}

func ownedInfluencerWorkCaptionTask(c *gin.Context) (*model.Task, bool) {
	task, ok := ownedInfluencerCLITask(c, c.Param("task_id"))
	if !ok {
		return nil, false
	}
	if task.TaskID != c.Param("task_id") {
		influencerError(c, http.StatusNotFound, "task_not_found", "creation not found")
		return nil, false
	}
	return task, true
}

// PostInfluencerWorkCaption handles POST /api/influencer/v1/tasks/:task_id/caption.
func PostInfluencerWorkCaption(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	var req influencerWorkCaptionRequest
	if !decodeInfluencerCLIRequest(c, &req, "request_id", "previous_revision") {
		return
	}
	if !influencerCLIRequestID.MatchString(req.RequestID) || req.PreviousRevision < 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid caption request id or revision")
		return
	}
	task, ok := ownedInfluencerWorkCaptionTask(c)
	if !ok || !requireInfluencerWriteForSurface(c, service.InfluencerSurfaceApp) {
		return
	}
	if !influencerWorkCaptionConfigured() {
		influencerError(c, http.StatusServiceUnavailable, "caption_unavailable", "work caption generation is temporarily unavailable")
		return
	}
	ctx := c.Request.Context()
	source, err := resolveInfluencerWorkCaptionSource(ctx, task)
	if err != nil {
		writeInfluencerWorkCaptionError(c, err)
		return
	}
	if source == "" {
		influencerError(c, http.StatusUnprocessableEntity, "caption_source_missing", "this work has no verified source caption")
		return
	}
	state := task.PrivateData.WorkCaption
	replay, err := state.CheckRequest(req.RequestID, req.PreviousRevision, time.Now())
	if err != nil {
		writeInfluencerWorkCaptionError(c, err)
		return
	}
	if replay {
		writeInfluencerWorkCaption(c, *state)
		return
	}

	userID := c.GetInt("id")
	attempt, claimed, err := model.ClaimInfluencerWorkCaption(ctx, userID, task.ID, req.RequestID, req.PreviousRevision, source)
	if err != nil {
		writeInfluencerWorkCaptionError(c, err)
		return
	}
	if !claimed {
		writeInfluencerWorkCaption(c, attempt)
		return
	}

	modelCtx, cancel := context.WithTimeout(ctx, influencerWorkCaptionModelTimeout)
	caption, rewriteErr := influencerWorkCaptionRewrite(modelCtx, source)
	cancel()
	caption = strings.TrimSpace(caption)
	if rewriteErr != nil || caption == strings.TrimSpace(source) || caption == attempt.Caption {
		caption = ""
	}
	// A completed attempt is recorded even if the client closes its sheet.
	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer finishCancel()
	result, err := model.FinishInfluencerWorkCaption(finishCtx, userID, task.ID, attempt.LeaseID, caption)
	if err != nil {
		writeInfluencerWorkCaptionError(c, err)
		return
	}
	if caption == "" {
		writeInfluencerWorkCaptionError(c, model.ErrInfluencerWorkCaptionFailed)
		return
	}
	writeInfluencerWorkCaption(c, result)
}

func findInfluencerWorkCaptionOriginalTask(ctx context.Context, task *model.Task) (*model.Task, error) {
	ownerID := task.UserId
	visited := make(map[string]bool, influencerWorkCaptionMaxSourceHops+1)
	for depth := 0; depth <= influencerWorkCaptionMaxSourceHops; depth++ {
		parentID, eligible := task.WorkCaptionVideoSourceTaskID()
		if !eligible {
			return nil, nil
		}
		if task.Action == ActionInfluencerMotion {
			return task, nil
		}
		visited[task.TaskID] = true
		if parentID == "" || visited[parentID] || depth == influencerWorkCaptionMaxSourceHops {
			return nil, nil
		}
		parent, err := model.LoadInfluencerWorkCaptionParent(ctx, ownerID, parentID)
		if err != nil || parent == nil {
			return nil, err
		}
		task = parent
	}
	return nil, nil
}

func resolveInfluencerWorkCaptionSource(ctx context.Context, task *model.Task) (string, error) {
	if _, eligible := task.WorkCaptionVideoSourceTaskID(); !eligible {
		return "", nil
	}
	if saved := task.PrivateData.WorkCaption; saved != nil {
		if saved.PastedSource {
			return "", nil
		}
		// Replacements use the verified original recorded with the first draft.
		if saved.Caption != "" {
			return strings.TrimSpace(saved.Source), nil
		}
	}
	source, err := loadInfluencerWorkCaptionOriginal(ctx, task)
	return strings.TrimSpace(source), err
}

func loadInfluencerWorkCaptionOriginal(ctx context.Context, task *model.Task) (string, error) {
	origin, err := findInfluencerWorkCaptionOriginalTask(ctx, task)
	if err != nil || origin == nil {
		return "", err
	}
	if locked := origin.PrivateData.WorkCaptionSource; locked != nil {
		return loadInfluencerExploreWorkCaptionSource(ctx, locked)
	}

	// Older tasks only recorded the URL. Resolve it by exact, unique catalog
	// media identity rather than trusting a display title.
	var input struct {
		VideoURL          string `json:"video_url"`
		VideoReferenceURL string `json:"video_reference_url"`
	}
	if raw := origin.Properties.Input; raw != "" {
		if err := common.UnmarshalJsonStr(raw, &input); err != nil {
			return "", err
		}
	}
	referenceURL := input.VideoReferenceURL
	if referenceURL == "" {
		referenceURL = input.VideoURL
	}
	if referenceURL == "" {
		return "", nil
	}
	return influencerWorkCaptionSource(ctx, referenceURL)
}

func writeInfluencerWorkCaption(c *gin.Context, state model.InfluencerWorkCaption) {
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"caption":  state.Caption,
			"revision": state.Revision,
		},
	})
}

func writeInfluencerWorkCaptionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrInfluencerWorkCaptionConflict):
		influencerError(c, http.StatusConflict, "caption_revision_conflict", "the work caption has changed")
	case errors.Is(err, model.ErrInfluencerWorkCaptionInProgress):
		influencerError(c, http.StatusConflict, "caption_in_progress", "the work caption is being generated")
	case errors.Is(err, model.ErrInfluencerWorkCaptionExpired):
		influencerError(c, http.StatusConflict, "caption_request_expired", "the caption request expired, please try again")
	case errors.Is(err, model.ErrInfluencerWorkCaptionFailed):
		influencerError(c, http.StatusBadGateway, "caption_generation_failed", "could not generate a new caption, please try again")
	case errors.Is(err, gorm.ErrRecordNotFound):
		influencerError(c, http.StatusNotFound, "task_not_found", "creation not found")
	default:
		influencerError(c, http.StatusServiceUnavailable, "caption_unavailable", "work caption generation is temporarily unavailable")
	}
}
