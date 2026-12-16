package service

import (
	"context"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	httpstd "net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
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

	influencerRecreateImageBytes = 8 * 1024 * 1024
	// The three turns run via the configured multimodal planner (default
	// gemini_native; OpenAI SSE when configured for gpt-6.3-astra) inside the
	// generation queue worker, measured in minutes for 15-30s video turns. This
	// deadline bounds one job so a stuck supplier cannot hold the account slot.
	influencerRecreatePlanTimeout = 600 * time.Second
)

// influencerRecreateInlineVideoMaxBytes and influencerRecreateProxyMaxBytes
// bound the direct MP4 upload and post-transcode proxy size. Package vars for tests.
var (
	influencerRecreateInlineVideoMaxBytes int64 = 8 * 1024 * 1024
	influencerRecreateProxyMaxBytes       int64 = 12 * 1024 * 1024
)

// InfluencerRecreatePlanInput is everything the recreation planner may read.
// VideoURL is decomposition material only; ImageURLs keep the caller's order.
type InfluencerRecreatePlanInput struct {
	VideoURL   string
	Resolution string
	ImageURLs  []string
	ImageTags  []string
	UserPrompt string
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

// influencerRecreateCompose is the subset of the compose answer the planner
// accepts; the full answer still travels to the workbench as the risk summary.
type influencerRecreateComposeAnswer struct {
	Prompt    string `json:"prompt"`
	RiskFlags []struct {
		Code     string `json:"code"`
		Severity string `json:"severity"`
		Note     string `json:"note"`
	} `json:"risk_flags"`
	Meta struct {
		PromptCharCount int `json:"prompt_char_count"`
	} `json:"meta"`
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

	video, err := influencerMotionFetchMedia(ctx, in.VideoURL, InfluencerRecreateMaxVideoBytes)
	if err != nil {
		return InfluencerRecreatePlan{}, errors.New("参考视频无法读取，请重新上传 5 到 30 秒的短视频")
	}
	// The generated clip does not take a caller-chosen length: it follows the
	// reference clip. The same temporary file feeds the probe and the key frames,
	// so the clip is downloaded and written exactly once.
	clip, err := influencerRecreatePrepareClip(ctx, video)
	if err != nil {
		return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, err)
	}
	durationSec, referenceSeconds := clip.DurationSec, clip.ReferenceSeconds

	session := newInfluencerRecreatePlanSession()
	stepCtx, cancelStep := context.WithCancel(ctx)
	defer cancelStep()

	var (
		analysis           string
		parsed             influencerRecreateAnalysis
		analysisErr        error
		analysisGateFailed bool
		imageJSON          string
		imageErr           error
		wg                 sync.WaitGroup
	)
	wg.Go(func() {
		analysis, analysisErr = influencerRecreateAnalyseVideo(stepCtx, clip, in, session)
		if analysisErr == nil {
			parsed, analysisErr = influencerRecreateAnalysisGate(analysis)
			if analysisErr != nil {
				analysisGateFailed = true
			}
		}
		if analysisErr != nil {
			cancelStep()
		}
	})
	wg.Go(func() {
		imageJSON, imageErr = influencerRecreateReadImages(stepCtx, in, session)
		if imageErr != nil {
			cancelStep()
		}
	})
	wg.Wait()

	if analysisErr != nil || imageErr != nil {
		if ctx.Err() != nil {
			return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, ctx.Err())
		}
		if analysisErr != nil && (imageErr == nil || !errors.Is(analysisErr, context.Canceled) || errors.Is(imageErr, context.Canceled)) {
			if analysisGateFailed {
				return InfluencerRecreatePlan{}, analysisErr
			}
			return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, analysisErr)
		}
		return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, imageErr)
	}
	prompt, risks, err := influencerRecreateCompose(ctx, analysis, imageJSON, in, durationSec, len(in.ImageURLs), session)
	if err != nil {
		return InfluencerRecreatePlan{}, influencerRecreatePlanFailure(ctx, err)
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
	}, nil
}

// influencerRecreateAnalyseVideo sends the full MP4 clip (original <= 8 MiB or
// transcoded audio-preserving proxy) directly to the multimodal planner.
func influencerRecreateAnalyseVideo(ctx context.Context, clip influencerRecreateClip, in InfluencerRecreatePlanInput, session *influencerRecreatePlanSession) (string, error) {
	if len(clip.Video) == 0 {
		return "", errors.New("参考视频内容为空，请重新上传")
	}
	intent := strings.TrimSpace(in.UserPrompt)
	if intent == "" {
		intent = "未指定（按结构 1:1 迁移到参考图主体）"
	}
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

// influencerRecreateReadImages describes the caller's own references by upload
// order. The texts are the compose turn's only source of subject appearance.
func influencerRecreateReadImages(ctx context.Context, in InfluencerRecreatePlanInput, session *influencerRecreatePlanSession) (string, error) {
	// Internal planner sends the MP4 inline via OpenAI Chat Completions `file`
	// parts (`data:video/mp4;base64,...`) directly to configured channels.
	// Empirical protocol checks on compatible gpt-6.3-astra lines showed
	// Chat Completions `file` blocks deliver both visual and audio tracks,
	// whereas `video_url` can be silently ignored and `/v1/responses` is not
	// uniformly enabled; public model-governance contracts stay unchanged.
	content := []map[string]any{
		{"type": "text", "text": fmt.Sprintf("参考图共 %d 张，按上传顺序输出 JSON 数组。", len(in.ImageURLs))},
	}
	for i, url := range in.ImageURLs {
		tag := ""
		if i < len(in.ImageTags) {
			tag = strings.TrimSpace(in.ImageTags[i])
		}
		if tag == "" {
			tag = "未标注"
		}
		image, err := influencerMotionFetchMedia(ctx, url, influencerRecreateImageBytes)
		if err != nil {
			return "", fmt.Errorf("第 %d 张参考图无法读取", i+1)
		}
		content = append(content,
			map[string]any{"type": "text", "text": fmt.Sprintf("参考图 %d（标签：%s）：", i+1, tag)},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + httpstd.DetectContentType(image) + ";base64," + base64.StdEncoding.EncodeToString(image)}},
		)
	}
	reply, err := InfluencerRecreateChat(ctx, influencerRecreateImageSystem, content, influencerRecreateImageMaxTokens, influencerRecreateImageReplyUsable(len(in.ImageURLs)), session)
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
	intent := strings.TrimSpace(in.UserPrompt)
	if intent == "" {
		intent = "未指定（按结构 1:1 迁移到参考图主体）"
	}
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
			risks := make([]string, 0, len(composed.RiskFlags))
			for _, flag := range composed.RiskFlags {
				if strings.TrimSpace(flag.Code) != "" {
					risks = append(risks, flag.Code)
				}
			}
			return composed.Prompt, risks, nil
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
// duration and returns inline MP4 bytes directly (<= 8 MiB MP4) or after
// transcoding an audio-preserving proxy MP4.
func influencerRecreatePrepareClip(parent context.Context, video []byte) (influencerRecreateClip, error) {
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
	proxyBytes, err := influencerRecreateTranscodeProxy(parent, path, directory)
	if err != nil {
		return influencerRecreateClip{}, err
	}
	return influencerRecreateClip{
		DurationSec:      rounded,
		ReferenceSeconds: seconds,
		Video:            proxyBytes,
		HasAudio:         hasAudio,
		ProxyTranscoded:  true,
	}, nil
}

var (
	errInfluencerProxyToolUnavailable = errors.New("ffmpeg is unavailable for proxy transcoding")
	errInfluencerProxyTranscodeFailed = errors.New("video proxy transcoding failed")
	errInfluencerProxyTooLarge        = errors.New("video proxy exceeds maximum inline size")
)

// influencerRecreateTranscodeProxy compresses oversized or non-MP4 clips into an
// H.264/AAC proxy MP4 so native video+audio upload stays bounded.
func influencerRecreateTranscodeProxy(ctx context.Context, inputPath, directory string) ([]byte, error) {
	proxyBytes, err := transcodeInfluencerVideoProxy(ctx, inputPath, directory, influencerRecreateInlineVideoMaxBytes, influencerRecreateProxyMaxBytes)
	if err == nil {
		return proxyBytes, nil
	}
	switch {
	case errors.Is(err, errInfluencerProxyToolUnavailable):
		return nil, errors.New("视频分析服务暂不可用，请稍后重试")
	case errors.Is(err, errInfluencerProxyTranscodeFailed):
		return nil, errors.New("参考视频转码失败，请换一段视频重试")
	case errors.Is(err, errInfluencerProxyTooLarge):
		return nil, errors.New("参考视频体积过大，请压缩后重试")
	default:
		return nil, err
	}
}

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
		command := exec.CommandContext(ctx, tool,
			"-nostdin", "-v", "error", "-y",
			"-i", inputPath,
			"-map", "0:v:0", "-map", "0:a:0?",
			"-vf", scaleExpr,
			"-r", preset.fps,
			"-c:v", "libx264", "-preset", "veryfast", "-crf", preset.crf, "-pix_fmt", "yuv420p", "-threads", "2",
			"-c:a", "aac", "-ac", "1", "-b:a", preset.audioBitrate,
			"-movflags", "+faststart",
			outputPath,
		)
		if runErr := command.Run(); runErr != nil {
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
