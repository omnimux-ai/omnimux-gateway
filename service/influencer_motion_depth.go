package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
)

const (
	influencerMotionDepthDefaultTimeoutSec   = 300
	influencerMotionDepthMinTimeoutSec       = 15
	influencerMotionDepthMaxTimeoutSec       = 600
	influencerMotionDepthDefaultMaxShortSide = 576
	influencerMotionDepthMinShortSide        = 300
	influencerMotionDepthMaxShortSide        = 2160
	influencerMotionDepthDefaultCRF          = 24
	influencerMotionDepthMinCRF              = 18
	influencerMotionDepthMaxCRF              = 32
	influencerMotionDepthStoragePrefix       = model.InternalUploadPathInfluencerReferenceDepth + "/"

	MotionDriverDepth     = "depth"
	MotionDriverPose      = "pose"
	MotionDriverMannequin = "mannequin"
)

// InfluencerMotionDepthOptions toggles Wholebody-guided head/hair decoupling and
// optional close-up pose-skeleton fallback in the depth sidecar.
type InfluencerMotionDepthOptions struct {
	SoftHead            bool
	SuppressOuterHair   bool
	CloseupPoseFallback bool
	ReturnFaceBlurStyle bool
	DriverOut           *string
	StyleVideoURLOut    *string
	StyleCleanupOut     *func()
}

type influencerMotionDepthOptionsKey struct{}

// WithInfluencerMotionDepthOptions attaches depth-processing options to ctx so
// callers using ConvertInfluencerMotionDepthVideo keep the existing function signature.
func WithInfluencerMotionDepthOptions(ctx context.Context, opts InfluencerMotionDepthOptions) context.Context {
	return context.WithValue(ctx, influencerMotionDepthOptionsKey{}, opts)
}

// InfluencerMotionDepthOptionsFromContext reads depth-processing options attached via
// WithInfluencerMotionDepthOptions.
func InfluencerMotionDepthOptionsFromContext(ctx context.Context) InfluencerMotionDepthOptions {
	if ctx == nil {
		return InfluencerMotionDepthOptions{}
	}
	opts, _ := ctx.Value(influencerMotionDepthOptionsKey{}).(InfluencerMotionDepthOptions)
	return opts
}

// InfluencerMotionDepthSoftHeadEnabled reports whether soft-head decoupling is enabled
// for human motion-transfer tasks (defaults to true unless explicitly turned off).
func InfluencerMotionDepthSoftHeadEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_SOFT_HEAD"))) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// InfluencerMotionDepthCloseupPoseEnabled reports whether tight close-up human clips
// automatically switch from grayscale depth to pure OpenPose skeleton driving
// (defaults to true unless explicitly turned off).
func InfluencerMotionDepthCloseupPoseEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_CLOSEUP_POSE"))) {
	case "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// InfluencerMotionDepthStyleBlurEnabled reports whether default human remakes
// request a face-desensitized style-reference video alongside the motion driver
// (opt-in: defaults to false unless explicitly enabled).
func InfluencerMotionDepthStyleBlurEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// Test seams for offline deterministic unit verification.
var (
	influencerMotionDepthHTTPClient  = GetSSRFProtectedHTTPClient
	influencerMotionDepthValidateURL = ValidateSSRFProtectedFetchURL
	influencerMotionDepthStore       = storeInfluencerMotionDepthVideo
)

func influencerMotionDepthConfig() (string, string, time.Duration) {
	endpoint := strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_URL"))
	token := strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_TOKEN"))
	timeoutSec := common.GetEnvOrDefault("INFLUENCER_MOTION_DEPTH_TIMEOUT", influencerMotionDepthDefaultTimeoutSec)
	if timeoutSec < influencerMotionDepthMinTimeoutSec {
		timeoutSec = influencerMotionDepthMinTimeoutSec
	} else if timeoutSec > influencerMotionDepthMaxTimeoutSec {
		timeoutSec = influencerMotionDepthMaxTimeoutSec
	}
	return endpoint, token, time.Duration(timeoutSec) * time.Second
}

func influencerMotionDepthOutputOptions() (int, int) {
	maxShortSide := influencerMotionDepthDefaultMaxShortSide
	if raw := strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			if parsed <= 0 {
				maxShortSide = 0
			} else if parsed < influencerMotionDepthMinShortSide {
				maxShortSide = influencerMotionDepthMinShortSide
			} else if parsed > influencerMotionDepthMaxShortSide {
				maxShortSide = influencerMotionDepthMaxShortSide
			} else {
				maxShortSide = parsed
			}
		}
	}

	crf := influencerMotionDepthDefaultCRF
	if raw := strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_DEPTH_CRF")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			if parsed < influencerMotionDepthMinCRF {
				crf = influencerMotionDepthMinCRF
			} else if parsed > influencerMotionDepthMaxCRF {
				crf = influencerMotionDepthMaxCRF
			} else {
				crf = parsed
			}
		}
	}

	return maxShortSide, crf
}

func hasSafeHTTPSHost(rawURL string) bool {
	if rawURL == "" || len(rawURL) > 2048 {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}

// InfluencerMotionDepthEnabled reports whether a valid HTTPS depth-video sidecar URL is configured.
func InfluencerMotionDepthEnabled() bool {
	endpoint, _, _ := influencerMotionDepthConfig()
	return hasSafeHTTPSHost(endpoint)
}

// ConvertInfluencerMotionDepthVideo calls the configured depth-video sidecar to render
// a silent grayscale depth video for videoURL, uploads it under the internal temporary
// storage quota, and returns its public HTTPS URL together with a discard cleanup function.
func ConvertInfluencerMotionDepthVideo(ctx context.Context, userID int, videoURL string) (string, func(), error) {
	return ConvertInfluencerMotionDepthVideoWithOptions(ctx, userID, videoURL, InfluencerMotionDepthOptionsFromContext(ctx))
}

// ConvertInfluencerMotionDepthVideoWithOptions sends explicit soft-head/hair-decoupling
// options alongside the standard depth-video conversion request.
func ConvertInfluencerMotionDepthVideoWithOptions(ctx context.Context, userID int, videoURL string, opts InfluencerMotionDepthOptions) (string, func(), error) {
	if opts.StyleVideoURLOut != nil {
		*opts.StyleVideoURLOut = ""
	}
	if opts.StyleCleanupOut != nil {
		*opts.StyleCleanupOut = nil
	}
	if userID <= 0 {
		return "", nil, errors.New("未授权访问")
	}
	if !hasSafeHTTPSHost(videoURL) {
		return "", nil, errors.New("depth input video URL must use https")
	}
	endpoint, token, timeout := influencerMotionDepthConfig()
	if !InfluencerMotionDepthEnabled() {
		return "", nil, errors.New("motion depth sidecar is not configured")
	}
	if err := influencerMotionDepthValidateURL(endpoint); err != nil {
		return "", nil, fmt.Errorf("motion depth endpoint rejected: %w", err)
	}
	if err := influencerMotionDepthValidateURL(videoURL); err != nil {
		return "", nil, fmt.Errorf("depth input video URL rejected: %w", err)
	}

	maxShortSide, crf := influencerMotionDepthOutputOptions()
	reqPayload := map[string]any{
		"video_url":             videoURL,
		"smoothing":             60,
		"subject_boost":         70,
		"bg_crush":              55,
		"gamma":                 0.85,
		"invert":                false,
		"preserve_audio":        false,
		"output_max_short_side": maxShortSide,
		"output_crf":            crf,
	}
	if opts.SoftHead {
		reqPayload["soft_head"] = true
	}
	if opts.SuppressOuterHair {
		reqPayload["suppress_outer_hair"] = true
	}
	if opts.CloseupPoseFallback {
		reqPayload["closeup_pose_fallback"] = true
	}
	if opts.ReturnFaceBlurStyle {
		reqPayload["return_face_blur_style"] = true
	}
	reqBody, err := common.Marshal(reqPayload)
	if err != nil {
		return "", nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	baseClient := influencerMotionDepthHTTPClient()
	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	origHost := req.URL.Host
	origCheckRedirect := baseClient.CheckRedirect
	clone := *baseClient
	// Bound request lifetime via INFLUENCER_MOTION_DEPTH_TIMEOUT instead of RELAY_TIMEOUT.
	clone.Timeout = 0
	clone.CheckRedirect = func(redirectReq *http.Request, via []*http.Request) error {
		if strings.ToLower(redirectReq.URL.Scheme) != "https" {
			return errors.New("redirect to non-https scheme is not allowed")
		}
		if redirectErr := influencerMotionDepthValidateURL(redirectReq.URL.String()); redirectErr != nil {
			return redirectErr
		}
		leftOrigin := !strings.EqualFold(redirectReq.URL.Host, origHost) ||
			slices.ContainsFunc(via, func(v *http.Request) bool {
				return !strings.EqualFold(v.URL.Host, origHost)
			})
		if leftOrigin {
			redirectReq.Header.Del("Authorization")
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(redirectReq, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}

	resp, err := clone.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("motion depth request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("motion depth service returned HTTP %d", resp.StatusCode)
	}

	mediaType, mediaParams, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	isMultipart := mediaErr == nil &&
		strings.EqualFold(mediaType, "multipart/mixed") &&
		strings.TrimSpace(mediaParams["boundary"]) != ""

	var (
		driverBytes []byte
		styleBytes  []byte
	)
	if isMultipart {
		maxMultipartBytes := int64(2*InfluencerVideoMaxBytes + 2*1024*1024)
		if resp.ContentLength > maxMultipartBytes {
			return "", nil, errors.New("motion depth multipart response exceeds size limit")
		}
		reader := multipart.NewReader(io.LimitReader(resp.Body, maxMultipartBytes+1), strings.TrimSpace(mediaParams["boundary"]))
		for {
			part, partErr := reader.NextPart()
			if errors.Is(partErr, io.EOF) {
				break
			}
			if partErr != nil {
				return "", nil, fmt.Errorf("failed reading motion depth multipart response: %w", partErr)
			}
			_, dispParams, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			name := strings.TrimSpace(dispParams["name"])
			if name == "" {
				name = part.FormName()
			}
			if name != "driver" && name != "style" {
				_ = part.Close()
				continue
			}
			if name == "driver" && len(driverBytes) > 0 {
				_ = part.Close()
				return "", nil, errors.New("motion depth multipart response contains duplicate driver part")
			}
			if name == "style" && len(styleBytes) > 0 {
				_ = part.Close()
				return "", nil, errors.New("motion depth multipart response contains duplicate style part")
			}
			partData, readErr := io.ReadAll(io.LimitReader(part, InfluencerVideoMaxBytes+1))
			_ = part.Close()
			if readErr != nil {
				return "", nil, fmt.Errorf("failed reading motion depth part %q: %w", name, readErr)
			}
			if len(partData) < 12 || len(partData) > InfluencerVideoMaxBytes || string(partData[4:8]) != "ftyp" {
				return "", nil, fmt.Errorf("motion depth part %q is not a valid MP4", name)
			}
			switch name {
			case "driver":
				driverBytes = partData
			case "style":
				styleBytes = partData
			}
		}
		if len(driverBytes) == 0 {
			return "", nil, errors.New("motion depth multipart response missing driver MP4")
		}
	} else {
		if resp.ContentLength > InfluencerVideoMaxBytes {
			return "", nil, errors.New("depth video exceeds 200MiB limit")
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, InfluencerVideoMaxBytes+1))
		if readErr != nil {
			return "", nil, fmt.Errorf("failed reading depth video body: %w", readErr)
		}
		if len(data) < 12 || len(data) > InfluencerVideoMaxBytes || string(data[4:8]) != "ftyp" {
			return "", nil, errors.New("motion depth response is not a valid MP4")
		}
		driverBytes = data
	}

	if opts.DriverOut != nil {
		switch strings.ToLower(strings.TrimSpace(resp.Header.Get("X-Motion-Driver"))) {
		case MotionDriverPose:
			*opts.DriverOut = MotionDriverPose
		case MotionDriverMannequin, "mannequin_25d", "mannequin_3d_head":
			*opts.DriverOut = MotionDriverMannequin
		default:
			*opts.DriverOut = MotionDriverDepth
		}
	}

	driverURL, driverCleanup, err := influencerMotionDepthStore(ctx, userID, driverBytes)
	if err != nil {
		return "", nil, err
	}
	if opts.ReturnFaceBlurStyle && opts.StyleVideoURLOut != nil && len(styleBytes) > 0 {
		styleURL, styleCleanup, styleErr := influencerMotionDepthStore(ctx, userID, styleBytes)
		if styleErr != nil {
			if ctx.Err() != nil {
				if driverCleanup != nil {
					driverCleanup()
				}
				return "", nil, ctx.Err()
			}
			common.SysLog("influencer motion style blur upload skipped: " + styleErr.Error())
			return driverURL, driverCleanup, nil
		}
		var styleCleanupOnce sync.Once
		guardedStyleCleanup := func() {
			styleCleanupOnce.Do(func() {
				if styleCleanup != nil {
					styleCleanup()
				}
			})
		}
		if opts.StyleCleanupOut != nil {
			*opts.StyleCleanupOut = guardedStyleCleanup
		}
		*opts.StyleVideoURLOut = styleURL
		combinedCleanup := func() {
			guardedStyleCleanup()
			if driverCleanup != nil {
				driverCleanup()
			}
		}
		return driverURL, combinedCleanup, nil
	}
	return driverURL, driverCleanup, nil
}

func storeInfluencerMotionDepthVideo(ctx context.Context, userID int, data []byte) (string, func(), error) {
	driver := storage.GetStorageDriver()
	if driver == nil {
		return "", nil, ErrInfluencerVideoUnavailable
	}
	count, err := model.CountActiveInternalFiles(userID)
	if err != nil {
		return "", nil, fmt.Errorf("%w: 内部文件记录不可用", ErrInfluencerVideoUnavailable)
	}
	if count >= model.DefaultUserMaxInternalFiles {
		return "", nil, errors.New("内部文件配额已耗尽")
	}

	id := common.GetUUID()
	name := id + ".mp4"
	key := influencerMotionDepthStoragePrefix + name
	expected := driver.GetPublicURL(key)
	if !strings.HasPrefix(expected, "https://") || influencerMotionDepthValidateURL(expected) != nil {
		return "", nil, fmt.Errorf("%w: 公开存储地址无效", ErrInfluencerVideoUnavailable)
	}

	now := time.Now()
	record := &model.File{
		FileId:       "file_" + id,
		UserId:       userID,
		FileName:     name,
		OriginalName: name,
		FileSize:     int64(len(data)),
		MimeType:     "video/mp4",
		StorageKey:   key,
		UploadPath:   model.InternalUploadPathInfluencerReferenceDepth,
		FileUrl:      expected,
		CreatedAt:    now,
		ExpiresAt:    now.Add(model.DefaultFileExpireDuration),
		Status:       model.FileStatusUploadPending,
	}
	if err := model.CreateFile(record); err != nil {
		return "", nil, fmt.Errorf("%w: 记录文件信息失败", ErrInfluencerVideoUnavailable)
	}

	cleanup := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if delErr := driver.Delete(cleanupCtx, key); delErr != nil {
			common.SysError("depth media object cleanup failed: " + delErr.Error())
			return
		}
		if delRecErr := model.DeleteFilePermanently(record.Id); delRecErr != nil {
			common.SysError("depth media record cleanup failed: " + delRecErr.Error())
		}
	}

	uploaded, err := driver.Upload(ctx, key, data, "video/mp4")
	if err != nil || ctx.Err() != nil || uploaded != expected {
		cleanup()
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		return "", nil, fmt.Errorf("%w: 上传深度视频失败", ErrInfluencerVideoUnavailable)
	}
	if err := model.ConfirmInternalFileUpload(record.Id, userID, int64(len(data)), "video/mp4", record.ExpiresAt); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("%w: 确认深度视频文件记录失败", ErrInfluencerVideoUnavailable)
	}
	return expected, cleanup, nil
}
