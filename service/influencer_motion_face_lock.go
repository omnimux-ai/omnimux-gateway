package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	influencerMotionFaceLockDefaultTimeoutSec = 120
	influencerMotionFaceLockMinTimeoutSec     = 15
	// Stay strictly below Modal's 150s sync cutoff and preserve >=45s headroom
	// inside the 180s outer postprocess/handoff deadlines.
	influencerMotionFaceLockMaxTimeoutSec = 135

	MotionFaceLockStatusLocked           = "locked"
	MotionFaceLockStatusSkippedDisabled  = "skipped_disabled"
	MotionFaceLockStatusSkippedNonHuman  = "skipped_non_human"
	MotionFaceLockStatusSkippedNoSource  = "skipped_no_source"
	MotionFaceLockStatusSkippedNoFace    = "skipped_no_source_face"
	MotionFaceLockStatusDegradedUnlocked = "degraded_unlocked"
)

// Test seams for offline deterministic unit verification.
var (
	influencerMotionFaceLockHTTPClient  = GetSSRFProtectedHTTPClient
	influencerMotionFaceLockValidateURL = ValidateSSRFProtectedFetchURL
	// InfluencerMotionFaceLocker runs post-generation face locking on a depth-motion output video.
	InfluencerMotionFaceLocker = ApplyInfluencerMotionFaceLock
)

func influencerMotionFaceLockConfig() (string, string, time.Duration) {
	endpoint := strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_FACE_LOCK_URL"))
	token := strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_FACE_LOCK_TOKEN"))
	timeoutSec := common.GetEnvOrDefault("INFLUENCER_MOTION_FACE_LOCK_TIMEOUT", influencerMotionFaceLockDefaultTimeoutSec)
	if timeoutSec < influencerMotionFaceLockMinTimeoutSec {
		timeoutSec = influencerMotionFaceLockMinTimeoutSec
	} else if timeoutSec > influencerMotionFaceLockMaxTimeoutSec {
		timeoutSec = influencerMotionFaceLockMaxTimeoutSec
	}
	return endpoint, token, time.Duration(timeoutSec) * time.Second
}

// InfluencerMotionFaceLockEnabled reports whether a valid HTTPS face-lock sidecar URL is configured.
func InfluencerMotionFaceLockEnabled() bool {
	endpoint, _, _ := influencerMotionFaceLockConfig()
	return hasSafeHTTPSHost(endpoint)
}

// ApplyInfluencerMotionFaceLock posts raw video bytes and sourceImageURL to the
// configured face-lock sidecar and returns the locked MP4 bytes and resolution status.
// Callers must fail open on error so already-generated videos are never discarded.
func ApplyInfluencerMotionFaceLock(ctx context.Context, videoBytes []byte, sourceImageURL string) ([]byte, string, error) {
	if len(videoBytes) == 0 {
		return nil, "", errors.New("face lock input video is empty")
	}
	if len(videoBytes) > InfluencerVideoMaxBytes {
		return nil, "", errors.New("face lock input video exceeds 200MiB limit")
	}
	endpoint, token, timeout := influencerMotionFaceLockConfig()
	if !hasSafeHTTPSHost(endpoint) {
		return nil, "", errors.New("motion face lock sidecar is not configured")
	}
	sourceImageURL = strings.TrimSpace(sourceImageURL)
	if !hasSafeHTTPSHost(sourceImageURL) {
		return nil, "", errors.New("face lock source_image_url must use https")
	}
	if err := influencerMotionFaceLockValidateURL(endpoint); err != nil {
		return nil, "", fmt.Errorf("motion face lock endpoint rejected: %w", err)
	}
	if err := influencerMotionFaceLockValidateURL(sourceImageURL); err != nil {
		return nil, "", fmt.Errorf("face lock source image URL rejected: %w", err)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("video", "output.mp4")
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(videoBytes); err != nil {
		return nil, "", err
	}
	for _, field := range []struct {
		key string
		val string
	}{
		{"source_image_url", sourceImageURL},
		{"swapper_weight", "0.90"},
		{"enhancer_blend", "35"},
		{"mask_blur", "0.35"},
	} {
		if err := mw.WriteField(field.key, field.val); err != nil {
			return nil, "", err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, &body)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	baseClient := influencerMotionFaceLockHTTPClient()
	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	origHost := req.URL.Host
	origCheckRedirect := baseClient.CheckRedirect
	clone := *baseClient
	// Bound request lifetime via INFLUENCER_MOTION_FACE_LOCK_TIMEOUT instead of RELAY_TIMEOUT.
	clone.Timeout = 0
	clone.CheckRedirect = func(redirectReq *http.Request, via []*http.Request) error {
		if strings.ToLower(redirectReq.URL.Scheme) != "https" {
			return errors.New("redirect to non-https scheme is not allowed")
		}
		if redirectErr := influencerMotionFaceLockValidateURL(redirectReq.URL.String()); redirectErr != nil {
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
		return nil, "", fmt.Errorf("motion face lock request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("motion face lock service returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > InfluencerVideoMaxBytes {
		return nil, "", errors.New("face lock video exceeds 200MiB limit")
	}

	status := strings.TrimSpace(resp.Header.Get("X-Face-Lock-Status"))
	if status == MotionFaceLockStatusSkippedNoFace {
		return videoBytes, MotionFaceLockStatusSkippedNoFace, nil
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, InfluencerVideoMaxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("failed reading face lock video body: %w", err)
	}
	if len(data) < 12 || len(data) > InfluencerVideoMaxBytes || string(data[4:8]) != "ftyp" {
		return nil, "", errors.New("motion face lock response is not a valid MP4")
	}
	if status == "" {
		status = MotionFaceLockStatusLocked
	}
	return data, status, nil
}
