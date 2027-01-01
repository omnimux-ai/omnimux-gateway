package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
)

const (
	influencerExploreCaptionMaxItems = 100
	influencerExploreCaptionMaxRunes = 2048
)

var influencerExploreCaptionNoise = regexp.MustCompile(`(?i)(?:https?://|www\.)[^\s\pZ]+|[#＃][^#＃\r\n]+\[话题\][#＃]|[#＃@＠][^\s\pZ#＃@＠]+`)

type influencerExploreCaptionInput struct {
	TemplateID        string `json:"template_id"`
	TemplateVideoURL  string `json:"template_video_url"`
	SourcePlatform    string `json:"source_platform"`
	SourcePostID      string `json:"source_post_id"`
	SourceURL         string `json:"source_url"`
	SourceTitle       string `json:"source_title"`
	SourceDescription string `json:"source_description"`
}

type influencerExploreCaptionWriteResult struct {
	TemplateID string `json:"template_id"`
	Status     string `json:"status"`
}

func cleanInfluencerExploreCaptionPart(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	raw = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, raw)
	raw = influencerExploreCaptionNoise.ReplaceAllString(raw, "")
	var lines []string
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimFunc(line, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("#＃@＠", r) })
		if line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func buildInfluencerExploreSourceCaption(title, description string) string {
	if !utf8.ValidString(title) || !utf8.ValidString(description) ||
		utf8.RuneCountInString(title) > influencerExploreCaptionMaxRunes ||
		utf8.RuneCountInString(description) > influencerExploreCaptionMaxRunes {
		return ""
	}
	title = cleanInfluencerExploreCaptionPart(title)
	description = cleanInfluencerExploreCaptionPart(description)
	var caption string
	switch {
	case title == "":
		caption = description
	case description == "" || title == description:
		caption = title
	default:
		caption = title + "\n" + description
	}
	if utf8.RuneCountInString(caption) > influencerExploreCaptionMaxRunes ||
		!strings.ContainsFunc(caption, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
		return ""
	}
	return caption
}

func isInfluencerExploreCaptionPlatform(platform string) bool {
	return platform == research.PlatformDouyin || platform == research.PlatformXiaohongshu
}

// Keep catalog storage URLs and their own gateway media paths equivalent without accepting an arbitrary host alias.
func influencerExploreCaptionVideoRef(driver storage.StorageDriver, surface, raw string) string {
	raw = strings.TrimSpace(raw)
	prefix := influencerExploreMediaPrefix + surface + "/"
	if filename, ok := strings.CutPrefix(raw, prefix); ok {
		if influencerExploreFilenamePattern.MatchString(filename) &&
			(strings.HasSuffix(filename, ".mp4") || strings.HasSuffix(filename, ".mov")) {
			return raw
		}
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || !isSafeInfluencerExploreMediaRef(raw, surface, false) ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.RawPath != "" {
		return ""
	}
	if parts := influencerExploreCatalogVideoPath.FindStringSubmatch(parsed.Path); len(parts) == 3 {
		if parts[1] != surface {
			return ""
		}
		if raw == driver.GetPublicURL(influencerExploreMediaKey(surface, parts[2])) {
			return prefix + parts[2]
		}
	}
	return raw
}

func findInfluencerExploreAppCaptionVideoMatch(ctx context.Context, referenceVideoURL string) (*influencerExploreVideoMatch, error) {
	driver := storage.GetStorageDriver()
	if driver == nil {
		return nil, errors.New("explore storage is unavailable")
	}
	const surface = influencerExploreSurfaceApp
	videoRef := influencerExploreCaptionVideoRef(driver, surface, referenceVideoURL)
	if videoRef == "" {
		return nil, nil
	}
	snapshot, _, err := loadInfluencerExploreSnapshot(ctx, driver, surface)
	if err != nil {
		return nil, err
	}
	raw := videoRef
	if filename, ok := strings.CutPrefix(videoRef, influencerExploreMediaPrefix+surface+"/"); ok {
		if public := driver.GetPublicURL(influencerExploreMediaKey(surface, filename)); public != "" {
			raw = public
		}
	}
	return matchInfluencerExploreVideoInSnapshot(snapshot, raw, videoRef), nil
}

func loadInfluencerExploreOriginalCaption(ctx context.Context, referenceVideoURL string) (string, error) {
	match, err := findInfluencerExploreAppCaptionVideoMatch(ctx, referenceVideoURL)
	if err != nil || match == nil || match.Ambiguous {
		return "", err
	}
	return loadInfluencerExploreWorkCaptionSource(ctx, &model.InfluencerWorkCaptionSource{
		TemplateID: match.Item.ID, VideoRef: match.VideoRef,
	})
}

func loadInfluencerExploreWorkCaptionSource(ctx context.Context, source *model.InfluencerWorkCaptionSource) (string, error) {
	if source == nil || source.TemplateID == "" || source.VideoRef == "" {
		return "", nil
	}
	row, err := model.GetInfluencerExploreOriginalCaption(ctx, influencerExploreSurfaceApp, source.TemplateID, source.VideoRef)
	if err != nil || row == nil {
		return "", err
	}
	return row.Caption, nil
}

type influencerExploreCaptionWriteOptions struct {
	dryRun            bool
	keepFirstPostText bool
}

func writeInfluencerExploreOriginalCaption(ctx context.Context, entry model.InfluencerExploreOriginalCaption, options influencerExploreCaptionWriteOptions) (string, error) {
	// Read first to make dry runs and idempotent imports use the same conflict rules.
	existing, err := model.GetInfluencerExploreOriginalCaption(ctx, entry.Surface, entry.TemplateID, entry.VideoRef)
	if err != nil {
		return "", err
	}
	if existing == nil {
		if options.dryRun {
			return "would_insert", nil
		}
		inserted, err := model.InsertInfluencerExploreOriginalCaption(ctx, entry)
		if err != nil {
			return "", err
		}
		if inserted {
			return "inserted", nil
		}
		existing, err = model.GetInfluencerExploreOriginalCaption(ctx, entry.Surface, entry.TemplateID, entry.VideoRef)
		if err != nil {
			return "", err
		}
	}
	if existing == nil {
		return "", errors.New("original caption write could not be verified")
	}
	if existing.SourcePlatform == entry.SourcePlatform &&
		existing.SourcePostID == entry.SourcePostID && (existing.Caption == entry.Caption || options.keepFirstPostText) {
		return "unchanged", nil
	}
	return "conflict", nil
}

func importInfluencerExploreCaption(ctx context.Context, driver storage.StorageDriver, snapshot InfluencerExploreSnapshot,
	index influencerExploreLinkIndex, item influencerExploreCaptionInput, stageMissing, dryRun bool,
) (string, error) {
	if !influencerExploreItemIDPattern.MatchString(item.TemplateID) ||
		!isInfluencerExploreCaptionPlatform(item.SourcePlatform) || len(item.SourceURL) > 1024 {
		return "invalid", nil
	}
	target, urlErr := research.ParseTargetURL(item.SourceURL)
	if urlErr != nil || target.IsShort || target.VideoID == "" || target.URL != item.SourceURL ||
		target.Platform != item.SourcePlatform || target.VideoID != item.SourcePostID {
		return "invalid", nil
	}
	caption := buildInfluencerExploreSourceCaption(item.SourceTitle, item.SourceDescription)
	if caption == "" {
		return "invalid", nil
	}
	canonicalKey := strings.ToLower(target.Platform + ":" + target.VideoID)
	if strings.HasPrefix(item.TemplateID, "sup_") && item.TemplateID != buildPublishTemplateID(canonicalKey) {
		return "source_mismatch", nil
	}
	if entry, exists := index.ByCanonical[canonicalKey]; exists && entry.TemplateID != item.TemplateID {
		return "source_mismatch", nil
	}
	for key, entry := range index.ByCanonical {
		if entry.TemplateID == item.TemplateID && key != canonicalKey {
			return "source_mismatch", nil
		}
	}

	surface := snapshot.Surface
	videoRef := influencerExploreCaptionVideoRef(driver, surface, item.TemplateVideoURL)
	if videoRef == "" {
		return "invalid", nil
	}
	var templateMatches, mediaMatches int
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, current := range shelf {
			currentRef := influencerExploreCaptionVideoRef(driver, surface, current.VideoURL)
			if current.ID == item.TemplateID {
				templateMatches++
				if currentRef != videoRef {
					return "source_mismatch", nil
				}
			}
			if currentRef == videoRef {
				mediaMatches++
			}
		}
	}
	if templateMatches > 1 || mediaMatches > 1 || templateMatches != mediaMatches {
		return "source_mismatch", nil
	}
	if templateMatches == 0 {
		filename, owned := strings.CutPrefix(videoRef, influencerExploreMediaPrefix+surface+"/")
		if !stageMissing || !owned || item.TemplateID != buildPublishTemplateID(canonicalKey) {
			return "source_mismatch", nil
		}
		meta, err := storage.InspectObject(ctx, driver, influencerExploreMediaKey(surface, filename))
		if isInfluencerExploreNotFound(err) {
			return "source_mismatch", nil
		}
		if err != nil {
			return "", err
		}
		if meta == nil || meta.Size <= 0 {
			return "source_mismatch", nil
		}
	}
	return writeInfluencerExploreOriginalCaption(ctx, model.InfluencerExploreOriginalCaption{
		Surface:        surface,
		TemplateID:     item.TemplateID,
		VideoRef:       videoRef,
		SourcePlatform: target.Platform,
		SourcePostID:   target.VideoID,
		Caption:        caption,
	}, influencerExploreCaptionWriteOptions{dryRun: dryRun})
}

// AdminPutInfluencerExploreCaptions attaches reviewed originals to active or staged catalog media.
func AdminPutInfluencerExploreCaptions(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok || surface != influencerExploreSurfaceApp {
		influencerError(c, http.StatusBadRequest, "invalid_request", "original captions are available for the app catalog")
		return
	}
	const maxBytes = 1 << 20
	if !limitFileUploadBody(c, maxBytes) {
		return
	}
	var req struct {
		DryRun                *bool                           `json:"dry_run"`
		StageMissingTemplates bool                            `json:"stage_missing_templates"`
		Items                 []influencerExploreCaptionInput `json:"items"`
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil || common.Unmarshal(raw, &req) != nil ||
		len(req.Items) == 0 || len(req.Items) > influencerExploreCaptionMaxItems {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON with 1 to 100 caption records is required")
		return
	}

	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}
	ctx := c.Request.Context()
	surfaceMu := influencerExplorePublishMuBySrf[surface]
	surfaceMu.Lock()
	defer surfaceMu.Unlock()
	snapshot, _, err := readInfluencerExploreSnapshotFresh(ctx, driver, surface)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "failed to read explore catalog")
		return
	}
	index, err := loadInfluencerExploreLinkIndex(ctx, driver, surface)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "failed to read explore provenance")
		return
	}

	dryRun := req.DryRun == nil || *req.DryRun
	results := make([]influencerExploreCaptionWriteResult, 0, len(req.Items))
	for _, item := range req.Items {
		status, err := importInfluencerExploreCaption(ctx, driver, snapshot, index, item, req.StageMissingTemplates, dryRun)
		if err != nil {
			// Provider or database errors can contain source data.
			common.SysError("failed to import explore original caption")
			influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "failed to store explore original captions")
			return
		}
		results = append(results, influencerExploreCaptionWriteResult{TemplateID: item.TemplateID, Status: status})
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"dry_run": dryRun, "results": results}})
}
