package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/http/httpguts"
)

var errTaskMediaRequestRejected = errors.New("task media request rejected")

var taskMediaResponseHeaderTimeout = 60 * time.Second
var taskMediaDataURLMaxEncodedBytes = 64 << 20

type taskMediaProxyError struct {
	status     int
	code       string
	message    string
	retryAfter string
	err        error
}

func (e *taskMediaProxyError) Error() string {
	if e.err == nil {
		return e.message
	}
	return e.message + ": " + e.err.Error()
}

func (e *taskMediaProxyError) Unwrap() error {
	return e.err
}

// videoProxyError returns a standardized OpenAI-style error response.
func videoProxyError(c *gin.Context, status int, errType, message string) {
	c.Header("Cache-Control", "private, no-store")
	c.JSON(status, gin.H{
		"error": gin.H{
			"message": message,
			"type":    errType,
		},
	})
}

func VideoProxy(c *gin.Context) {
	taskID := c.Param("task_id")
	if taskID == "" {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "task_id is required")
		return
	}

	task, exists, err := getTaskForArtifactRequest(c, taskID)
	usedPublicImageLookup := false
	if !exists || task == nil {
		// Only the legacy anonymous image route is a public capability URL. A
		// request carrying a user or token identity must never fall through to a
		// lookup that ignores task ownership.
		publicImageRoute := strings.HasPrefix(c.Request.URL.Path, "/v1/images/") &&
			c.GetInt("id") == 0 && c.GetInt("token_id") == 0
		if !publicImageRoute {
			videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
			return
		}
		usedPublicImageLookup = true
		task, exists, err = model.GetUniqueByOnlyTaskId(taskID)
	}
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Failed to query task %s: %s", taskID, err.Error()))
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to query task")
		return
	}
	if !exists || task == nil {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
		return
	}
	if usedPublicImageLookup {
		if task.UserId > 0 {
			owner, ownerErr := model.GetUserById(task.UserId, false)
			if ownerErr != nil || owner == nil || owner.Status != common.UserStatusEnabled {
				videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
				return
			}
		}
		if !legacyImageAvailable(task) {
			videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
			return
		}
	}
	if task.Status != model.TaskStatusSuccess {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error",
			fmt.Sprintf("Task is not completed yet, current status: %s", task.Status))
		return
	}

	// fork: inline image results already live in the native artifact store,
	// while URL-backed legacy image tasks may miss on the first fetch right
	// after completion. Persist-and-serve keeps the high-entropy public route
	// working immediately without ever falling through to authenticated or
	// video plugin proxying.
	if strings.HasPrefix(c.Request.URL.Path, "/v1/images/") && legacyImageAvailable(task) {
		if !task.ResultRetrievable() {
			videoProxyError(c, http.StatusGone, "artifact_gone", "Artifact content is no longer available")
			return
		}
		store := service.GetTaskArtifactStore()
		if ref, err := store.Resolve(task, "image"); err == nil && ref != nil {
			if err := store.Serve(c, task, ref); err != nil && !c.Writer.Written() {
				videoProxyError(c, http.StatusGone, "artifact_gone", "Artifact storage is unavailable")
			}
			return
		}
		serveUncachedLegacyImage(c, task, store)
		return
	}
	if usedPublicImageLookup {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
		return
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/videos/") {
		if !task.ResultRetrievable() {
			videoProxyError(c, http.StatusGone, "artifact_gone", "Artifact content is no longer available")
			return
		}
		store := service.GetTaskArtifactStore()
		if ref, err := store.Resolve(task, taskVideoArtifactKey); err == nil && ref != nil {
			if err := store.Serve(c, task, ref); err != nil && !c.Writer.Written() {
				videoProxyError(c, http.StatusGone, "artifact_gone", "Artifact storage is unavailable")
			}
			return
		}
	}

	var descriptor *relaychannel.TaskContentRequest
	if taskHasPluginExecution(task) {
		artifacts, projectionErr := projectTaskArtifacts(task)
		if projectionErr == nil {
			for _, artifact := range artifacts {
				if artifact.Type != "video" {
					continue
				}
				adaptor, adaptorErr := initTaskArtifactAdaptor(task)
				if adaptorErr == nil {
					if provider, ok := adaptor.(relaychannel.TaskContentRequestProvider); ok {
						descriptor, adaptorErr = provider.BuildContentRequest(c.Request.Context(), task, artifact.Key, relaychannel.TaskArtifactClientRequest{
							Method:  c.Request.Method,
							Headers: taskArtifactClientHeaders(c.Request.Header),
						})
					}
				}
				if adaptorErr != nil {
					logger.LogWarn(c.Request.Context(), common.LogText("Failed to resolve plugin video content for task %s: %v", taskID, adaptorErr))
					descriptor = nil
				}
				break
			}
		} else {
			logger.LogWarn(c.Request.Context(), common.LogText("Failed to project plugin video for task %s", taskID))
		}
	}
	if descriptor == nil {
		resultURL := task.GetRawUpstreamURL()
		if isTaskMediaFallbackLoop(resultURL, task.TaskID) {
			writeTaskMediaProxyError(c, &taskMediaProxyError{
				status: http.StatusGone, code: "artifact_gone",
				message: "Artifact content is no longer available",
			})
			return
		}
		descriptor = &relaychannel.TaskContentRequest{
			URL:            resultURL,
			Method:         c.Request.Method,
			Credentialless: true,
		}
	}
	if err := proxyTaskMedia(c, task, descriptor); err != nil {
		writeTaskMediaProxyError(c, err)
	}
}

func proxyTaskMedia(c *gin.Context, task *model.Task, descriptor *relaychannel.TaskContentRequest) error {
	if descriptor == nil {
		return &taskMediaProxyError{
			status: http.StatusInternalServerError, code: "artifact_plugin_error",
			message: "Artifact content plugin returned no request",
		}
	}
	rawURL := strings.TrimSpace(descriptor.URL)
	if rawURL == "" {
		return &taskMediaProxyError{
			status: http.StatusGone, code: "artifact_gone",
			message: "Artifact content is no longer available",
		}
	}
	if strings.HasPrefix(rawURL, "data:") {
		if len(rawURL) > taskMediaDataURLMaxEncodedBytes {
			return &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_request_rejected",
				message: "Artifact request was rejected", err: errTaskMediaRequestRejected,
			}
		}
		if err := writeVideoDataURL(c, rawURL); err != nil {
			return &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_upstream_error",
				message: "Failed to decode artifact content", err: err,
			}
		}
		return nil
	}
	if len(rawURL) > 64<<10 {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}

	parsedURL, err := url.Parse(rawURL)
	if err != nil || parsedURL == nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") ||
		parsedURL.Host == "" || parsedURL.User != nil || parsedURL.Fragment != "" {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}
	if isTaskMediaFallbackLoop(rawURL, task.TaskID) || isSelfTaskMediaURL(c, parsedURL) {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact proxy loop was rejected", err: errTaskMediaRequestRejected,
		}
	}

	method := strings.ToUpper(strings.TrimSpace(descriptor.Method))
	if method == "" {
		method = c.Request.Method
	}
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request method was rejected", err: errTaskMediaRequestRejected,
		}
	}
	if len(descriptor.Body) > 1<<20 {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request body was rejected", err: errTaskMediaRequestRejected,
		}
	}
	if descriptor.Credentialless &&
		(method != http.MethodGet && method != http.MethodHead ||
			descriptor.Body != nil || len(descriptor.Headers) != 0) {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Credentialless artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}

	channel, err := model.CacheGetChannel(task.ChannelId)
	if err != nil {
		return &taskMediaProxyError{
			status: http.StatusServiceUnavailable, code: "artifact_plugin_unavailable",
			message: "Artifact channel is unavailable", err: err,
		}
	}
	setting := channel.GetSetting()
	proxy := strings.TrimSpace(setting.Proxy)
	if err := validateTaskMediaURL(rawURL, proxy); err != nil {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: err,
		}
	}

	client, err := service.GetSSRFProtectedHTTPClientWithProxySettings(proxy, setting)
	if err != nil {
		return &taskMediaProxyError{
			status: http.StatusInternalServerError, code: "artifact_internal_error",
			message: "Failed to create artifact proxy client", err: err,
		}
	}

	req, err := http.NewRequestWithContext(c.Request.Context(), method, parsedURL.String(), bytes.NewReader(descriptor.Body))
	if err != nil {
		return &taskMediaProxyError{
			status: http.StatusInternalServerError, code: "artifact_internal_error",
			message: "Failed to create artifact request", err: err,
		}
	}
	if err := applyTaskMediaRequestHeaders(req.Header, descriptor.Headers); err != nil {
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request headers were rejected", err: err,
		}
	}
	clientHeaders := taskArtifactClientHeaders(c.Request.Header)
	for name, value := range clientHeaders {
		req.Header.Set(name, value)
	}

	client = taskMediaRedirectClient(client, proxy, c, task.TaskID, clientHeaders, descriptor.Credentialless)
	clientWithoutBodyTimeout := *client
	clientWithoutBodyTimeout.Timeout = 0
	resp, err := doTaskMediaRequest(&clientWithoutBodyTimeout, req, taskMediaResponseHeaderTimeout)
	if err != nil {
		if errors.Is(err, errTaskMediaRequestRejected) {
			return &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_request_rejected",
				message: "Artifact redirect was rejected", err: err,
			}
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
			return &taskMediaProxyError{
				status: http.StatusGatewayTimeout, code: "artifact_upstream_timeout",
				message: "Artifact upstream request timed out", err: err,
			}
		}
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_error",
			message: "Failed to fetch artifact content", err: err,
		}
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusNotModified, http.StatusRequestedRangeNotSatisfiable:
		copyTaskMediaResponseHeaders(c.Writer.Header(), resp.Header)
		setUntrustedMediaResponseSecurityHeaders(c.Writer.Header())
		c.Status(resp.StatusCode)
		c.Writer.WriteHeaderNow()
		if c.Request.Method == http.MethodHead || resp.StatusCode == http.StatusNotModified {
			return nil
		}
		if _, err := io.Copy(c.Writer, resp.Body); err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Failed to stream task media: %v", err))
		}
		return nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_auth_failed",
			message: "Artifact upstream authentication failed",
		}
	case http.StatusNotFound, http.StatusGone:
		return &taskMediaProxyError{
			status: http.StatusGone, code: "artifact_gone",
			message: "Artifact content is no longer available",
		}
	case http.StatusTooManyRequests:
		retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
		if len(retryAfter) > 256 || !httpguts.ValidHeaderFieldValue(retryAfter) {
			retryAfter = ""
		}
		return &taskMediaProxyError{
			status: http.StatusServiceUnavailable, code: "artifact_upstream_busy",
			message: "Artifact upstream is busy", retryAfter: retryAfter,
		}
	default:
		return &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_error",
			message: fmt.Sprintf("Artifact upstream returned status %d", resp.StatusCode),
		}
	}
}

// bufferedTaskMedia is one fetched upstream media payload kept for storage
// persistence and an immediate response.
type bufferedTaskMedia struct {
	data     []byte
	mimeType string
}

// fetchTaskMediaForPersist shares proxyTaskMedia's validation and client
// selection but buffers the body instead of streaming it, so the gateway can
// keep its own copy in object storage. Only clean 200 responses are buffered;
// anything else signals the caller to fall back to the regular proxy path.
func fetchTaskMediaForPersist(c *gin.Context, task *model.Task, descriptor *relaychannel.TaskContentRequest, maxBytes int64) (*bufferedTaskMedia, error) {
	ctx := context.Background()
	var clientHeaders map[string]string
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
		clientHeaders = taskArtifactClientHeaders(c.Request.Header)
	}
	return fetchTaskMediaForPersistContext(ctx, c, task, descriptor, maxBytes, clientHeaders)
}

// safeLegacyImageMIME accepts only raster image media types safe for inline
// rendering on the legacy public image route.
func safeLegacyImageMIME(raw string) (string, bool) {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(raw)), ";")
	base = strings.TrimSpace(base)
	switch base {
	case "image/gif", "image/jpeg", "image/png", "image/webp", "image/avif":
		return base, true
	default:
		return "", false
	}
}

// resolveSafeLegacyImageMIME validates an upstream response before persisting
// or serving it on /v1/images/:task_id/content. Non-image declared types (such
// as HTML, SVG, JSON, or video) are rejected up front, and payload bytes must
// always sniff to a supported raster image format so a spoofed image header
// cannot poison immutable object storage.
func resolveSafeLegacyImageMIME(declared string, data []byte) (string, bool) {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(declared)), ";")
	base = strings.TrimSpace(base)
	switch base {
	case "", "application/octet-stream", "binary/octet-stream", "image/jpg",
		"image/gif", "image/jpeg", "image/png", "image/webp", "image/avif":
	default:
		return "", false
	}
	detected := strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
	if mimeType, ok := safeLegacyImageMIME(detected); ok {
		return mimeType, true
	}
	if len(data) >= 16 && string(data[4:8]) == "ftyp" {
		boxSize := uint64(binary.BigEndian.Uint32(data[0:4]))
		if boxSize == 0 {
			boxSize = uint64(len(data))
		}
		if boxSize >= 16 {
			major := string(data[8:12])
			if major == "avif" || major == "avis" {
				return "image/avif", true
			}
			if major == "mif1" || major == "msf1" {
				limit := min(boxSize, min(uint64(len(data)), uint64(512)))
				for offset := uint64(16); offset+4 <= limit; offset += 4 {
					brand := string(data[offset : offset+4])
					if brand == "avif" || brand == "avis" {
						return "image/avif", true
					}
				}
			}
		}
	}
	return "", false
}

// serveUncachedLegacyImage performs a single credentialless fetch for an
// unpersisted legacy image task, validates that the payload is a supported
// raster image, persists it into object storage, and serves it.
func serveUncachedLegacyImage(c *gin.Context, task *model.Task, store service.TaskArtifactStore) {
	rawURL := strings.TrimSpace(task.GetRawUpstreamURL())
	if rawURL == "" || isTaskMediaFallbackLoop(rawURL, task.TaskID) {
		videoProxyError(c, http.StatusGone, "artifact_gone", "Artifact content is no longer available")
		return
	}
	if strings.HasPrefix(rawURL, "data:") {
		if len(rawURL) > taskMediaDataURLMaxEncodedBytes {
			videoProxyError(c, http.StatusBadGateway, "artifact_request_rejected", "Artifact request was rejected")
			return
		}
		header, payload, found := strings.Cut(rawURL, ",")
		rest, hasPrefix := strings.CutPrefix(header, "data:")
		mimePart, hasSuffix := strings.CutSuffix(rest, ";base64")
		if !found || !hasPrefix || !hasSuffix || strings.Contains(mimePart, ";") {
			videoProxyError(c, http.StatusBadGateway, "artifact_request_rejected", "Artifact request was rejected")
			return
		}
		if _, ok := safeLegacyImageMIME(mimePart); !ok {
			videoProxyError(c, http.StatusBadGateway, "artifact_request_rejected", "Artifact request was rejected")
			return
		}
		var decoded []byte
		var decodeErr error
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
			decoded, decodeErr = encoding.DecodeString(payload)
			if decodeErr == nil {
				break
			}
		}
		if decodeErr != nil {
			writeTaskMediaProxyError(c, &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_upstream_error",
				message: "Failed to decode artifact content", err: decodeErr,
			})
			return
		}
		if len(decoded) == 0 {
			videoProxyError(c, http.StatusBadGateway, "artifact_upstream_error", "Artifact upstream returned empty image")
			return
		}
		mimeType, ok := resolveSafeLegacyImageMIME(mimePart, decoded)
		if !ok {
			videoProxyError(c, http.StatusBadGateway, "artifact_upstream_error", "Artifact upstream did not return a supported image")
			return
		}
		c.Writer.Header().Set("Content-Type", mimeType)
		c.Writer.Header().Set("Content-Length", strconv.Itoa(len(decoded)))
		setUntrustedMediaResponseSecurityHeaders(c.Writer.Header())
		c.Status(http.StatusOK)
		c.Writer.WriteHeaderNow()
		if c.Request.Method == http.MethodHead {
			return
		}
		if _, err := c.Writer.Write(decoded); err != nil {
			logger.LogError(c.Request.Context(), common.LogText("Failed to stream legacy image: %v", err))
		}
		return
	}

	descriptor := &relaychannel.TaskContentRequest{
		URL:            rawURL,
		Method:         http.MethodGet,
		Credentialless: true,
	}
	buffered, err := fetchTaskMediaForPersistContext(c.Request.Context(), c, task, descriptor, service.ImageThumbnailMaxInputBytes, nil)
	if err != nil {
		writeTaskMediaProxyError(c, err)
		return
	}
	if len(buffered.data) == 0 {
		videoProxyError(c, http.StatusBadGateway, "artifact_upstream_error", "Artifact upstream returned empty image")
		return
	}
	mimeType, ok := resolveSafeLegacyImageMIME(buffered.mimeType, buffered.data)
	if !ok {
		videoProxyError(c, http.StatusBadGateway, "artifact_upstream_error", "Artifact upstream did not return a supported image")
		return
	}
	ref, persistErr := service.PersistTaskArtifact(c.Request.Context(), task, "image", mimeType, buffered.data)
	if persistErr == nil && ref != nil {
		serveErr := store.Serve(c, task, ref)
		if serveErr == nil || c.Writer.Written() {
			if serveErr != nil {
				logger.LogError(c.Request.Context(), common.LogText("Failed to serve persisted legacy image for task %s: %v", task.TaskID, serveErr))
			}
			return
		}
		logger.LogWarn(c.Request.Context(), common.LogText("Failed to serve persisted legacy image for task %s, serving fetched bytes: %v", task.TaskID, serveErr))
	} else if persistErr != nil {
		logger.LogWarn(c.Request.Context(), common.LogText("Failed to persist legacy image for task %s, serving fetched bytes: %v", task.TaskID, persistErr))
	}
	c.Writer.Header().Set("Content-Type", mimeType)
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(buffered.data)))
	setUntrustedMediaResponseSecurityHeaders(c.Writer.Header())
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	if c.Request.Method == http.MethodHead {
		return
	}
	if _, err := c.Writer.Write(buffered.data); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Failed to stream legacy image: %v", err))
	}
}

// fetchTaskMediaForPersistContext is the context-driven form used by callers
// with no HTTP request of their own, such as the artifact preheater. A nil gin
// context simply skips the same-host loop guard it feeds.
func fetchTaskMediaForPersistContext(ctx context.Context, c *gin.Context, task *model.Task, descriptor *relaychannel.TaskContentRequest, maxBytes int64, clientHeaders map[string]string) (*bufferedTaskMedia, error) {
	if descriptor == nil {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}
	rawURL := strings.TrimSpace(descriptor.URL)
	if rawURL == "" || strings.HasPrefix(rawURL, "data:") || len(rawURL) > 64<<10 {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}
	parsedURL, err := url.Parse(rawURL)
	if err != nil || parsedURL == nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") ||
		parsedURL.Host == "" || parsedURL.User != nil || parsedURL.Fragment != "" {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}
	if isTaskMediaFallbackLoop(rawURL, task.TaskID) || isSelfTaskMediaURL(c, parsedURL) {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact proxy loop was rejected", err: errTaskMediaRequestRejected,
		}
	}
	if len(descriptor.Body) > 1<<20 {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request body was rejected", err: errTaskMediaRequestRejected,
		}
	}
	method := strings.ToUpper(strings.TrimSpace(descriptor.Method))
	if method == "" || method == http.MethodHead {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request method was rejected", err: errTaskMediaRequestRejected,
		}
	}
	if descriptor.Credentialless &&
		(method != http.MethodGet || descriptor.Body != nil || len(descriptor.Headers) != 0) {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Credentialless artifact request was rejected", err: errTaskMediaRequestRejected,
		}
	}

	channel, err := model.CacheGetChannel(task.ChannelId)
	if err != nil {
		return nil, &taskMediaProxyError{
			status: http.StatusServiceUnavailable, code: "artifact_plugin_unavailable",
			message: "Artifact channel is unavailable", err: err,
		}
	}
	setting := channel.GetSetting()
	proxy := strings.TrimSpace(setting.Proxy)
	if err := validateTaskMediaURL(rawURL, proxy); err != nil {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request was rejected", err: fmt.Errorf("%w: %v", errTaskMediaRequestRejected, err),
		}
	}
	client, err := service.GetSSRFProtectedHTTPClientWithProxySettings(proxy, setting)
	if err != nil {
		return nil, &taskMediaProxyError{
			status: http.StatusInternalServerError, code: "artifact_internal_error",
			message: "Failed to create artifact proxy client", err: err,
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, parsedURL.String(), bytes.NewReader(descriptor.Body))
	if err != nil {
		return nil, &taskMediaProxyError{
			status: http.StatusInternalServerError, code: "artifact_internal_error",
			message: "Failed to create artifact request", err: err,
		}
	}
	if err := applyTaskMediaRequestHeaders(req.Header, descriptor.Headers); err != nil {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_request_rejected",
			message: "Artifact request headers were rejected", err: err,
		}
	}
	for name, value := range clientHeaders {
		req.Header.Set(name, value)
	}
	client = taskMediaRedirectClient(client, proxy, c, task.TaskID, clientHeaders, descriptor.Credentialless)
	clientCopy := *client
	clientCopy.Timeout = taskMediaResponseHeaderTimeout
	resp, err := doTaskMediaRequest(&clientCopy, req, taskMediaResponseHeaderTimeout)
	if err != nil {
		if errors.Is(err, errTaskMediaRequestRejected) {
			return nil, &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_request_rejected",
				message: "Artifact redirect was rejected", err: err,
			}
		}
		var netErr net.Error
		if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
			return nil, &taskMediaProxyError{
				status: http.StatusGatewayTimeout, code: "artifact_upstream_timeout",
				message: "Artifact upstream request timed out", err: err,
			}
		}
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_error",
			message: "Failed to fetch artifact content", err: err,
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		upstreamErr := fmt.Errorf("%w: upstream status %d", errTaskMediaRequestRejected, resp.StatusCode)
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_upstream_auth_failed",
				message: "Artifact upstream authentication failed", err: upstreamErr,
			}
		case http.StatusNotFound, http.StatusGone:
			return nil, &taskMediaProxyError{
				status: http.StatusGone, code: "artifact_gone",
				message: "Artifact content is no longer available", err: upstreamErr,
			}
		case http.StatusTooManyRequests:
			retryAfter := strings.TrimSpace(resp.Header.Get("Retry-After"))
			if len(retryAfter) > 256 || !httpguts.ValidHeaderFieldValue(retryAfter) {
				retryAfter = ""
			}
			return nil, &taskMediaProxyError{
				status: http.StatusServiceUnavailable, code: "artifact_upstream_busy",
				message: "Artifact upstream is busy", retryAfter: retryAfter, err: upstreamErr,
			}
		default:
			return nil, &taskMediaProxyError{
				status: http.StatusBadGateway, code: "artifact_upstream_error",
				message: fmt.Sprintf("Artifact upstream returned status %d", resp.StatusCode), err: upstreamErr,
			}
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_error",
			message: "Failed to read artifact content", err: err,
		}
	}
	if int64(len(data)) > maxBytes {
		return nil, &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_error",
			message: "Artifact content exceeds persistence size limit",
			err:     fmt.Errorf("%w: upstream body exceeds persist limit", errTaskMediaRequestRejected),
		}
	}
	mimeType := resp.Header.Get("Content-Type")
	return &bufferedTaskMedia{data: data, mimeType: mimeType}, nil
}

type taskMediaHTTPResult struct {
	response *http.Response
	err      error
}

type taskMediaCancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	once   sync.Once
}

func (b *taskMediaCancelBody) Close() error {
	b.once.Do(b.cancel)
	return b.ReadCloser.Close()
}

func doTaskMediaRequest(client *http.Client, request *http.Request, responseHeaderTimeout time.Duration) (*http.Response, error) {
	if client == nil {
		client = http.DefaultClient
	}
	requestContext, cancel := context.WithCancel(request.Context())
	request = request.Clone(requestContext)
	resultChannel := make(chan taskMediaHTTPResult, 1)
	go func() {
		response, err := client.Do(request)
		resultChannel <- taskMediaHTTPResult{response: response, err: err}
	}()

	timer := time.NewTimer(responseHeaderTimeout)
	defer timer.Stop()
	cleanupResult := func() {
		go func() {
			result := <-resultChannel
			if result.response != nil && result.response.Body != nil {
				_ = result.response.Body.Close()
			}
		}()
	}

	select {
	case result := <-resultChannel:
		if result.err != nil {
			cancel()
			if result.response != nil && result.response.Body != nil {
				_ = result.response.Body.Close()
			}
			return nil, result.err
		}
		if result.response == nil || result.response.Body == nil {
			cancel()
			return nil, errors.New("artifact upstream returned no response body")
		}
		result.response.Body = &taskMediaCancelBody{
			ReadCloser: result.response.Body,
			cancel:     cancel,
		}
		return result.response, nil
	case <-timer.C:
		cancel()
		cleanupResult()
		return nil, context.DeadlineExceeded
	case <-request.Context().Done():
		cancel()
		cleanupResult()
		return nil, request.Context().Err()
	}
}

func applyTaskMediaRequestHeaders(destination http.Header, headers map[string]string) error {
	if jsplugin.ValidateRequestHeaders(headers) != nil {
		return errTaskMediaRequestRejected
	}
	for name, value := range headers {
		destination.Set(strings.TrimSpace(name), value)
	}
	return nil
}

func taskMediaRedirectClient(base *http.Client, proxy string, c *gin.Context, taskID string, clientHeaders map[string]string, credentialless bool) *http.Client {
	cloned := *base
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("%w: too many redirects", errTaskMediaRequestRejected)
		}
		if req.URL == nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") ||
			req.URL.Host == "" || req.URL.User != nil || req.URL.Fragment != "" {
			return fmt.Errorf("%w: invalid redirect URL", errTaskMediaRequestRejected)
		}
		if err := validateTaskMediaURL(req.URL.String(), proxy); err != nil {
			return fmt.Errorf("%w: %v", errTaskMediaRequestRejected, err)
		}
		if isTaskMediaFallbackLoop(req.URL.String(), taskID) || isSelfTaskMediaURL(c, req.URL) {
			return fmt.Errorf("%w: proxy loop", errTaskMediaRequestRejected)
		}
		if len(via) > 0 && !sameTaskMediaOrigin(via[len(via)-1].URL, req.URL) {
			if !credentialless {
				return fmt.Errorf("%w: credentialed cross-origin redirect", errTaskMediaRequestRejected)
			}
			for name := range req.Header {
				req.Header.Del(name)
			}
			req.Body = http.NoBody
			req.GetBody = nil
			req.ContentLength = 0
		}
		for name, value := range clientHeaders {
			req.Header.Set(name, value)
		}
		return nil
	}
	return &cloned
}

func validateTaskMediaURL(rawURL, proxy string) error {
	if proxy == "" {
		return service.ValidateSSRFProtectedFetchURL(rawURL)
	}
	fetchSetting := system_setting.GetFetchSetting()
	return common.ValidateURLWithFetchSetting(
		rawURL,
		fetchSetting.EnableSSRFProtection,
		fetchSetting.AllowPrivateIp,
		fetchSetting.DomainFilterMode,
		fetchSetting.IpFilterMode,
		fetchSetting.DomainList,
		fetchSetting.IpList,
		fetchSetting.AllowedPorts,
		fetchSetting.ApplyIPFilterForDomain,
	)
}

func sameTaskMediaOrigin(left, right *url.URL) bool {
	if left == nil || right == nil {
		return false
	}
	return strings.EqualFold(left.Scheme, right.Scheme) &&
		strings.EqualFold(normalizeTaskMediaHost(left.Scheme, left.Host), normalizeTaskMediaHost(right.Scheme, right.Host))
}

func normalizeTaskMediaHost(scheme, host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	hostname, port, err := net.SplitHostPort(host)
	if err != nil {
		return strings.TrimSuffix(host, ".")
	}
	hostname = strings.TrimSuffix(strings.ToLower(hostname), ".")
	if (strings.EqualFold(scheme, "http") && port == "80") || (strings.EqualFold(scheme, "https") && port == "443") {
		return hostname
	}
	return net.JoinHostPort(hostname, port)
}

func isSelfTaskMediaURL(c *gin.Context, target *url.URL) bool {
	if c == nil || target == nil {
		return false
	}
	unescaped, err := url.PathUnescape(target.EscapedPath())
	if err != nil {
		unescaped = target.Path
	}
	cleanPath := path.Clean("/" + strings.TrimPrefix(unescaped, "/"))
	if !isTaskMediaProxyPath(cleanPath) {
		return false
	}
	targetHost := normalizeTaskMediaHost(target.Scheme, target.Host)
	if targetHost == "" {
		return true
	}
	scheme := strings.TrimSpace(strings.Split(c.Request.Header.Get("X-Forwarded-Proto"), ",")[0])
	if scheme == "" {
		scheme = "http"
		if c.Request.TLS != nil {
			scheme = "https"
		}
	}
	hosts := []string{c.Request.Host}
	if forwardedHost := strings.TrimSpace(strings.Split(c.Request.Header.Get("X-Forwarded-Host"), ",")[0]); forwardedHost != "" {
		hosts = append(hosts, forwardedHost)
	}
	for _, host := range hosts {
		if strings.EqualFold(targetHost, normalizeTaskMediaHost(scheme, host)) {
			return true
		}
	}
	return false
}

func isTaskMediaProxyPath(path string) bool {
	if (strings.HasPrefix(path, "/v1/videos/") || strings.HasPrefix(path, "/v1/images/")) && strings.HasSuffix(path, "/content") {
		return true
	}
	return strings.HasPrefix(path, "/v1/tasks/") &&
		strings.Contains(path, "/artifacts/") &&
		(strings.HasSuffix(path, "/content") || strings.HasSuffix(path, "/content.wav"))
}

func isTaskMediaFallbackLoop(rawURL, taskID string) bool {
	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsedURL == nil {
		return false
	}
	unescaped, err := url.PathUnescape(parsedURL.EscapedPath())
	if err != nil {
		unescaped = parsedURL.Path
	}
	cleanPath := path.Clean("/" + strings.TrimPrefix(unescaped, "/"))
	if cleanPath == "/v1/videos/"+taskID+"/content" || cleanPath == "/v1/images/"+taskID+"/content" {
		return true
	}
	artifactPrefix := "/v1/tasks/" + taskID + "/artifacts/"
	return strings.HasPrefix(cleanPath, artifactPrefix) && (strings.HasSuffix(cleanPath, "/content") || strings.HasSuffix(cleanPath, "/content.wav"))
}

func copyTaskMediaResponseHeaders(destination, source http.Header) {
	for _, name := range []string{
		"Content-Type",
		"Content-Length",
		"Content-Range",
		"Accept-Ranges",
		"ETag",
		"Last-Modified",
		"Content-Disposition",
	} {
		for _, value := range source.Values(name) {
			destination.Add(name, value)
		}
	}
}

func setUntrustedMediaResponseSecurityHeaders(header http.Header) {
	header.Set("Cache-Control", "private, no-store")
	header.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
}

func writeTaskMediaProxyError(c *gin.Context, err error) {
	if c.Writer.Written() {
		logger.LogError(c.Request.Context(), err.Error())
		return
	}
	var proxyErr *taskMediaProxyError
	if !errors.As(err, &proxyErr) {
		proxyErr = &taskMediaProxyError{
			status: http.StatusBadGateway, code: "artifact_upstream_error",
			message: "Failed to fetch artifact content", err: err,
		}
	}
	c.Header("Cache-Control", "private, no-store")
	if proxyErr.status == http.StatusServiceUnavailable && !middleware.IsTaskArtifactAccess(c) && proxyErr.retryAfter != "" {
		c.Header("Retry-After", proxyErr.retryAfter)
	}
	writeTaskArtifactError(c, proxyErr.status, proxyErr.code, proxyErr.message)
}

func writeVideoDataURL(c *gin.Context, dataURL string) error {
	if len(dataURL) > taskMediaDataURLMaxEncodedBytes {
		return errTaskMediaRequestRejected
	}
	parts := strings.SplitN(dataURL, ",", 2)
	if len(parts) != 2 {
		return fmt.Errorf("invalid data url")
	}

	header := parts[0]
	payload := parts[1]
	if !strings.HasPrefix(header, "data:") || !strings.Contains(header, ";base64") {
		return fmt.Errorf("unsupported data url")
	}

	mimeType := strings.TrimPrefix(header, "data:")
	mimeType = strings.TrimSuffix(mimeType, ";base64")
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	if len(mimeType) > 255 || !httpguts.ValidHeaderFieldValue(mimeType) {
		return fmt.Errorf("invalid data url media type")
	}

	var encoding *base64.Encoding
	var contentLength int64
	for _, candidate := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decodedLength, err := io.Copy(io.Discard, base64.NewDecoder(candidate, strings.NewReader(payload)))
		if err == nil {
			encoding = candidate
			contentLength = decodedLength
			break
		}
	}
	if encoding == nil {
		return fmt.Errorf("invalid base64 data")
	}

	c.Writer.Header().Set("Content-Type", mimeType)
	c.Writer.Header().Set("Content-Length", strconv.FormatInt(contentLength, 10))
	setUntrustedMediaResponseSecurityHeaders(c.Writer.Header())
	c.Writer.WriteHeader(http.StatusOK)
	if c.Request.Method == http.MethodHead {
		return nil
	}
	_, err := io.Copy(c.Writer, base64.NewDecoder(encoding, strings.NewReader(payload)))
	return err
}

// isSelfServerURL reports whether rawURL targets this server's own configured address.
func isSelfServerURL(rawURL string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" {
		return false
	}
	serverAddr, err := url.Parse(strings.TrimSpace(system_setting.ServerAddress))
	if err == nil && serverAddr.Host != "" && strings.EqualFold(parsed.Host, serverAddr.Host) {
		return true
	}
	return false
}

// isTaskProxyContentURL reports whether rawURL is already this gateway's task proxy content URL.
func isTaskProxyContentURL(rawURL, taskID string) bool {
	if rawURL == "" {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Path == "" {
		return false
	}
	expectedVideo := "/v1/videos/" + taskID + "/content"
	expectedImage := "/v1/images/" + taskID + "/content"
	return strings.HasSuffix(parsed.Path, expectedVideo) || strings.HasSuffix(parsed.Path, expectedImage)
}
