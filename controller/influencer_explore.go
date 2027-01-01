package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/gin-gonic/gin"
)

const (
	influencerExploreSurfaceWeb       = "web"
	influencerExploreSurfaceApp       = "app"
	influencerExploreMaxManifestBytes = 8 << 20
	influencerExploreCacheTTL         = 60 * time.Second
	influencerExploreMaxItems         = 2000
	influencerExploreMediaPrefix      = "/api/influencer/explore/media/"
	influencerExplorePresignTTL       = 15 * time.Minute
)

var (
	influencerExploreFilenamePattern  = regexp.MustCompile(`^[0-9a-f]{16}\.(webp|jpg|png|mp4|mov)$`)
	influencerExploreCatalogVideoPath = regexp.MustCompile(`^/influencer/catalog/(web|app)/media/([0-9a-f]{16}\.(?:mp4|mov))$`)
	influencerExploreItemIDPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	influencerExploreSHA256Pattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)

	influencerExploreImageMIME = map[string]string{
		"image/png":  "png",
		"image/jpeg": "jpg",
		"image/webp": "webp",
	}
	influencerExploreMediaContentTypes = map[string]string{
		"webp": "image/webp",
		"jpg":  "image/jpeg",
		"png":  "image/png",
		"mp4":  "video/mp4",
		"mov":  "video/quicktime",
	}
)

// InfluencerExploreSnapshot is the surface-isolated motion presets and
// community trends payload served by GET /api/influencer/explore.
type InfluencerExploreSnapshot struct {
	Version   int                     `json:"version"`
	Surface   string                  `json:"surface,omitempty"`
	UpdatedAt string                  `json:"updated_at,omitempty"`
	Hero      []string                `json:"hero"`
	Presets   []InfluencerExploreItem `json:"presets"`
	Community []InfluencerExploreItem `json:"community"`
}

// InfluencerExploreItem matches the frontend MotionExplorePreset contract while
// omitting upstream scrape provenance fields.
type InfluencerExploreItem struct {
	ID             string                           `json:"id"`
	Title          string                           `json:"title"`
	Description    string                           `json:"description,omitempty"`
	Prompt         string                           `json:"prompt,omitempty"`
	Mode           string                           `json:"mode"`
	VideoURL       string                           `json:"videoUrl"`
	ThumbPath      string                           `json:"thumbPath"`
	ThumbKey       string                           `json:"thumbKey,omitempty"`
	DurationSec    int                              `json:"durationSec"`
	JobSetType     string                           `json:"jobSetType,omitempty"`
	Category       string                           `json:"category,omitempty"`
	Tags           []string                         `json:"tags,omitempty"`
	ActionType     string                           `json:"actionType,omitempty"`
	AestheticStyle string                           `json:"aestheticStyle,omitempty"`
	Framing        string                           `json:"framing,omitempty"`
	UseCases       []string                         `json:"useCases,omitempty"`
	RecTraceID     string                           `json:"recTraceId,omitempty"`
	PoolStage      string                           `json:"poolStage,omitempty"`
	SourceChannel  string                           `json:"sourceChannel,omitempty"`
	VideoMetadata  *service.InfluencerVideoMetadata `json:"videoMetadata,omitempty"`
}

type influencerExploreCacheEntry struct {
	snapshot  InfluencerExploreSnapshot
	etag      string
	expiresAt time.Time
	driver    storage.StorageDriver
}

var (
	influencerExploreCacheMu sync.RWMutex
	influencerExploreCache   = map[string]influencerExploreCacheEntry{}
)

func parseInfluencerExploreSurface(raw string, defaultWeb bool) (string, bool) {
	surface := strings.ToLower(strings.TrimSpace(raw))
	if surface == "" && defaultWeb {
		return influencerExploreSurfaceWeb, true
	}
	if surface == influencerExploreSurfaceWeb || surface == influencerExploreSurfaceApp {
		return surface, true
	}
	return "", false
}

func influencerExploreManifestKey(surface string) string {
	return "influencer/catalog/" + surface + "/motion-explore.json"
}

func influencerExploreMediaKey(surface, filename string) string {
	return "influencer/catalog/" + surface + "/media/" + filename
}

func emptyInfluencerExploreSnapshot(surface string) InfluencerExploreSnapshot {
	return InfluencerExploreSnapshot{
		Version:   1,
		Surface:   surface,
		Hero:      []string{},
		Presets:   []InfluencerExploreItem{},
		Community: []InfluencerExploreItem{},
	}
}

func invalidateInfluencerExploreCache(surface string) {
	influencerExploreCacheMu.Lock()
	delete(influencerExploreCache, surface)
	influencerExploreCacheMu.Unlock()
}

func isInfluencerExploreNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, storage.ErrObjectNotFound) || errors.Is(err, os.ErrNotExist) {
		return true
	}
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		code := coded.ErrorCode()
		if code == "NoSuchKey" || code == "NotFound" {
			return true
		}
	}
	return false
}

func loadInfluencerExploreSnapshot(ctx context.Context, driver storage.StorageDriver, surface string) (InfluencerExploreSnapshot, string, error) {
	now := time.Now()
	influencerExploreCacheMu.RLock()
	cached, ok := influencerExploreCache[surface]
	influencerExploreCacheMu.RUnlock()
	if ok && cached.driver == driver && cached.expiresAt.After(now) {
		return cached.snapshot, cached.etag, nil
	}

	snapshot, etag, err := readInfluencerExploreSnapshotFresh(ctx, driver, surface)
	if err != nil {
		return InfluencerExploreSnapshot{}, "", err
	}

	influencerExploreCacheMu.Lock()
	influencerExploreCache[surface] = influencerExploreCacheEntry{
		snapshot:  snapshot,
		etag:      etag,
		expiresAt: now.Add(influencerExploreCacheTTL),
		driver:    driver,
	}
	influencerExploreCacheMu.Unlock()
	return snapshot, etag, nil
}

func readInfluencerExploreSnapshotFresh(ctx context.Context, driver storage.StorageDriver, surface string) (InfluencerExploreSnapshot, string, error) {
	key := influencerExploreManifestKey(surface)
	var snapshot InfluencerExploreSnapshot
	missing := false

	// Check Head first because R2StorageDriver.Get wraps S3 errors without ErrObjectNotFound.
	if metaReader, hasHead := driver.(storage.MetadataReader); hasHead {
		if _, err := metaReader.Head(ctx, key); err != nil {
			if isInfluencerExploreNotFound(err) {
				missing = true
			} else {
				return InfluencerExploreSnapshot{}, "", err
			}
		}
	}

	if !missing {
		reader, _, _, err := driver.Get(ctx, key)
		if err != nil {
			if !isInfluencerExploreNotFound(err) {
				return InfluencerExploreSnapshot{}, "", err
			}
			missing = true
		} else {
			defer reader.Close()
			raw, readErr := io.ReadAll(io.LimitReader(reader, influencerExploreMaxManifestBytes+1))
			if readErr != nil {
				return InfluencerExploreSnapshot{}, "", readErr
			}
			if len(raw) > influencerExploreMaxManifestBytes {
				return InfluencerExploreSnapshot{}, "", errors.New("explore manifest exceeds size limit")
			}
			if err := common.Unmarshal(raw, &snapshot); err != nil {
				return InfluencerExploreSnapshot{}, "", err
			}
			normalizeInfluencerExploreSnapshot(&snapshot, surface)
		}
	}

	if missing {
		if surface == influencerExploreSurfaceWeb {
			snapshot = builtinWebExploreSnapshot()
		} else {
			snapshot = emptyInfluencerExploreSnapshot(surface)
		}
	}
	canonical, err := common.Marshal(snapshot)
	if err != nil {
		return InfluencerExploreSnapshot{}, "", err
	}
	etag := fmt.Sprintf("\"%s\"", influencerPresetDigest(canonical))
	return snapshot, etag, nil
}

func normalizeInfluencerExploreSnapshot(snapshot *InfluencerExploreSnapshot, surface string) {
	if snapshot.Version == 0 {
		snapshot.Version = 1
	}
	snapshot.Surface = surface
	if snapshot.Hero == nil {
		snapshot.Hero = []string{}
	}
	if snapshot.Presets == nil {
		snapshot.Presets = []InfluencerExploreItem{}
	}
	if snapshot.Community == nil {
		snapshot.Community = []InfluencerExploreItem{}
	}
}

func builtinWebExploreSnapshot() InfluencerExploreSnapshot {
	src := influencer.BuiltinWebExplore()
	convert := func(items []influencer.BuiltinExploreItem) []InfluencerExploreItem {
		out := make([]InfluencerExploreItem, len(items))
		for i, item := range items {
			var meta *service.InfluencerVideoMetadata
			if item.VideoMetadata != nil {
				m := service.InfluencerVideoMetadata{
					Duration:      item.VideoMetadata.Duration,
					VideoDuration: item.VideoMetadata.VideoDuration,
					Width:         item.VideoMetadata.Width,
					Height:        item.VideoMetadata.Height,
					FrameRate:     item.VideoMetadata.FrameRate,
					VideoCodec:    item.VideoMetadata.VideoCodec,
					AudioCodec:    item.VideoMetadata.AudioCodec,
					Container:     item.VideoMetadata.Container,
					SizeBytes:     item.VideoMetadata.SizeBytes,
				}
				meta = &m
			}
			out[i] = InfluencerExploreItem{
				ID:            item.ID,
				Title:         item.Title,
				Description:   item.Description,
				Prompt:        item.Prompt,
				Mode:          item.Mode,
				VideoURL:      item.VideoURL,
				ThumbPath:     item.ThumbPath,
				DurationSec:   item.DurationSec,
				Category:      item.Category,
				Tags:          item.Tags,
				VideoMetadata: meta,
			}
		}
		return out
	}
	snapshot := InfluencerExploreSnapshot{
		Version:   src.Version,
		Surface:   influencerExploreSurfaceWeb,
		Hero:      src.Hero,
		Presets:   convert(src.Presets),
		Community: convert(src.Community),
	}
	normalizeInfluencerExploreSnapshot(&snapshot, influencerExploreSurfaceWeb)
	return snapshot
}

// GetInfluencerExplore handles GET /api/influencer/explore?surface=web|app.
func GetInfluencerExplore(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Query("surface"), true)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}
	snapshot, etag, err := loadInfluencerExploreSnapshot(c.Request.Context(), driver, surface)
	if err != nil {
		common.SysError("load influencer explore manifest failed (" + surface + "): " + err.Error())
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "failed to read explore catalog")
		return
	}
	c.Header("ETag", etag)
	c.Header("Cache-Control", "private, max-age=60")
	c.Header("Vary", "Accept-Encoding")
	if common.ETagMatches(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": snapshot, "etag": etag})
}

// GetInfluencerExploreMedia handles GET /api/influencer/explore/media/:surface/:filename.
func GetInfluencerExploreMedia(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		writeInfluencerPresetAssetError(c)
		return
	}
	filename := strings.TrimSpace(c.Param("filename"))
	if !influencerExploreFilenamePattern.MatchString(filename) {
		writeInfluencerPresetAssetError(c)
		return
	}
	driver := storage.GetStorageDriver()
	if driver == nil {
		writeInfluencerPresetAssetError(c)
		return
	}
	key := influencerExploreMediaKey(surface, filename)
	if driver.IsR2() {
		if publicURL := driver.GetPublicURL(key); isIsolatedPublicFileURL(c, publicURL) {
			c.Header("Cache-Control", "private, max-age=300")
			c.Redirect(http.StatusFound, publicURL)
			return
		}
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Minute)
	defer cancel()
	reader, storedMIME, size, err := driver.Get(ctx, key)
	if err != nil {
		writeInfluencerPresetAssetError(c)
		return
	}
	defer reader.Close()

	ext := strings.TrimPrefix(strings.ToLower(filename[strings.LastIndexByte(filename, '.'):]), ".")
	contentType := influencerExploreMediaContentTypes[ext]
	if contentType == "" {
		contentType = storedMIME
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	if rs, ok := reader.(io.ReadSeeker); ok {
		c.Header("Content-Type", contentType)
		http.ServeContent(c.Writer, c.Request, filename, time.Time{}, rs)
		return
	}
	c.DataFromReader(http.StatusOK, size, contentType, reader, nil)
}

// AdminPutInfluencerExplore handles PUT /api/influencer/admin/explore/:surface.
func AdminPutInfluencerExplore(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	if !limitFileUploadBody(c, influencerExploreMaxManifestBytes) {
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "failed to read explore manifest")
		return
	}
	var snapshot InfluencerExploreSnapshot
	if err := common.Unmarshal(raw, &snapshot); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON manifest is required")
		return
	}
	if err := validateAndNormalizeInfluencerExploreSnapshot(&snapshot, surface); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}
	surfaceMu := influencerExplorePublishMuBySrf[surface]
	if surfaceMu != nil {
		surfaceMu.Lock()
		defer surfaceMu.Unlock()
	}
	encoded, err := common.Marshal(snapshot)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "internal_error", "failed to encode explore manifest")
		return
	}
	if _, err := driver.Upload(c.Request.Context(), influencerExploreManifestKey(surface), encoded, "application/json"); err != nil {
		common.SysError("upload influencer explore manifest failed (" + surface + "): " + err.Error())
		influencerError(c, http.StatusInternalServerError, "storage_failed", "failed to store explore manifest")
		return
	}
	invalidateInfluencerExploreCache(surface)
	if err := syncInfluencerExploreFeatures(c.Request.Context(), surface, snapshot); err != nil {
		common.SysError("sync influencer explore features failed (" + surface + "): " + err.Error())
	}
	etag := fmt.Sprintf("\"%s\"", influencerPresetDigest(encoded))
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":    surface,
			"etag":       etag,
			"presets":    len(snapshot.Presets),
			"community":  len(snapshot.Community),
			"updated_at": snapshot.UpdatedAt,
		},
	})
}

func validateAndNormalizeInfluencerExploreSnapshot(snapshot *InfluencerExploreSnapshot, surface string) error {
	if snapshot.Version < 0 {
		return errors.New("version must be positive")
	}
	normalizeInfluencerExploreSnapshot(snapshot, surface)
	if len(snapshot.Presets)+len(snapshot.Community) > influencerExploreMaxItems {
		return fmt.Errorf("total items exceed %d", influencerExploreMaxItems)
	}
	if err := validateInfluencerExploreShelf("presets", surface, snapshot.Presets); err != nil {
		return err
	}
	if err := validateInfluencerExploreShelf("community", surface, snapshot.Community); err != nil {
		return err
	}
	snapshot.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return nil
}

func validateInfluencerExploreShelf(shelf, surface string, items []InfluencerExploreItem) error {
	seen := make(map[string]struct{}, len(items))
	for i := range items {
		item := &items[i]
		item.ID = strings.TrimSpace(item.ID)
		if !influencerExploreItemIDPattern.MatchString(item.ID) {
			return fmt.Errorf("%s[%d].id is invalid", shelf, i)
		}
		if _, dup := seen[item.ID]; dup {
			return fmt.Errorf("%s[%d].id %q is duplicated", shelf, i, item.ID)
		}
		seen[item.ID] = struct{}{}

		item.Title = strings.TrimSpace(item.Title)
		if item.Title == "" || utf8.RuneCountInString(item.Title) > influencerPresetNameMaxLength {
			return fmt.Errorf("%s[%d].title must be 1 to %d characters", shelf, i, influencerPresetNameMaxLength)
		}
		item.Mode = strings.TrimSpace(item.Mode)
		if item.Mode != "motion" && item.Mode != "replace" && item.Mode != "recreate" {
			return fmt.Errorf("%s[%d].mode must be motion, replace, or recreate", shelf, i)
		}
		if item.DurationSec < 1 || item.DurationSec > 300 {
			return fmt.Errorf("%s[%d].durationSec must be between 1 and 300", shelf, i)
		}
		item.VideoURL = strings.TrimSpace(item.VideoURL)
		if !isSafeInfluencerExploreMediaRef(item.VideoURL, surface, false) {
			return fmt.Errorf("%s[%d].videoUrl must be https or same-surface media path", shelf, i)
		}
		item.ThumbPath = strings.TrimSpace(item.ThumbPath)
		if !isSafeInfluencerExploreMediaRef(item.ThumbPath, surface, true) {
			return fmt.Errorf("%s[%d].thumbPath must be https or same-surface media path", shelf, i)
		}
		item.Category = strings.TrimSpace(item.Category)
		if utf8.RuneCountInString(item.Category) > 64 {
			return fmt.Errorf("%s[%d].category exceeds 64 characters", shelf, i)
		}
		if len(item.Tags) > 20 {
			return fmt.Errorf("%s[%d].tags exceeds 20 entries", shelf, i)
		}
		for idx, tag := range item.Tags {
			trimmed := strings.TrimSpace(tag)
			if trimmed == "" || utf8.RuneCountInString(trimmed) > 40 {
				return fmt.Errorf("%s[%d].tags[%d] is invalid", shelf, i, idx)
			}
			item.Tags[idx] = trimmed
		}
	}
	return nil
}

func isSafeInfluencerExploreMediaRef(raw, surface string, allowWebLegacyThumb bool) bool {
	if raw == "" || len(raw) > 2048 || strings.ContainsAny(raw, "\r\n") {
		return false
	}
	if filename, ok := strings.CutPrefix(raw, influencerExploreMediaPrefix+surface+"/"); ok {
		return influencerExploreFilenamePattern.MatchString(filename)
	}
	if allowWebLegacyThumb && surface == influencerExploreSurfaceWeb {
		if filename, ok := strings.CutPrefix(raw, "/influencer-motion/"); ok {
			return filename != "" && !strings.ContainsAny(filename, "/\\?#")
		}
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil && parsed.Fragment == ""
}

// AdminUploadInfluencerExploreAsset handles POST /api/influencer/admin/explore/:surface/assets.
func AdminUploadInfluencerExploreAsset(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	if !limitFileUploadBody(c, service.InfluencerVideoMaxBytes+(1<<20)) {
		return
	}
	fileHeader, err := c.FormFile("file")
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_param", "multipart field file is required")
		return
	}
	if fileHeader.Size <= 0 || fileHeader.Size > service.InfluencerVideoMaxBytes {
		influencerError(c, http.StatusBadRequest, "invalid_param", "file size is out of bounds")
		return
	}
	opened, err := fileHeader.Open()
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_param", "uploaded file could not be read")
		return
	}
	defer opened.Close()

	data, err := io.ReadAll(io.LimitReader(opened, service.InfluencerVideoMaxBytes+1))
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_param", "uploaded file could not be read")
		return
	}
	if len(data) == 0 || int64(len(data)) > service.InfluencerVideoMaxBytes {
		influencerError(c, http.StatusBadRequest, "invalid_param", "file size is out of bounds")
		return
	}

	mimeType, ext, width, height, err := sniffInfluencerExploreAsset(data)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_param", err.Error())
		return
	}

	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}
	filename := influencerPresetDigest(data) + "." + ext
	key := influencerExploreMediaKey(surface, filename)
	if _, err := driver.Upload(c.Request.Context(), key, data, mimeType); err != nil {
		common.SysError("upload influencer explore asset failed: " + err.Error())
		influencerError(c, http.StatusInternalServerError, "storage_failed", "failed to store asset")
		return
	}

	mediaPath := influencerExploreMediaPrefix + surface + "/" + filename
	deliveryURL := mediaPath
	if driver.IsR2() {
		if publicURL := driver.GetPublicURL(key); isIsolatedPublicFileURL(c, publicURL) {
			deliveryURL = publicURL
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":    surface,
			"filename":   filename,
			"key":        key,
			"url":        deliveryURL,
			"path":       mediaPath,
			"mime_type":  mimeType,
			"size_bytes": len(data),
			"width":      width,
			"height":     height,
		},
	})
}

func sniffInfluencerExploreAsset(data []byte) (mimeType string, ext string, width int, height int, err error) {
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
	if imageExt, ok := influencerExploreImageMIME[detected]; ok {
		if len(data) > influencerPresetMaxAssetBytes {
			return "", "", 0, 0, fmt.Errorf("image exceeds %d bytes", influencerPresetMaxAssetBytes)
		}
		w, h := influencerPresetImageSize(data)
		return detected, imageExt, w, h, nil
	}
	if videoMIME, videoExt, ok := detectInfluencerExploreVideoContainer(data); ok {
		return videoMIME, videoExt, 0, 0, nil
	}
	return "", "", 0, 0, fmt.Errorf("unsupported media type %q", detected)
}

func detectInfluencerExploreVideoContainer(data []byte) (string, string, bool) {
	if len(data) < 16 || string(data[4:8]) != "ftyp" {
		return "", "", false
	}
	majorBrand := string(data[8:12])
	switch majorBrand {
	case "M4A ", "M4B ", "M4P ", "avif", "avis", "heic", "heix", "hevc", "hevx", "mif1", "msf1":
		return "", "", false
	}
	if majorBrand == "qt  " {
		return "video/quicktime", "mov", true
	}
	boxEnd := min(len(data), 128)
	for offset := 8; offset+4 <= boxEnd; offset += 4 {
		if offset == 12 {
			continue // minor_version is not a brand entry.
		}
		switch string(data[offset : offset+4]) {
		case "qt  ":
			return "video/quicktime", "mov", true
		case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "iso7", "iso8", "iso9", "mp41", "mp42", "avc1", "hvc1", "hev1":
			return "video/mp4", "mp4", true
		}
	}
	return "", "", false
}

// AdminPresignInfluencerExploreAsset handles POST /api/influencer/admin/explore/:surface/assets/presign.
func AdminPresignInfluencerExploreAsset(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	if !limitFileUploadBody(c, maxUploadMetadataBytes) {
		return
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "failed to read presign request")
		return
	}
	var req struct {
		SHA256   string `json:"sha256"`
		MimeType string `json:"mime_type"`
		FileSize int64  `json:"file_size"`
	}
	if err := common.Unmarshal(raw, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "valid JSON body is required")
		return
	}
	digest := strings.ToLower(strings.TrimSpace(req.SHA256))
	if !influencerExploreSHA256Pattern.MatchString(digest) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "sha256 must be a 64-character hex string")
		return
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(req.MimeType, ";")[0]))
	ext, maxBytes, ok := influencerExplorePresignSpec(mimeType)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported mime_type")
		return
	}
	if req.FileSize <= 0 || req.FileSize > maxBytes {
		influencerError(c, http.StatusBadRequest, "invalid_request", fmt.Sprintf("file_size must be between 1 and %d bytes", maxBytes))
		return
	}
	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "storage backend is unavailable")
		return
	}

	filename := digest[:16] + "." + ext
	key := influencerExploreMediaKey(surface, filename)
	ticket, err := driver.PresignPut(c.Request.Context(), key, mimeType, req.FileSize, influencerExplorePresignTTL)
	if err != nil {
		if errors.Is(err, storage.ErrPresignUnsupported) {
			influencerError(c, http.StatusNotImplemented, "presign_unsupported", "storage backend does not support presigned uploads")
			return
		}
		common.SysError("presign influencer explore asset failed: " + err.Error())
		influencerError(c, http.StatusInternalServerError, "storage_failed", "failed to presign asset upload")
		return
	}

	mediaPath := influencerExploreMediaPrefix + surface + "/" + filename
	deliveryURL := mediaPath
	if driver.IsR2() {
		if publicURL := driver.GetPublicURL(key); isIsolatedPublicFileURL(c, publicURL) {
			deliveryURL = publicURL
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface":        surface,
			"filename":       filename,
			"key":            key,
			"url":            deliveryURL,
			"path":           mediaPath,
			"upload_url":     ticket.URL,
			"upload_method":  ticket.Method,
			"upload_headers": ticket.Headers,
			"expires_at":     ticket.ExpiresAt.Unix(),
		},
	})
}

func influencerExplorePresignSpec(mimeType string) (ext string, maxBytes int64, ok bool) {
	if imageExt, isImage := influencerExploreImageMIME[mimeType]; isImage {
		return imageExt, influencerPresetMaxAssetBytes, true
	}
	switch mimeType {
	case "video/mp4":
		return "mp4", service.InfluencerVideoMaxBytes, true
	case "video/quicktime", "video/x-quicktime":
		return "mov", service.InfluencerVideoMaxBytes, true
	default:
		return "", 0, false
	}
}

func isInfluencerExploreVideoReference(ctx context.Context, raw string) (bool, error) {
	_, ok, err := lookupInfluencerExploreVideoReference(ctx, raw)
	return ok, err
}

type influencerExploreVideoMatch struct {
	Item      InfluencerExploreItem
	Surface   string
	VideoRef  string
	Ambiguous bool
}

func lookupInfluencerExploreVideoReference(ctx context.Context, raw string) (InfluencerExploreItem, bool, error) {
	match, err := findInfluencerExploreVideoMatch(ctx, raw)
	if err != nil || match == nil {
		return InfluencerExploreItem{}, false, err
	}
	return match.Item, true, nil
}

func findInfluencerExploreVideoMatch(ctx context.Context, raw string) (*influencerExploreVideoMatch, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.RawQuery != "" || parsed.RawPath != "" || parsed.User != nil || parsed.Fragment != "" {
		return nil, nil
	}
	if matches := influencerExploreCatalogVideoPath.FindStringSubmatch(parsed.Path); len(matches) == 3 {
		surface, filename := matches[1], matches[2]
		driver := storage.GetStorageDriver()
		if driver == nil || !driver.IsR2() {
			return nil, nil
		}
		key := influencerExploreMediaKey(surface, filename)
		if driver.GetPublicURL(key) != raw {
			return nil, nil
		}
		snapshot, _, err := loadInfluencerExploreSnapshot(ctx, driver, surface)
		if err != nil {
			return nil, err
		}
		relativeRef := influencerExploreMediaPrefix + surface + "/" + filename
		return matchInfluencerExploreVideoInSnapshot(snapshot, raw, relativeRef), nil
	}
	if parsed.Host == "files.omnimux.ai" && influencerBuiltinVideoPath.MatchString(parsed.Path) {
		var snapshot InfluencerExploreSnapshot
		if driver := storage.GetStorageDriver(); driver != nil && driver.IsR2() {
			loaded, _, err := loadInfluencerExploreSnapshot(ctx, driver, influencerExploreSurfaceWeb)
			if err != nil {
				return nil, err
			}
			snapshot = loaded
		} else {
			snapshot = builtinWebExploreSnapshot()
		}
		return matchInfluencerExploreVideoInSnapshot(snapshot, raw, raw), nil
	}
	return nil, nil
}

func matchInfluencerExploreVideoInSnapshot(snapshot InfluencerExploreSnapshot, raw, videoRef string) *influencerExploreVideoMatch {
	var match *influencerExploreVideoMatch
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			if item.VideoURL != raw && item.VideoURL != videoRef {
				continue
			}
			if match != nil {
				match.Ambiguous = true
				return match
			}
			match = &influencerExploreVideoMatch{Item: item, Surface: snapshot.Surface, VideoRef: videoRef}
		}
	}
	return match
}

func influencerExploreTrustedDurationSec(item InfluencerExploreItem) int {
	var sec float64
	if item.VideoMetadata != nil {
		sec = item.VideoMetadata.VideoDuration
		if sec <= 0 {
			sec = item.VideoMetadata.Duration
		}
	}
	if sec <= 0 && item.DurationSec > 0 {
		sec = float64(item.DurationSec)
	}
	if sec <= 0 || math.IsNaN(sec) || math.IsInf(sec, 0) ||
		sec < float64(service.InfluencerRecreateMinSeconds)-0.5 ||
		sec > float64(service.InfluencerRecreateMaxSeconds)+0.5 {
		return 0
	}
	rounded := int(math.Round(sec))
	if rounded < service.InfluencerRecreateMinSeconds || rounded > service.InfluencerRecreateMaxSeconds {
		return 0
	}
	return rounded
}
