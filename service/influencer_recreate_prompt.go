package service

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	httpstd "net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/errgroup"
)

// fork: influencer viral-recreation planning. A user supplies a reference clip
// that is used ONLY as decomposition material plus the reference images that
// define their own product or character. Three internal turns later the workbench
// has a Seedance 2.5 prompt and a human-readable breakdown; the generation request
// later carries images and the prompt and never the clip. The clip therefore
// never reaches the video model, which is the product promise of this surface.

// ErrInfluencerRecreateTimeout marks a plan that ran past the product request
// budget. The handler turns it into a retryable answer instead of a proxy timeout.
var ErrInfluencerRecreateTimeout = errors.New("参考视频分析超时，请稍后重试")

//go:embed influencer_recreate_prompts/analysis.txt
var influencerRecreateAnalysisSystem string

//go:embed influencer_recreate_prompts/image.txt
var influencerRecreateImageSystem string

//go:embed influencer_recreate_prompts/compose.txt
var influencerRecreateComposeSystem string

//go:embed influencer_recreate_prompts/direct.txt
var influencerRecreateDirectSystem string

const (
	// InfluencerRecreateMaxVideoBytes caps the decomposition download before
	// inline upload or proxy transcoding to an analysis-sized MP4.
	InfluencerRecreateMaxVideoBytes = 64 * 1024 * 1024
	// InfluencerRecreateMaxPromptRunes is the same public prompt ceiling the
	// generation route enforces, counted in runes.
	InfluencerRecreateMaxPromptRunes = 4000
	// InfluencerRecreateMaxImages bounds one recreation image set. The mode now
	// shares the motion line (seedance-2-5), whose reference ceiling is 30.
	InfluencerRecreateMaxImages = 30
	// InfluencerRecreateMinSeconds and InfluencerRecreateMaxSeconds bound the
	// generated clip. The output length follows the reference clip instead of a
	// caller choice; the shared seedance-2-5 plus lines accept 5-30 whole seconds.
	InfluencerRecreateMinSeconds = 5
	InfluencerRecreateMaxSeconds = 30

	influencerRecreateImageBytes               = 8 * 1024 * 1024
	influencerRecreateImageMaxDim              = 768
	influencerRecreateImageReencodeBytes       = 512 * 1024
	influencerRecreateImageDownloadConcurrency = 6
	// The multimodal planner turns run via the configured planner model inside the
	// generation queue worker, measured in minutes for 15-30s video turns. This
	// deadline bounds one job so a stuck supplier cannot hold the account slot.
	influencerRecreatePlanTimeout     = 600 * time.Second
	influencerRecreateAllowFileURIEnv = "INFLUENCER_RECREATE_ALLOW_FILE_URI"
)

// influencerRecreateInlineVideoMaxBytes and influencerRecreateProxyMaxBytes
// bound the direct MP4 upload and post-transcode proxy size. Clips <= 2 MiB are
// uploaded inline without transcoding; larger MP4s transcode to proxy when ffmpeg
// is present, falling back to <= 8 MiB original MP4s if ffmpeg is unavailable.
var (
	influencerRecreateInlineVideoMaxBytes      int64 = 2 * 1024 * 1024
	influencerRecreateNoFFmpegFallbackMaxBytes int64 = 8 * 1024 * 1024
	influencerRecreateProxyMaxBytes            int64 = 12 * 1024 * 1024
)

// InfluencerRecreatePlanInput is everything the recreation planner may read.
// VideoURL is decomposition material only; ImageURLs keep the caller's order.
type InfluencerRecreatePlanInput struct {
	UserID             int
	VideoURL           string
	Resolution         string
	ImageURLs          []string
	ImageTags          []string
	UserPrompt         string
	DirectMode         bool
	TrustedDurationSec int
	PublicCatalogVideo bool
}

// InfluencerRecreatePlan is the planner's accepted result. AnalysisJSON is the
// structured breakdown the workbench renders next to the prompt; ImageJSON keeps
// the per-image reading so the product can show what the model locked.
type InfluencerRecreatePlan struct {
	Prompt           string
	AnalysisJSON     string
	ImageJSON        string
	ShotCount        int
	DurationSec      int
	ReferenceSeconds float64
	Hook             string
	RiskFlags        []string
	Traces           []InfluencerPlannerTrace
	CacheHit         bool
}

// influencerRecreateAnalysis is the subset of the breakdown the planner gates on
// and reports to the workbench. Unknown fields stay in AnalysisJSON.
type influencerRecreateAnalysis struct {
	Evidence struct {
		Grade string `json:"grade"`
		Media struct {
			AnalysisStatus string  `json:"analysis_status"`
			DurationS      float64 `json:"duration_s"`
		} `json:"media"`
	} `json:"evidence"`
	Shots []struct {
		ShotID       string  `json:"shot_id"`
		StartS       float64 `json:"start_s"`
		EndS         float64 `json:"end_s"`
		NarrativeJob string  `json:"narrative_job"`
	} `json:"shots"`
	Hook struct {
		Mechanism        []string `json:"mechanism"`
		WhyItStopsScroll string   `json:"why_it_stops_scroll"`
	} `json:"hook"`
}

type influencerRecreateRiskFlag struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Note     string `json:"note"`
}

// influencerRecreateCompose is the subset of the compose answer the planner
// accepts; the full answer still travels to the workbench as the risk summary.
type influencerRecreateComposeAnswer struct {
	Prompt    string                       `json:"prompt"`
	RiskFlags []influencerRecreateRiskFlag `json:"risk_flags"`
	Meta      struct {
		PromptCharCount int `json:"prompt_char_count"`
	} `json:"meta"`
}

type influencerRecreateDirectAnswer struct {
	SourceForbidden []string                     `json:"source_forbidden"`
	Beats           []string                     `json:"beats"`
	Prompt          string                       `json:"prompt"`
	RiskFlags       []influencerRecreateRiskFlag `json:"risk_flags"`
}

// PlanInfluencerRecreatePrompt runs analysis, reference-image reading and prompt
// composition. Any gate failure returns an error and the product shows it; it
// never substitutes a guessed prompt, because a wrong prompt still bills a video.
func PlanInfluencerRecreatePrompt(parent context.Context, in InfluencerRecreatePlanInput) (InfluencerRecreatePlan, error) {
	ctx, cancel := context.WithTimeout(parent, influencerRecreatePlanTimeout)
	defer cancel()
	if !strings.HasPrefix(strings.TrimSpace(in.VideoURL), "https://") {
		return InfluencerRecreatePlan{}, errors.New("只能拆解已上传的参考视频")
	}
	if len(in.ImageURLs) == 0 {
		return InfluencerRecreatePlan{}, errors.New("至少需要一张参考图来锁定生成主体")
	}
	if len(in.ImageURLs) > InfluencerRecreateMaxImages {
		return InfluencerRecreatePlan{}, fmt.Errorf("参考图最多 %d 张", InfluencerRecreateMaxImages)
	}
	switch in.Resolution {
	case "480p", "720p", "1080p":
	default:
		in.Resolution = "720p"
	}
	if _, err := influencerRecreatePlannerGroup(); err != nil {
		common.SysError(common.LogText("influencer recreate planner invalid group config: %v", err))
		return InfluencerRecreatePlan{}, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	if in.DirectMode {
		return planInfluencerRecreateDirect(ctx, in)
	}

	modelName := ResolveInfluencerRecreatePlannerModel()
	canUsePublicAnalysisCache := in.PublicCatalogVideo && strings.TrimSpace(in.UserPrompt) == ""

	var (
		clip             influencerRecreateClip
		preparedImages   []influencerRecreatePreparedImage
		analysis         string
		parsed           influencerRecreateAnalysis
		analysisCacheHit bool
		trustedURIKey    string
		durationSec      int
		referenceSeconds float64
		err              error
	)
	if canUsePublicAnalysisCache &&
		in.TrustedDurationSec >= InfluencerRecreateMinSeconds &&
		in.TrustedDurationSec <= InfluencerRecreateMaxSeconds {
		if uriID, ok := influencerRecreateStaticVideoCacheURI(in.VideoURL); ok {
			trustedURIKey = influencerRecreatePublicAnalysisCacheKey(modelName, uriID, in.TrustedDurationSec)
			if cached, hit := influencerRecreateCacheGet[influencerRecreateCachedAnalysis](ctx, trustedURIKey); hit {
				if gated, gateErr := influencerRecreateAnalysisGate(cached.AnalysisJSON); gateErr == nil {
					analysis = cached.AnalysisJSON
					parsed = gated
					analysisCacheHit = true
					durationSec = in.TrustedDurationSec
					referenceSeconds = cached.ReferenceSeconds
					if referenceSeconds <= 0 {
						referenceSeconds = float64(durationSec)
					}
				}
			}
		}
	}

	if analysisCacheHit {
		_, preparedImages, err = influencerRecreatePrepareMedia(ctx, in, true)
		if err != nil {
			return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, err)
		}
	} else {
		// Run video prep (download + probe + proxy) concurrently with reference image
		// downloads/resizing before spending LLM tokens on Turn 1 and Turn 2.
		clip, preparedImages, err = influencerRecreatePrepareMedia(ctx, in, false)
		if err != nil {
			return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, err)
		}
		durationSec, referenceSeconds = clip.DurationSec, clip.ReferenceSeconds
	}

	session := newInfluencerRecreatePlanSession()
	stepCtx, cancelStep := context.WithCancel(ctx)
	defer cancelStep()

	var (
		analysisErr        error
		analysisGateFailed bool
		hitRefSeconds      float64
		imageJSON          string
		imageErr           error
		wg                 sync.WaitGroup
	)
	var publicSHAKey, publicURIKey, analysisCacheKey string
	if !analysisCacheHit {
		if canUsePublicAnalysisCache {
			publicSHAKey = influencerRecreatePublicAnalysisCacheKey(modelName, "sha256:"+clip.RawSHA256, durationSec)
			if uriID, ok := influencerRecreateStaticVideoCacheURI(in.VideoURL); ok {
				publicURIKey = influencerRecreatePublicAnalysisCacheKey(modelName, uriID, durationSec)
			}
		} else {
			analysisCacheKey = influencerRecreateAnalysisCacheKey(in.UserID, modelName, clip.RawSHA256, in.UserPrompt, durationSec)
		}
	}
	wg.Go(func() {
		if analysisCacheHit {
			return
		}
		tryCacheHit := func(key string) bool {
			if key == "" {
				return false
			}
			if cached, ok := influencerRecreateCacheGet[influencerRecreateCachedAnalysis](stepCtx, key); ok {
				if gated, gateErr := influencerRecreateAnalysisGate(cached.AnalysisJSON); gateErr == nil {
					analysis = cached.AnalysisJSON
					parsed = gated
					hitRefSeconds = cached.ReferenceSeconds
					analysisCacheHit = true
					return true
				}
			}
			return false
		}
		if canUsePublicAnalysisCache {
			if tryCacheHit(publicSHAKey) || (publicURIKey != trustedURIKey && tryCacheHit(publicURIKey)) {
				return
			}
		} else if tryCacheHit(analysisCacheKey) {
			return
		}
		analysis, analysisErr = influencerRecreateAnalyseVideo(stepCtx, clip, in, session)
		if analysisErr == nil {
			parsed, analysisErr = influencerRecreateAnalysisGate(analysis)
			if analysisErr != nil {
				analysisGateFailed = true
			} else {
				entry := influencerRecreateCachedAnalysis{
					AnalysisJSON:     analysis,
					ReferenceSeconds: referenceSeconds,
				}
				if canUsePublicAnalysisCache {
					influencerRecreateCacheSetWithTTL(stepCtx, publicSHAKey, entry, influencerRecreatePublicCacheTTL)
					influencerRecreateCacheSetWithTTL(stepCtx, publicURIKey, entry, influencerRecreatePublicCacheTTL)
				} else {
					influencerRecreateCacheSet(stepCtx, analysisCacheKey, entry)
				}
			}
		}
		if analysisErr != nil {
			cancelStep()
		}
	})
	wg.Go(func() {
		imageJSON, imageErr = influencerRecreateReadImages(stepCtx, preparedImages, session)
		if imageErr != nil {
			cancelStep()
		}
	})
	wg.Wait()
	if hitRefSeconds > 0 {
		referenceSeconds = hitRefSeconds
	}

	if analysisErr != nil || imageErr != nil {
		traces := session.tracesCopy()
		if ctx.Err() != nil {
			return InfluencerRecreatePlan{Traces: traces}, influencerRecreatePlanFailure(ctx, ctx.Err())
		}
		if analysisErr != nil && (imageErr == nil || !errors.Is(analysisErr, context.Canceled) || errors.Is(imageErr, context.Canceled)) {
			if analysisGateFailed {
				return InfluencerRecreatePlan{Traces: traces}, analysisErr
			}
			return InfluencerRecreatePlan{Traces: traces}, influencerRecreatePlanFailure(ctx, analysisErr)
		}
		return InfluencerRecreatePlan{Traces: traces}, influencerRecreatePlanFailure(ctx, imageErr)
	}
	prompt, risks, err := influencerRecreateCompose(ctx, analysis, imageJSON, in, durationSec, len(in.ImageURLs), session)
	if err != nil {
		return InfluencerRecreatePlan{Traces: session.tracesCopy()}, influencerRecreatePlanFailure(ctx, err)
	}
	hook := ""
	if len(parsed.Hook.Mechanism) > 0 {
		hook = strings.Join(parsed.Hook.Mechanism, ",")
	}
	return InfluencerRecreatePlan{
		Prompt:           prompt,
		AnalysisJSON:     analysis,
		ImageJSON:        imageJSON,
		ShotCount:        len(parsed.Shots),
		DurationSec:      durationSec,
		ReferenceSeconds: referenceSeconds,
		Hook:             hook,
		RiskFlags:        risks,
		Traces:           session.tracesCopy(),
		CacheHit:         analysisCacheHit,
	}, nil
}

// influencerRecreateAnalyseVideo sends the full MP4 clip (original <= 8 MiB or
// transcoded audio-preserving proxy) directly to the multimodal planner.
func influencerRecreateAnalyseVideo(ctx context.Context, clip influencerRecreateClip, in InfluencerRecreatePlanInput, session *influencerRecreatePlanSession) (string, error) {
	if len(clip.Video) == 0 {
		return "", errors.New("参考视频内容为空，请重新上传")
	}
	intent := influencerRecreateDefaultIntent(in.UserPrompt)
	audioHint := "无音轨"
	if clip.HasAudio {
		audioHint = "含音轨"
	}
	// Internal planner sends the MP4 inline via OpenAI Chat Completions `file`
	// parts (`data:video/mp4;base64,...`) directly to configured channels.
	// Empirical protocol checks on compatible gpt-6.3-astra lines showed
	// Chat Completions `file` blocks deliver both visual and audio tracks,
	// whereas `video_url` can be silently ignored and `/v1/responses` is not
	// uniformly enabled; public model-governance contracts stay unchanged.
	content := []map[string]any{
		{"type": "text", "text": fmt.Sprintf("参考视频为完整视频（mp4，时长 %.1f 秒，%s）。请直接结合画面与音轨做结构拆解并只输出 JSON，不识别人物身份。", clip.ReferenceSeconds, audioHint)},
		{"type": "file", "file": map[string]any{
			"filename":  "reference.mp4",
			"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(clip.Video),
		}},
		{"type": "text", "text": "用户意图：" + intent},
		{"type": "text", "text": fmt.Sprintf("目标平台：tiktok；目标时长：%d 秒；内容语言：跟随视频。", clip.DurationSec)},
	}
	reply, err := InfluencerRecreateChat(ctx, influencerRecreateAnalysisSystem, content, influencerRecreateAnalysisMaxTokens, influencerRecreateAnalysisReplyUsable, session)
	if err != nil {
		return "", fmt.Errorf("参考视频拆解失败: %w", err)
	}
	return influencerMotionStripFence(reply), nil
}

// influencerRecreateAnalysisReplyUsable rejects prose, blocked-media replies,
// non-visual guesses, or empty shot lists so the transport can try another line
// or fail closed instead of compiling from a hallucinated breakdown.
func influencerRecreateAnalysisReplyUsable(reply string) error {
	var parsed influencerRecreateAnalysis
	if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil {
		return errors.New("no usable breakdown json")
	}
	if strings.EqualFold(strings.TrimSpace(parsed.Evidence.Media.AnalysisStatus), "BLOCKED") {
		return errors.New("breakdown reported blocked media")
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Evidence.Grade)) {
	case "url-only", "summary-only", "transcript-only":
		return errors.New("breakdown did not observe visual media")
	}
	if len(parsed.Shots) == 0 {
		return errors.New("breakdown has no shots")
	}
	return nil
}

// influencerRecreateAnalysisGate enforces the product gates on an accepted
// breakdown: the model must have been able to read the clip, and its shot list
// must be a real timeline.
func influencerRecreateAnalysisGate(analysis string) (influencerRecreateAnalysis, error) {
	var parsed influencerRecreateAnalysis
	if err := common.UnmarshalJsonStr(analysis, &parsed); err != nil {
		return influencerRecreateAnalysis{}, errors.New("参考视频拆解结果无法解析，请换一段视频重试")
	}
	if strings.EqualFold(parsed.Evidence.Media.AnalysisStatus, "BLOCKED") {
		return influencerRecreateAnalysis{}, errors.New("这段参考视频无法拆解，请上传可正常播放的 5 到 30 秒短视频")
	}
	if len(parsed.Shots) == 0 {
		return influencerRecreateAnalysis{}, errors.New("参考视频没有可用分镜，请换一段视频重试")
	}
	return parsed, nil
}

type influencerRecreatePreparedImage struct {
	Tag     string
	DataURL string
}

type influencerRecreateDirectSource struct {
	FileURI          string
	Clip             influencerRecreateClip
	DurationSec      int
	ReferenceSeconds float64
}

func influencerRecreateDefaultIntent(raw string) string {
	intent := strings.TrimSpace(raw)
	if intent == "" {
		return "未指定（按结构 1:1 迁移到参考图主体）"
	}
	return intent
}

func influencerRecreateRiskCodes(flags []influencerRecreateRiskFlag) []string {
	risks := make([]string, 0, len(flags))
	for _, flag := range flags {
		if code := strings.TrimSpace(flag.Code); code != "" {
			risks = append(risks, code)
		}
	}
	return risks
}

func influencerRecreateFetchAndPrepareClip(ctx context.Context, rawURL string) (influencerRecreateClip, error) {
	video, err := influencerMotionFetchMedia(ctx, rawURL, InfluencerRecreateMaxVideoBytes)
	if err != nil {
		if ctx.Err() != nil {
			return influencerRecreateClip{}, ctx.Err()
		}
		return influencerRecreateClip{}, errors.New("参考视频无法读取，请重新上传 5 到 30 秒的短视频")
	}
	clip, err := influencerRecreatePrepareClip(ctx, video)
	if err != nil {
		return influencerRecreateClip{}, err
	}
	clip.RawSHA256 = influencerRecreateBytesSHA256Hex(video)
	return clip, nil
}

func influencerRecreateDownscaleImage(raw []byte) ([]byte, string) {
	origMIME := httpstd.DetectContentType(raw)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return raw, origMIME
	}
	if int64(cfg.Width)*int64(cfg.Height) > 64_000_000 {
		return raw, origMIME
	}
	if cfg.Width <= influencerRecreateImageMaxDim && cfg.Height <= influencerRecreateImageMaxDim && len(raw) <= influencerRecreateImageReencodeBytes {
		return raw, origMIME
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return raw, origMIME
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return raw, origMIME
	}
	dstW, dstH := w, h
	if w > influencerRecreateImageMaxDim || h > influencerRecreateImageMaxDim {
		if w >= h {
			dstW = influencerRecreateImageMaxDim
			dstH = max(1, int(math.Round(float64(h)*float64(influencerRecreateImageMaxDim)/float64(w))))
		} else {
			dstH = influencerRecreateImageMaxDim
			dstW = max(1, int(math.Round(float64(w)*float64(influencerRecreateImageMaxDim)/float64(h))))
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	// Paint white backdrop first so transparent PNG cutouts encode to JPEG without black fringes.
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.BiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}); err != nil {
		return raw, origMIME
	}
	if out.Len() == 0 || out.Len() >= len(raw) {
		return raw, origMIME
	}
	return out.Bytes(), "image/jpeg"
}

func influencerRecreatePrepareImages(ctx context.Context, imageURLs, imageTags []string) ([]influencerRecreatePreparedImage, error) {
	prepared := make([]influencerRecreatePreparedImage, len(imageURLs))
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(influencerRecreateImageDownloadConcurrency)
	for i, rawURL := range imageURLs {
		tag := ""
		if i < len(imageTags) {
			tag = strings.TrimSpace(imageTags[i])
		}
		if tag == "" {
			tag = "未标注"
		}
		prepared[i].Tag = tag
		g.Go(func() error {
			raw, err := influencerMotionFetchMedia(gCtx, rawURL, influencerRecreateImageBytes)
			if err != nil {
				if gCtx.Err() != nil {
					return gCtx.Err()
				}
				return fmt.Errorf("第 %d 张参考图无法读取", i+1)
			}
			scaled, mimeType := influencerRecreateDownscaleImage(raw)
			prepared[i].DataURL = "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(scaled)
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return prepared, nil
}

func influencerRecreatePrepareMedia(ctx context.Context, in InfluencerRecreatePlanInput, skipVideo bool) (influencerRecreateClip, []influencerRecreatePreparedImage, error) {
	stepCtx, cancelStep := context.WithCancel(ctx)
	defer cancelStep()

	var (
		images   []influencerRecreatePreparedImage
		imageErr error
		clip     influencerRecreateClip
		clipErr  error
		wg       sync.WaitGroup
	)
	wg.Go(func() {
		images, imageErr = influencerRecreatePrepareImages(stepCtx, in.ImageURLs, in.ImageTags)
		if imageErr != nil {
			cancelStep()
		}
	})
	if !skipVideo {
		wg.Go(func() {
			clip, clipErr = influencerRecreateFetchAndPrepareClip(stepCtx, in.VideoURL)
			if clipErr != nil {
				cancelStep()
			}
		})
	}
	wg.Wait()

	if imageErr != nil || clipErr != nil {
		if ctx.Err() != nil {
			return influencerRecreateClip{}, nil, ctx.Err()
		}
		if clipErr != nil && !errors.Is(clipErr, context.Canceled) {
			return influencerRecreateClip{}, nil, clipErr
		}
		if imageErr != nil && !errors.Is(imageErr, context.Canceled) {
			return influencerRecreateClip{}, nil, imageErr
		}
		if clipErr != nil {
			return influencerRecreateClip{}, nil, clipErr
		}
		return influencerRecreateClip{}, nil, imageErr
	}
	return clip, images, nil
}

func planInfluencerRecreateDirect(ctx context.Context, in InfluencerRecreatePlanInput) (InfluencerRecreatePlan, error) {
	modelName := ResolveInfluencerRecreatePlannerModel()
	var staticDirectCacheKey string
	if uriIdentity, ok := influencerRecreateStaticVideoCacheURI(in.VideoURL); ok {
		staticDirectCacheKey = influencerRecreateDirectCacheKey(in, modelName, uriIdentity)
		if cached, hit := influencerRecreateCacheGet[influencerRecreateCachedDirectPlan](ctx, staticDirectCacheKey); hit &&
			strings.TrimSpace(cached.Prompt) != "" &&
			cached.DurationSec >= InfluencerRecreateMinSeconds &&
			cached.DurationSec <= InfluencerRecreateMaxSeconds &&
			InfluencerRecreatePromptGate(cached.Prompt, len(in.ImageURLs)) == "" {
			return InfluencerRecreatePlan{
				Prompt:           cached.Prompt,
				ShotCount:        cached.ShotCount,
				DurationSec:      cached.DurationSec,
				ReferenceSeconds: cached.ReferenceSeconds,
				RiskFlags:        append([]string(nil), cached.RiskFlags...),
				CacheHit:         true,
			}, nil
		}
	}

	allowEnv := strings.TrimSpace(os.Getenv(influencerRecreateAllowFileURIEnv))
	allowFileURI := allowEnv == "1" || strings.EqualFold(allowEnv, "true") || strings.EqualFold(allowEnv, "yes")
	protocol := influencerPlannerProtocolForModel(modelName)
	canUseFileURI := allowFileURI &&
		in.TrustedDurationSec >= InfluencerRecreateMinSeconds &&
		in.TrustedDurationSec <= InfluencerRecreateMaxSeconds &&
		protocol == influencerPlannerProtocolGeminiNative

	clip, images, err := influencerRecreatePrepareMedia(ctx, in, canUseFileURI)
	if err != nil {
		return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, err)
	}

	shaDirectCacheKey := ""
	if clip.RawSHA256 != "" {
		shaDirectCacheKey = influencerRecreateDirectCacheKey(in, modelName, "sha256:"+clip.RawSHA256)
		if cached, hit := influencerRecreateCacheGet[influencerRecreateCachedDirectPlan](ctx, shaDirectCacheKey); hit &&
			strings.TrimSpace(cached.Prompt) != "" &&
			cached.DurationSec >= InfluencerRecreateMinSeconds &&
			cached.DurationSec <= InfluencerRecreateMaxSeconds &&
			InfluencerRecreatePromptGate(cached.Prompt, len(in.ImageURLs)) == "" {
			return InfluencerRecreatePlan{
				Prompt:           cached.Prompt,
				ShotCount:        cached.ShotCount,
				DurationSec:      cached.DurationSec,
				ReferenceSeconds: cached.ReferenceSeconds,
				RiskFlags:        append([]string(nil), cached.RiskFlags...),
				CacheHit:         true,
			}, nil
		}
	}

	storeDirectCache := func(plan InfluencerRecreatePlan, rawSHA string) {
		if strings.TrimSpace(plan.Prompt) == "" || plan.DurationSec < InfluencerRecreateMinSeconds || plan.DurationSec > InfluencerRecreateMaxSeconds {
			return
		}
		entry := influencerRecreateCachedDirectPlan{
			Prompt:           plan.Prompt,
			ShotCount:        plan.ShotCount,
			DurationSec:      plan.DurationSec,
			ReferenceSeconds: plan.ReferenceSeconds,
			RiskFlags:        plan.RiskFlags,
		}
		influencerRecreateCacheSet(ctx, staticDirectCacheKey, entry)
		if rawSHA != "" {
			influencerRecreateCacheSet(ctx, influencerRecreateDirectCacheKey(in, modelName, "sha256:"+rawSHA), entry)
		}
	}

	var fallbackTraces []InfluencerPlannerTrace
	if canUseFileURI {
		// Use an isolated planner session for the file_uri attempt so channel
		// rejections of fileUri do not block the inline proxy fallback below.
		fileSession := newInfluencerRecreatePlanSession()
		plan, err := influencerRecreateRunDirect(ctx, in, influencerRecreateDirectSource{
			FileURI:          strings.TrimSpace(in.VideoURL),
			DurationSec:      in.TrustedDurationSec,
			ReferenceSeconds: float64(in.TrustedDurationSec),
		}, images, fileSession)
		if err == nil {
			storeDirectCache(plan, "")
			return plan, nil
		}
		fallbackTraces = fileSession.tracesCopy()
		if ctx.Err() != nil {
			return InfluencerRecreatePlan{Traces: fallbackTraces}, influencerRecreatePlanFailure(ctx, ctx.Err())
		}
		common.SysLog(common.LogText("influencer recreate file_uri fast path failed, falling back to inline proxy: %v", err))
		clip, err = influencerRecreateFetchAndPrepareClip(ctx, in.VideoURL)
		if err != nil {
			return InfluencerRecreatePlan{Traces: fallbackTraces}, influencerRecreatePlanFailure(ctx, err)
		}
	}

	inlineSession := newInfluencerRecreatePlanSession()
	plan, err := influencerRecreateRunDirect(ctx, in, influencerRecreateDirectSource{
		Clip:             clip,
		DurationSec:      clip.DurationSec,
		ReferenceSeconds: clip.ReferenceSeconds,
	}, images, inlineSession)
	if err != nil {
		traces := append(fallbackTraces, inlineSession.tracesCopy()...)
		return InfluencerRecreatePlan{Traces: traces}, influencerRecreatePlanFailure(ctx, err)
	}
	if len(fallbackTraces) > 0 {
		plan.Traces = append(fallbackTraces, plan.Traces...)
	}
	storeDirectCache(plan, clip.RawSHA256)
	return plan, nil
}

func influencerRecreateRunDirect(
	ctx context.Context,
	in InfluencerRecreatePlanInput,
	source influencerRecreateDirectSource,
	images []influencerRecreatePreparedImage,
	session *influencerRecreatePlanSession,
) (InfluencerRecreatePlan, error) {
	var videoBlock map[string]any
	audioHint := "音轨以视频实际为准"
	if source.FileURI != "" {
		mimeType := "video/mp4"
		if parsed, parseErr := url.Parse(strings.TrimSpace(source.FileURI)); parseErr == nil && strings.EqualFold(path.Ext(parsed.Path), ".mov") {
			mimeType = "video/quicktime"
		}
		videoBlock = map[string]any{
			"type":      "file_uri",
			"file_uri":  source.FileURI,
			"mime_type": mimeType,
		}
	} else {
		if len(source.Clip.Video) == 0 {
			return InfluencerRecreatePlan{}, errors.New("参考视频内容为空，请重新上传")
		}
		audioHint = "无音轨"
		if source.Clip.HasAudio {
			audioHint = "含音轨"
		}
		videoBlock = map[string]any{
			"type": "file",
			"file": map[string]any{
				"filename":  "reference.mp4",
				"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(source.Clip.Video),
			},
		}
	}

	base := make([]map[string]any, 0, 5+len(images)*2)
	base = append(base,
		map[string]any{"type": "text", "text": fmt.Sprintf("参考视频为完整视频（mp4，时长 %.1f 秒，%s）。请观察其节奏、景别、运镜、Hook 与音频线索，但严禁将原片人物/服饰/品牌/字幕/专属道具写入最终 prompt。", source.ReferenceSeconds, audioHint)},
		videoBlock,
		map[string]any{"type": "text", "text": fmt.Sprintf("以下共 %d 张参考图，按上传顺序编号 image 1 .. image %d，其中 image 1 为主角/核心产品主体：", len(images), len(images))},
	)
	for i, img := range images {
		base = append(base,
			map[string]any{"type": "text", "text": fmt.Sprintf("image %d（标签：%s）：", i+1, img.Tag)},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": img.DataURL}},
		)
	}
	base = append(base,
		map[string]any{"type": "text", "text": "用户意图：" + influencerRecreateDefaultIntent(in.UserPrompt)},
		map[string]any{"type": "text", "text": fmt.Sprintf("目标参数：duration_sec=%d（跟随参考视频），aspect_ratio=9:16，resolution=%s，image_count=%d，platform=tiktok，prompt_max_chars=%d。只输出严格 JSON。", source.DurationSec, in.Resolution, len(images), InfluencerRecreateMaxPromptRunes)},
	)

	var correction string
	for range 2 {
		content := append([]map[string]any{}, base...)
		if correction != "" {
			content = append(content, map[string]any{"type": "text", "text": correction})
		}
		reply, err := InfluencerRecreateChat(ctx, influencerRecreateDirectSystem, content, influencerRecreateDirectMaxTokens, influencerRecreateDirectReplyUsable, session)
		if err != nil {
			return InfluencerRecreatePlan{Traces: session.tracesCopy()}, fmt.Errorf("参考视频拆解失败: %w", err)
		}
		var parsed influencerRecreateDirectAnswer
		if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil {
			return InfluencerRecreatePlan{Traces: session.tracesCopy()}, errors.New("提示词编译结果无法解析，请重试")
		}
		if strings.TrimSpace(parsed.Prompt) == "" {
			return InfluencerRecreatePlan{Traces: session.tracesCopy()}, errors.New("提示词编译结果为空，请重试")
		}
		gate := InfluencerRecreatePromptGate(parsed.Prompt, len(images))
		if gate == "" {
			return InfluencerRecreatePlan{
				Prompt:           parsed.Prompt,
				ShotCount:        len(parsed.Beats),
				DurationSec:      source.DurationSec,
				ReferenceSeconds: source.ReferenceSeconds,
				RiskFlags:        influencerRecreateRiskCodes(parsed.RiskFlags),
				Traces:           session.tracesCopy(),
			}, nil
		}
		correction = fmt.Sprintf("上一次输出违反了产品门禁（%s）。请只输出修正后的完整 JSON，确保 prompt 不包含原视频引用词且包含无字幕约束与 reference image 1..%d。", gate, len(images))
	}
	return InfluencerRecreatePlan{Traces: session.tracesCopy()}, errors.New("提示词编译未通过门禁，请调整意图后重试")
}

func influencerRecreateDirectReplyUsable(reply string) error {
	var parsed influencerRecreateDirectAnswer
	if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil {
		return errors.New("no usable direct json")
	}
	if parsed.SourceForbidden == nil {
		return errors.New("direct answer missing source_forbidden")
	}
	if strings.TrimSpace(parsed.Prompt) == "" {
		return errors.New("direct answer has no prompt")
	}
	return nil
}

// influencerRecreateReadImages describes the caller's own references by upload
// order. The texts are the compose turn's only source of subject appearance.
func influencerRecreateReadImages(ctx context.Context, prepared []influencerRecreatePreparedImage, session *influencerRecreatePlanSession) (string, error) {
	content := make([]map[string]any, 0, 1+len(prepared)*2)
	content = append(content, map[string]any{"type": "text", "text": fmt.Sprintf("参考图共 %d 张，按上传顺序输出 JSON 数组。", len(prepared))})
	for i, img := range prepared {
		content = append(content,
			map[string]any{"type": "text", "text": fmt.Sprintf("参考图 %d（标签：%s）：", i+1, img.Tag)},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": img.DataURL}},
		)
	}
	reply, err := InfluencerRecreateChat(ctx, influencerRecreateImageSystem, content, influencerRecreateImageMaxTokens, influencerRecreateImageReplyUsable(len(prepared)), session)
	if err != nil {
		return "", fmt.Errorf("参考图分析失败: %w", err)
	}
	return influencerMotionStripFence(reply), nil
}

// influencerRecreateImageReplyUsable requires one entry per uploaded image so the
// compose turn can never reference an angle the user did not provide.
func influencerRecreateImageReplyUsable(count int) func(string) error {
	return func(reply string) error {
		var items []struct {
			ImageIndex int    `json:"image_index"`
			Kind       string `json:"kind"`
			Summary    string `json:"summary"`
		}
		if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &items); err != nil {
			return errors.New("no usable image reading json")
		}
		if len(items) != count {
			return fmt.Errorf("image reading covered %d of %d images", len(items), count)
		}
		for _, item := range items {
			if item.ImageIndex < 1 || item.ImageIndex > count || strings.TrimSpace(item.Summary) == "" {
				return errors.New("image reading is out of order")
			}
		}
		return nil
	}
}

// influencerRecreateCompose runs the compile turn and enforces the prompt gates.
// One corrective retry is allowed; a second failure stops before any video is
// billed.
func influencerRecreateCompose(ctx context.Context, analysis, imageJSON string, in InfluencerRecreatePlanInput, durationSec, imageCount int, session *influencerRecreatePlanSession) (string, []string, error) {
	intent := influencerRecreateDefaultIntent(in.UserPrompt)
	base := []map[string]any{
		{"type": "text", "text": "参考视频结构化拆解（JSON）：\n" + analysis},
		{"type": "text", "text": "参考图分析（按上传顺序，image 1 起）：\n" + imageJSON},
		{"type": "text", "text": "用户意图：" + intent},
		{"type": "text", "text": fmt.Sprintf("目标参数：duration_sec=%d（跟随参考视频），aspect_ratio=9:16，resolution=%s，image_count=%d，platform=tiktok，prompt_max_chars=%d。", durationSec, in.Resolution, imageCount, InfluencerRecreateMaxPromptRunes)},
	}
	var correction string
	for attempt := 0; attempt < 2; attempt++ {
		content := append([]map[string]any{}, base...)
		if correction != "" {
			content = append(content, map[string]any{"type": "text", "text": correction})
		}
		reply, err := InfluencerRecreateChat(ctx, influencerRecreateComposeSystem, content, influencerRecreateComposeMaxTokens, influencerRecreateComposeReplyUsable, session)
		if err != nil {
			return "", nil, fmt.Errorf("提示词编译失败: %w", err)
		}
		composed, err := influencerRecreateParseCompose(influencerMotionStripFence(reply))
		if err != nil {
			return "", nil, err
		}
		gate := InfluencerRecreatePromptGate(composed.Prompt, imageCount)
		if gate == "" {
			return composed.Prompt, influencerRecreateRiskCodes(composed.RiskFlags), nil
		}
		correction = "上一次输出违反了产品门禁（" + gate + "）。请只输出修正后的完整 JSON。"
	}
	return "", nil, errors.New("提示词编译未通过门禁，请调整意图后重试")
}

// influencerRecreateComposeReplyUsable requires the compose shape; a prose answer
// must never become a billed prompt.
func influencerRecreateComposeReplyUsable(reply string) error {
	var parsed influencerRecreateComposeAnswer
	if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil {
		return errors.New("no usable compose json")
	}
	if strings.TrimSpace(parsed.Prompt) == "" {
		return errors.New("compose answer has no prompt")
	}
	return nil
}

func influencerRecreateParseCompose(reply string) (influencerRecreateComposeAnswer, error) {
	var parsed influencerRecreateComposeAnswer
	if err := common.UnmarshalJsonStr(reply, &parsed); err != nil {
		return influencerRecreateComposeAnswer{}, errors.New("提示词编译结果无法解析，请重试")
	}
	if strings.TrimSpace(parsed.Prompt) == "" {
		return influencerRecreateComposeAnswer{}, errors.New("提示词编译结果为空，请重试")
	}
	return parsed, nil
}

var (
	// influencerRecreateVideoRefs rejects any wording that would make the video
	// model look for a clip, a source edit or shared footage. This mode never
	// sends one, so a prompt that names one is malformed by construction.
	influencerRecreateVideoRefs = regexp.MustCompile(`(?i)\b(video|footage|original clip|reference clip)\b|原视频|参考视频|原片`)
	// influencerRecreateAdditiveText rejects prompts that ask the model to draw
	// captions, titles or logos instead of leaving them to post-production.
	influencerRecreateAdditiveText = regexp.MustCompile(`(?i)\b(add|adding|include|including|overlay|overlaying|with)\b[^.\n]{0,24}\b(captions?|subtitles?|title cards?|text overlay|logos?)\b`)
	// influencerRecreateCleanFrame requires the positive no-text constraint.
	influencerRecreateCleanFrame = regexp.MustCompile(`(?i)(free of|no)\s+[^.\n]{0,40}(captions?|lettering|text|logos?|watermarks?)`)
	influencerRecreateImageRef   = regexp.MustCompile(`(?i)\bimage\s*([0-9]{1,2})\b`)
)

// InfluencerRecreatePromptGate returns a short reason when a composed prompt is
// unusable, or an empty string when it may be billed.
func InfluencerRecreatePromptGate(prompt string, imageCount int) string {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return "提示词为空"
	}
	if len([]rune(trimmed)) > InfluencerRecreateMaxPromptRunes {
		return fmt.Sprintf("提示词超过 %d 字符", InfluencerRecreateMaxPromptRunes)
	}
	if influencerRecreateVideoRefs.MatchString(trimmed) {
		return "提示词引用了视频素材"
	}
	if influencerRecreateAdditiveText.MatchString(trimmed) {
		return "提示词要求生成字幕或 logo"
	}
	if !influencerRecreateCleanFrame.MatchString(trimmed) {
		return "提示词缺少无字幕约束"
	}
	refs := influencerRecreateImageRef.FindAllStringSubmatch(trimmed, -1)
	if len(refs) == 0 {
		return "提示词没有引用参考图"
	}
	seenFirst := false
	for _, ref := range refs {
		index := 0
		for _, ch := range ref[1] {
			index = index*10 + int(ch-'0')
		}
		if index < 1 || index > imageCount {
			return "提示词引用了不存在的参考图"
		}
		if index == 1 {
			seenFirst = true
		}
	}
	if !seenFirst {
		return "提示词没有把 image 1 作为主体"
	}
	return ""
}

// influencerRecreateClip holds the probed clip duration and the bounded MP4
// bytes sent inline to the multimodal recreation planner.
type influencerRecreateClip struct {
	DurationSec      int
	ReferenceSeconds float64
	Video            []byte
	RawSHA256        string
	HasAudio         bool
	ProxyTranscoded  bool
}

// influencerRecreatePlanFailure turns a plan error into the retryable timeout the
// handler answers with, so a slow supplier never becomes a proxy timeout.
func influencerRecreatePlanFailure(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return ErrInfluencerRecreateTimeout
	}
	return err
}

// influencerRecreatePrepareClip probes the downloaded clip's real picture
// duration and returns inline MP4 bytes directly (<= 2 MiB MP4, or <= 8 MiB MP4
// fallback without ffmpeg) or after transcoding an audio-preserving proxy MP4.
func influencerRecreatePrepareClip(parent context.Context, video []byte) (influencerRecreateClip, error) {
	if parent.Err() != nil {
		return influencerRecreateClip{}, parent.Err()
	}
	directory, err := os.MkdirTemp("", "influencer-recreate-*")
	if err != nil {
		return influencerRecreateClip{}, errors.New("参考视频暂时无法读取，请重试")
	}
	defer os.RemoveAll(directory)
	path := filepath.Join(directory, "reference")
	if err := os.WriteFile(path, video, 0o600); err != nil {
		return influencerRecreateClip{}, errors.New("参考视频暂时无法读取，请重试")
	}
	metadata, err := influencerVideoPreparationProbe(parent, path)
	if err != nil {
		if parent.Err() != nil {
			return influencerRecreateClip{}, parent.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return influencerRecreateClip{}, err
		}
		return influencerRecreateClip{}, errors.New("参考视频无法解析，请换一段 5 到 30 秒、能正常播放的 mp4")
	}
	seconds := metadata.VideoDuration
	if seconds <= 0 {
		seconds = metadata.Duration
	}
	if seconds <= 0 {
		return influencerRecreateClip{}, errors.New("参考视频没有可读的画面时长，请换一段 5 到 30 秒的 mp4")
	}
	rounded := int(math.Round(seconds))
	if rounded < InfluencerRecreateMinSeconds {
		return influencerRecreateClip{}, fmt.Errorf("参考视频只有 %.1f 秒，请上传至少 %d 秒的视频", seconds, InfluencerRecreateMinSeconds)
	}
	if rounded > InfluencerRecreateMaxSeconds {
		return influencerRecreateClip{}, fmt.Errorf("参考视频有 %.1f 秒，当前最多复刻 %d 秒，请先剪辑到 %d 秒以内", seconds, InfluencerRecreateMaxSeconds, InfluencerRecreateMaxSeconds)
	}
	hasAudio := strings.TrimSpace(metadata.AudioCodec) != ""
	if metadata.Container == "mp4" && int64(len(video)) <= influencerRecreateInlineVideoMaxBytes {
		return influencerRecreateClip{
			DurationSec:      rounded,
			ReferenceSeconds: seconds,
			Video:            video,
			HasAudio:         hasAudio,
			ProxyTranscoded:  false,
		}, nil
	}
	proxyBytes, err := transcodeInfluencerVideoProxy(parent, path, directory, influencerRecreateInlineVideoMaxBytes, influencerRecreateProxyMaxBytes)
	if err == nil {
		return influencerRecreateClip{
			DurationSec:      rounded,
			ReferenceSeconds: seconds,
			Video:            proxyBytes,
			HasAudio:         hasAudio,
			ProxyTranscoded:  true,
		}, nil
	}
	if errors.Is(err, errInfluencerProxyToolUnavailable) && metadata.Container == "mp4" && int64(len(video)) <= influencerRecreateNoFFmpegFallbackMaxBytes {
		return influencerRecreateClip{
			DurationSec:      rounded,
			ReferenceSeconds: seconds,
			Video:            video,
			HasAudio:         hasAudio,
			ProxyTranscoded:  false,
		}, nil
	}
	switch {
	case errors.Is(err, errInfluencerProxyToolUnavailable):
		return influencerRecreateClip{}, errors.New("视频分析服务暂不可用，请稍后重试")
	case errors.Is(err, errInfluencerProxyTranscodeFailed):
		return influencerRecreateClip{}, errors.New("参考视频转码失败，请换一段视频重试")
	case errors.Is(err, errInfluencerProxyTooLarge):
		return influencerRecreateClip{}, errors.New("参考视频体积过大，请压缩后重试")
	default:
		return influencerRecreateClip{}, err
	}
}

var (
	errInfluencerProxyToolUnavailable = errors.New("ffmpeg is unavailable for proxy transcoding")
	errInfluencerProxyTranscodeFailed = errors.New("video proxy transcoding failed")
	errInfluencerProxyTooLarge        = errors.New("video proxy exceeds maximum inline size")
)

// transcodeInfluencerVideoProxy compresses an input video into a bounded H.264/AAC
// MP4 proxy using a two-pass quality ladder, keeping audio when present.
func transcodeInfluencerVideoProxy(ctx context.Context, inputPath, directory string, inlineTargetBytes, maxProxyBytes int64) ([]byte, error) {
	if maxProxyBytes <= 0 {
		return nil, errInfluencerProxyTooLarge
	}
	tool, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errInfluencerProxyToolUnavailable
	}
	containerKind, err := detectSafeVideoContainerFile(inputPath)
	if err != nil {
		return nil, errInfluencerProxyTranscodeFailed
	}
	presets := []struct {
		maxDim       int
		fps          string
		crf          string
		audioBitrate string
		outputName   string
	}{
		{maxDim: 854, fps: "15", crf: "30", audioBitrate: "48k", outputName: "proxy1.mp4"},
		{maxDim: 640, fps: "10", crf: "36", audioBitrate: "32k", outputName: "proxy2.mp4"},
	}
	var proxyBytes []byte
	for index, preset := range presets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		outputPath := filepath.Join(directory, preset.outputName)
		scaleExpr := fmt.Sprintf(
			"scale=w='min(%d,iw)':h='min(%d,ih)':force_original_aspect_ratio=decrease,scale=trunc(iw/2)*2:trunc(ih/2)*2,setsar=1",
			preset.maxDim, preset.maxDim,
		)
		args := append(
			safeVideoFFmpegInputArgs(containerKind, inputPath),
			"-y",
			"-map", "0:v:0", "-map", "0:a:0?",
			"-vf", scaleExpr,
			"-r", preset.fps,
			"-c:v", "libx264", "-preset", "veryfast", "-crf", preset.crf, "-pix_fmt", "yuv420p", "-threads", "2",
			"-c:a", "aac", "-ac", "1", "-b:a", preset.audioBitrate,
			"-movflags", "+faststart",
			outputPath,
		)
		if _, _, runErr := runBoundedFFmpegOutput(ctx, tool, args, nil, 64<<10, 64<<10); runErr != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errInfluencerProxyTranscodeFailed
		}
		data, readErr := os.ReadFile(outputPath)
		if readErr != nil || len(data) == 0 {
			return nil, errInfluencerProxyTranscodeFailed
		}
		proxyBytes = data
		if int64(len(proxyBytes)) <= inlineTargetBytes || index == len(presets)-1 {
			break
		}
	}
	if len(proxyBytes) == 0 || int64(len(proxyBytes)) > maxProxyBytes {
		return nil, errInfluencerProxyTooLarge
	}
	return proxyBytes, nil
}
