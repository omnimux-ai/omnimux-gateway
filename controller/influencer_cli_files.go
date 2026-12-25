package controller

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const maxInfluencerFileStatusBatch = 50

var influencerFileIDPattern = regexp.MustCompile(`^file_[0-9a-zA-Z_-]{8,56}$`)

type influencerFileStatusRequest struct {
	FileIDs []string `json:"file_ids"`
}

type influencerFileStatusItem struct {
	Status         string `json:"status"`
	RetentionClass string `json:"retention_class,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	ArchivedAt     string `json:"archived_at,omitempty"`
}

// PostInfluencerCLIFilesStatus reports owner-scoped lifecycle status for a
// batch of uploaded file_ids using the unique file_id index without hitting storage.
func PostInfluencerCLIFilesStatus(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "未授权访问")
		return
	}
	var req influencerFileStatusRequest
	if !decodeInfluencerCLIRequest(c, &req, "file_ids") {
		return
	}
	if len(req.FileIDs) == 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "file_ids is required")
		return
	}
	if len(req.FileIDs) > maxInfluencerFileStatusBatch*4 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "file_ids batch is too large")
		return
	}

	seen := make(map[string]struct{}, len(req.FileIDs))
	unique := make([]string, 0, len(req.FileIDs))
	for _, raw := range req.FileIDs {
		id := strings.TrimSpace(raw)
		if !influencerFileIDPattern.MatchString(id) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "invalid file_id format")
			return
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 || len(unique) > maxInfluencerFileStatusBatch {
		influencerError(c, http.StatusBadRequest, "invalid_request", "file_ids must contain 1 to 50 items")
		return
	}
	if model.DB == nil {
		influencerError(c, http.StatusServiceUnavailable, "service_unavailable", "file records unavailable")
		return
	}

	rows, err := model.GetUserFilesByFileIds(c.Request.Context(), userID, unique)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "service_unavailable", "file records unavailable")
		return
	}

	byID := make(map[string]model.File, len(rows))
	for _, row := range rows {
		byID[row.FileId] = row
	}
	now := time.Now()
	items := make(map[string]influencerFileStatusItem, len(unique))
	for _, id := range unique {
		row, ok := byID[id]
		if !ok {
			items[id] = influencerFileStatusItem{Status: "missing"}
			continue
		}
		normalizedClass := model.NormalizeFileRetentionClass(row.RetentionClass)
		switch row.Status {
		case model.FileStatusArchived:
			entry := influencerFileStatusItem{
				Status:         "archived",
				RetentionClass: normalizedClass,
			}
			if row.ArchivedAt != nil && !row.ArchivedAt.IsZero() {
				entry.ArchivedAt = row.ArchivedAt.UTC().Format(time.RFC3339)
			}
			items[id] = entry
		case model.FileStatusExpired:
			items[id] = influencerFileStatusItem{
				Status:         "expired",
				RetentionClass: normalizedClass,
			}
		case model.FileStatusActive:
			if row.ExpiresAt.After(now) {
				items[id] = influencerFileStatusItem{
					Status:         "active",
					RetentionClass: normalizedClass,
					ExpiresAt:      row.ExpiresAt.UTC().Format(time.RFC3339),
				}
			} else if model.IsArchivableRetentionClass(row.RetentionClass) {
				items[id] = influencerFileStatusItem{
					Status:         "archived",
					RetentionClass: normalizedClass,
				}
			} else {
				items[id] = influencerFileStatusItem{
					Status:         "expired",
					RetentionClass: normalizedClass,
				}
			}
		default:
			items[id] = influencerFileStatusItem{Status: "missing"}
		}
	}

	c.JSON(http.StatusOK, gin.H{"items": items})
}
