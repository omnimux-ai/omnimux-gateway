package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/service/influencer"
)

const (
	influencerTemplateFrameTimeout   = 45 * time.Second
	influencerTemplateRecognizeLimit = 35 * time.Second
	influencerTemplateMaxFrameBytes  = 4 * 1024 * 1024
	influencerTemplateMaxCoverBytes  = 8 * 1024 * 1024
	influencerTemplateTitleMaxRunes  = 24
)

var allowedExploreTemplateCategories = []string{
	influencer.FeedCategoryGesture,
	influencer.FeedCategoryKpop,
	influencer.FeedCategoryGuofeng,
	influencer.FeedCategoryVibeTransform,
	influencer.FeedCategoryOOTD,
	influencer.FeedCategoryJazz,
	influencer.FeedCategoryTextureOOTD,
	influencer.FeedCategoryMakeupStyle,
	influencer.FeedCategoryDailyCandid,
}

// PreparedTemplateMedia holds probed metadata, cover bytes, and sampled frames
// extracted from a downloaded reference video file.
type PreparedTemplateMedia struct {
	Probe          dto.VideoUpscaleProbeResult
	CoverBytes     []byte
	CoverMIME      string
	CoverExt       string
	SampledFrames  [][]byte
	VideoCodec     string
	AudioCodec     string
	ContainerLabel string
}

// InfluencerTemplateRecognitionInput carries sampled frames and metadata for
// automated women-only classification and tagging.
type InfluencerTemplateRecognitionInput struct {
	Platform       string
	DurationSec    int
	RawTitle       string
	RawDescription string
	SampledFrames  [][]byte
	FallbackTitle  string
	VideoWidth     int
	VideoHeight    int
}

// InfluencerTemplateRecognitionResult contains normalized catalog fields derived
// from the video frames and metadata.
type InfluencerTemplateRecognitionResult struct {
	IsFemaleSolo      bool     `json:"is_female_solo"`
	Title             string   `json:"title"`
	Category          string   `json:"category"`
	ActionTypes       []string `json:"action_types"`
	AestheticStyles   []string `json:"aesthetic_styles"`
	OutfitTags        []string `json:"outfit_tags"`
	SceneTags         []string `json:"scene_tags"`
	UseCases          []string `json:"use_cases"`
	Framing           string   `json:"framing"`
	MotionIntensity   string   `json:"motion_intensity"`
	RemakeFeasibility float64  `json:"remake_feasibility"`
	RejectReason      string   `json:"reject_reason,omitempty"`
	Source            string   `json:"source"`
}

// InfluencerTemplateMediaPreparer extracts video metadata, cover, and frames.
// Tests replace it to run without ffmpeg/ffprobe.
var InfluencerTemplateMediaPreparer = PrepareInfluencerTemplateMedia

// InfluencerTemplateRecognizer analyzes sampled frames and metadata to classify
// a template video. Tests replace it to stay provider-free.
var InfluencerTemplateRecognizer = recognizeInfluencerTemplateVideo

// PrepareInfluencerTemplateMedia inspects a local video file with ffprobe and
// extracts a cover image plus four sampled JPEG frames for automated tagging.
func PrepareInfluencerTemplateMedia(parent context.Context, videoPath string, _ []byte) (PreparedTemplateMedia, error) {
	var out PreparedTemplateMedia
	kind, err := detectSafeVideoContainerFile(videoPath)
	if err != nil {
		return out, err
	}
	probe, err := ProbeVideoUpscaleFile(parent, videoPath)
	if err != nil {
		return out, err
	}
	out.Probe = probe
	out.ContainerLabel = strings.TrimSpace(probe.Container)
	if out.ContainerLabel == "" {
		out.ContainerLabel = "mp4"
	}

	codecCtx, codecCancel := context.WithTimeout(parent, 15*time.Second)
	defer codecCancel()
	select {
	case influencerVideoProbeSlots <- struct{}{}:
		defer func() { <-influencerVideoProbeSlots }()
	case <-parent.Done():
		return out, parent.Err()
	}
	out.VideoCodec = probeStreamCodec(codecCtx, kind, videoPath, "v:0")
	out.AudioCodec = probeStreamCodec(codecCtx, kind, videoPath, "a:0")

	duration := probe.Duration
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		duration = 4
	}

	tmpDir, err := os.MkdirTemp("", "influencer-tpl-frames-*")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(tmpDir)

	coverTime := min(max(0.5, duration*0.18), max(0.5, duration-0.5))
	coverWebPPath := filepath.Join(tmpDir, "cover.webp")
	coverCtx, coverCancel := context.WithTimeout(parent, influencerTemplateFrameTimeout)
	defer coverCancel()
	if err := extractSingleFrame(coverCtx, kind, videoPath, coverTime, coverWebPPath, []string{
		"-vf", "scale='min(1080,iw)':-2",
		"-c:v", "libwebp",
		"-quality", "84",
	}); err == nil {
		if data, readErr := readBoundedTempFile(coverWebPPath, influencerTemplateMaxCoverBytes); readErr == nil {
			out.CoverBytes = data
			out.CoverMIME = "image/webp"
			out.CoverExt = "webp"
		}
	}
	if len(out.CoverBytes) == 0 {
		coverJPGPath := filepath.Join(tmpDir, "cover.jpg")
		if err := extractSingleFrame(coverCtx, kind, videoPath, coverTime, coverJPGPath, []string{
			"-vf", "scale='min(1080,iw)':-2",
			"-q:v", "3",
		}); err == nil {
			if data, readErr := readBoundedTempFile(coverJPGPath, influencerTemplateMaxCoverBytes); readErr == nil {
				out.CoverBytes = data
				out.CoverMIME = "image/jpeg"
				out.CoverExt = "jpg"
			}
		}
	}

	ratios := []float64{0.15, 0.40, 0.65, 0.88}
	frameCtx, frameCancel := context.WithTimeout(parent, influencerTemplateFrameTimeout)
	defer frameCancel()
	maxSampleTime := max(0.1, duration-0.2)
	for i, ratio := range ratios {
		ts := min(max(0.1, duration*ratio), maxSampleTime)
		framePath := filepath.Join(tmpDir, fmt.Sprintf("frame_%d.jpg", i))
		if err := extractSingleFrame(frameCtx, kind, videoPath, ts, framePath, []string{
			"-vf", "scale='min(512,iw)':-2",
			"-q:v", "5",
		}); err != nil {
			continue
		}
		if data, readErr := readBoundedTempFile(framePath, influencerTemplateMaxFrameBytes); readErr == nil {
			out.SampledFrames = append(out.SampledFrames, data)
		}
	}

	return out, nil
}

func probeStreamCodec(ctx context.Context, kind safeVideoContainerKind, videoPath, selector string) string {
	args := safeVideoFFprobeArgs(kind, videoPath, "-select_streams", selector, "-show_entries", "stream=codec_name", "-of", "csv=p=0")
	stdout, _, err := runBoundedFFmpegOutput(ctx, "ffprobe", args, nil, 1024, 8*1024)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(stdout)), "\n")
	return strings.TrimSpace(line)
}

func extractSingleFrame(ctx context.Context, kind safeVideoContainerKind, videoPath string, timeSec float64, outPath string, codecArgs []string) error {
	args := []string{
		"-nostdin", "-hide_banner", "-v", "error", "-y",
		"-threads", "1",
		"-max_alloc", "67108864",
		"-ss", fmt.Sprintf("%.2f", timeSec),
	}
	args = append(args, safeVideoFFmpegPerInputArgs(kind, videoPath)...)
	args = append(args, "-frames:v", "1")
	args = append(args, codecArgs...)
	args = append(args, outPath)
	_, stderr, err := runBoundedFFmpegOutput(ctx, "ffmpeg", args, nil, 4096, 16*1024)
	if err != nil {
		return fmt.Errorf("extract frame failed: %w: %s", err, trimFFmpegStderr(stderr))
	}
	return nil
}

func readBoundedTempFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
		return nil, errors.New("extracted media file missing or out of bounds")
	}
	return os.ReadFile(path)
}

const templatePublishSystemPrompt = `你是纯女性创作者短视频模板库的视觉审核与打标助手。
请仔细观察传入的 4 张视频关键帧图片及原始元数据，严格输出一个 JSON 对象（禁止 Markdown、禁止额外说明），字段如下：
{
  "is_female_solo": boolean,
  "reject_reason": string,
  "title": string,
  "category": string,
  "action_types": string[],
  "aesthetic_styles": string[],
  "outfit_tags": string[],
  "scene_tags": string[],
  "use_cases": string[],
  "framing": "closeup" | "half_body" | "full_body",
  "motion_intensity": "low" | "medium" | "high",
  "remake_feasibility": number
}

硬性规则：
1. 纯女性单人主体门禁：仅当画面主角为单人女性时 is_female_solo=true；若为男性主体、多人舞/情侣、纯宠物/非人主角，必须置 is_female_solo=false 并在 reject_reason 中用简短中文说明原因。
2. title 必须是 4 到 12 个汉字左右的简洁画面风格标题（例如「墨底绣花旗袍」「暗场聚光灯爵士」「暖光居家手势舞」），禁止包含 #话题、中点“·”、换行、@账号名、平台名。
3. category 必须从以下枚举中单选一项：["gesture", "kpop", "guofeng", "vibe_transform", "ootd", "jazz", "质感穿搭", "妆造美学", "生活随拍"]。
4. action_types 仅可从 ["gesture_dance", "kpop_beat", "jazz_groove", "slow_lookback", "outfit_transition", "street_walk", "seated_tease", "lipsync_closeup"] 选取 1 到 2 项。
5. aesthetic_styles 仅可从 ["pure_desire", "old_money_gala", "kpop_idol", "cool_guofeng", "hk_retro", "quiet_luxury", "sweet_spicy_y2k", "island_sunset", "french_chic"] 选取 1 到 2 项。
6. use_cases 仅可从 ["pre_live_warmup", "viral_transform", "fan_reward", "outfit_testing"] 选取 1 到 2 项。
7. outfit_tags 与 scene_tags 用简短英文小写标签（如 knit, silk, hanfu, new_chinese, warm_home, city_street, clean_studio 等）。
8. remake_feasibility 取值 0 到 1。`

type rawTemplateRecognitionPayload struct {
	IsFemaleSolo      bool     `json:"is_female_solo"`
	RejectReason      string   `json:"reject_reason"`
	Title             string   `json:"title"`
	Category          string   `json:"category"`
	ActionTypes       []string `json:"action_types"`
	AestheticStyles   []string `json:"aesthetic_styles"`
	OutfitTags        []string `json:"outfit_tags"`
	SceneTags         []string `json:"scene_tags"`
	UseCases          []string `json:"use_cases"`
	Framing           string   `json:"framing"`
	MotionIntensity   string   `json:"motion_intensity"`
	RemakeFeasibility float64  `json:"remake_feasibility"`
}

func recognizeInfluencerTemplateVideo(parent context.Context, in InfluencerTemplateRecognitionInput) (InfluencerTemplateRecognitionResult, error) {
	if len(in.SampledFrames) == 0 {
		return InfluencerTemplateRecognitionResult{}, errors.New("no video frames extracted for visual verification")
	}
	if _, err := ResolveInfluencerMotionPlannerGroup(); err != nil {
		return InfluencerTemplateRecognitionResult{}, fmt.Errorf("multimodal planner unavailable: %w", err)
	}

	ctx, cancel := context.WithTimeout(parent, influencerTemplateRecognizeLimit)
	defer cancel()

	metaText := fmt.Sprintf(
		"平台：%s\n时长：%d秒\n原始标题：%s\n原始描述：%s",
		strings.TrimSpace(in.Platform),
		max(0, in.DurationSec),
		truncateTemplateMeta(in.RawTitle, 120),
		truncateTemplateMeta(in.RawDescription, 200),
	)
	content := make([]map[string]any, 0, 1+len(in.SampledFrames)*2)
	content = append(content, map[string]any{"type": "text", "text": metaText})
	for i, frame := range in.SampledFrames {
		content = append(content,
			map[string]any{"type": "text", "text": fmt.Sprintf("关键帧 %d：", i+1)},
			map[string]any{
				"type": "image_url",
				"image_url": map[string]any{
					"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(frame),
				},
			},
		)
	}

	var parsed rawTemplateRecognitionPayload
	shapeCheck := func(reply string) error {
		var tmp rawTemplateRecognitionPayload
		cleaned := influencerMotionStripFence(reply)
		if err := common.UnmarshalJsonStr(cleaned, &tmp); err != nil {
			return err
		}
		parsed = tmp
		return nil
	}
	session := newInfluencerMotionPlanSession()
	reply, err := InfluencerMotionChat(ctx, templatePublishSystemPrompt, content, shapeCheck, session)
	if err != nil {
		return InfluencerTemplateRecognitionResult{}, fmt.Errorf("multimodal template recognition failed: %w", err)
	}
	if parsed.Title == "" && parsed.Category == "" && !parsed.IsFemaleSolo && parsed.RejectReason == "" {
		if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil {
			return InfluencerTemplateRecognitionResult{}, fmt.Errorf("invalid multimodal template recognition payload: %w", err)
		}
	}
	return normalizeTemplateRecognitionResult(parsed, in, "vlm"), nil
}

func normalizeTemplateRecognitionResult(raw rawTemplateRecognitionPayload, in InfluencerTemplateRecognitionInput, source string) InfluencerTemplateRecognitionResult {
	if !raw.IsFemaleSolo {
		reason := strings.TrimSpace(strings.ReplaceAll(raw.RejectReason, "\u00b7", " "))
		if reason == "" {
			reason = "仅支持单人女性创作者视频，未通过纯女性内容识别"
		}
		return InfluencerTemplateRecognitionResult{
			IsFemaleSolo: false,
			RejectReason: truncateTemplateMeta(reason, 80),
			Source:       source,
		}
	}

	normTagging, err := influencer.NormalizeImportTaggingResult(influencer.ImportTaggingResult{
		IsFemaleSolo:      true,
		ActionTypes:       raw.ActionTypes,
		AestheticStyles:   raw.AestheticStyles,
		OutfitTags:        raw.OutfitTags,
		SceneTags:         raw.SceneTags,
		UseCases:          raw.UseCases,
		Framing:           raw.Framing,
		MotionIntensity:   raw.MotionIntensity,
		DurationSec:       in.DurationSec,
		RemakeFeasibility: raw.RemakeFeasibility,
		Confidence:        0.85,
	})

	category := NormalizeExploreTemplateCategory(raw.Category)
	if err != nil {
		seedTags := append(append([]string{}, raw.ActionTypes...), raw.AestheticStyles...)
		inferred := influencer.InferExploreFeatureMetadata(category, seedTags, in.DurationSec, in.VideoWidth, in.VideoHeight)
		normTagging = influencer.ImportTaggingResult{
			IsFemaleSolo:      true,
			ActionTypes:       inferred.ActionTypes,
			AestheticStyles:   inferred.AestheticStyles,
			OutfitTags:        influencer.NormalizeExploreTags(raw.OutfitTags),
			SceneTags:         influencer.NormalizeExploreTags(raw.SceneTags),
			UseCases:          inferred.UseCases,
			Framing:           inferred.Framing,
			MotionIntensity:   inferred.MotionIntensity,
			DurationSec:       in.DurationSec,
			RemakeFeasibility: inferred.RemakeFeasibility,
		}
	}
	if category == "" {
		category = ResolveExploreCategoryFromTags(normTagging.ActionTypes, normTagging.AestheticStyles)
	}
	if normTagging.RemakeFeasibility <= 0 {
		normTagging.RemakeFeasibility = 0.80
	}

	title := SanitizeExploreTemplateTitle(raw.Title, "")
	if title == "" {
		title = SanitizeExploreTemplateTitle(in.RawTitle, "")
	}
	if title == "" {
		label := influencer.HomeFeedCategoryLabels[category]
		if label == "" {
			label = "精选"
		}
		title = SanitizeExploreTemplateTitle(in.FallbackTitle, label+"同款模板")
	}

	return InfluencerTemplateRecognitionResult{
		IsFemaleSolo:      true,
		Title:             title,
		Category:          category,
		ActionTypes:       normTagging.ActionTypes,
		AestheticStyles:   normTagging.AestheticStyles,
		OutfitTags:        normTagging.OutfitTags,
		SceneTags:         normTagging.SceneTags,
		UseCases:          normTagging.UseCases,
		Framing:           normTagging.Framing,
		MotionIntensity:   normTagging.MotionIntensity,
		RemakeFeasibility: normTagging.RemakeFeasibility,
		Source:            source,
	}
}

// ResolveExploreCategoryFromTags maps normalized action and aesthetic tags to
// an active Home explore category ID.
func ResolveExploreCategoryFromTags(actionTypes, aestheticStyles []string) string {
	switch {
	case slices.Contains(actionTypes, "gesture_dance"):
		return influencer.FeedCategoryGesture
	case slices.Contains(actionTypes, "kpop_beat"):
		return influencer.FeedCategoryKpop
	case slices.Contains(actionTypes, "jazz_groove"):
		return influencer.FeedCategoryJazz
	case slices.Contains(aestheticStyles, "cool_guofeng"):
		return influencer.FeedCategoryGuofeng
	case slices.Contains(actionTypes, "outfit_transition"):
		return influencer.FeedCategoryVibeTransform
	case slices.Contains(actionTypes, "street_walk"):
		return influencer.FeedCategoryOOTD
	case slices.Contains(aestheticStyles, "old_money_gala"), slices.Contains(aestheticStyles, "hk_retro"):
		return influencer.FeedCategoryMakeupStyle
	case slices.Contains(aestheticStyles, "quiet_luxury"), slices.Contains(aestheticStyles, "french_chic"):
		return influencer.FeedCategoryTextureOOTD
	default:
		return influencer.FeedCategoryDailyCandid
	}
}

// NormalizeExploreTemplateCategory validates raw against the allowed explore
// category IDs or Chinese labels and returns the canonical category ID.
func NormalizeExploreTemplateCategory(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	for _, cat := range allowedExploreTemplateCategories {
		if strings.ToLower(cat) == lower {
			return cat
		}
	}
	for id, label := range influencer.HomeFeedCategoryLabels {
		if id == influencer.FeedCategoryRecommended {
			continue
		}
		if strings.ToLower(label) == lower {
			return id
		}
	}
	return ""
}

// SanitizeExploreTemplateTitle strips hashtags, middle dots, control characters,
// and bounds rune length for display on template cards.
func SanitizeExploreTemplateTitle(raw, fallback string) string {
	s := strings.ReplaceAll(raw, "\u00b7", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	fields := strings.Fields(s)
	kept := make([]string, 0, len(fields))
	for _, f := range fields {
		if strings.HasPrefix(f, "#") || strings.HasPrefix(f, "@") {
			continue
		}
		kept = append(kept, f)
	}
	cleaned := strings.TrimSpace(strings.Join(kept, " "))
	if cleaned == "" {
		cleaned = strings.TrimSpace(fallback)
	}
	return truncateTemplateMeta(cleaned, influencerTemplateTitleMaxRunes)
}

func truncateTemplateMeta(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(trimmed) <= maxRunes {
		return trimmed
	}
	runes := []rune(trimmed)
	return strings.TrimSpace(string(runes[:maxRunes]))
}
