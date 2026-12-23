package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"golang.org/x/image/webp"
)

// FileService 统一的文件处理服务
// 提供文件下载、解码、缓存等功能的统一入口

// getContextCacheKey 生成 URL context 缓存的 key
func getContextCacheKey(url string) string {
	return fmt.Sprintf("file_cache_%s", common.GenerateHMAC(url))
}

// getBase64ContextCacheKey 生成 base64 context 缓存的 key
// 使用 length + MIME + 前 128 字符作为输入，避免对整个 base64 数据做 hash
func getBase64ContextCacheKey(data string, mimeType string) string {
	keyMaterial := fmt.Sprintf("%d:%s:", len(data), mimeType)
	if len(data) > 128 {
		keyMaterial += data[:128]
	} else {
		keyMaterial += data
	}
	return fmt.Sprintf("b64_cache_%s", common.GenerateHMAC(keyMaterial))
}

// LoadFileSource 加载文件源数据
// 这是统一的入口，会自动处理缓存和不同的来源类型
func LoadFileSource(c *gin.Context, source types.FileSource, reason ...string) (*types.CachedFileData, error) {
	if source == nil {
		return nil, fmt.Errorf("file source is nil")
	}

	if common.DebugEnabled {
		logger.LogDebug(c, "LoadFileSource starting for: %s", source.GetIdentifier())
	}

	// 1. 快速检查内部缓存
	if source.HasCache() {
		if c != nil {
			registerSourceForCleanup(c, source)
		}
		return source.GetCache(), nil
	}

	// 2. 加锁保护加载过程
	source.Mu().Lock()
	defer source.Mu().Unlock()

	// 3. 双重检查
	if source.HasCache() {
		if c != nil {
			registerSourceForCleanup(c, source)
		}
		return source.GetCache(), nil
	}

	// 4. 根据来源类型加载（含 URL context 缓存查找）
	var cachedData *types.CachedFileData
	var contextKey string
	var err error

	switch s := source.(type) {
	case *types.URLSource:
		if c != nil {
			contextKey = getContextCacheKey(s.URL)
			if cached, exists := c.Get(contextKey); exists {
				data := cached.(*types.CachedFileData)
				source.SetCache(data)
				registerSourceForCleanup(c, source)
				return data, nil
			}
		}
		cachedData, err = loadFromURL(c, s.URL, reason...)
	case *types.Base64Source:
		if c != nil {
			contextKey = getBase64ContextCacheKey(s.Base64Data, s.MimeType)
			if cached, exists := c.Get(contextKey); exists {
				data := cached.(*types.CachedFileData)
				source.SetCache(data)
				registerSourceForCleanup(c, source)
				return data, nil
			}
		}
		cachedData, err = loadFromBase64(s.Base64Data, s.MimeType)
	default:
		return nil, fmt.Errorf("unsupported file source type: %T", source)
	}

	if err != nil {
		return nil, err
	}

	// 5. 设置缓存
	source.SetCache(cachedData)
	if contextKey != "" && c != nil {
		c.Set(contextKey, cachedData)
	}

	// 6. 注册到 context 以便请求结束时自动清理
	if c != nil {
		registerSourceForCleanup(c, source)
	}

	return cachedData, nil
}

// registerSourceForCleanup 注册 FileSource 到 context 以便请求结束时清理
func registerSourceForCleanup(c *gin.Context, source types.FileSource) {
	if source.IsRegistered() {
		return
	}

	key := string(constant.ContextKeyFileSourcesToCleanup)
	var sources []types.FileSource
	if existing, exists := c.Get(key); exists {
		sources = existing.([]types.FileSource)
	}
	sources = append(sources, source)
	c.Set(key, sources)
	source.SetRegistered(true)
}

// CleanupFileSources 清理请求中所有注册的 FileSource
// 应在请求结束时调用（通常由中间件自动调用）
func CleanupFileSources(c *gin.Context) {
	key := string(constant.ContextKeyFileSourcesToCleanup)
	if sources, exists := c.Get(key); exists {
		for _, source := range sources.([]types.FileSource) {
			if cache := source.GetCache(); cache != nil {
				cache.Close()
			}
		}
		c.Set(key, nil)
	}
}

// loadFromURL 从 URL 加载文件
func loadFromURL(c *gin.Context, url string, reason ...string) (*types.CachedFileData, error) {
	// 下载文件
	var maxFileSize = constant.MaxFileDownloadMB * 1024 * 1024

	if common.DebugEnabled {
		logger.LogDebug(c, "loadFromURL: initiating download")
	}
	resp, err := DoDownloadRequest(url, reason...)
	if err != nil {
		return nil, fmt.Errorf("failed to download file from %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to download file, status code: %d", resp.StatusCode)
	}

	// 读取文件内容（限制大小）
	if common.DebugEnabled {
		logger.LogDebug(c, "loadFromURL: reading response body")
	}
	fileBytes, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxFileSize+1)))
	if err != nil {
		return nil, fmt.Errorf("failed to read file content: %w", err)
	}
	if len(fileBytes) > maxFileSize {
		return nil, fmt.Errorf("file size exceeds maximum allowed size: %dMB", constant.MaxFileDownloadMB)
	}

	// 转换为 base64
	base64Data := base64.StdEncoding.EncodeToString(fileBytes)

	// 智能获取 MIME 类型
	mimeType := smartDetectMimeType(resp, url, fileBytes)

	// 判断是否使用磁盘缓存
	base64Size := int64(len(base64Data))
	var cachedData *types.CachedFileData

	if shouldUseDiskCache(base64Size) {
		// 使用磁盘缓存
		diskPath, err := writeToDiskCache(base64Data)
		if err != nil {
			// 磁盘缓存失败，回退到内存
			logger.LogWarn(c, common.LogText("Failed to write to disk cache, falling back to memory: %v", err))
			cachedData = types.NewMemoryCachedData(base64Data, mimeType, int64(len(fileBytes)))
		} else {
			cachedData = types.NewDiskCachedData(diskPath, mimeType, int64(len(fileBytes)))
			cachedData.DiskSize = base64Size
			cachedData.OnClose = func(size int64) {
				common.DecrementDiskFiles(size)
			}
			common.IncrementDiskFiles(base64Size)
			if common.DebugEnabled {
				logger.LogDebug(c, "File cached to disk: %s, size: %d bytes", diskPath, base64Size)
			}
		}
	} else {
		// 使用内存缓存
		cachedData = types.NewMemoryCachedData(base64Data, mimeType, int64(len(fileBytes)))
	}

	// 如果是图片，尝试获取图片配置
	if strings.HasPrefix(mimeType, "image/") {
		if common.DebugEnabled {
			logger.LogDebug(c, "loadFromURL: decoding image config")
		}
		config, format, err := decodeImageConfig(fileBytes)
		if err == nil {
			cachedData.ImageConfig = &config
			cachedData.ImageFormat = format
			// 如果通过图片解码获取了更准确的格式，更新 MIME 类型
			if mimeType == "application/octet-stream" || mimeType == "" {
				cachedData.MimeType = "image/" + format
			}
		}
	}

	return cachedData, nil
}

// shouldUseDiskCache 判断是否应该使用磁盘缓存
func shouldUseDiskCache(dataSize int64) bool {
	return common.ShouldUseDiskCache(dataSize)
}

// writeToDiskCache 将数据写入磁盘缓存
func writeToDiskCache(base64Data string) (string, error) {
	return common.WriteDiskCacheFileString(common.DiskCacheTypeFile, base64Data)
}

// smartDetectMimeType 智能检测 MIME 类型
func smartDetectMimeType(resp *http.Response, url string, fileBytes []byte) string {
	// 1. 尝试从 Content-Type header 获取
	mimeType := resp.Header.Get("Content-Type")
	if idx := strings.Index(mimeType, ";"); idx != -1 {
		mimeType = strings.TrimSpace(mimeType[:idx])
	}
	if mimeType != "" && mimeType != "application/octet-stream" {
		return mimeType
	}

	// 2. 尝试从 Content-Disposition header 的 filename 获取
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		parts := strings.SplitSeq(cd, ";")
		for part := range parts {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(strings.ToLower(part), "filename=") {
				name := strings.TrimSpace(strings.TrimPrefix(part, "filename="))
				// 移除引号
				if len(name) > 2 && name[0] == '"' && name[len(name)-1] == '"' {
					name = name[1 : len(name)-1]
				}
				if dot := strings.LastIndex(name, "."); dot != -1 && dot+1 < len(name) {
					ext := strings.ToLower(name[dot+1:])
					if ext != "" {
						mt := GetMimeTypeByExtension(ext)
						if mt != "application/octet-stream" {
							return mt
						}
					}
				}
				break
			}
		}
	}

	// 3. 尝试从 URL 路径获取扩展名
	mt := guessMimeTypeFromURL(url)
	if mt != "application/octet-stream" {
		return mt
	}

	// 4. 使用 http.DetectContentType 内容嗅探
	if len(fileBytes) > 0 {
		sniffed := http.DetectContentType(fileBytes)
		if sniffed != "" && sniffed != "application/octet-stream" {
			// 去除可能的 charset 参数
			if idx := strings.Index(sniffed, ";"); idx != -1 {
				sniffed = strings.TrimSpace(sniffed[:idx])
			}
			return sniffed
		}

		// 4.5 尝试 HEIF/HEIC 检测（Go 标准库不识别）
		if heifMime := detectHEIF(fileBytes); heifMime != "" {
			return heifMime
		}
	}

	// 5. 尝试作为图片解码获取格式
	if len(fileBytes) > 0 {
		if _, format, err := decodeImageConfig(fileBytes); err == nil && format != "" {
			return "image/" + strings.ToLower(format)
		}
	}

	// 最终回退
	return "application/octet-stream"
}

// mediaInputError marks invalid client-supplied media payloads (such as
// malformed base64 or undecodable image headers) so relay and token-counting
// handlers can return HTTP 400 instead of HTTP 500.
type mediaInputError struct {
	err error
}

func (e *mediaInputError) Error() string { return e.err.Error() }
func (e *mediaInputError) Unwrap() error { return e.err }

func asMediaInputError(err error) error {
	if err == nil {
		return nil
	}
	var mediaErr *mediaInputError
	if errors.As(err, &mediaErr) {
		return err
	}
	return &mediaInputError{err: err}
}

// IsMediaInputError reports whether err stems from invalid client media input.
func IsMediaInputError(err error) bool {
	var mediaErr *mediaInputError
	return errors.As(err, &mediaErr)
}

// decodeBase64Payload decodes RFC 4648 base64 data. Standard padded base64
// stays on the fast path without re-encoding; unpadded and URL-safe variants
// are normalized to canonical standard padded base64 for downstream consumers.
func decodeBase64Payload(raw string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(raw)
	decoded, stdErr := base64.StdEncoding.DecodeString(trimmed)
	if stdErr == nil {
		return decoded, trimmed, nil
	}
	for _, encoding := range []*base64.Encoding{
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if decoded, err := encoding.DecodeString(trimmed); err == nil {
			return decoded, base64.StdEncoding.EncodeToString(decoded), nil
		}
	}
	return nil, "", stdErr
}

// loadFromBase64 从 base64 字符串加载文件
func loadFromBase64(base64String string, providedMimeType string) (*types.CachedFileData, error) {
	var mimeType string
	var cleanBase64 string

	base64String = strings.TrimSpace(base64String)
	// 处理 data: 前缀
	if strings.HasPrefix(base64String, "data:") {
		before, after, ok := strings.Cut(base64String, ",")
		if ok {
			header := before
			cleanBase64 = after

			if strings.Contains(header, ":") && strings.Contains(header, ";") {
				mimeStart := strings.Index(header, ":") + 1
				mimeEnd := strings.Index(header, ";")
				if mimeStart < mimeEnd {
					mimeType = header[mimeStart:mimeEnd]
				}
			}
		} else {
			cleanBase64 = base64String
		}
	} else {
		cleanBase64 = base64String
	}

	if providedMimeType != "" {
		mimeType = providedMimeType
	}

	decodedData, cleanBase64, err := decodeBase64Payload(cleanBase64)
	if err != nil {
		return nil, asMediaInputError(fmt.Errorf("failed to decode base64 data: %w", err))
	}

	base64Size := int64(len(cleanBase64))
	var cachedData *types.CachedFileData

	if shouldUseDiskCache(base64Size) {
		diskPath, err := writeToDiskCache(cleanBase64)
		if err != nil {
			cachedData = types.NewMemoryCachedData(cleanBase64, mimeType, int64(len(decodedData)))
		} else {
			cachedData = types.NewDiskCachedData(diskPath, mimeType, int64(len(decodedData)))
			cachedData.DiskSize = base64Size
			cachedData.OnClose = func(size int64) {
				common.DecrementDiskFiles(size)
			}
			common.IncrementDiskFiles(base64Size)
		}
	} else {
		cachedData = types.NewMemoryCachedData(cleanBase64, mimeType, int64(len(decodedData)))
	}

	if mimeType == "" || strings.HasPrefix(mimeType, "image/") {
		config, format, err := decodeImageConfig(decodedData)
		if err == nil {
			cachedData.ImageConfig = &config
			cachedData.ImageFormat = format
			if mimeType == "" {
				cachedData.MimeType = "image/" + format
			}
		}
	}

	return cachedData, nil
}

// LoadVideoReferenceImage snapshots one image before submission. Verify the
// bytes and forward that same snapshot so a remote URL cannot change media type
// between validation and the upstream download.
func LoadVideoReferenceImage(c *gin.Context, source string, maxBytes int64) (string, int64, error) {
	if maxBytes <= 0 {
		return "", 0, fmt.Errorf("reference images exceed the file size limit")
	}
	var data []byte
	var err error
	if header, payload, ok := strings.Cut(source, ","); ok && strings.HasPrefix(header, "data:") {
		if !strings.HasSuffix(header, ";base64") || base64.StdEncoding.DecodedLen(len(payload)) > int(maxBytes)+2 {
			return "", 0, fmt.Errorf("invalid or oversized reference image data URL")
		}
		data, err = base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return "", 0, fmt.Errorf("invalid reference image data URL")
		}
	} else {
		target, parseErr := url.Parse(source)
		if parseErr != nil || target.Hostname() == "" || target.User != nil || (target.Scheme != "https" && target.Scheme != "http") {
			return "", 0, fmt.Errorf("reference image must be an HTTP URL or a Base64 data URL")
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
		defer cancel()
		var reader io.ReadCloser
		var size int64
		fileID, managed := strings.CutPrefix(target.Path, "/api/v1/files/download/")
		if managed && strings.EqualFold(target.Host, c.Request.Host) {
			file, lookupErr := model.GetFileByFileId(fileID)
			if lookupErr != nil || file.DownloadUrl != source || file.UserId != c.GetInt("id") || file.Status != model.FileStatusActive || !file.ExpiresAt.After(time.Now()) {
				return "", 0, fmt.Errorf("uploaded reference image is unavailable to this account")
			}
			reader, _, size, err = storage.GetStorageDriver().Get(ctx, file.StorageKey)
			if err != nil {
				return "", 0, fmt.Errorf("uploaded reference image could not be read")
			}
		} else {
			if err := ValidateSSRFProtectedFetchURL(source); err != nil {
				return "", 0, fmt.Errorf("reference image URL is blocked by the fetch policy")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
			if err != nil {
				return "", 0, fmt.Errorf("invalid reference image URL")
			}
			resp, err := GetSSRFProtectedHTTPClient().Do(req)
			if err != nil {
				return "", 0, fmt.Errorf("reference image could not be downloaded")
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				return "", 0, fmt.Errorf("reference image returned HTTP %d", resp.StatusCode)
			}
			reader, size = resp.Body, resp.ContentLength
		}
		defer reader.Close()
		if size > maxBytes {
			return "", 0, fmt.Errorf("reference images exceed the file size limit")
		}
		data, err = io.ReadAll(io.LimitReader(reader, maxBytes+1))
		if err != nil {
			return "", 0, fmt.Errorf("reference image could not be read")
		}
	}
	if int64(len(data)) > maxBytes {
		return "", 0, fmt.Errorf("reference images exceed the file size limit")
	}
	config, format, err := decodeImageConfig(data)
	if err != nil || config.Width <= 0 || config.Height <= 0 || (format != "jpeg" && format != "png" && format != "webp") {
		return "", 0, fmt.Errorf("reference must be a JPEG, PNG or WebP image")
	}
	return "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(data), int64(len(data)), nil
}

const maxVideoReferenceMediaBytes int64 = 40 << 20 // 40 MiB per uploaded reference asset

// PrepareVideoReferenceMedia validates and snapshots one multimodal video or
// audio reference as a canonical base64 data URL bounded by both the caller's
// remaining request byte budget and the 40 MiB per-asset cap.
func PrepareVideoReferenceMedia(c *gin.Context, kind string, source string, maxBytes int64) (string, int64, error) {
	if kind != "video" && kind != "audio" {
		return "", 0, fmt.Errorf("unsupported reference media kind %q", kind)
	}
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return "", 0, fmt.Errorf("reference %s must be non-empty", kind)
	}
	effectiveMax := min(maxBytes, maxVideoReferenceMediaBytes)
	if effectiveMax <= 0 {
		return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
	}

	var data []byte
	var declaredMIME string

	switch {
	case strings.HasPrefix(strings.ToLower(trimmed), "data:"):
		header, encoded, ok := strings.Cut(trimmed, ",")
		if !ok {
			return "", 0, fmt.Errorf("reference %s data URL is invalid", kind)
		}
		meta := strings.TrimPrefix(strings.ToLower(header), "data:")
		hasBase64 := false
		for part := range strings.SplitSeq(meta, ";") {
			token := strings.TrimSpace(part)
			if token == "base64" {
				hasBase64 = true
			} else if declaredMIME == "" && strings.Contains(token, "/") {
				declaredMIME = token
			}
		}
		if !hasBase64 || declaredMIME == "" || declaredMIME == "application/octet-stream" {
			return "", 0, fmt.Errorf("reference %s data URL must declare a supported base64 MIME type", kind)
		}
		cleanEncoded := strings.TrimSpace(encoded)
		if base64.StdEncoding.DecodedLen(len(cleanEncoded)) > int(effectiveMax)+2 {
			return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
		}
		decoded, err := base64.StdEncoding.DecodeString(cleanEncoded)
		if err != nil {
			return "", 0, fmt.Errorf("reference %s base64 payload is invalid", kind)
		}
		if len(decoded) == 0 {
			return "", 0, fmt.Errorf("reference %s must not be empty", kind)
		}
		if int64(len(decoded)) > effectiveMax {
			return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
		}
		data = decoded
	default:
		target, err := url.Parse(trimmed)
		if err != nil || target.Hostname() == "" || target.User != nil || (!strings.EqualFold(target.Scheme, "http") && !strings.EqualFold(target.Scheme, "https")) {
			return "", 0, fmt.Errorf("reference %s must be an http(s) URL, data URL or managed file URL", kind)
		}
		baseCtx := context.Background()
		if c != nil && c.Request != nil {
			baseCtx = c.Request.Context()
		}
		reqCtx, cancel := context.WithTimeout(baseCtx, 30*time.Second)
		defer cancel()

		fileID, managed := strings.CutPrefix(target.Path, "/api/v1/files/download/")
		if managed && c != nil && c.Request != nil && strings.EqualFold(target.Host, c.Request.Host) {
			if fileID == "" || strings.Contains(fileID, "/") {
				return "", 0, fmt.Errorf("managed reference %s ID is invalid", kind)
			}
			file, lookupErr := model.GetFileByFileId(fileID)
			userID := c.GetInt("id")
			if lookupErr != nil || file == nil || userID <= 0 || file.UserId <= 0 || file.DownloadUrl != trimmed || file.UserId != userID || file.Status != model.FileStatusActive || !file.ExpiresAt.After(time.Now()) {
				return "", 0, fmt.Errorf("managed reference %s is unavailable to this account", kind)
			}
			if file.FileSize > effectiveMax {
				return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
			}
			driver := storage.GetStorageDriver()
			if driver == nil {
				return "", 0, fmt.Errorf("storage driver is unavailable")
			}
			reader, storedMIME, size, getErr := driver.Get(reqCtx, file.StorageKey)
			if getErr != nil {
				return "", 0, fmt.Errorf("failed to read managed reference %s", kind)
			}
			if size > effectiveMax {
				_ = reader.Close()
				return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
			}
			limited, readErr := io.ReadAll(io.LimitReader(reader, effectiveMax+1))
			_ = reader.Close()
			if readErr != nil || len(limited) == 0 {
				return "", 0, fmt.Errorf("failed to read managed reference %s", kind)
			}
			if int64(len(limited)) > effectiveMax {
				return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
			}
			data = limited
			declaredMIME = strings.TrimSpace(storedMIME)
			if declaredMIME == "" {
				declaredMIME = file.MimeType
			}
		} else {
			if err := ValidateSSRFProtectedFetchURL(trimmed); err != nil {
				return "", 0, fmt.Errorf("reference %s URL is blocked by the fetch policy", kind)
			}
			req, reqErr := http.NewRequestWithContext(reqCtx, http.MethodGet, trimmed, nil)
			if reqErr != nil {
				return "", 0, fmt.Errorf("reference %s URL is invalid", kind)
			}
			resp, fetchErr := GetSSRFProtectedHTTPClient().Do(req)
			if fetchErr != nil {
				return "", 0, fmt.Errorf("reference %s could not be downloaded", kind)
			}
			if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
				_ = resp.Body.Close()
				return "", 0, fmt.Errorf("reference %s returned HTTP %d", kind, resp.StatusCode)
			}
			if resp.ContentLength > effectiveMax {
				_ = resp.Body.Close()
				return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
			}
			limited, readErr := io.ReadAll(io.LimitReader(resp.Body, effectiveMax+1))
			_ = resp.Body.Close()
			if readErr != nil || len(limited) == 0 {
				return "", 0, fmt.Errorf("failed to read reference %s", kind)
			}
			if int64(len(limited)) > effectiveMax {
				return "", 0, fmt.Errorf("reference %ss exceed the file size limit", kind)
			}
			data = limited
			declaredMIME = resp.Header.Get("Content-Type")
		}
	}

	canonicalMIME, err := validateVideoReferenceMediaBytes(kind, declaredMIME, data)
	if err != nil {
		return "", 0, err
	}
	return "data:" + canonicalMIME + ";base64," + base64.StdEncoding.EncodeToString(data), int64(len(data)), nil
}

func normalizeVideoReferenceMIME(kind string, rawMIME string) (string, bool) {
	mimeBase, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(rawMIME)), ";")
	mimeBase = strings.TrimSpace(mimeBase)
	if mimeBase == "" || mimeBase == "application/octet-stream" {
		return "", true
	}
	switch kind {
	case "video":
		switch mimeBase {
		case "video/mp4":
			return "video/mp4", true
		case "video/quicktime", "video/mov":
			return "video/quicktime", true
		case "video/webm":
			return "video/webm", true
		case "video/3gpp":
			return "video/3gpp", true
		}
	case "audio":
		switch mimeBase {
		case "audio/mpeg", "audio/mp3":
			return "audio/mpeg", true
		case "audio/wav", "audio/x-wav", "audio/wave":
			return "audio/wav", true
		case "audio/mp4", "audio/x-m4a", "audio/m4a":
			return "audio/mp4", true
		case "audio/ogg":
			return "audio/ogg", true
		case "audio/opus":
			return "audio/opus", true
		case "audio/flac", "audio/x-flac":
			return "audio/flac", true
		case "audio/aac", "audio/x-aac":
			return "audio/aac", true
		}
	}
	return "", false
}

func validateVideoReferenceMediaBytes(kind string, declaredMIME string, data []byte) (string, error) {
	hintMIME, allowedHint := normalizeVideoReferenceMIME(kind, declaredMIME)
	if !allowedHint {
		return "", fmt.Errorf("reference %s MIME type is unsupported", kind)
	}

	var detected string
	switch kind {
	case "video":
		switch {
		case len(data) >= 4 && data[0] == 0x1a && data[1] == 0x45 && data[2] == 0xdf && data[3] == 0xa3:
			detected = "video/webm"
		case len(data) >= 12 && binary.BigEndian.Uint32(data[0:4]) >= 8 && string(data[4:8]) == "ftyp":
			brand := string(data[8:12])
			switch brand {
			case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1", "avif", "avis", "M4A ", "M4B ", "M4P ":
				detected = ""
			case "qt  ":
				detected = "video/quicktime"
			default:
				if strings.HasPrefix(brand, "3gp") || strings.HasPrefix(brand, "3g2") {
					detected = "video/3gpp"
				} else {
					detected = "video/mp4"
				}
			}
		case len(data) >= 8 && (string(data[4:8]) == "moov" || string(data[4:8]) == "wide") && hintMIME == "video/quicktime":
			detected = "video/quicktime"
		}
		if detected == "" {
			return "", fmt.Errorf("reference must be an MP4, MOV, WebM or 3GP video")
		}
	case "audio":
		switch {
		case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE":
			detected = "audio/wav"
		case len(data) >= 4 && string(data[0:4]) == "fLaC":
			detected = "audio/flac"
		case len(data) >= 4 && string(data[0:4]) == "OggS":
			if hintMIME == "audio/opus" || bytes.Contains(data[:min(len(data), 64)], []byte("OpusHead")) {
				detected = "audio/opus"
			} else {
				detected = "audio/ogg"
			}
		case len(data) >= 4 && string(data[0:4]) == "ADIF":
			detected = "audio/aac"
		case len(data) >= 2 && data[0] == 0xFF && (data[1]&0xF6) == 0xF0:
			detected = "audio/aac"
		case len(data) >= 3 && string(data[0:3]) == "ID3":
			detected = "audio/mpeg"
		case len(data) >= 2 && data[0] == 0xFF && (data[1]&0xE0) == 0xE0 && (data[1]&0x06) != 0:
			detected = "audio/mpeg"
		case len(data) >= 12 && binary.BigEndian.Uint32(data[0:4]) >= 8 && string(data[4:8]) == "ftyp":
			brand := string(data[8:12])
			switch {
			case brand == "qt  " || strings.HasPrefix(brand, "3gp") || strings.HasPrefix(brand, "3g2"):
				detected = ""
			case brand == "heic" || brand == "heix" || brand == "hevc" || brand == "hevx" || brand == "heim" || brand == "heis" || brand == "mif1" || brand == "msf1" || brand == "avif" || brand == "avis":
				detected = ""
			default:
				detected = "audio/mp4"
			}
		}
		if detected == "" {
			return "", fmt.Errorf("reference must be an MP3, WAV, M4A, OGG, FLAC, AAC or Opus audio file")
		}
	}

	if hintMIME != "" && hintMIME != detected {
		compatibleOgg := kind == "audio" && (hintMIME == "audio/ogg" || hintMIME == "audio/opus") && (detected == "audio/ogg" || detected == "audio/opus")
		if !compatibleOgg {
			return "", fmt.Errorf("reference %s content does not match declared MIME type %s", kind, hintMIME)
		}
		return hintMIME, nil
	}
	return detected, nil
}

// GetImageConfig 获取图片配置
func GetImageConfig(c *gin.Context, source types.FileSource) (image.Config, string, error) {
	cachedData, err := LoadFileSource(c, source, "get_image_config")
	if err != nil {
		return image.Config{}, "", err
	}

	if cachedData.ImageConfig != nil {
		return *cachedData.ImageConfig, cachedData.ImageFormat, nil
	}

	base64Str, err := cachedData.GetBase64Data()
	if err != nil {
		return image.Config{}, "", fmt.Errorf("failed to get base64 data: %w", err)
	}
	decodedData, _, err := decodeBase64Payload(base64Str)
	if err != nil {
		return image.Config{}, "", asMediaInputError(fmt.Errorf("failed to decode base64 for image config: %w", err))
	}

	config, format, err := decodeImageConfig(decodedData)
	if err != nil {
		return image.Config{}, "", err
	}

	cachedData.ImageConfig = &config
	cachedData.ImageFormat = format

	return config, format, nil
}

// GetBase64Data 获取 base64 编码的数据
func GetBase64Data(c *gin.Context, source types.FileSource, reason ...string) (string, string, error) {
	cachedData, err := LoadFileSource(c, source, reason...)
	if err != nil {
		return "", "", err
	}
	base64Str, err := cachedData.GetBase64Data()
	if err != nil {
		return "", "", fmt.Errorf("failed to get base64 data: %w", err)
	}
	return base64Str, cachedData.MimeType, nil
}

// GetMimeType 获取文件的 MIME 类型
func GetMimeType(c *gin.Context, source types.FileSource) (string, error) {
	if source.HasCache() {
		return source.GetCache().MimeType, nil
	}

	if urlSource, ok := source.(*types.URLSource); ok {
		mimeType, err := GetFileTypeFromUrl(c, urlSource.URL, "get_mime_type")
		if err == nil && mimeType != "" && mimeType != "application/octet-stream" {
			return mimeType, nil
		}
	}

	cachedData, err := LoadFileSource(c, source, "get_mime_type")
	if err != nil {
		return "", err
	}
	return cachedData.MimeType, nil
}

// DetectFileType 检测文件类型
func DetectFileType(mimeType string) types.FileType {
	if strings.HasPrefix(mimeType, "image/") {
		return types.FileTypeImage
	}
	if strings.HasPrefix(mimeType, "audio/") {
		return types.FileTypeAudio
	}
	if strings.HasPrefix(mimeType, "video/") {
		return types.FileTypeVideo
	}
	return types.FileTypeFile
}

// decodeImageConfig 从字节数据解码图片配置
func decodeImageConfig(data []byte) (image.Config, string, error) {
	reader := bytes.NewReader(data)

	config, format, err := image.DecodeConfig(reader)
	if err == nil {
		return config, format, nil
	}

	reader.Seek(0, io.SeekStart)
	config, err = webp.DecodeConfig(reader)
	if err == nil {
		return config, "webp", nil
	}

	// Try HEIF/HEIC: parse ISOBMFF ispe box for dimensions
	if heifMime := detectHEIF(data); heifMime != "" {
		formatName := "heif"
		if heifMime == "image/heic" {
			formatName = "heic"
		}
		if w, h, ok := parseHEIFDimensions(data); ok {
			return image.Config{Width: w, Height: h}, formatName, nil
		}
		return image.Config{}, "", asMediaInputError(fmt.Errorf("failed to decode HEIF/HEIC image dimensions"))
	}

	return image.Config{}, "", asMediaInputError(fmt.Errorf("failed to decode image config: unsupported format"))
}

// DecodeImageConfig exposes the shared image-header decoder to callers outside
// this package (the influencer preset publish path measures uploaded artwork
// with it). It adds no behaviour of its own: the unexported implementation and
// its existing callers stay untouched.
func DecodeImageConfig(data []byte) (image.Config, string, error) {
	return decodeImageConfig(data)
}

// detectHEIF checks ISOBMFF magic bytes to detect HEIC/HEIF files.
// Returns "image/heic", "image/heif", or "" if not recognized.
func detectHEIF(data []byte) string {
	if len(data) < 12 {
		return ""
	}
	// ISOBMFF: bytes[4:8] must be "ftyp"
	if string(data[4:8]) != "ftyp" {
		return ""
	}
	brand := string(data[8:12])
	switch brand {
	case "heic", "heix", "hevc", "hevx", "heim", "heis":
		return "image/heic"
	case "mif1", "msf1":
		return "image/heif"
	default:
		return ""
	}
}

// parseHEIFDimensions parses ISOBMFF box tree to find the ispe box
// and extract image width/height. Returns (width, height, ok).
func parseHEIFDimensions(data []byte) (int, int, bool) {
	size := len(data)
	if size < 12 {
		return 0, 0, false
	}

	// Walk top-level boxes to find "meta"
	offset := 0
	for offset+8 <= size {
		boxSize := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		boxType := string(data[offset+4 : offset+8])
		headerLen := 8

		if boxSize == 1 {
			// 64-bit extended size
			if offset+16 > size {
				break
			}
			boxSize = int(binary.BigEndian.Uint64(data[offset+8 : offset+16]))
			headerLen = 16
		} else if boxSize == 0 {
			// box extends to end of data
			boxSize = size - offset
		}

		if boxSize < headerLen || offset+boxSize > size {
			break
		}

		if boxType == "meta" {
			// meta is a full box: 4 bytes version/flags after header
			metaData := data[offset+headerLen : offset+boxSize]
			if len(metaData) < 4 {
				return 0, 0, false
			}
			return findISPE(metaData[4:])
		}
		offset += boxSize
	}
	return 0, 0, false
}

// findISPE recursively searches for the ispe box within container boxes.
// Path: meta -> iprp -> ipco -> ispe
func findISPE(data []byte) (int, int, bool) {
	offset := 0
	size := len(data)
	for offset+8 <= size {
		boxSize := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		boxType := string(data[offset+4 : offset+8])
		if boxSize < 8 || offset+boxSize > size {
			break
		}
		content := data[offset+8 : offset+boxSize]
		switch boxType {
		case "iprp", "ipco":
			if w, h, ok := findISPE(content); ok {
				return w, h, true
			}
		case "ispe":
			// ispe is a full box: 4 bytes version/flags, then 4 bytes width, 4 bytes height
			if len(content) >= 12 {
				w := int(binary.BigEndian.Uint32(content[4:8]))
				h := int(binary.BigEndian.Uint32(content[8:12]))
				if w > 0 && h > 0 {
					return w, h, true
				}
			}
		}
		offset += boxSize
	}
	return 0, 0, false
}

// guessMimeTypeFromURL 从 URL 猜测 MIME 类型
func guessMimeTypeFromURL(url string) string {
	cleanedURL := url
	if q := strings.Index(cleanedURL, "?"); q != -1 {
		cleanedURL = cleanedURL[:q]
	}

	if slash := strings.LastIndex(cleanedURL, "/"); slash != -1 && slash+1 < len(cleanedURL) {
		last := cleanedURL[slash+1:]
		if dot := strings.LastIndex(last, "."); dot != -1 && dot+1 < len(last) {
			ext := strings.ToLower(last[dot+1:])
			return GetMimeTypeByExtension(ext)
		}
	}

	return "application/octet-stream"
}
