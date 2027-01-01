package controller

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
)

const (
	influencerExploreMinShortEdgePx  = 480
	influencerExploreMaxIndexBytes   = 4 << 20
	influencerPublishDownloadLimit   = 60 * time.Second
	influencerPublishAsyncMaxQueued  = 12
	influencerPublishAsyncMaxWorkers = 3
	influencerPublishAsyncJobTTL     = 24 * time.Hour
	influencerPublishAsyncMaxJobList = 30
	influencerPublishAsyncJobTimeout = 4 * time.Minute
)

var (
	influencerExploreShareURLRe     = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	influencerExploreTrailingPunct  = regexp.MustCompile(`[.,!?;:'"\]}]+$`)
	influencerExploreDirectVideoRe  = regexp.MustCompile(`(?i)\.(mp4|mov)$`)
	influencerExplorePublishMuBySrf = map[string]*sync.Mutex{
		influencerExploreSurfaceApp: {},
		influencerExploreSurfaceWeb: {},
	}
	influencerExploreInFlightMu      sync.Mutex
	influencerExploreInFlightKeys    = map[string]struct{}{}
	influencerPublishAsyncQueueSlots = make(chan struct{}, influencerPublishAsyncMaxQueued)
	influencerPublishAsyncWorkerSem  = make(chan struct{}, influencerPublishAsyncMaxWorkers)
	influencerPublishJobMu           sync.RWMutex
	influencerPublishJobsMem         = map[string]InfluencerExplorePublishJob{}
	influencerPublishJobOrderMem     = map[string][]string{}
)

// InfluencerExplorePublishJobStatus tracks the lifecycle of an async publish-link job.
type InfluencerExplorePublishJobStatus string

const (
	InfluencerExplorePublishJobQueued    InfluencerExplorePublishJobStatus = "queued"
	InfluencerExplorePublishJobRunning   InfluencerExplorePublishJobStatus = "running"
	InfluencerExplorePublishJobSucceeded InfluencerExplorePublishJobStatus = "succeeded"
	InfluencerExplorePublishJobDuplicate InfluencerExplorePublishJobStatus = "duplicate"
	InfluencerExplorePublishJobFailed    InfluencerExplorePublishJobStatus = "failed"
)

// InfluencerExplorePublishJob is returned by async publish-link enqueue and job list endpoints.
type InfluencerExplorePublishJob struct {
	ID                string                              `json:"id"`
	Surface           string                              `json:"surface"`
	UserID            int                                 `json:"user_id"`
	SourceURL         string                              `json:"source_url"`
	Platform          string                              `json:"platform"`
	Status            InfluencerExplorePublishJobStatus   `json:"status"`
	ErrorCode         string                              `json:"error_code,omitempty"`
	ErrorMessage      string                              `json:"error_message,omitempty"`
	DuplicateReason   string                              `json:"duplicate_reason,omitempty"`
	Template          *InfluencerExploreItem              `json:"template,omitempty"`
	CategoryLabel     string                              `json:"category_label,omitempty"`
	ExistingTemplate  *InfluencerExploreItem              `json:"existing_template,omitempty"`
	Stage             string                              `json:"stage,omitempty"`
	ExtractElements   []string                            `json:"extract_elements,omitempty"`
	ExtractedElements []InfluencerPublishExtractedElement `json:"extracted_elements,omitempty"`
	CreatedAt         string                              `json:"created_at"`
	UpdatedAt         string                              `json:"updated_at"`
}

func influencerPublishJobKey(surface, jobID string) string {
	return "influencer:explore:publish_job:" + surface + ":" + jobID
}

func influencerPublishJobListKey(surface string, userID int) string {
	return "influencer:explore:publish_jobs:" + surface + ":" + strconv.Itoa(userID)
}

func newPublishJobID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
		return "pub_" + hex.EncodeToString(sum[:8])
	}
	return "pub_" + hex.EncodeToString(b[:])
}

func cloneExploreItem(item *InfluencerExploreItem) *InfluencerExploreItem {
	if item == nil {
		return nil
	}
	copied := *item
	if item.Tags != nil {
		copied.Tags = append([]string(nil), item.Tags...)
	}
	if item.UseCases != nil {
		copied.UseCases = append([]string(nil), item.UseCases...)
	}
	if item.VideoMetadata != nil {
		meta := *item.VideoMetadata
		copied.VideoMetadata = &meta
	}
	return &copied
}

func clonePublishJob(job InfluencerExplorePublishJob) InfluencerExplorePublishJob {
	job.Template = cloneExploreItem(job.Template)
	job.ExistingTemplate = cloneExploreItem(job.ExistingTemplate)
	if job.ExtractElements != nil {
		job.ExtractElements = append([]string(nil), job.ExtractElements...)
	}
	job.ExtractedElements = cloneExtractedElements(job.ExtractedElements)
	return job
}

func saveInfluencerExplorePublishJob(ctx context.Context, job InfluencerExplorePublishJob, recordInList bool) (InfluencerExplorePublishJob, error) {
	job.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if job.CreatedAt == "" {
		job.CreatedAt = job.UpdatedAt
	}
	if common.RedisEnabled && common.RDB != nil {
		encoded, err := common.Marshal(job)
		if err != nil {
			return job, err
		}
		jobKey := influencerPublishJobKey(job.Surface, job.ID)
		if err := common.RDB.Set(ctx, jobKey, string(encoded), influencerPublishAsyncJobTTL).Err(); err != nil {
			return job, err
		}
		if recordInList {
			listKey := influencerPublishJobListKey(job.Surface, job.UserID)
			pipe := common.RDB.Pipeline()
			pipe.LPush(ctx, listKey, job.ID)
			pipe.LTrim(ctx, listKey, 0, influencerPublishAsyncMaxJobList-1)
			pipe.Expire(ctx, listKey, influencerPublishAsyncJobTTL)
			if _, err := pipe.Exec(ctx); err != nil {
				return job, err
			}
		}
		return job, nil
	}

	influencerPublishJobMu.Lock()
	defer influencerPublishJobMu.Unlock()
	mapKey := influencerPublishJobKey(job.Surface, job.ID)
	influencerPublishJobsMem[mapKey] = clonePublishJob(job)
	if recordInList {
		listKey := influencerPublishJobListKey(job.Surface, job.UserID)
		order := append([]string{job.ID}, influencerPublishJobOrderMem[listKey]...)
		if len(order) > influencerPublishAsyncMaxJobList {
			for _, droppedID := range order[influencerPublishAsyncMaxJobList:] {
				delete(influencerPublishJobsMem, influencerPublishJobKey(job.Surface, droppedID))
			}
			order = order[:influencerPublishAsyncMaxJobList]
		}
		influencerPublishJobOrderMem[listKey] = order
	}
	return job, nil
}

func listInfluencerExplorePublishJobs(ctx context.Context, surface string, userID int, limit int) ([]InfluencerExplorePublishJob, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > influencerPublishAsyncMaxJobList {
		limit = influencerPublishAsyncMaxJobList
	}

	if common.RedisEnabled && common.RDB != nil {
		listKey := influencerPublishJobListKey(surface, userID)
		ids, err := common.RDB.LRange(ctx, listKey, 0, int64(limit-1)).Result()
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return []InfluencerExplorePublishJob{}, nil
		}
		keys := make([]string, len(ids))
		for i, id := range ids {
			keys[i] = influencerPublishJobKey(surface, id)
		}
		rawVals, err := common.RDB.MGet(ctx, keys...).Result()
		if err != nil {
			return nil, err
		}
		jobs := make([]InfluencerExplorePublishJob, 0, len(rawVals))
		for _, raw := range rawVals {
			if raw == nil {
				continue
			}
			rawStr, ok := raw.(string)
			if !ok || rawStr == "" {
				continue
			}
			var job InfluencerExplorePublishJob
			if err := common.Unmarshal([]byte(rawStr), &job); err != nil {
				continue
			}
			if job.Surface != surface || job.UserID != userID {
				continue
			}
			jobs = append(jobs, job)
		}
		return jobs, nil
	}

	influencerPublishJobMu.RLock()
	defer influencerPublishJobMu.RUnlock()
	listKey := influencerPublishJobListKey(surface, userID)
	ids := influencerPublishJobOrderMem[listKey]
	if len(ids) == 0 {
		return []InfluencerExplorePublishJob{}, nil
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	cutoff := time.Now().UTC().Add(-influencerPublishAsyncJobTTL)
	jobs := make([]InfluencerExplorePublishJob, 0, len(ids))
	for _, id := range ids {
		job, ok := influencerPublishJobsMem[influencerPublishJobKey(surface, id)]
		if !ok || job.Surface != surface || job.UserID != userID {
			continue
		}
		if ts, err := time.Parse(time.RFC3339Nano, job.UpdatedAt); err == nil && ts.Before(cutoff) {
			continue
		}
		jobs = append(jobs, clonePublishJob(job))
	}
	return jobs, nil
}

// newDetachedPublishGinContext builds a minimal gin.Context for background execution
// while retaining gin's engine pointer (needed by ClientIP during consume logging)
// without retaining the recycled HTTP body, credentials, ResponseWriter, or mutable
// request-scoped audit/token middleware pointers.
func newDetachedPublishGinContext(ctx context.Context, src *gin.Context) *gin.Context {
	bgGin := src.Copy()
	bgGin.Keys = map[string]any{}
	bgGin.Params = nil
	allowKeys := []string{
		common.RequestIdKey,
		common.UpstreamRequestIdKey,
		"id",
		"username",
		"group",
		"token_quota",
		string(constant.ContextKeyUserGroup),
		string(constant.ContextKeyUserSetting),
		string(constant.ContextKeyLanguage),
	}
	for _, key := range allowKeys {
		if val, ok := src.Get(key); ok {
			bgGin.Set(key, val)
		}
	}
	if src.Request != nil {
		req := (&http.Request{
			Method:     src.Request.Method,
			URL:        src.Request.URL,
			Host:       src.Request.Host,
			TLS:        src.Request.TLS,
			RemoteAddr: src.Request.RemoteAddr,
			Body:       http.NoBody,
			Header:     make(http.Header),
		}).WithContext(ctx)
		for _, hdr := range []string{"X-Forwarded-Proto", "Accept-Language", "X-Forwarded-For", "X-Real-IP"} {
			if val := src.Request.Header.Get(hdr); val != "" {
				req.Header.Set(hdr, val)
			}
		}
		bgGin.Request = req
	}
	return bgGin
}

// influencerExploreResearchVideoFn resolves a supported social link into internal
// upstream media details. Tests replace it to stay network-free.
var influencerExploreResearchVideoFn = func(ctx context.Context, req research.VideoRequest, charge research.ChargeCallback) (*research.ResolvedVideo, *research.DryRunPreview, *research.ResearchError) {
	svc := researchServiceFactory()
	return svc.Video(ctx, req, charge)
}

// influencerExploreDownloadVideoFn streams an SSRF-checked resolved platform
// video or direct HTTPS video link to disk while computing SHA-256 and sniffing
// header bytes. Tests replace it.
var influencerExploreDownloadVideoFn = downloadExplorePublishVideoToFile

// influencerExploreDownloadCoverFn performs an SSRF-checked fetch for a small
// fallback cover image. Tests replace it.
var influencerExploreDownloadCoverFn = downloadExplorePublishCover

// influencerExploreLinkIndex is stored privately under each surface's R2 prefix
// (never served by public routes) to enforce multi-layer anti-duplicate publishing.
type influencerExploreLinkIndex struct {
	Version       int                                        `json:"version"`
	UpdatedAt     string                                     `json:"updated_at,omitempty"`
	ByCanonical   map[string]influencerExploreLinkIndexEntry `json:"by_canonical"`
	BySourceURL   map[string]influencerExploreLinkIndexEntry `json:"by_source_url"`
	ByVideoSHA256 map[string]influencerExploreLinkIndexEntry `json:"by_video_sha256"`
}

type influencerExploreLinkIndexEntry struct {
	TemplateID  string `json:"template_id"`
	Platform    string `json:"platform,omitempty"`
	VideoSHA256 string `json:"video_sha256,omitempty"`
	PublishedAt string `json:"published_at"`
}

func influencerExploreLinkIndexKey(surface string) string {
	return "influencer/catalog/" + surface + "/publish-link-index.json"
}

func emptyInfluencerExploreLinkIndex() influencerExploreLinkIndex {
	return influencerExploreLinkIndex{
		Version:       1,
		ByCanonical:   map[string]influencerExploreLinkIndexEntry{},
		BySourceURL:   map[string]influencerExploreLinkIndexEntry{},
		ByVideoSHA256: map[string]influencerExploreLinkIndexEntry{},
	}
}

func loadInfluencerExploreLinkIndex(ctx context.Context, driver storage.StorageDriver, surface string) (influencerExploreLinkIndex, error) {
	idx := emptyInfluencerExploreLinkIndex()
	key := influencerExploreLinkIndexKey(surface)

	if metaReader, hasHead := driver.(storage.MetadataReader); hasHead {
		if _, err := metaReader.Head(ctx, key); err != nil {
			if isInfluencerExploreNotFound(err) {
				return idx, nil
			}
			return idx, err
		}
	}

	reader, _, _, err := driver.Get(ctx, key)
	if err != nil {
		if isInfluencerExploreNotFound(err) {
			return idx, nil
		}
		return idx, err
	}
	defer reader.Close()

	raw, err := io.ReadAll(io.LimitReader(reader, influencerExploreMaxIndexBytes+1))
	if err != nil {
		return idx, err
	}
	if len(raw) > influencerExploreMaxIndexBytes {
		return idx, errors.New("publish link index exceeds size limit")
	}
	if err := common.Unmarshal(raw, &idx); err != nil {
		return idx, err
	}
	if idx.Version == 0 {
		idx.Version = 1
	}
	if idx.ByCanonical == nil {
		idx.ByCanonical = map[string]influencerExploreLinkIndexEntry{}
	}
	if idx.BySourceURL == nil {
		idx.BySourceURL = map[string]influencerExploreLinkIndexEntry{}
	}
	if idx.ByVideoSHA256 == nil {
		idx.ByVideoSHA256 = map[string]influencerExploreLinkIndexEntry{}
	}
	return idx, nil
}

func saveInfluencerExploreLinkIndex(ctx context.Context, driver storage.StorageDriver, surface string, idx influencerExploreLinkIndex) error {
	idx.Version = 1
	idx.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	encoded, err := common.Marshal(idx)
	if err != nil {
		return err
	}
	_, err = driver.Upload(ctx, influencerExploreLinkIndexKey(surface), encoded, "application/json")
	return err
}

func tryAcquireInFlightPublishKeys(surface string, rawKeys ...string) ([]string, bool) {
	keys := make([]string, 0, len(rawKeys))
	seen := map[string]struct{}{}
	for _, raw := range rawKeys {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		scoped := surface + "::" + trimmed
		if _, dup := seen[scoped]; dup {
			continue
		}
		seen[scoped] = struct{}{}
		keys = append(keys, scoped)
	}

	influencerExploreInFlightMu.Lock()
	defer influencerExploreInFlightMu.Unlock()
	for _, k := range keys {
		if _, busy := influencerExploreInFlightKeys[k]; busy {
			return nil, false
		}
	}
	for _, k := range keys {
		influencerExploreInFlightKeys[k] = struct{}{}
	}
	return keys, true
}

func releaseInFlightPublishKeys(keys []string) {
	if len(keys) == 0 {
		return
	}
	influencerExploreInFlightMu.Lock()
	for _, k := range keys {
		delete(influencerExploreInFlightKeys, k)
	}
	influencerExploreInFlightMu.Unlock()
}

func extractPublishShareURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	match := influencerExploreShareURLRe.FindString(trimmed)
	if match == "" {
		return ""
	}
	candidate := influencerExploreTrailingPunct.ReplaceAllString(match, "")
	for strings.HasSuffix(candidate, ")") && strings.Count(candidate, ")") > strings.Count(candidate, "(") {
		candidate = strings.TrimSuffix(candidate, ")")
	}
	candidate = influencerExploreTrailingPunct.ReplaceAllString(candidate, "")
	if len(candidate) == 0 || len(candidate) > research.MaxURLLength {
		return ""
	}
	parsed, err := url.Parse(candidate)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	return candidate
}

var directTrackingQueryKeys = map[string]struct{}{
	"spm":          {},
	"from":         {},
	"share_source": {},
	"share_medium": {},
	"timestamp":    {},
	"t":            {},
	"fbclid":       {},
	"gclid":        {},
}

func normalizePublishSourceURLKey(raw string, isDirect bool) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" {
		path = "/"
	}
	q := url.Values{}
	if isDirect {
		for k, vals := range parsed.Query() {
			lower := strings.ToLower(strings.TrimSpace(k))
			if strings.HasPrefix(lower, "utm_") {
				continue
			}
			if _, drop := directTrackingQueryKeys[lower]; drop {
				continue
			}
			for _, v := range vals {
				q.Add(k, v)
			}
		}
	} else {
		// Preserve meaningful query parameters only (e.g. Bilibili ?p=, Douyin ?modal_id=); drop tracking params.
		for _, keep := range []string{"p", "modal_id", "v", "aid", "bvid"} {
			if v := strings.TrimSpace(parsed.Query().Get(keep)); v != "" {
				q.Set(keep, v)
			}
		}
	}
	if encoded := q.Encode(); encoded != "" {
		return "url:" + host + path + "?" + encoded
	}
	return "url:" + host + path
}

func buildPublishTemplateID(canonicalKey string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(canonicalKey))))
	return "sup_" + hex.EncodeToString(sum[:8])
}

func findCatalogItemByID(snapshot InfluencerExploreSnapshot, id string) (InfluencerExploreItem, bool) {
	if id == "" {
		return InfluencerExploreItem{}, false
	}
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			if item.ID == id {
				return item, true
			}
		}
	}
	return InfluencerExploreItem{}, false
}

func findCatalogItemByVideoDigest(snapshot InfluencerExploreSnapshot, digest16 string) (InfluencerExploreItem, bool) {
	if len(digest16) != 16 {
		return InfluencerExploreItem{}, false
	}
	mp4Suffix := "/" + digest16 + ".mp4"
	movSuffix := "/" + digest16 + ".mov"
	for _, shelf := range [][]InfluencerExploreItem{snapshot.Presets, snapshot.Community} {
		for _, item := range shelf {
			cleanURL := strings.ToLower(strings.TrimSpace(item.VideoURL))
			cleanURL, _, _ = strings.Cut(cleanURL, "?")
			cleanURL, _, _ = strings.Cut(cleanURL, "#")
			if strings.HasSuffix(cleanURL, mp4Suffix) || strings.HasSuffix(cleanURL, movSuffix) {
				return item, true
			}
		}
	}
	return InfluencerExploreItem{}, false
}

type publishDuplicateCheck struct {
	sourceURLKeys []string
	canonicalKeys []string
	templateIDs   []string
	videoSHA256   string
}

func findDuplicateTemplate(snapshot InfluencerExploreSnapshot, idx influencerExploreLinkIndex, check publishDuplicateCheck) (InfluencerExploreItem, string, bool) {
	for _, ck := range check.canonicalKeys {
		ck = strings.ToLower(strings.TrimSpace(ck))
		if ck == "" {
			continue
		}
		if entry, ok := idx.ByCanonical[ck]; ok {
			if existing, exists := findCatalogItemByID(snapshot, entry.TemplateID); exists {
				return existing, "canonical_video_id", true
			}
		}
	}
	for _, id := range check.templateIDs {
		if existing, exists := findCatalogItemByID(snapshot, id); exists {
			return existing, "canonical_video_id", true
		}
	}
	for _, uk := range check.sourceURLKeys {
		uk = strings.TrimSpace(uk)
		if uk == "" {
			continue
		}
		if entry, ok := idx.BySourceURL[uk]; ok {
			if existing, exists := findCatalogItemByID(snapshot, entry.TemplateID); exists {
				return existing, "source_link", true
			}
		}
	}
	if check.videoSHA256 != "" {
		if entry, ok := idx.ByVideoSHA256[check.videoSHA256]; ok {
			if existing, exists := findCatalogItemByID(snapshot, entry.TemplateID); exists {
				return existing, "video_content", true
			}
		}
		if len(check.videoSHA256) >= 16 {
			if existing, exists := findCatalogItemByVideoDigest(snapshot, check.videoSHA256[:16]); exists {
				return existing, "video_content", true
			}
		}
	}
	return InfluencerExploreItem{}, "", false
}

func respondDuplicateTemplate(c *gin.Context, existing InfluencerExploreItem, reason string) {
	c.JSON(http.StatusConflict, gin.H{
		"success": false,
		"code":    "duplicate_template",
		"message": "该链接对应的模板已存在，无需重复发布",
		"data": gin.H{
			"existing_template": existing,
			"duplicate_reason":  reason,
		},
	})
}

func selectBestPublishVariant(resolved *research.ResolvedVideo) research.ResolvedVideoVariant {
	candidates := resolved.Variants
	if len(candidates) == 0 {
		return resolved.Selected
	}
	score := func(v research.ResolvedVideoVariant) (int, int, int) {
		codecLower := strings.ToLower(strings.TrimSpace(v.Codec))
		codecRank := 1
		switch {
		case strings.Contains(codecLower, "h264"), strings.Contains(codecLower, "avc"):
			codecRank = 3
		case strings.Contains(codecLower, "h265"), strings.Contains(codecLower, "hevc"):
			codecRank = 2
		case strings.Contains(codecLower, "av1"), strings.Contains(codecLower, "bytevc2"), strings.Contains(codecLower, "vvc"), strings.Contains(codecLower, "266"):
			codecRank = 0
		}
		area := 0
		if v.Width != nil && v.Height != nil && *v.Width > 0 && *v.Height > 0 {
			area = (*v.Width) * (*v.Height)
		}
		bitrate := 0
		if v.BitrateKbps != nil && *v.BitrateKbps > 0 {
			bitrate = *v.BitrateKbps
		}
		return codecRank, area, bitrate
	}
	var best research.ResolvedVideoVariant
	hasBest := false
	bc, ba, bb := 0, 0, 0
	for _, cand := range candidates {
		if strings.TrimSpace(cand.UpstreamURL) == "" {
			continue
		}
		cc, ca, cb := score(cand)
		if !hasBest || cc > bc || (cc == bc && ca > ba) || (cc == bc && ca == ba && cb > bb) {
			best = cand
			bc, ba, bb = cc, ca, cb
			hasBest = true
		}
	}
	if !hasBest {
		return resolved.Selected
	}
	return best
}

type boundedHeadWriter struct {
	buf bytes.Buffer
	max int
}

func (w *boundedHeadWriter) Write(p []byte) (int, error) {
	if rem := w.max - w.buf.Len(); rem > 0 {
		if len(p) <= rem {
			w.buf.Write(p)
		} else {
			w.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func buildExplorePublishHTTPClient(platform, initialScheme string) (*http.Client, func()) {
	// Always build on NewInfluencerReferenceHTTPClient so DNS/private-IP SSRF
	// protection stays enforced even if the global fetch toggle is off.
	base := service.NewInfluencerReferenceHTTPClient()
	client := *base
	client.Timeout = influencerPublishDownloadLimit
	client.Jar = nil
	if platform == "direct" {
		client.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return service.CheckInfluencerReferenceURL(nextReq.URL.String())
		}
	} else {
		client.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			scheme := strings.ToLower(nextReq.URL.Scheme)
			if (scheme != "http" && scheme != "https") || nextReq.URL.User != nil {
				return errors.New("redirect scheme or userinfo not allowed")
			}
			if initialScheme == "https" && scheme != "https" {
				return errors.New("HTTPS downgrade redirect not allowed")
			}
			if !research.IsVideoMediaHostAllowed(platform, nextReq.URL.Hostname()) {
				return errors.New("redirect host not allowed")
			}
			if port := nextReq.URL.Port(); port != "" && port != "80" && port != "443" {
				return errors.New("redirect port not allowed")
			}
			return nil
		}
	}
	return &client, base.CloseIdleConnections
}

func openExplorePublishMediaResponse(ctx context.Context, platform, rawURL string, maxBytes int64) (*http.Response, func(), error) {
	target, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || target.User != nil {
		return nil, nil, errors.New("media URL is invalid")
	}
	scheme := strings.ToLower(target.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, nil, errors.New("media URL scheme is invalid")
	}
	if port := target.Port(); port != "" && port != "80" && port != "443" {
		return nil, nil, errors.New("media URL port is not allowed")
	}
	if platform != "direct" {
		if !research.IsVideoMediaHostAllowed(platform, target.Hostname()) {
			return nil, nil, errors.New("media host is not allowed")
		}
	} else if scheme != "https" {
		return nil, nil, errors.New("direct video link must use https")
	} else if err := service.CheckInfluencerReferenceURL(target.String()); err != nil {
		return nil, nil, err
	}

	dlCtx, cancel := context.WithTimeout(ctx, influencerPublishDownloadLimit)
	client, closeIdle := buildExplorePublishHTTPClient(platform, scheme)
	cleanup := func() {
		closeIdle()
		cancel()
	}

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, target.String(), nil)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if platform != "direct" {
		if referer := research.VideoMediaReferer(platform); referer != "" {
			req.Header.Set("Referer", referer)
		}
	}

	resp, err := client.Do(req)
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cleanup()
		return nil, nil, fmt.Errorf("media download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		resp.Body.Close()
		cleanup()
		return nil, nil, errors.New("media file exceeds size limit")
	}
	return resp, func() {
		resp.Body.Close()
		cleanup()
	}, nil
}

func downloadExplorePublishVideoToFile(ctx context.Context, platform, rawURL, dstPath string, maxBytes int64, decodeKey uint64) (int64, string, []byte, error) {
	resp, cleanup, err := openExplorePublishMediaResponse(ctx, platform, rawURL, maxBytes)
	if err != nil {
		return 0, "", nil, err
	}
	defer cleanup()

	outFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, "", nil, err
	}
	closeErr := func(writeErr error) (int64, string, []byte, error) {
		_ = outFile.Close()
		_ = os.Remove(dstPath)
		return 0, "", nil, writeErr
	}

	var reader io.Reader = io.LimitReader(resp.Body, maxBytes+1)
	if decodeKey > 0 && platform == research.PlatformWeChatChannels {
		reader = research.NewOffsetDecryptReader(reader, decodeKey, 0)
	}
	hasher := sha256.New()
	head := &boundedHeadWriter{max: 64}
	n, err := io.Copy(io.MultiWriter(outFile, hasher, head), reader)
	if err != nil {
		return closeErr(err)
	}
	if err := outFile.Close(); err != nil {
		_ = os.Remove(dstPath)
		return 0, "", nil, err
	}
	if n <= 0 || n > maxBytes {
		_ = os.Remove(dstPath)
		return 0, "", nil, errors.New("media file is empty or exceeds size limit")
	}
	return n, hex.EncodeToString(hasher.Sum(nil)), head.buf.Bytes(), nil
}

func downloadExplorePublishCover(ctx context.Context, platform, rawURL string, maxBytes int64) ([]byte, error) {
	resp, cleanup, err := openExplorePublishMediaResponse(ctx, platform, rawURL, maxBytes)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > maxBytes {
		return nil, errors.New("cover image is empty or exceeds size limit")
	}
	return data, nil
}

type explorePublishPipelineInput struct {
	surface             string
	extractedURL        string
	isDirect            bool
	customTitle         string
	customCategory      string
	customTags          []string
	extractElements     []string
	driver              storage.StorageDriver
	snapshot            InfluencerExploreSnapshot
	linkIndex           influencerExploreLinkIndex
	sourceURLKeys       []string
	canonicalKeys       []string
	templateIDs         []string
	preCanonicalKey     string
	bilibiliPage        int
	userID              int
	ginCtx              *gin.Context
	onTemplatePublished func(template *InfluencerExploreItem, categoryLabel string, elements []InfluencerPublishExtractedElement)
	onElementsProgress  func(elements []InfluencerPublishExtractedElement)
}

type explorePublishOutcome struct {
	status            int
	errCode           string
	errMessage        string
	duplicate         bool
	duplicateReason   string
	existing          *InfluencerExploreItem
	template          *InfluencerExploreItem
	categoryLabel     string
	recSource         string
	publishedAt       string
	platform          string
	extractedElements []InfluencerPublishExtractedElement
}

func executeExplorePublishPipeline(ctx context.Context, in explorePublishPipelineInput) explorePublishOutcome {
	sourceURLKeys := append([]string(nil), in.sourceURLKeys...)
	canonicalKeys := append([]string(nil), in.canonicalKeys...)
	templateIDs := append([]string(nil), in.templateIDs...)
	snapshot := in.snapshot
	linkIndex := in.linkIndex

	var (
		platformName   = "direct"
		rawTitle       = ""
		rawDescription = ""
		sourceCaption  = ""
		sourcePostID   = ""
		mediaURL       = in.extractedURL
		coverFallback  = ""
		decodeKey      uint64
		canonicalKey   = ""
		templateID     = ""
	)

	if !in.isDirect {
		resolved, _, rErr := influencerExploreResearchVideoFn(
			ctx,
			research.VideoRequest{URL: in.extractedURL, Quality: "highest", TelemetryOptOut: true},
			makeResearchChargeCallback(in.ginCtx, in.userID),
		)
		if rErr != nil || resolved == nil {
			msg := "视频链接解析失败，请确认链接有效后重试"
			status := http.StatusBadGateway
			if rErr != nil {
				if rErr.HTTPStatus >= 400 && rErr.HTTPStatus < 500 {
					status = rErr.HTTPStatus
				}
				if strings.TrimSpace(rErr.Message) != "" && rErr.HTTPStatus == http.StatusBadRequest {
					msg = rErr.Message
				}
			}
			return explorePublishOutcome{status: status, errCode: "resolve_failed", errMessage: msg, platform: platformName}
		}
		platformName = strings.ToLower(strings.TrimSpace(resolved.Platform))
		rawTitle = strings.TrimSpace(resolved.Title)
		rawDescription = strings.TrimSpace(resolved.Description)
		if in.surface == influencerExploreSurfaceApp && isInfluencerExploreCaptionPlatform(platformName) {
			sourceCaption = buildInfluencerExploreSourceCaption(rawTitle, rawDescription)
			if sourceCaption != "" {
				target, urlErr := research.ParseTargetURL(resolved.URL)
				if urlErr != nil || target.IsShort || target.Platform != platformName ||
					target.VideoID == "" || target.VideoID != strings.TrimSpace(resolved.ID) {
					return explorePublishOutcome{status: http.StatusBadGateway, errCode: "resolve_failed", errMessage: "无法确认原帖来源，请稍后重试", platform: platformName}
				}
				sourcePostID = target.VideoID
			}
		}
		coverFallback = strings.TrimSpace(resolved.CoverUpstreamURL)
		if resolvedURLKey := normalizePublishSourceURLKey(resolved.URL, false); resolvedURLKey != "" {
			sourceURLKeys = append(sourceURLKeys, resolvedURLKey)
		}
		if resolvedID := strings.TrimSpace(resolved.ID); resolvedID != "" {
			canonicalKey = strings.ToLower(platformName + ":" + resolvedID)
			if platformName == research.PlatformBilibili && in.bilibiliPage > 1 && !strings.Contains(strings.ToLower(resolvedID), ":p") {
				canonicalKey += fmt.Sprintf(":p%d", in.bilibiliPage)
			}
			templateID = buildPublishTemplateID(canonicalKey)
			canonicalKeys = append(canonicalKeys, canonicalKey)
			templateIDs = append(templateIDs, templateID)
		}
		if platformName == research.PlatformWeChatChannels && strings.TrimSpace(resolved.DecodeKey) != "" {
			parsedKey, keyErr := strconv.ParseUint(strings.TrimSpace(resolved.DecodeKey), 10, 64)
			if keyErr != nil {
				return explorePublishOutcome{status: http.StatusBadGateway, errCode: "resolve_failed", errMessage: "视频解密参数异常，请稍后重试", platform: platformName}
			}
			decodeKey = parsedKey
		}
		bestVariant := selectBestPublishVariant(resolved)
		mediaURL = strings.TrimSpace(bestVariant.UpstreamURL)
		if mediaURL == "" {
			return explorePublishOutcome{status: http.StatusBadGateway, errCode: "resolve_failed", errMessage: "未获取到可用的视频地址", platform: platformName}
		}

		// Acquire post-resolve canonical lock if different from pre-resolve keys.
		if canonicalKey != "" && canonicalKey != in.preCanonicalKey {
			moreLocks, moreOK := tryAcquireInFlightPublishKeys(in.surface, canonicalKey)
			if !moreOK {
				return explorePublishOutcome{status: http.StatusConflict, errCode: "duplicate_in_progress", errMessage: "该链接正在发布处理中，请稍候", platform: platformName}
			}
			defer releaseInFlightPublishKeys(moreLocks)
		}

		// Layer 2: post-resolve dedupe catches short links resolving to the same video ID.
		if existing, reason, dup := findDuplicateTemplate(snapshot, linkIndex, publishDuplicateCheck{
			sourceURLKeys: sourceURLKeys,
			canonicalKeys: canonicalKeys,
			templateIDs:   templateIDs,
		}); dup {
			return explorePublishOutcome{
				status:          http.StatusConflict,
				errCode:         "duplicate_template",
				errMessage:      "该链接对应的模板已存在，无需重复发布",
				duplicate:       true,
				duplicateReason: reason,
				existing:        cloneExploreItem(&existing),
				platform:        platformName,
			}
		}
	}

	tmpDir, tmpErr := os.MkdirTemp("", "influencer-publish-link-*")
	if tmpErr != nil {
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "internal_error", errMessage: "临时文件初始化失败，请稍后重试", platform: platformName}
	}
	defer os.RemoveAll(tmpDir)

	rawPath := filepath.Join(tmpDir, "source.bin")
	videoSize, videoSHA256, headBytes, dlErr := influencerExploreDownloadVideoFn(ctx, platformName, mediaURL, rawPath, service.InfluencerVideoMaxBytes, decodeKey)
	if dlErr != nil {
		common.SysError("publish-link download video failed: " + dlErr.Error())
		return explorePublishOutcome{status: http.StatusBadGateway, errCode: "download_failed", errMessage: "视频下载失败，请稍后重试", platform: platformName}
	}
	videoMIME, videoExt, okContainer := detectInfluencerExploreVideoContainer(headBytes)
	if !okContainer {
		return explorePublishOutcome{status: http.StatusUnprocessableEntity, errCode: "invalid_video_format", errMessage: "下载内容不是有效的 MP4 或 MOV 视频文件", platform: platformName}
	}

	videoDigest16 := videoSHA256[:16]
	if canonicalKey == "" {
		canonicalKey = platformName + ":" + videoDigest16
		templateID = buildPublishTemplateID(canonicalKey)
		canonicalKeys = append(canonicalKeys, canonicalKey)
		templateIDs = append(templateIDs, templateID)
	}

	// Layer 3: binary SHA-256 content dedupe (also catches legacy manually published items).
	if existing, reason, dup := findDuplicateTemplate(snapshot, linkIndex, publishDuplicateCheck{
		sourceURLKeys: sourceURLKeys,
		canonicalKeys: canonicalKeys,
		templateIDs:   templateIDs,
		videoSHA256:   videoSHA256,
	}); dup {
		return explorePublishOutcome{
			status:          http.StatusConflict,
			errCode:         "duplicate_template",
			errMessage:      "该链接对应的模板已存在，无需重复发布",
			duplicate:       true,
			duplicateReason: reason,
			existing:        cloneExploreItem(&existing),
			platform:        platformName,
		}
	}

	videoPath := filepath.Join(tmpDir, "source."+videoExt)
	if err := os.Rename(rawPath, videoPath); err != nil {
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "internal_error", errMessage: "视频写入临时目录失败", platform: platformName}
	}

	prepared, prepErr := service.InfluencerTemplateMediaPreparer(ctx, videoPath, nil)
	if prepErr != nil {
		common.SysError("publish-link prepare media failed: " + prepErr.Error())
		return explorePublishOutcome{status: http.StatusUnprocessableEntity, errCode: "media_probe_failed", errMessage: "视频参数解析失败，请确认链接为有效短视频", platform: platformName}
	}

	roundedDuration := int(math.Round(prepared.Probe.Duration))
	if roundedDuration < influencer.MinTemplateDurationSec || roundedDuration > influencer.MaxTemplateDurationSec {
		return explorePublishOutcome{status: http.StatusUnprocessableEntity, errCode: "invalid_video_duration", errMessage: "模板视频时长需在 4 到 30 秒之间", platform: platformName}
	}
	if prepared.Probe.Width <= 0 || prepared.Probe.Height <= 0 || min(prepared.Probe.Width, prepared.Probe.Height) < influencerExploreMinShortEdgePx {
		return explorePublishOutcome{status: http.StatusUnprocessableEntity, errCode: "invalid_video_resolution", errMessage: "视频清晰度过低，短边需至少 480px", platform: platformName}
	}

	coverBytes := prepared.CoverBytes
	coverMIME := prepared.CoverMIME
	coverExt := prepared.CoverExt
	if len(coverBytes) == 0 && coverFallback != "" {
		if fetchedCover, cErr := influencerExploreDownloadCoverFn(ctx, platformName, coverFallback, influencerPresetMaxAssetBytes); cErr == nil {
			if sniffMIME, sniffExt, _, _, sErr := sniffInfluencerExploreAsset(fetchedCover); sErr == nil && strings.HasPrefix(sniffMIME, "image/") {
				coverBytes = fetchedCover
				coverMIME = sniffMIME
				coverExt = sniffExt
			}
		}
	}
	if len(coverBytes) == 0 {
		return explorePublishOutcome{status: http.StatusUnprocessableEntity, errCode: "cover_extract_failed", errMessage: "无法截取模板封面图，请稍后重试", platform: platformName}
	}

	rec, recErr := service.InfluencerTemplateRecognizer(ctx, service.InfluencerTemplateRecognitionInput{
		Platform:        platformName,
		DurationSec:     roundedDuration,
		RawTitle:        rawTitle,
		RawDescription:  rawDescription,
		SampledFrames:   prepared.SampledFrames,
		VideoWidth:      prepared.Probe.Width,
		VideoHeight:     prepared.Probe.Height,
		ExtractElements: in.extractElements,
	})
	if recErr != nil {
		common.SysError("publish-link recognition failed: " + recErr.Error())
		return explorePublishOutcome{status: http.StatusServiceUnavailable, errCode: "recognition_failed", errMessage: "视频内容识别暂不可用，请稍后重试", platform: platformName}
	}
	if !rec.IsFemaleSolo {
		reason := strings.TrimSpace(strings.ReplaceAll(rec.RejectReason, "\u00b7", " "))
		if reason == "" {
			reason = "仅支持单人女性创作者视频，未通过纯女性内容识别"
		}
		return explorePublishOutcome{status: http.StatusUnprocessableEntity, errCode: "non_female_subject", errMessage: reason, platform: platformName}
	}

	finalTitle := rec.Title
	if customTitle := strings.TrimSpace(in.customTitle); customTitle != "" {
		finalTitle = service.SanitizeExploreTemplateTitle(customTitle, rec.Title)
	}
	finalCategory := rec.Category
	if in.customCategory != "" {
		finalCategory = in.customCategory
	}
	combinedTags := make([]string, 0, 20)
	addUnique := func(src []string) {
		for _, rawTag := range src {
			tag := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(rawTag, "\u00b7", "")))
			if tag == "" || len([]rune(tag)) > 40 {
				continue
			}
			exists := false
			for _, cur := range combinedTags {
				if cur == tag {
					exists = true
					break
				}
			}
			if !exists {
				combinedTags = append(combinedTags, tag)
				if len(combinedTags) >= 20 {
					return
				}
			}
		}
	}
	if len(in.customTags) > 0 {
		addUnique(in.customTags)
	} else {
		addUnique(rec.AestheticStyles)
		addUnique(rec.ActionTypes)
		addUnique(rec.OutfitTags)
		addUnique(rec.SceneTags)
	}

	categoryLabel := influencer.HomeFeedCategoryLabels[finalCategory]
	if categoryLabel == "" {
		categoryLabel = finalCategory
	}

	videoFilename := videoDigest16 + "." + videoExt
	videoKey := influencerExploreMediaKey(in.surface, videoFilename)
	videoDeliveryURL := influencerExploreMediaPrefix + in.surface + "/" + videoFilename
	if in.driver.IsR2() {
		if publicURL := in.driver.GetPublicURL(videoKey); isIsolatedPublicFileURL(in.ginCtx, publicURL) {
			videoDeliveryURL = publicURL
		}
	}

	coverFilename := influencerPresetDigest(coverBytes) + "." + coverExt
	coverKey := influencerExploreMediaKey(in.surface, coverFilename)
	coverDeliveryURL := influencerExploreMediaPrefix + in.surface + "/" + coverFilename
	if in.driver.IsR2() {
		if publicURL := in.driver.GetPublicURL(coverKey); isIsolatedPublicFileURL(in.ginCtx, publicURL) {
			coverDeliveryURL = publicURL
		}
	}

	firstAction := ""
	if len(rec.ActionTypes) > 0 {
		firstAction = rec.ActionTypes[0]
	}
	firstAesthetic := ""
	if len(rec.AestheticStyles) > 0 {
		firstAesthetic = rec.AestheticStyles[0]
	}

	newItem := InfluencerExploreItem{
		ID:             templateID,
		Title:          finalTitle,
		Description:    fmt.Sprintf("%s %ds", categoryLabel, roundedDuration),
		Mode:           "motion",
		VideoURL:       videoDeliveryURL,
		ThumbPath:      coverDeliveryURL,
		ThumbKey:       coverFilename,
		DurationSec:    roundedDuration,
		JobSetType:     "hf_mult_motion_control",
		Category:       finalCategory,
		Tags:           combinedTags,
		ActionType:     firstAction,
		AestheticStyle: firstAesthetic,
		UseCases:       rec.UseCases,
		VideoMetadata: &service.InfluencerVideoMetadata{
			Duration:      prepared.Probe.Duration,
			VideoDuration: prepared.Probe.Duration,
			Width:         prepared.Probe.Width,
			Height:        prepared.Probe.Height,
			FrameRate:     prepared.Probe.FrameRate,
			VideoCodec:    prepared.VideoCodec,
			AudioCodec:    prepared.AudioCodec,
			Container:     prepared.ContainerLabel,
			SizeBytes:     videoSize,
		},
	}

	// Serialized read-modify-write per surface prevents concurrent publishes from clobbering each other
	// and avoids uploading orphan R2 objects on lost races, full catalogs, or invalid manifests.
	surfaceMu := influencerExplorePublishMuBySrf[in.surface]
	surfaceMu.Lock()

	latestSnapshot, _, err := readInfluencerExploreSnapshotFresh(ctx, in.driver, in.surface)
	if err != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link reload explore manifest failed: " + err.Error())
		return explorePublishOutcome{status: http.StatusServiceUnavailable, errCode: "explore_unavailable", errMessage: "读取最新模板库失败，请稍后重试", platform: platformName}
	}
	latestIndex, err := loadInfluencerExploreLinkIndex(ctx, in.driver, in.surface)
	if err != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link reload link index failed: " + err.Error())
		return explorePublishOutcome{status: http.StatusServiceUnavailable, errCode: "explore_unavailable", errMessage: "读取最新防重索引失败，请稍后重试", platform: platformName}
	}
	if existing, reason, dup := findDuplicateTemplate(latestSnapshot, latestIndex, publishDuplicateCheck{
		sourceURLKeys: sourceURLKeys,
		canonicalKeys: canonicalKeys,
		templateIDs:   templateIDs,
		videoSHA256:   videoSHA256,
	}); dup {
		surfaceMu.Unlock()
		return explorePublishOutcome{
			status:          http.StatusConflict,
			errCode:         "duplicate_template",
			errMessage:      "该链接对应的模板已存在，无需重复发布",
			duplicate:       true,
			duplicateReason: reason,
			existing:        cloneExploreItem(&existing),
			platform:        platformName,
		}
	}

	maxCommunity := max(0, influencerExploreMaxItems-len(latestSnapshot.Presets))
	if maxCommunity == 0 {
		surfaceMu.Unlock()
		return explorePublishOutcome{status: http.StatusConflict, errCode: "catalog_full", errMessage: "模板库已满，无法继续发布", platform: platformName}
	}
	latestSnapshot.Community = append([]InfluencerExploreItem{newItem}, latestSnapshot.Community...)
	if len(latestSnapshot.Community) > maxCommunity {
		latestSnapshot.Community = latestSnapshot.Community[:maxCommunity]
	}
	if err := validateAndNormalizeInfluencerExploreSnapshot(&latestSnapshot, in.surface); err != nil {
		surfaceMu.Unlock()
		return explorePublishOutcome{status: http.StatusBadRequest, errCode: "invalid_request", errMessage: err.Error(), platform: platformName}
	}

	encodedSnapshot, err := common.Marshal(latestSnapshot)
	if err != nil {
		surfaceMu.Unlock()
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "internal_error", errMessage: "序列化模板库失败", platform: platformName}
	}

	videoBytes, readErr := os.ReadFile(videoPath)
	if readErr != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link read video file failed: " + readErr.Error())
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "internal_error", errMessage: "读取模板视频失败，请稍后重试", platform: platformName}
	}
	if _, err := in.driver.Upload(ctx, videoKey, videoBytes, videoMIME); err != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link upload video failed: " + err.Error())
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "storage_failed", errMessage: "模板视频上传失败，请稍后重试", platform: platformName}
	}
	videoBytes = nil
	if _, err := in.driver.Upload(ctx, coverKey, coverBytes, coverMIME); err != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link upload cover failed: " + err.Error())
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "storage_failed", errMessage: "模板封面上传失败，请稍后重试", platform: platformName}
	}

	// A retry may encounter an original already saved for this exact post and media.
	if sourceCaption != "" {
		status, err := writeInfluencerExploreOriginalCaption(ctx, model.InfluencerExploreOriginalCaption{
			Surface:        in.surface,
			TemplateID:     newItem.ID,
			VideoRef:       influencerExploreMediaPrefix + in.surface + "/" + videoFilename,
			SourcePlatform: platformName,
			SourcePostID:   sourcePostID,
			Caption:        sourceCaption,
		}, influencerExploreCaptionWriteOptions{keepFirstPostText: true})
		if err != nil {
			surfaceMu.Unlock()
			common.SysError("publish-link failed to store original caption")
			return explorePublishOutcome{status: http.StatusServiceUnavailable, errCode: "storage_failed", errMessage: "保存原文失败，请稍后重试", platform: platformName}
		}
		if status == "conflict" {
			surfaceMu.Unlock()
			return explorePublishOutcome{status: http.StatusConflict, errCode: "caption_conflict", errMessage: "该模板已有关联的原文，请核对后再发布", platform: platformName}
		}
	}

	// Persist dedupe index before manifest so index entries stay fail-closed and self-heal
	// against the manifest if the subsequent manifest write fails.
	entry := influencerExploreLinkIndexEntry{
		TemplateID:  newItem.ID,
		Platform:    platformName,
		VideoSHA256: videoSHA256,
		PublishedAt: latestSnapshot.UpdatedAt,
	}
	for _, ck := range canonicalKeys {
		if normalized := strings.ToLower(strings.TrimSpace(ck)); normalized != "" {
			latestIndex.ByCanonical[normalized] = entry
		}
	}
	for _, uk := range sourceURLKeys {
		if trimmed := strings.TrimSpace(uk); trimmed != "" {
			latestIndex.BySourceURL[trimmed] = entry
		}
	}
	latestIndex.ByVideoSHA256[videoSHA256] = entry
	if err := saveInfluencerExploreLinkIndex(ctx, in.driver, in.surface, latestIndex); err != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link save link index failed: " + err.Error())
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "storage_failed", errMessage: "写入防重索引失败，请稍后重试", platform: platformName}
	}
	if _, err := in.driver.Upload(ctx, influencerExploreManifestKey(in.surface), encodedSnapshot, "application/json"); err != nil {
		surfaceMu.Unlock()
		common.SysError("publish-link upload manifest failed: " + err.Error())
		return explorePublishOutcome{status: http.StatusInternalServerError, errCode: "storage_failed", errMessage: "写入模板库失败，请稍后重试", platform: platformName}
	}

	invalidateInfluencerExploreCache(in.surface)
	if model.DB != nil {
		if err := syncInfluencerExploreFeatures(ctx, in.surface, latestSnapshot); err != nil {
			common.SysError("publish-link sync explore features failed (" + in.surface + "): " + err.Error())
		}
	}
	surfaceMu.Unlock()

	publishedTemplate := cloneExploreItem(&newItem)
	var extractedElements []InfluencerPublishExtractedElement
	if len(in.extractElements) > 0 {
		if in.onTemplatePublished != nil {
			in.onTemplatePublished(cloneExploreItem(publishedTemplate), categoryLabel, initialExtractedElementStates(in.extractElements))
		}
		extractedElements = extractAndIngestTemplateElements(ctx, in, newItem.ID, videoPath, prepared, rec.Elements, in.onElementsProgress)
	}

	return explorePublishOutcome{
		status:            http.StatusOK,
		template:          publishedTemplate,
		categoryLabel:     categoryLabel,
		recSource:         rec.Source,
		publishedAt:       latestSnapshot.UpdatedAt,
		platform:          platformName,
		extractedElements: extractedElements,
	}
}

func runAsyncExplorePublishJob(
	bgCtx context.Context,
	cancel context.CancelFunc,
	job InfluencerExplorePublishJob,
	in explorePublishPipelineInput,
	heldLocks []string,
) {
	persistJob := func(updated InfluencerExplorePublishJob) {
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer saveCancel()
		if _, err := saveInfluencerExplorePublishJob(saveCtx, updated, false); err != nil {
			common.SysError("publish-link persist job state failed (" + updated.ID + "): " + err.Error())
		}
	}

	var (
		workerHeld bool
		workerOnce sync.Once
		locksOnce  sync.Once
		slotOnce   sync.Once
	)
	releaseWorker := func() {
		if workerHeld {
			workerOnce.Do(func() { <-influencerPublishAsyncWorkerSem })
		}
	}
	releaseLocks := func() {
		locksOnce.Do(func() { releaseInFlightPublishKeys(heldLocks) })
	}
	releaseSlot := func() {
		slotOnce.Do(func() { <-influencerPublishAsyncQueueSlots })
	}
	// Release all concurrency guards before persisting terminal state so immediate
	// follow-up retries see clean locks/slots as soon as GET .../jobs reports completion.
	releaseBeforeTerminal := func() {
		releaseWorker()
		releaseLocks()
		releaseSlot()
	}

	defer cancel()
	defer releaseSlot()
	defer releaseLocks()
	defer releaseWorker()
	defer func() {
		if r := recover(); r != nil {
			common.SysError(fmt.Sprintf("publish-link async panic (%s): %v\n%s", job.ID, r, string(debug.Stack())))
			job.Status = InfluencerExplorePublishJobFailed
			job.ErrorCode = "internal_error"
			job.ErrorMessage = "后台发布任务异常中断，请稍后重试"
			releaseBeforeTerminal()
			persistJob(job)
		}
	}()

	select {
	case influencerPublishAsyncWorkerSem <- struct{}{}:
		workerHeld = true
	case <-bgCtx.Done():
		job.Status = InfluencerExplorePublishJobFailed
		job.ErrorCode = "request_timeout"
		job.ErrorMessage = "后台发布排队超时，请稍后重试"
		releaseBeforeTerminal()
		persistJob(job)
		return
	}

	job.Status = InfluencerExplorePublishJobRunning
	job.Stage = "publishing_template"
	persistJob(job)

	var jobMu sync.Mutex
	in.onTemplatePublished = func(template *InfluencerExploreItem, categoryLabel string, elements []InfluencerPublishExtractedElement) {
		jobMu.Lock()
		job.Template = template
		job.CategoryLabel = categoryLabel
		job.Stage = "extracting_elements"
		job.ExtractedElements = cloneExtractedElements(elements)
		snapshot := clonePublishJob(job)
		jobMu.Unlock()
		persistJob(snapshot)
	}
	in.onElementsProgress = func(elements []InfluencerPublishExtractedElement) {
		jobMu.Lock()
		job.ExtractedElements = cloneExtractedElements(elements)
		snapshot := clonePublishJob(job)
		jobMu.Unlock()
		persistJob(snapshot)
	}

	outcome := executeExplorePublishPipeline(bgCtx, in)
	jobMu.Lock()
	job.Stage = ""
	if outcome.platform != "" {
		job.Platform = outcome.platform
	}
	switch {
	case outcome.errCode == "" && outcome.template != nil:
		job.Status = InfluencerExplorePublishJobSucceeded
		job.Template = outcome.template
		job.CategoryLabel = outcome.categoryLabel
		if outcome.extractedElements != nil {
			job.ExtractedElements = cloneExtractedElements(outcome.extractedElements)
		}
		job.ErrorCode = ""
		job.ErrorMessage = ""
	case outcome.duplicate:
		job.Status = InfluencerExplorePublishJobDuplicate
		job.DuplicateReason = outcome.duplicateReason
		job.ExistingTemplate = outcome.existing
		job.ErrorCode = "duplicate_template"
		job.ErrorMessage = outcome.errMessage
	default:
		job.Status = InfluencerExplorePublishJobFailed
		job.ErrorCode = outcome.errCode
		job.ErrorMessage = outcome.errMessage
	}
	finalJob := clonePublishJob(job)
	jobMu.Unlock()
	releaseBeforeTerminal()
	persistJob(finalJob)
}

// AdminListInfluencerExplorePublishJobs handles GET /api/influencer/admin/explore/:surface/publish-link/jobs.
// Mounted outside CriticalRateLimit so clients can poll background job status cleanly.
func AdminListInfluencerExplorePublishJobs(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	limit := 20
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if parsed, err := strconv.Atoi(rawLimit); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > influencerPublishAsyncMaxJobList {
		limit = influencerPublishAsyncMaxJobList
	}
	jobs, err := listInfluencerExplorePublishJobs(c.Request.Context(), surface, c.GetInt("id"), limit)
	if err != nil {
		common.SysError("publish-link list jobs failed: " + err.Error())
		influencerError(c, http.StatusServiceUnavailable, "jobs_unavailable", "读取后台发布任务失败，请稍后重试")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"surface": surface,
			"jobs":    jobs,
		},
	})
}

// AdminPublishInfluencerExploreFromLink handles POST /api/influencer/admin/explore/:surface/publish-link.
// It resolves a supported share URL, enforces 4-layer anti-duplicate checks, probes and
// tags the clip automatically for the women-only catalog, uploads media to R2, prepends
// the template to motion-explore.json, invalidates the cache, and syncs active features.
// When async=true, pre-validation and Layer 1/4 dedupe execute synchronously before
// returning 202 Accepted with a queued background job.
func AdminPublishInfluencerExploreFromLink(c *gin.Context) {
	surface, ok := parseInfluencerExploreSurface(c.Param("surface"), false)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "surface must be web or app")
		return
	}
	if !limitFileUploadBody(c, 64<<10) {
		return
	}
	var req struct {
		URL             string   `json:"url"`
		Title           string   `json:"title,omitempty"`
		Category        string   `json:"category,omitempty"`
		Tags            []string `json:"tags,omitempty"`
		ExtractElements []string `json:"extract_elements,omitempty"`
		Async           bool     `json:"async,omitempty"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "请求参数无法解析")
		return
	}
	extractElements, elemErr := normalizeAdminPublishExtractElements(req.ExtractElements)
	if elemErr != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "不支持的提取元素类型")
		return
	}
	extractedURL := extractPublishShareURL(req.URL)
	if extractedURL == "" {
		influencerError(c, http.StatusBadRequest, "invalid_link", "请输入有效的视频链接")
		return
	}

	normalizedCategory := ""
	if customCat := strings.TrimSpace(req.Category); customCat != "" {
		normalizedCategory = service.NormalizeExploreTemplateCategory(customCat)
		if normalizedCategory == "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "不支持的模板分类")
			return
		}
	}

	isDirect := false
	initialPlatform := "direct"
	parsedTarget, parseErr := research.ParseTargetURL(extractedURL)
	if parseErr != nil {
		parsedRaw, urlErr := url.Parse(extractedURL)
		if urlErr == nil && parsedRaw.Scheme == "https" && influencerExploreDirectVideoRe.MatchString(parsedRaw.Path) {
			isDirect = true
		} else {
			msg := "暂不支持该平台链接，支持视频号、抖音、小红书、快手、TikTok、B站、Instagram、X 及直链视频"
			if parseErr.Code == research.ErrCodeInvalidRequest && strings.Contains(strings.ToLower(parseErr.Message), "photo") {
				msg = "暂不支持图文帖，请粘贴视频链接"
			}
			influencerError(c, http.StatusBadRequest, "invalid_link", msg)
			return
		}
	} else if parsedTarget.Kind == "photo" {
		influencerError(c, http.StatusBadRequest, "invalid_link", "暂不支持图文帖，请粘贴视频链接")
		return
	} else if strings.TrimSpace(parsedTarget.Platform) != "" {
		initialPlatform = strings.ToLower(strings.TrimSpace(parsedTarget.Platform))
	}

	driver := storage.GetStorageDriver()
	if driver == nil {
		influencerError(c, http.StatusServiceUnavailable, "storage_unavailable", "存储服务暂不可用，请稍后重试")
		return
	}

	ctx := c.Request.Context()
	inputURLKey := normalizePublishSourceURLKey(extractedURL, isDirect)
	preCanonicalKey := ""
	preTemplateID := ""
	sourceURLKeys := []string{inputURLKey}
	canonicalKeys := []string{}
	templateIDs := []string{}
	bilibiliPage := 0

	if !isDirect {
		if parsedTarget.Platform == research.PlatformBilibili && parsedTarget.Page > 1 {
			bilibiliPage = parsedTarget.Page
		}
		if targetKey := normalizePublishSourceURLKey(parsedTarget.URL, false); targetKey != "" && targetKey != inputURLKey {
			sourceURLKeys = append(sourceURLKeys, targetKey)
		}
		if parsedTarget.VideoID != "" {
			preCanonicalKey = strings.ToLower(parsedTarget.Platform + ":" + parsedTarget.VideoID)
			if bilibiliPage > 1 {
				preCanonicalKey += fmt.Sprintf(":p%d", bilibiliPage)
			}
			preTemplateID = buildPublishTemplateID(preCanonicalKey)
			canonicalKeys = append(canonicalKeys, preCanonicalKey)
			templateIDs = append(templateIDs, preTemplateID)
		}
	}

	// Layer 4: singleflight in-flight lock on input URL and pre-resolved canonical ID.
	heldLocks, acquired := tryAcquireInFlightPublishKeys(surface, append(append([]string{}, sourceURLKeys...), canonicalKeys...)...)
	if !acquired {
		influencerError(c, http.StatusConflict, "duplicate_in_progress", "该链接正在发布处理中，请稍候")
		return
	}
	locksTransferred := false
	defer func() {
		if !locksTransferred {
			releaseInFlightPublishKeys(heldLocks)
		}
	}()

	// Layer 1: pre-resolve duplicate check against live manifest + private index.
	snapshot, _, err := readInfluencerExploreSnapshotFresh(ctx, driver, surface)
	if err != nil {
		common.SysError("publish-link read explore manifest failed: " + err.Error())
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "读取模板库失败，请稍后重试")
		return
	}
	linkIndex, idxErr := loadInfluencerExploreLinkIndex(ctx, driver, surface)
	if idxErr != nil {
		common.SysError("publish-link read link index failed: " + idxErr.Error())
		influencerError(c, http.StatusServiceUnavailable, "explore_unavailable", "读取防重索引失败，请稍后重试")
		return
	}
	if existing, reason, dup := findDuplicateTemplate(snapshot, linkIndex, publishDuplicateCheck{
		sourceURLKeys: sourceURLKeys,
		canonicalKeys: canonicalKeys,
		templateIDs:   templateIDs,
	}); dup {
		respondDuplicateTemplate(c, existing, reason)
		return
	}

	userID := c.GetInt("id")
	pipelineInput := explorePublishPipelineInput{
		surface:         surface,
		extractedURL:    extractedURL,
		isDirect:        isDirect,
		customTitle:     req.Title,
		customCategory:  normalizedCategory,
		customTags:      req.Tags,
		extractElements: extractElements,
		driver:          driver,
		snapshot:        snapshot,
		linkIndex:       linkIndex,
		sourceURLKeys:   sourceURLKeys,
		canonicalKeys:   canonicalKeys,
		templateIDs:     templateIDs,
		preCanonicalKey: preCanonicalKey,
		bilibiliPage:    bilibiliPage,
		userID:          userID,
		ginCtx:          c,
	}

	if req.Async {
		select {
		case influencerPublishAsyncQueueSlots <- struct{}{}:
		default:
			influencerError(c, http.StatusTooManyRequests, "queue_full", "后台发布队列已满，请稍候再试")
			return
		}
		slotTransferred := false
		defer func() {
			if !slotTransferred {
				<-influencerPublishAsyncQueueSlots
			}
		}()

		now := time.Now().UTC().Format(time.RFC3339Nano)
		job := InfluencerExplorePublishJob{
			ID:                newPublishJobID(),
			Surface:           surface,
			UserID:            userID,
			SourceURL:         extractedURL,
			Platform:          initialPlatform,
			Status:            InfluencerExplorePublishJobQueued,
			Stage:             "publishing_template",
			ExtractElements:   slices.Clone(extractElements),
			ExtractedElements: initialExtractedElementStates(extractElements),
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		job, err = saveInfluencerExplorePublishJob(ctx, job, true)
		if err != nil {
			common.SysError("publish-link enqueue job failed: " + err.Error())
			influencerError(c, http.StatusServiceUnavailable, "jobs_unavailable", "后台任务队列暂不可用，请稍后重试")
			return
		}

		jobTimeout := influencerPublishAsyncJobTimeout
		if len(extractElements) > 0 {
			jobTimeout = influencerPublishExtractJobTimeout
		}
		bgCtx, cancel := context.WithTimeout(context.Background(), jobTimeout)
		defer func() {
			if !slotTransferred {
				cancel()
			}
		}()
		pipelineInput.ginCtx = newDetachedPublishGinContext(bgCtx, c)
		locksTransferred = true
		slotTransferred = true
		go runAsyncExplorePublishJob(bgCtx, cancel, job, pipelineInput, heldLocks)

		c.JSON(http.StatusAccepted, gin.H{
			"success": true,
			"data": gin.H{
				"surface": surface,
				"job":     job,
			},
		})
		return
	}

	outcome := executeExplorePublishPipeline(ctx, pipelineInput)
	if outcome.duplicate && outcome.existing != nil {
		respondDuplicateTemplate(c, *outcome.existing, outcome.duplicateReason)
		return
	}
	if outcome.errCode != "" || outcome.template == nil {
		influencerError(c, outcome.status, outcome.errCode, outcome.errMessage)
		return
	}

	respData := gin.H{
		"surface":            surface,
		"template":           *outcome.template,
		"category_label":     outcome.categoryLabel,
		"recognition_source": outcome.recSource,
		"published_at":       outcome.publishedAt,
	}
	if len(outcome.extractedElements) > 0 {
		respData["extracted_elements"] = outcome.extractedElements
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    respData,
	})
}
