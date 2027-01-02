package service

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// fork: influencer motion prompt planning. Before a queued motion task is sent,
// a vision model reads the reference clip (reverse) and then writes the final
// Seedance 2.5 prompt from that breakdown, the labelled reference images and the
// caller's own words (rewrite). The caller's intent ranks first; the system only
// completes what the caller left out and keeps one fixed section structure.
// Any failure returns an error and the caller keeps its fixed framing.

//go:embed influencer_motion_prompts/reverse.txt
var influencerMotionReverseSystem string

//go:embed influencer_motion_prompts/rewrite.txt
var influencerMotionRewriteSystem string

//go:embed influencer_motion_prompts/motion_depth_joint.txt
var influencerMotionDepthJointSystem string

const (
	// InfluencerMotionPlannerModel and InfluencerMotionPlannerGroup name the
	// internal vision call and its dedicated low-cost group. Internal model
	// requests route to the configured model (default gemini-4-hydrogen) strictly
	// inside that single configured group (overridable via env), using channel
	// priority (0 = highest) within the group without cross-group fallback.
	InfluencerMotionPlannerModel    = InfluencerPlannerDefaultModel
	InfluencerMotionPlannerGroup    = InfluencerPlannerDefaultGroup
	influencerMotionPlannerModelEnv = "INFLUENCER_MOTION_PLANNER_MODEL"
	influencerMotionPlannerGroupEnv = "INFLUENCER_MOTION_PLANNER_GROUP"

	// An inline-video multimodal planner turn is measured in minutes, not
	// seconds. Planning runs in the background queue after receipt, and a failed
	// tier is remembered per plan so the rewrite turn does not pay for it
	// again. The user is not blocked on this budget because the worker, not the
	// submit request, waits.
	influencerMotionPlanTimeout   = 600 * time.Second
	influencerMotionMaxFrameBytes = 8 * 1024 * 1024
	influencerMotionMaxReplyBytes = 2 * 1024 * 1024

	// influencerMotionPlannerMaxRoutes bounds candidate route retries inside
	// the single low-cost group across multi-model, multi-supplier chains.
	influencerMotionPlannerMaxRoutes       = 8
	influencerMotionPlannerMaxOutputTokens = 16384
)

// ResolveInfluencerMotionPlannerModels returns the ordered candidate models for
// internal motion planning, defaulting to gemini-4-hydrogen.
func ResolveInfluencerMotionPlannerModels() []string {
	return resolveInfluencerPlannerModels(InfluencerMotionPlannerModel, influencerMotionPlannerModelEnv, influencerPlannerModelEnv)
}

// ResolveInfluencerMotionPlannerModel returns the configured primary model for
// internal motion planning, defaulting to gemini-4-hydrogen.
func ResolveInfluencerMotionPlannerModel() string {
	return resolveInfluencerPlannerModel(InfluencerMotionPlannerModel, influencerMotionPlannerModelEnv, influencerPlannerModelEnv)
}

// ResolveInfluencerMotionPlannerGroup returns the single configured low-cost
// group for internal motion planning, failing closed on multi-group or auto values.
func ResolveInfluencerMotionPlannerGroup() (string, error) {
	return resolveInfluencerPlannerGroup(InfluencerMotionPlannerGroup, influencerMotionPlannerGroupEnv, influencerPlannerGroupEnv)
}

// InfluencerMotionPlanInput is everything the planner may read. VideoURL is
// the frozen reference clip; images keep the caller's order (image 1 = 图片1).
type InfluencerMotionPlanInput struct {
	UserID             int
	VideoURL           string
	SourceVideoURL     string
	VideoSHA256        string
	PublicCatalogVideo bool
	DurationSec        int
	ImageURLs          []string
	ImageTags          []string
	UserPrompt         string
}

// InfluencerMotionPlan is the planner's accepted result plus credential-free
// transport traces across its planner turns when run via channel transport.
type InfluencerMotionPlan struct {
	Prompt          string
	NegationRemoved bool
	CacheHit        bool
	Traces          []InfluencerPlannerTrace
}

// influencerMotionPlanSession remembers the priority tiers that failed within
// one plan, so the rewrite turn does not spend its budget on a line the reverse
// turn already rejected.
type influencerMotionPlanSession struct {
	mu        sync.Mutex
	failed    map[int64]bool
	transport *influencerPlannerSession
}

func newInfluencerMotionPlanSession() *influencerMotionPlanSession {
	return &influencerMotionPlanSession{
		failed:    make(map[int64]bool),
		transport: newInfluencerPlannerSession(),
	}
}

func (s *influencerMotionPlanSession) ensureTransport() *influencerPlannerSession {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.transport == nil {
		s.transport = newInfluencerPlannerSession()
	}
	return s.transport
}

func (s *influencerMotionPlanSession) syncToTransport(group string, ts *influencerPlannerSession) {
	if s == nil || ts == nil {
		return
	}
	s.mu.Lock()
	var priorities []int64
	for priority, failed := range s.failed {
		if failed {
			priorities = append(priorities, priority)
		}
	}
	s.mu.Unlock()
	for _, priority := range priorities {
		ts.markFailed(influencerPlannerRouteKey{group: group, priority: priority})
	}
}

func (s *influencerMotionPlanSession) syncFromTransport(group string, ts *influencerPlannerSession) {
	if s == nil || ts == nil {
		return
	}
	priorities := ts.failedPriorities(group)
	if len(priorities) == 0 {
		return
	}
	s.mu.Lock()
	if s.failed == nil {
		s.failed = make(map[int64]bool)
	}
	for _, priority := range priorities {
		s.failed[priority] = true
	}
	s.mu.Unlock()
}

func (s *influencerMotionPlanSession) traces() []InfluencerPlannerTrace {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	ts := s.transport
	s.mu.Unlock()
	return ts.snapshotTraces()
}

// InfluencerMotionChat sends one planner turn through the shared planner
// transport and returns the assistant text. The optional check rejects an
// unusable answer so the transport can try the next candidate line. It is a
// variable so tests can supply a local fake instead of a provider.
var InfluencerMotionChat = influencerMotionChatViaChannel

// influencerMotionSelectChannel picks one planner line; the retry index selects
// the priority tier (cheapest first). Tests replace it to stay provider-free.
var influencerMotionSelectChannel = model.GetRandomSatisfiedChannel

// influencerMotionFetchMedia downloads one reference; tests replace it.
var influencerMotionFetchMedia = influencerMotionFetch
var influencerMotionFetchHTTPClient = GetSSRFProtectedHTTPClient
var influencerMotionFetchValidateURL = ValidateSSRFProtectedFetchURL

// ErrInfluencerMotionVideoUnobserved reports that the planner provider failed to
// confirm VIDEO prompt token consumption for an inline reference video.
var ErrInfluencerMotionVideoUnobserved = errors.New("motion planner did not observe the reference video")

// ErrInfluencerMotionReferenceUnavailable reports that a reference image or
// video permanently returned HTTP 403, 404, or 410 during motion planning.
var ErrInfluencerMotionReferenceUnavailable = errors.New("motion reference is unavailable")

// influencerMotionInlineVideoMaxBytes and influencerMotionProxyMaxBytes bound
// direct video upload and proxy output sizes before calling the motion planner.
var (
	influencerMotionInlineVideoMaxBytes int64 = 8 * 1024 * 1024
	influencerMotionProxyMaxBytes       int64 = 12 * 1024 * 1024
	influencerMotionPrepareVideo              = prepareInfluencerMotionVideo
)

// influencerMotionReverseReplyUsable rejects a reply with a different shape so
// the transport can try the next audited line instead of using it as a breakdown.
func influencerMotionReverseReplyUsable(reply string) error {
	var parsed map[string]any
	if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil || parsed["timeline"] == nil {
		return errors.New("no usable breakdown")
	}
	return nil
}

// influencerMotionRewriteReplyUsable requires a non-empty planned prompt.
func influencerMotionRewriteReplyUsable(reply string) error {
	var rewrite struct {
		FinalPrompt string `json:"final_prompt"`
	}
	if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &rewrite); err != nil || strings.TrimSpace(rewrite.FinalPrompt) == "" {
		return errors.New("no usable prompt")
	}
	return nil
}

// PlanInfluencerMotionPrompt runs reverse then rewrite and checks the result.
func PlanInfluencerMotionPrompt(parent context.Context, in InfluencerMotionPlanInput) (InfluencerMotionPlan, error) {
	ctx, cancel := context.WithTimeout(parent, influencerMotionPlanTimeout)
	defer cancel()
	if !strings.HasPrefix(in.VideoURL, "https://") || len(in.ImageURLs) == 0 {
		return InfluencerMotionPlan{}, errors.New("motion plan input is incomplete")
	}
	if _, err := ResolveInfluencerMotionPlannerGroup(); err != nil {
		common.SysError(common.LogText("influencer planner invalid group config: %v", err))
		return InfluencerMotionPlan{}, fmt.Errorf("motion planner group config invalid: %w", err)
	}
	video, err := influencerMotionFetchMedia(ctx, in.VideoURL, InfluencerVideoMaxBytes)
	if err != nil {
		return InfluencerMotionPlan{}, err
	}
	video, err = influencerMotionPrepareVideo(ctx, video)
	if err != nil {
		return InfluencerMotionPlan{}, err
	}
	reverseContent := []map[string]any{
		{"type": "text", "text": fmt.Sprintf("参考视频文件，时长 %d 秒。动作、时间和节拍以视频为准。", in.DurationSec)},
		{"type": "file", "file": map[string]any{"filename": "reference.mp4", "file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(video)}},
	}
	session := newInfluencerMotionPlanSession()
	breakdown, err := InfluencerMotionChat(ctx, influencerMotionReverseSystem, reverseContent, influencerMotionReverseReplyUsable, session)
	if err != nil {
		return InfluencerMotionPlan{Traces: session.traces()}, fmt.Errorf("motion reverse failed: %w", err)
	}
	breakdown = influencerMotionStripFence(breakdown)
	var parsed map[string]any
	if err := common.UnmarshalJsonStr(breakdown, &parsed); err != nil || parsed["timeline"] == nil {
		return InfluencerMotionPlan{Traces: session.traces()}, errors.New("motion reverse returned no usable breakdown")
	}

	rewriteContent := []map[string]any{
		{"type": "text", "text": "参考视频结构化拆解：\n" + breakdown},
		{"type": "text", "text": "生成时的视频素材：视频1 = 参考原视频本身（含原音）。参考中的字幕和后期叠层不属于场景元素，禁止写进最终提示词。"},
	}
	rewriteContent, err = appendInfluencerMotionImageParts(ctx, rewriteContent, in.ImageURLs, in.ImageTags, "图片%d（标签：%s）：")
	if err != nil {
		return InfluencerMotionPlan{Traces: session.traces()}, err
	}
	userPrompt := strings.TrimSpace(in.UserPrompt)
	if userPrompt == "" {
		userPrompt = "无（按规则补全）"
	}
	rewriteContent = append(rewriteContent, map[string]any{"type": "text", "text": "用户要求：" + userPrompt})
	reply, err := InfluencerMotionChat(ctx, influencerMotionRewriteSystem, rewriteContent, influencerMotionRewriteReplyUsable, session)
	if err != nil {
		return InfluencerMotionPlan{Traces: session.traces()}, fmt.Errorf("motion rewrite failed: %w", err)
	}
	var rewrite struct {
		FinalPrompt string `json:"final_prompt"`
	}
	if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &rewrite); err != nil {
		return InfluencerMotionPlan{Traces: session.traces()}, errors.New("motion rewrite returned no usable prompt")
	}
	prompt, removed, err := GuardInfluencerMotionPrompt(rewrite.FinalPrompt)
	if err != nil {
		return InfluencerMotionPlan{Traces: session.traces()}, err
	}
	if modReport := ScreenInfluencerMotionModeration(prompt); modReport.HighRisk {
		rewritten, _ := rewriteInfluencerMotionPromptForModeration(
			ctx,
			prompt,
			modReport,
			func(candidate string) (string, error) {
				guarded, _, guardErr := GuardInfluencerMotionPrompt(candidate)
				return guarded, guardErr
			},
			session,
		)
		if rewritten != prompt {
			prompt = rewritten
			removed = true
		}
	}
	return InfluencerMotionPlan{Prompt: prompt, NegationRemoved: removed, Traces: session.traces()}, nil
}

var influencerMotionDepthSections = []string{
	"【素材分工】",
	"【主体与服饰】",
	"【场景与光线】",
	"【首帧与动作时间轴】",
	"【画质、声音与锁定项】",
}

const (
	influencerMotionDepthTimelineOpenMandate  = "开场与全片动作起止时机、手势卡点节拍、转身方向与取景范围完全同步@视频1。"
	influencerMotionDepthTimelineCloseMandate = "以上文字仅作动作对照，时序、幅度与转身方向与@视频1冲突时以@视频1逐帧为准。"
	influencerMotionDepthSilentMandate        = "本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"
	influencerMotionDepthDriverLockMandate    = "@视频1仅用于参考躯干、头部与四肢动作轨迹及运镜，忽略@视频1中与目标人物五官、发型、造型或场景冲突的原视频轮廓干扰。成片为真实实拍画面，严禁出现灰度深度图白模轮廓或驱动黑底。"

	influencerMotionDepthAddendumHeader = "【本次输入补充规则】"
	influencerMotionDepthModuleAnchor   = "- 定妆锚点规则：当参考图标签指明为定妆锚点、首帧或综合参考时，判定为 role: \"styled_anchor\"，将其视为人物身份、发型、妆容、穿搭、场景布局与光学调色质感的整体锚点；直接锁定其穿搭、场景与光学特征，并在 outfit_breakdown 中标明锁定目标参考；严禁写不带入该图背景或衣物，也严禁覆盖其复古或柔焦光学质感。"
	influencerMotionDepthModuleMultiID  = "- 多人物参考图规则：首张主人物图（通常为@图片1）锁定面部五官、骨相、原生肤质与默认发型；其余人物图补充身高比例、体态与多视角一致性（含侧背面发型轮廓）。若参考图含纯色棚拍背景、无影底或展示底座，在锁定项中抽象写明「不带入@图片N的纯色背景与展示底座」。"
	influencerMotionDepthModuleSlotRef  = "- 独立单槽参考图规则：独立槽位参考图（服装/发型/妆容/配饰/场景/道具等）严格执行单槽隔离，仅迁移各自维度，明确不带入该图无关人物、五官、发型、姿势、原有背景、图标或展示底座（定妆锚点除外）。已提供独立槽位参考图的维度直接锁定目标参考，若锁定维度涉及服装则在 outfit_breakdown 中标明锁定目标参考；其余未锁定维度按原片如实反推。"
	influencerMotionDepthModuleStyleRef = "- 独立风格参考图规则：若存在独立风格参考图（@图片K，role: \"style\"），须在【素材分工】与【场景与光线】中显式写明「整体影像载体、曝光、色调、高光晕染与柔焦颗粒质感严格锁定@图片K」并写出从该图观测到的具体光学特征；并在【画质、声音与锁定项】写明「仅参考@图片K的光学曝光、色温、高光晕染与柔焦颗粒质感，不带入@图片K的人物五官、脸型与发型」。"
	influencerMotionDepthModuleUserText = "- 用户明确要求优先：用户要求中明确点名的服饰、发型、妆容、配饰、场景、道具或风格享有最高优先级并直接落盘；用户未点名的其余维度仍按原片如实反推，不可因局部要求遗漏原片其余视觉元素。"
)

var (
	influencerMotionDepthAnchorKeywords    = []string{"styled_anchor", "定妆", "锚点", "首帧", "综合参考", "first_frame"}
	influencerMotionDepthUserAnchorPhrases = []string{"定妆锚点", "styled_anchor", "first_frame", "综合参考", "按首帧", "锁定首帧"}
	influencerMotionDepthMultiIDExact      = []string{"角色", "人物", "character", "人脸标准卡", "素衣全身卡", "人脸参考", "人脸参考照", "人物多视角参考", "角色正脸", "角色半身", "角色全身", "角色侧全身", "角色多视角", "角色正面", "角色背面", "角色侧面"}
	influencerMotionDepthMultiIDSub        = []string{"人脸标准卡", "素衣全身卡", "多视角", "半身", "全身", "正面", "侧面", "背面"}
	influencerMotionDepthNonIDSlotKeywords = []string{"服装", "服饰", "穿搭", "outfit", "衣", "裙", "裤", "鞋", "外套", "发型", "hair", "妆容", "makeup", "配饰", "饰品", "accessory", "场景", "scene", "道具", "prop", "风格", "style", "调色", "滤镜", "光影"}
	influencerMotionDepthStyleKeywords     = []string{"风格", "style", "调色", "滤镜", "光影"}
)

func normalizeInfluencerMotionImageTag(idx int, tags []string) string {
	tag := "未标注"
	if idx == 0 {
		tag = "角色"
	}
	if idx < len(tags) && strings.TrimSpace(tags[idx]) != "" {
		tag = strings.TrimSpace(tags[idx])
	}
	return tag
}

func containsAnyKeywordFold(s string, keywords []string) bool {
	lower := strings.ToLower(s)
	for _, kw := range keywords {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

func isInfluencerMotionIdentityTag(tag string) bool {
	trimmed := strings.TrimSpace(tag)
	if trimmed == "" {
		return false
	}
	if slices.Contains(influencerMotionDepthMultiIDExact, trimmed) || slices.Contains(influencerMotionDepthMultiIDExact, strings.ToLower(trimmed)) {
		return true
	}
	if containsAnyKeywordFold(trimmed, influencerMotionDepthAnchorKeywords) || containsAnyKeywordFold(trimmed, influencerMotionDepthNonIDSlotKeywords) {
		return false
	}
	return containsAnyKeywordFold(trimmed, influencerMotionDepthMultiIDSub)
}

// BuildInfluencerMotionDepthSystemPrompt assembles the lean, universal base
// planner prompt with only the conditional rule modules needed for the current
// input slots and user request.
func BuildInfluencerMotionDepthSystemPrompt(in InfluencerMotionPlanInput) string {
	var (
		hasAnchor   bool
		hasMultiID  bool
		hasSlotRef  bool
		hasStyleRef bool
		idCount     int
	)
	imgCount := len(in.ImageURLs)
	if imgCount == 0 && len(in.ImageTags) > 0 {
		imgCount = len(in.ImageTags)
	}
	for i := range imgCount {
		tag := normalizeInfluencerMotionImageTag(i, in.ImageTags)
		tagIsAnchor := containsAnyKeywordFold(tag, influencerMotionDepthAnchorKeywords)
		tagIsStyle := !tagIsAnchor && containsAnyKeywordFold(tag, influencerMotionDepthStyleKeywords)
		tagIsID := !tagIsAnchor && isInfluencerMotionIdentityTag(tag)
		tagIsUnlabeled := tag == "未标注"

		if tagIsAnchor {
			hasAnchor = true
		}
		if imgCount > 1 {
			if tagIsID || tagIsUnlabeled {
				idCount++
			}
			if !tagIsAnchor && !containsAnyKeywordFold(tag, influencerMotionDepthNonIDSlotKeywords) && containsAnyKeywordFold(tag, influencerMotionDepthMultiIDSub) {
				hasMultiID = true
			}
			if !tagIsID && !tagIsAnchor {
				hasSlotRef = true
			}
			if tagIsStyle || tagIsUnlabeled {
				hasStyleRef = true
			}
		}
	}
	if idCount >= 2 {
		hasMultiID = true
	}
	userPrompt := strings.TrimSpace(in.UserPrompt)
	if containsAnyKeywordFold(userPrompt, influencerMotionDepthUserAnchorPhrases) {
		hasAnchor = true
	}

	var modules []string
	if hasAnchor {
		modules = append(modules, influencerMotionDepthModuleAnchor)
	}
	if hasMultiID {
		modules = append(modules, influencerMotionDepthModuleMultiID)
	}
	if hasSlotRef {
		modules = append(modules, influencerMotionDepthModuleSlotRef)
	}
	if hasStyleRef {
		modules = append(modules, influencerMotionDepthModuleStyleRef)
	}
	if userPrompt != "" {
		modules = append(modules, influencerMotionDepthModuleUserText)
	}

	base := strings.TrimSpace(influencerMotionDepthJointSystem)
	if len(modules) == 0 {
		return base
	}
	var b strings.Builder
	b.WriteString(base)
	b.WriteString("\n\n")
	b.WriteString(influencerMotionDepthAddendumHeader)
	for _, m := range modules {
		b.WriteByte('\n')
		b.WriteString(m)
	}
	return b.String()
}

// FinalizeInfluencerMotionDepthPrompt deterministically injects fixed protocol
// sentences into the five-section depth motion prompt without duplicating them.
// Prompts missing required headings or with out-of-order headings are returned
// unchanged so GuardInfluencerMotionDepthPrompt rejects them explicitly.
func FinalizeInfluencerMotionDepthPrompt(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return trimmed
	}
	starts := make([]int, len(influencerMotionDepthSections))
	prevIdx := -1
	for i, heading := range influencerMotionDepthSections {
		idx := strings.Index(trimmed, heading)
		if idx < 0 || idx <= prevIdx {
			return trimmed
		}
		starts[i] = idx
		prevIdx = idx
	}

	const (
		timelineIdx = 3
		qualityIdx  = 4
	)

	var b strings.Builder
	b.WriteString(trimmed[:starts[timelineIdx]])

	// 【首帧与动作时间轴】
	timelineHeading := influencerMotionDepthSections[timelineIdx]
	timelineBody := strings.TrimSpace(trimmed[starts[timelineIdx]+len(timelineHeading) : starts[qualityIdx]])
	b.WriteString(timelineHeading)
	b.WriteByte('\n')
	if !strings.Contains(timelineBody, "同步@视频1") && !strings.Contains(timelineBody, "跟随@视频1") {
		b.WriteString(influencerMotionDepthTimelineOpenMandate)
		if timelineBody != "" {
			b.WriteByte('\n')
		}
	}
	if timelineBody != "" {
		b.WriteString(timelineBody)
	}
	if !strings.Contains(timelineBody, "以@视频1逐帧为准") {
		if timelineBody != "" || (!strings.Contains(timelineBody, "同步@视频1") && !strings.Contains(timelineBody, "跟随@视频1")) {
			b.WriteByte('\n')
		}
		b.WriteString(influencerMotionDepthTimelineCloseMandate)
	}
	b.WriteString("\n\n")

	// 【画质、声音与锁定项】
	qualityHeading := influencerMotionDepthSections[qualityIdx]
	qualityBody := strings.TrimSpace(trimmed[starts[qualityIdx]+len(qualityHeading):])
	b.WriteString(qualityHeading)
	b.WriteByte('\n')
	if qualityBody != "" {
		b.WriteString(qualityBody)
	}
	hasContent := qualityBody != ""
	if !strings.Contains(qualityBody, influencerMotionDepthSilentMandate) {
		if hasContent {
			b.WriteByte('\n')
		}
		b.WriteString(influencerMotionDepthSilentMandate)
		hasContent = true
	}
	if !strings.Contains(qualityBody, "灰度深度图白模轮廓或驱动黑底") &&
		!strings.Contains(qualityBody, "彩色骨骼线条") &&
		!strings.Contains(qualityBody, "纯白石膏人偶") {
		if hasContent {
			b.WriteByte('\n')
		}
		b.WriteString(influencerMotionDepthDriverLockMandate)
	}
	return b.String()
}

var (
	influencerMotionStickerNegationRe = regexp.MustCompile(`(?:(?:严禁|禁止|避免)(?:出现|添补|带入)|不凭空添补|不添补|不含|不带|无)[^，,。；;\n【】的且但并]{0,18}(?:贴纸|贴片|标签|水印|徽标)(?:装饰|水印|贴纸|贴片|标签|徽标)*`)
	influencerMotionStickerMotifs     = []string{"兔耳", "兔子", "猫耳", "熊耳", "蝴蝶结", "徽章", "爱心", "卡通", "昵称", "花字"}
	influencerMotionGarmentNoPrefixes = []string{"无袖", "无领", "无肩", "无痕", "无框", "无缝"}
	influencerMotionDupStickerSafeRe  = regexp.MustCompile(`无贴纸水印与多余贴片装饰(?:[，,；;、\s]*无贴纸水印与多余贴片装饰)+`)
	influencerMotionNegationModifiers = `(?:任何|多余|明显|额外|繁复|夸张|闪亮|金属|金色|银色|白色|黑色|粉色|红色|彩色|珍珠|水钻|花朵|卡通|复古|简约|细小|大型|小型|长款|短款|细|粗|大|小|长|短)*`
	influencerMotionAccessoryNouns    = `(?:耳饰|耳坠|耳环|耳钉|项链|颈链|吊坠|手镯|手链|腕饰|戒指|指环|发夹|发卡|发箍|头饰|胸针|配饰|饰品|饰物|首饰|墨镜|眼镜)`
	influencerMotionPatternNouns      = `(?:刺绣|绣花|印花|花纹|暗纹|纹样|图案)`
	influencerMotionAccessoryNounRe   = regexp.MustCompile(influencerMotionAccessoryNouns)
	influencerMotionPatternNounRe     = regexp.MustCompile(influencerMotionPatternNouns)
	influencerMotionNamedNegationRe   = regexp.MustCompile(
		`(?:(?:严禁|禁止|避免)(?:佩戴|戴|出现|添补)|不佩戴|未佩戴|不戴|未戴|不凭空添补|不添补|(?:绝|毫|并|均)?无|不含|不带)` +
			influencerMotionNegationModifiers +
			`(?:` + influencerMotionPatternNouns + `|` + influencerMotionAccessoryNouns + `)` +
			`(?:(?:[、与和及或]?|以及|等)` + influencerMotionNegationModifiers +
			`(?:` + influencerMotionPatternNouns + `|` + influencerMotionAccessoryNouns + `|贴片|贴纸|装饰品|装饰))*`,
	)
	influencerMotionDupMixedSafeRe     = regexp.MustCompile(`纯色素面且保持素净留白(?:[，,；;、 \t]*纯色素面且保持素净留白)+`)
	influencerMotionDupAccessorySafeRe = regexp.MustCompile(`保持素净留白(?:[，,；;、 \t]*保持素净留白)+`)
	influencerMotionDupPatternSafeRe   = regexp.MustCompile(`纯色素面平整(?:[，,；;、 \t]*纯色素面平整)+`)
)

func isInfluencerMotionClosedClauseEnd(rest string) bool {
	if rest == "" {
		return true
	}
	for _, boundary := range []string{"，", ",", "。", "；", ";", "！", "!", "）", ")", "】", "」", "』", "\n", "\r", "且", "但", "并"} {
		if strings.HasPrefix(rest, boundary) {
			return true
		}
	}
	return false
}

// sanitizeInfluencerMotionNamedNegations rewrites closed negative clauses naming
// concrete accessories and/or garment patterns in a single pass into
// positive-only wording so video models do not hallucinate negated items while
// preserving mixed-category clauses, unlisted list tails, modifiers, and word boundaries.
func sanitizeInfluencerMotionNamedNegations(prompt string) string {
	var out strings.Builder
	pos := 0
	changed := false
	for pos < len(prompt) {
		loc := influencerMotionNamedNegationRe.FindStringIndex(prompt[pos:])
		if loc == nil {
			out.WriteString(prompt[pos:])
			break
		}
		start := pos + loc[0]
		end := pos + loc[1]
		match := prompt[start:end]
		if strings.HasPrefix(match, "无") && strings.HasSuffix(prompt[:start], "有") {
			out.WriteString(prompt[pos : start+len("无")])
			pos = start + len("无")
			continue
		}
		if !isInfluencerMotionClosedClauseEnd(prompt[end:]) {
			out.WriteString(prompt[pos:end])
			pos = end
			continue
		}
		hasPattern := influencerMotionPatternNounRe.MatchString(match)
		hasAccessory := influencerMotionAccessoryNounRe.MatchString(match)
		replacement := "保持素净留白"
		switch {
		case hasPattern && hasAccessory:
			replacement = "纯色素面且保持素净留白"
		case hasPattern:
			replacement = "纯色素面平整"
		}
		out.WriteString(prompt[pos:start])
		out.WriteString(replacement)
		pos = end
		changed = true
	}
	if !changed {
		return prompt
	}
	cleaned := influencerMotionDupMixedSafeRe.ReplaceAllString(out.String(), "纯色素面且保持素净留白")
	cleaned = influencerMotionDupPatternSafeRe.ReplaceAllString(cleaned, "纯色素面平整")
	cleaned = influencerMotionDupAccessorySafeRe.ReplaceAllString(cleaned, "保持素净留白")
	return cleaned
}

// sanitizeInfluencerMotionStickerNegations rewrites negative clauses that name
// concrete sticker/motif shapes paired with an overlay noun into abstract
// positive wording so downstream video models do not hallucinate the named
// patch onto clothing or backgrounds while preserving garment descriptions.
func sanitizeInfluencerMotionStickerNegations(prompt string) string {
	if !influencerMotionStickerNegationRe.MatchString(prompt) {
		return prompt
	}
	cleaned := influencerMotionStickerNegationRe.ReplaceAllStringFunc(prompt, func(match string) string {
		for _, prefix := range influencerMotionGarmentNoPrefixes {
			if strings.HasPrefix(match, prefix) {
				return match
			}
		}
		for _, motif := range influencerMotionStickerMotifs {
			if strings.Contains(match, motif) {
				return "无贴纸水印与多余贴片装饰"
			}
		}
		return match
	})
	return influencerMotionDupStickerSafeRe.ReplaceAllString(cleaned, "无贴纸水印与多余贴片装饰")
}

// GuardInfluencerMotionDepthPrompt deterministically neutralizes high-risk phrasing
// and rejects prompts that omit/reorder any required depth-motion section or
// contain upstream video-edit trigger words.
func GuardInfluencerMotionDepthPrompt(prompt string) (string, error) {
	cleaned := strings.TrimSpace(prompt)
	cleaned, _ = NeutralizeInfluencerMotionPrompt(cleaned)
	cleaned = sanitizeInfluencerMotionStickerNegations(cleaned)
	cleaned = sanitizeInfluencerMotionNamedNegations(cleaned)
	if cleaned == "" || len([]rune(cleaned)) > 6000 {
		return "", errors.New("motion depth prompt is empty or too long")
	}
	for _, word := range influencerMotionEditWords {
		if strings.Contains(cleaned, word) {
			return "", fmt.Errorf("motion depth prompt contains edit wording %q", word)
		}
	}
	prevIdx := -1
	for _, heading := range influencerMotionDepthSections {
		idx := strings.Index(cleaned, heading)
		if idx < 0 || idx <= prevIdx {
			return "", errors.New("motion depth prompt sections are missing or out of order")
		}
		prevIdx = idx
	}
	return cleaned, nil
}

// PlanInfluencerMotionDepthPrompt jointly reverses the reference clip and rewrites
// the final depth-motion prompt in a single multimodal turn.
func PlanInfluencerMotionDepthPrompt(parent context.Context, in InfluencerMotionPlanInput) (InfluencerMotionPlan, error) {
	ctx, cancel := context.WithTimeout(parent, influencerMotionPlanTimeout)
	defer cancel()
	if !strings.HasPrefix(in.VideoURL, "https://") || len(in.ImageURLs) == 0 {
		return InfluencerMotionPlan{}, errors.New("motion plan input is incomplete")
	}
	if _, err := ResolveInfluencerMotionPlannerGroup(); err != nil {
		common.SysError(common.LogText("influencer planner invalid group config: %v", err))
		return InfluencerMotionPlan{}, fmt.Errorf("motion depth planner group config invalid: %w", err)
	}

	modelName := ResolveInfluencerMotionPlannerModel()
	systemPrompt := BuildInfluencerMotionDepthSystemPrompt(in)
	var shaKey, publicURIKey string
	if trimmedSHA := strings.ToLower(strings.TrimSpace(in.VideoSHA256)); trimmedSHA != "" {
		shaKey = influencerMotionDepthCacheKey(in, modelName, "sha256:"+trimmedSHA)
	}
	if in.PublicCatalogVideo {
		if uriID, ok := influencerRecreateStaticVideoCacheURI(in.SourceVideoURL); ok {
			publicURIKey = influencerMotionDepthCacheKey(in, modelName, uriID)
		}
	}
	for _, key := range []string{shaKey, publicURIKey} {
		if cached, hit := influencerMotionPlanCacheGet(ctx, key); hit {
			if guarded, guardErr := GuardInfluencerMotionDepthPrompt(FinalizeInfluencerMotionDepthPrompt(cached.Prompt)); guardErr == nil {
				return InfluencerMotionPlan{Prompt: guarded, CacheHit: true}, nil
			}
		}
	}

	video, err := influencerMotionFetchMedia(ctx, in.VideoURL, InfluencerVideoMaxBytes)
	if err != nil {
		return InfluencerMotionPlan{}, err
	}
	if shaKey == "" {
		shaKey = influencerMotionDepthCacheKey(in, modelName, "sha256:"+influencerRecreateBytesSHA256Hex(video))
		if cached, hit := influencerMotionPlanCacheGet(ctx, shaKey); hit {
			if guarded, guardErr := GuardInfluencerMotionDepthPrompt(FinalizeInfluencerMotionDepthPrompt(cached.Prompt)); guardErr == nil {
				return InfluencerMotionPlan{Prompt: guarded, CacheHit: true}, nil
			}
		}
	}
	video, err = influencerMotionPrepareVideo(ctx, video)
	if err != nil {
		return InfluencerMotionPlan{}, err
	}

	content := []map[string]any{
		{
			"type": "text",
			"text": fmt.Sprintf(
				"以下为本次深度运动交换任务的全部素材，请联合观察原始参考视频与所有参考图片。\n"+
					"原始参考视频元数据：时长 %d 秒，下游提交给视频生成模型的 @视频1 将是此视频转换后的近白远黑灰度深度视频（已剥离音轨，仅提供动作与构图参考）。",
				in.DurationSec,
			),
		},
		{
			"type": "file",
			"file": map[string]any{
				"filename":  "reference.mp4",
				"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(video),
			},
		},
	}

	content, err = appendInfluencerMotionImageParts(ctx, content, in.ImageURLs, in.ImageTags, "@图片%d（标签：%s）：")
	if err != nil {
		return InfluencerMotionPlan{}, err
	}

	userPrompt := strings.TrimSpace(in.UserPrompt)
	if userPrompt == "" {
		userPrompt = "无（按规则补全）"
	}
	content = append(content, map[string]any{"type": "text", "text": "用户要求：" + userPrompt})

	var validatedPrompt string
	shapeCheck := func(reply string) error {
		cleaned, checkErr := parseAndGuardInfluencerMotionDepthPrompt(reply)
		if checkErr != nil {
			return checkErr
		}
		validatedPrompt = cleaned
		return nil
	}

	session := newInfluencerMotionPlanSession()
	reply, err := InfluencerMotionChat(ctx, systemPrompt, content, shapeCheck, session)
	if err != nil {
		return InfluencerMotionPlan{Traces: session.traces()}, fmt.Errorf("motion depth plan failed: %w", err)
	}
	if validatedPrompt == "" {
		validatedPrompt, err = parseAndGuardInfluencerMotionDepthPrompt(reply)
		if err != nil {
			return InfluencerMotionPlan{Traces: session.traces()}, err
		}
	}
	if modReport := ScreenInfluencerMotionModeration(validatedPrompt); modReport.HighRisk {
		validatedPrompt, _ = rewriteInfluencerMotionPromptForModeration(
			ctx,
			validatedPrompt,
			modReport,
			func(candidate string) (string, error) {
				return GuardInfluencerMotionDepthPrompt(FinalizeInfluencerMotionDepthPrompt(candidate))
			},
			session,
		)
	}
	entry := influencerMotionCachedDepthPlan{Prompt: validatedPrompt}
	influencerMotionPlanCacheSet(ctx, shaKey, entry, in.PublicCatalogVideo)
	if publicURIKey != "" && publicURIKey != shaKey {
		influencerMotionPlanCacheSet(ctx, publicURIKey, entry, true)
	}
	return InfluencerMotionPlan{Prompt: validatedPrompt, Traces: session.traces()}, nil
}

func parseAndGuardInfluencerMotionDepthPrompt(reply string) (string, error) {
	var parsed struct {
		FinalPrompt string `json:"final_prompt"`
	}
	if unmarshalErr := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); unmarshalErr != nil {
		return "", errors.New("no usable depth prompt")
	}
	return GuardInfluencerMotionDepthPrompt(FinalizeInfluencerMotionDepthPrompt(parsed.FinalPrompt))
}

func appendInfluencerMotionImageParts(ctx context.Context, content []map[string]any, imageURLs, imageTags []string, labelFormat string) ([]map[string]any, error) {
	for i, imgURL := range imageURLs {
		tag := normalizeInfluencerMotionImageTag(i, imageTags)
		imgBytes, err := influencerMotionFetchMedia(ctx, imgURL, influencerMotionMaxFrameBytes)
		if err != nil {
			return nil, err
		}
		content = append(content,
			map[string]any{"type": "text", "text": fmt.Sprintf(labelFormat, i+1, tag)},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:" + http.DetectContentType(imgBytes) + ";base64," + base64.StdEncoding.EncodeToString(imgBytes)}},
		)
	}
	return content, nil
}

var (
	// influencerMotionNegation matches clauses that name and negate a belonging
	// ("不佩戴X", "无X配饰"): naming a forbidden item re-introduces it.
	influencerMotionNegation  = regexp.MustCompile(`[，,；;、]?\s*(?:全身)?(?:不佩戴|不戴|不穿|无)[^，,。；;\n【】]*(?:墨镜|眼镜|配饰|饰品|帽|首饰)[^，,。；;\n【】]*`)
	influencerMotionEditWords = []string{"替换", "换成", "改成", "修改", "删除", "去掉", "编辑", "原来的"}
)

// GuardInfluencerMotionPrompt removes named negations, applies deterministic
// moderation neutralization, and rejects prompts that would read as a video edit
// or break the fixed section order.
func GuardInfluencerMotionPrompt(prompt string) (string, bool, error) {
	trimmed := strings.TrimSpace(prompt)
	cleaned := influencerMotionNegation.ReplaceAllString(trimmed, "")
	cleaned, _ = NeutralizeInfluencerMotionPrompt(cleaned)
	removed := cleaned != trimmed
	if cleaned == "" || len([]rune(cleaned)) > 6000 {
		return "", removed, errors.New("motion prompt is empty or too long")
	}
	for _, word := range influencerMotionEditWords {
		if strings.Contains(cleaned, word) {
			// Name the matched word: the prompt text itself is user-derived and
			// stays out of the log, but the word is what makes a fallback
			// diagnosable without reproducing the plan.
			return "", removed, fmt.Errorf("motion prompt contains edit wording %q", word)
		}
	}
	subject, scene := strings.Index(cleaned, "【主体】"), strings.Index(cleaned, "【场景】")
	if subject < 0 || scene < 0 || subject > scene {
		return "", removed, errors.New("motion prompt sections are out of order")
	}
	return cleaned, removed, nil
}

func influencerMotionStripFence(text string) string {
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	return strings.TrimSpace(strings.TrimSuffix(text, "```"))
}

func influencerMotionFetch(ctx context.Context, url string, limit int64) ([]byte, error) {
	if err := influencerMotionFetchValidateURL(url); err != nil {
		return nil, errors.New("motion reference address is not allowed")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := influencerMotionFetchHTTPClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("motion reference is unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusForbidden {
			return nil, ErrInfluencerMotionReferenceUnavailable
		}
		return nil, errors.New("motion reference is unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("motion reference is empty or too large")
	}
	if len(data) == 0 || int64(len(data)) > limit {
		return nil, errors.New("motion reference is empty or too large")
	}
	return data, nil
}

// influencerPlannerChatResult is one planner exchange: the answer text
// plus the admin-only delivery evidence both planners record.
type influencerPlannerChatResult struct {
	Text         string
	Model        string
	Group        string
	Transport    string
	ChannelID    int
	RequestID    string
	Usage        json.RawMessage
	FinishReason string
	Outcome      string
}

// isInfluencerMotionNonMP4Container detects non-MP4 video containers so
// inline data URLs labeled video/mp4 never forward mislabeled payloads.
func isInfluencerMotionNonMP4Container(video []byte) bool {
	if len(video) >= 12 && string(video[4:8]) == "ftyp" && string(video[8:12]) == "qt  " {
		return true
	}
	if len(video) >= 4 && video[0] == 0x1a && video[1] == 0x45 && video[2] == 0xdf && video[3] == 0xa3 {
		return true
	}
	if len(video) >= 12 && string(video[0:4]) == "RIFF" && string(video[8:12]) == "AVI " {
		return true
	}
	if len(video) >= 3 && string(video[0:3]) == "FLV" {
		return true
	}
	if len(video) >= 189 && video[0] == 0x47 && video[188] == 0x47 {
		return true
	}
	return false
}

// prepareInfluencerMotionVideo keeps compact MP4 inputs inline and transcodes
// oversized or non-MP4 inputs into a bounded proxy MP4 before calling the planner.
func prepareInfluencerMotionVideo(ctx context.Context, video []byte) ([]byte, error) {
	if len(video) == 0 || int64(len(video)) > InfluencerVideoMaxBytes {
		return nil, errors.New("motion reference video is empty or too large")
	}
	if int64(len(video)) <= influencerMotionInlineVideoMaxBytes && !isInfluencerMotionNonMP4Container(video) {
		return video, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	directory, err := os.MkdirTemp("", "influencer-motion-proxy-*")
	if err != nil {
		return nil, fmt.Errorf("motion reference video proxy failed: %w", err)
	}
	defer os.RemoveAll(directory)
	inputPath := filepath.Join(directory, "reference")
	if err := os.WriteFile(inputPath, video, 0o600); err != nil {
		return nil, fmt.Errorf("motion reference video proxy failed: %w", err)
	}
	started := time.Now()
	proxyBytes, err := transcodeInfluencerVideoProxy(ctx, inputPath, directory, influencerMotionInlineVideoMaxBytes, influencerMotionProxyMaxBytes)
	if err != nil {
		return nil, fmt.Errorf("motion reference video proxy failed: %w", err)
	}
	common.SysLog(fmt.Sprintf("influencer motion proxy transcoded %d -> %d bytes in %s", len(video), len(proxyBytes), time.Since(started).Round(time.Millisecond)))
	return proxyBytes, nil
}

type influencerPromptUsageSummary struct {
	PromptTokenCount int
	Modalities       []string
	Reported         bool
	CollapsedText    bool
	OpenAIBridged    bool
	OpenAITextOnly   bool
	OpenAIZeroMedia  bool
}

type influencerModalityObservation struct {
	Observed       bool
	CollapsedText  bool
	OpenAIBridged  bool
	OpenAITextOnly bool
	PromptTokens   int
	Modalities     []string
	Missing        []string
}

type influencerOpenAIPromptTokensDetails struct {
	TextTokens   int `json:"text_tokens"`
	CachedTokens int `json:"cached_tokens"`
	AudioTokens  int `json:"audio_tokens"`
	ImageTokens  int `json:"image_tokens"`
}

func isInfluencerOpenAITextOnlyDetails(details *influencerOpenAIPromptTokensDetails, promptTotal int) bool {
	if details == nil {
		return false
	}
	return details.ImageTokens <= 0 &&
		details.AudioTokens <= 0 &&
		details.TextTokens > 0 &&
		(promptTotal <= 0 || details.TextTokens+details.CachedTokens >= promptTotal)
}

func parseInfluencerPromptUsage(usage json.RawMessage) influencerPromptUsageSummary {
	var summary influencerPromptUsageSummary
	if len(usage) == 0 {
		return summary
	}
	var parsed struct {
		PromptTokenCount    int `json:"promptTokenCount"`
		PromptTokens        int `json:"prompt_tokens"`
		PromptTokensDetails []struct {
			Modality   string `json:"modality"`
			TokenCount int    `json:"tokenCount"`
		} `json:"promptTokensDetails"`
		OpenAIPromptTokensDetails *influencerOpenAIPromptTokensDetails `json:"prompt_tokens_details"`
		BillingUsage              *struct {
			Source      string `json:"source"`
			Semantic    string `json:"semantic"`
			OpenAIUsage *struct {
				PromptTokens        int                                  `json:"prompt_tokens"`
				PromptTokensDetails *influencerOpenAIPromptTokensDetails `json:"prompt_tokens_details"`
			} `json:"openai_usage"`
		} `json:"billing_usage"`
	}
	if common.Unmarshal(usage, &parsed) != nil {
		return summary
	}
	summary.PromptTokenCount = parsed.PromptTokenCount
	if parsed.BillingUsage != nil {
		if strings.EqualFold(strings.TrimSpace(parsed.BillingUsage.Source), "oai_chat") ||
			strings.EqualFold(strings.TrimSpace(parsed.BillingUsage.Semantic), "openai") {
			summary.OpenAIBridged = true
		}
		if oai := parsed.BillingUsage.OpenAIUsage; oai != nil && oai.PromptTokensDetails != nil {
			if oai.PromptTokensDetails.ImageTokens <= 0 && oai.PromptTokensDetails.AudioTokens <= 0 {
				summary.OpenAIZeroMedia = true
			}
			if isInfluencerOpenAITextOnlyDetails(oai.PromptTokensDetails, oai.PromptTokens) {
				summary.OpenAITextOnly = true
			}
		}
	}
	if isInfluencerOpenAITextOnlyDetails(parsed.OpenAIPromptTokensDetails, parsed.PromptTokens) {
		summary.OpenAITextOnly = true
	}
	rawCount := len(parsed.PromptTokensDetails)
	if rawCount == 0 {
		return summary
	}
	summary.Reported = true
	summary.Modalities = make([]string, 0, rawCount)
	for _, detail := range parsed.PromptTokensDetails {
		name := strings.ToUpper(strings.TrimSpace(detail.Modality))
		if name == "" || detail.TokenCount <= 0 {
			continue
		}
		summary.Modalities = append(summary.Modalities, name)
	}
	if rawCount == 1 {
		d0 := parsed.PromptTokensDetails[0]
		if strings.ToUpper(strings.TrimSpace(d0.Modality)) == "TEXT" &&
			d0.TokenCount > 0 &&
			parsed.PromptTokenCount > 0 &&
			d0.TokenCount == parsed.PromptTokenCount {
			summary.CollapsedText = true
		}
	}
	return summary
}

// influencerObservedPromptModalities reads the provider's own breakdown of
// what it consumed. reported=false means the line returned no modality list, so
// coverage stays unknown instead of being claimed either way.
func influencerObservedPromptModalities(usage json.RawMessage) ([]string, bool) {
	summary := parseInfluencerPromptUsage(usage)
	if !summary.Reported {
		return nil, false
	}
	return summary.Modalities, true
}

func influencerContentHasImage(content []map[string]any) bool {
	for _, block := range content {
		switch block["type"] {
		case "image_url":
			image, _ := block["image_url"].(map[string]any)
			raw, _ := image["url"].(string)
			normalized := strings.ToLower(strings.TrimSpace(raw))
			if normalized != "" && !strings.HasPrefix(normalized, "data:video/") {
				return true
			}
		case "file":
			file, _ := block["file"].(map[string]any)
			raw, _ := file["file_data"].(string)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "data:image/") {
				return true
			}
		case "file_uri":
			mimeType, _ := block["mime_type"].(string)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
				return true
			}
		}
	}
	return false
}

func influencerContentRequiredModalities(content []map[string]any) []string {
	var required []string
	if influencerContentHasVideo(content) {
		required = append(required, "VIDEO")
	}
	if influencerContentHasImage(content) {
		required = append(required, "IMAGE")
	}
	return required
}

func influencerContentHasVideo(content []map[string]any) bool {
	if influencerContentHasInlineVideo(content) {
		return true
	}
	for _, block := range content {
		if block["type"] != "file_uri" {
			continue
		}
		mimeType, _ := block["mime_type"].(string)
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "video/") {
			return true
		}
	}
	return false
}

func influencerContentHasInlineVideo(content []map[string]any) bool {
	for _, block := range content {
		switch block["type"] {
		case "file":
			file, _ := block["file"].(map[string]any)
			raw, _ := file["file_data"].(string)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "data:video/") {
				return true
			}
		case "image_url":
			image, _ := block["image_url"].(map[string]any)
			raw, _ := image["url"].(string)
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "data:video/") {
				return true
			}
		}
	}
	return false
}

// influencerPlannerObservedRequiredModalities fails closed unless usage
// confirms consumption of every required modality. Any OpenAI-bridged,
// text-only, or zero-media usage breakdown fails immediately; gemini_native
// calls without explicit promptTokensDetails also fail closed rather than
// inferring media consumption from promptTokenCount.
func influencerPlannerObservedRequiredModalities(usage json.RawMessage, transport string, required []string) influencerModalityObservation {
	normalized := make([]string, 0, len(required))
	for _, item := range required {
		mod := strings.ToUpper(strings.TrimSpace(item))
		if mod == "" || slices.Contains(normalized, mod) {
			continue
		}
		normalized = append(normalized, mod)
	}
	if len(normalized) == 0 {
		return influencerModalityObservation{Observed: true}
	}
	summary := parseInfluencerPromptUsage(usage)
	obs := influencerModalityObservation{
		CollapsedText:  summary.CollapsedText,
		OpenAIBridged:  summary.OpenAIBridged,
		OpenAITextOnly: summary.OpenAITextOnly,
		PromptTokens:   summary.PromptTokenCount,
		Modalities:     summary.Modalities,
	}
	if (transport == string(influencerPlannerProtocolGeminiNative) && summary.OpenAIBridged) || summary.OpenAITextOnly || summary.OpenAIZeroMedia {
		obs.Missing = normalized
		return obs
	}
	if summary.Reported {
		var missing []string
		for _, mod := range normalized {
			if !slices.Contains(summary.Modalities, mod) {
				missing = append(missing, mod)
			}
		}
		if len(missing) > 0 {
			obs.Missing = missing
			return obs
		}
		obs.Observed = true
		return obs
	}
	if transport == string(influencerPlannerProtocolGeminiNative) {
		obs.Missing = normalized
		return obs
	}
	obs.Observed = true
	return obs
}

func influencerPlannerObservedRequiredModality(usage json.RawMessage, transport, modality string) influencerModalityObservation {
	return influencerPlannerObservedRequiredModalities(usage, transport, []string{modality})
}

// influencerMotionChatViaChannel is the motion planner's thin wrapper over the
// shared planner transport; it checks every supplied media modality (VIDEO and
// IMAGE) when calling multimodal lines and keeps motion's shape checks.
func influencerMotionChatViaChannel(ctx context.Context, system string, content []map[string]any, check func(string) error, session *influencerMotionPlanSession) (string, error) {
	requiredModalities := influencerContentRequiredModalities(content)
	exchangeCheck := func(exchange influencerPlannerChatResult) error {
		if len(requiredModalities) > 0 {
			obs := influencerPlannerObservedRequiredModalities(exchange.Usage, exchange.Transport, requiredModalities)
			if !obs.Observed {
				return ErrInfluencerMotionVideoUnobserved
			}
		}
		if check != nil {
			return check(exchange.Text)
		}
		return nil
	}
	group, err := ResolveInfluencerMotionPlannerGroup()
	if err != nil {
		common.SysError(common.LogText("influencer planner invalid group config: %v", err))
		return "", err
	}
	models := ResolveInfluencerMotionPlannerModels()
	primaryModel := ""
	var fallbackModels []string
	if len(models) > 0 {
		primaryModel = models[0]
		fallbackModels = models[1:]
	}
	result, err := influencerPlannerChatViaChannel(ctx, primaryModel, group, system, content, exchangeCheck, session, fallbackModels...)
	return result.Text, err
}

// influencerPlannerChatViaChannel calls one planner model (plus optional ordered
// fallback models) strictly within a single configured group via the shared
// multimodal planner transport.
func influencerPlannerChatViaChannel(ctx context.Context, modelName, group, system string, content []map[string]any, check func(influencerPlannerChatResult) error, session *influencerMotionPlanSession, fallbackModels ...string) (influencerPlannerChatResult, error) {
	transportSession := session.ensureTransport()
	validatedGroup, groupErr := validateInfluencerPlannerGroup(group)
	if groupErr == nil {
		session.syncToTransport(validatedGroup, transportSession)
	}
	var exchangeCheck func(influencerPlannerExchange) error
	if check != nil {
		exchangeCheck = func(ex influencerPlannerExchange) error {
			return check(influencerPlannerChatResult{
				Text:         ex.Text,
				Model:        ex.Model,
				Group:        ex.Group,
				Transport:    ex.Transport,
				ChannelID:    ex.ChannelID,
				RequestID:    ex.RequestID,
				Usage:        ex.Usage,
				FinishReason: ex.FinishReason,
				Outcome:      ex.Outcome,
			})
		}
	}
	exchange, err := influencerPlannerDispatch(ctx, influencerPlannerDispatchConfig{
		Model:           modelName,
		FallbackModels:  fallbackModels,
		Group:           group,
		MaxRoutes:       influencerMotionPlannerMaxRoutes,
		Protocol:        influencerPlannerProtocolForModel(modelName),
		System:          system,
		Content:         content,
		MaxOutputTokens: influencerMotionPlannerMaxOutputTokens,
		Session:         transportSession,
		SelectChannel:   influencerMotionSelectChannel,
		Check:           exchangeCheck,
		LogPrefix:       "influencer planner",
	})
	if groupErr == nil {
		session.syncFromTransport(validatedGroup, transportSession)
	}
	return influencerPlannerChatResult{
		Text:         exchange.Text,
		Model:        exchange.Model,
		Group:        exchange.Group,
		Transport:    exchange.Transport,
		ChannelID:    exchange.ChannelID,
		RequestID:    exchange.RequestID,
		Usage:        exchange.Usage,
		FinishReason: exchange.FinishReason,
		Outcome:      exchange.Outcome,
	}, err
}

type influencerPlannerNativeReplyBody struct {
	Text         string
	FinishReason string
	ResponseID   string
	Usage        json.RawMessage
}

// influencerPlannerNativeReply reads the answer text and delivery evidence of
// the first candidate. Thinking parts are excluded so the planner only reads the
// final answer.
func influencerPlannerNativeReply(raw []byte) influencerPlannerNativeReplyBody {
	var reply struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text    string `json:"text"`
					Thought bool   `json:"thought"`
				} `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
		ResponseID    string          `json:"responseId"`
		UsageMetadata json.RawMessage `json:"usageMetadata"`
	}
	var result influencerPlannerNativeReplyBody
	if common.Unmarshal(raw, &reply) != nil || len(reply.Candidates) == 0 {
		return result
	}
	result.ResponseID = reply.ResponseID
	result.FinishReason = reply.Candidates[0].FinishReason
	if len(reply.UsageMetadata) != 0 && string(reply.UsageMetadata) != "null" {
		result.Usage = reply.UsageMetadata
	}
	var text strings.Builder
	for _, part := range reply.Candidates[0].Content.Parts {
		if part.Thought {
			continue
		}
		text.WriteString(part.Text)
	}
	result.Text = strings.TrimSpace(text.String())
	return result
}

// influencerMotionNativeParts translates the planner's neutral blocks into
// native Gemini parts. Callers keep building text, the clip and labelled images;
// only the wire shape differs from a chat completion.
func influencerMotionNativeParts(content []map[string]any) ([]map[string]any, error) {
	parts := make([]map[string]any, 0, len(content))
	for _, block := range content {
		switch block["type"] {
		case "text":
			text, _ := block["text"].(string)
			parts = append(parts, map[string]any{"text": text})
		case "file":
			file, _ := block["file"].(map[string]any)
			raw, _ := file["file_data"].(string)
			part, err := influencerMotionInlinePart(raw)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		case "image_url":
			image, _ := block["image_url"].(map[string]any)
			raw, _ := image["url"].(string)
			part, err := influencerMotionInlinePart(raw)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		case "file_uri":
			uri, _ := block["file_uri"].(string)
			mimeType, _ := block["mime_type"].(string)
			part, err := influencerMotionFileDataPart(uri, mimeType)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		default:
			return nil, errors.New("planner content block is unsupported")
		}
	}
	if len(parts) == 0 {
		return nil, errors.New("planner content is empty")
	}
	return parts, nil
}

func influencerMotionFileDataPart(uri, mimeType string) (map[string]any, error) {
	trimmedURI := strings.TrimSpace(uri)
	parsed, err := url.Parse(trimmedURI)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" || parsed.User != nil {
		return nil, errors.New("planner file_uri must be an https URL")
	}
	baseMIME, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(mimeType)), ";")
	baseMIME = strings.TrimSpace(baseMIME)
	if !strings.HasPrefix(baseMIME, "video/") && !strings.HasPrefix(baseMIME, "image/") {
		return nil, errors.New("planner file_uri mime_type is unsupported")
	}
	return map[string]any{
		"fileData": map[string]any{
			"mimeType": baseMIME,
			"fileUri":  trimmedURI,
		},
	}, nil
}

// influencerMotionInlinePart turns one inline data URL into a native inlineData
// part. Only image and video payloads reach the planner.
func influencerMotionInlinePart(raw string) (map[string]any, error) {
	const prefix = "data:"
	if !strings.HasPrefix(raw, prefix) {
		return nil, errors.New("planner media is not inline")
	}
	header, data, found := strings.Cut(raw[len(prefix):], ",")
	if !found || !strings.HasSuffix(header, ";base64") {
		return nil, errors.New("planner media is not base64 encoded")
	}
	mimeType := strings.TrimSuffix(header, ";base64")
	if !strings.HasPrefix(mimeType, "image/") && !strings.HasPrefix(mimeType, "video/") {
		return nil, errors.New("planner media type is unsupported")
	}
	return map[string]any{"inlineData": map[string]any{"mimeType": mimeType, "data": data}}, nil
}

func containsMotionRoleAnchor(s string) bool {
	return strings.Contains(s, "@图片") || strings.Contains(s, "第0帧") || strings.Contains(s, "第 0 帧")
}

// replaceInfluencerMotionDriverRoleSection swaps the @视频1 driver wording inside
// 【素材分工】 while retaining reference-image boundary and anti-collage clauses
// (@图片K / 第0帧 / 第 0 帧) emitted by the planner. Splitting on the earliest of
// "\n\n" and "\n【" avoids swallowing the next heading when no blank line separates sections.
func replaceInfluencerMotionDriverRoleSection(cleaned, driverCue string) string {
	rest, found := strings.CutPrefix(cleaned, "【素材分工】")
	if !found {
		return driverCue + "\n\n" + cleaned
	}
	driverCueBody := strings.TrimPrefix(driverCue, "【素材分工】\n")
	breakIdx := strings.Index(rest, "\n\n")
	nextHeaderIdx := strings.Index(rest, "\n【")
	var roleBody, suffix string
	switch {
	case breakIdx >= 0 && (nextHeaderIdx < 0 || breakIdx < nextHeaderIdx):
		roleBody = rest[:breakIdx]
		suffix = "\n\n" + rest[breakIdx+len("\n\n"):]
	case nextHeaderIdx >= 0:
		roleBody = rest[:nextHeaderIdx]
		suffix = "\n\n【" + rest[nextHeaderIdx+len("\n【"):]
	default:
		roleBody = rest
		suffix = ""
	}
	if preserved := extractPreservedMotionRoleClauses(roleBody, driverCueBody); preserved != "" {
		return driverCue + "\n" + preserved + suffix
	}
	return driverCue + suffix
}

// extractPreservedMotionRoleClauses keeps image-role and frame-0 anti-collage
// clauses while dropping @视频1 driver-only text and any already-applied driver cue
// so repeated pose/mannequin adaptation stays idempotent.
func extractPreservedMotionRoleClauses(sectionBody, driverCueBody string) string {
	body := strings.TrimLeft(sectionBody, "\n")
	if stripped, hasCue := strings.CutPrefix(body, driverCueBody); hasCue {
		body = stripped
	}
	var kept []string
	for line := range strings.SplitSeq(body, "\n") {
		remaining := strings.TrimSpace(line)
		for remaining != "" {
			part, tail, hasPeriod := strings.Cut(remaining, "。")
			remaining = strings.TrimSpace(tail)
			s := strings.TrimSpace(part)
			if s == "" {
				continue
			}
			end := ""
			if hasPeriod {
				end = "。"
			}
			if !strings.Contains(s, "@视频1") {
				if containsMotionRoleAnchor(s) {
					kept = append(kept, s+end)
				}
				continue
			}
			var sentenceKept []string
			for semiClause := range strings.SplitSeq(s, "；") {
				c := strings.TrimSpace(semiClause)
				if c == "" {
					continue
				}
				if !strings.Contains(c, "@视频1") {
					if containsMotionRoleAnchor(c) {
						sentenceKept = append(sentenceKept, c)
					}
					continue
				}
				inImage := false
				var subKept []string
				for commaClause := range strings.SplitSeq(c, "，") {
					sc := strings.TrimSpace(commaClause)
					if sc == "" {
						continue
					}
					switch {
					case strings.Contains(sc, "@视频1"):
						inImage = false
					case containsMotionRoleAnchor(sc):
						inImage = true
						subKept = append(subKept, sc)
					case inImage:
						subKept = append(subKept, sc)
					}
				}
				if len(subKept) > 0 {
					sentenceKept = append(sentenceKept, strings.Join(subKept, "，"))
				}
			}
			if len(sentenceKept) > 0 {
				kept = append(kept, strings.Join(sentenceKept, "；")+end)
			}
		}
	}
	return strings.Join(kept, "\n")
}

// AdaptInfluencerMotionPromptForPoseDriver rewrites depth-driver wording when the
// motion sidecar selected the black-background OpenPose skeleton driver for a tight
// close-up shot so the video model ignores skeleton visuals and locks facial shape
// strictly to the target identity reference images.
func AdaptInfluencerMotionPromptForPoseDriver(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return ""
	}
	const poseCue = "【素材分工】\n@视频1为纯黑底彩色骨骼动作参考视频（仅含关节与肢体轨迹，不含人脸、下颌或发型轮廓），严格跟随其动作、手势与景别运镜；人物脸型、下颌轮廓、五官与发型严格锁定@图片1与其余人物参考图。成片为真实实拍画面，严禁出现骨骼线条或纯黑驱动背景。"
	cleaned := strings.ReplaceAll(trimmed, "灰度深度图白模轮廓或驱动黑底", "彩色骨骼线条或纯黑驱动背景")
	cleaned = strings.ReplaceAll(cleaned, "灰度深度视频", "彩色骨骼动作参考视频")
	cleaned = strings.ReplaceAll(cleaned, "灰度深度", "骨骼动作")
	cleaned = strings.ReplaceAll(cleaned, "深度运动交换模式", "骨骼动作驱动模式")
	cleaned = strings.ReplaceAll(cleaned, "深度视频", "骨骼动作参考视频")
	cleaned = strings.ReplaceAll(cleaned, "深度轮廓", "动作参考轮廓")
	cleaned = strings.ReplaceAll(cleaned, "深度图", "骨骼动作参考图")
	return replaceInfluencerMotionDriverRoleSection(cleaned, poseCue)
}

// AdaptInfluencerMotionPromptForMannequinDriver rewrites depth-driver wording when
// the motion sidecar selected a matte-white mannequin driver so the video model
// ignores the solid-color driver backdrop and plaster surface while locking face
// shape, skin tone, and default hairstyle strictly to the identity reference images.
func AdaptInfluencerMotionPromptForMannequinDriver(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return ""
	}
	const mannequinCue = "【素材分工】\n@视频1为纯色背景下的哑光纯白人偶动作驱动视频（仅提供三维躯干、头部朝向、手势与肢体轨迹及景别运镜，不含人脸五官、肤色或发型细节），严格跟随其动作节拍、转身方向、手势与取景运镜；人物脸型、下颌轮廓、五官、自然肤质与默认发型严格锁定@图片1与其余人物参考图。成片为真实实拍画面，严禁出现纯白石膏人偶质感或纯色驱动背景。"
	cleaned := strings.ReplaceAll(trimmed, "灰度深度图白模轮廓或驱动黑底", "纯白石膏人偶轮廓或纯色驱动背景")
	cleaned = strings.ReplaceAll(cleaned, "灰度深度视频", "纯白人偶动作参考视频")
	cleaned = strings.ReplaceAll(cleaned, "灰度深度", "白模动作")
	cleaned = strings.ReplaceAll(cleaned, "深度运动交换模式", "白模动作驱动模式")
	cleaned = strings.ReplaceAll(cleaned, "深度视频", "白模动作参考视频")
	cleaned = strings.ReplaceAll(cleaned, "深度轮廓", "动作参考轮廓")
	cleaned = strings.ReplaceAll(cleaned, "深度图", "白模动作参考图")
	return replaceInfluencerMotionDriverRoleSection(cleaned, mannequinCue)
}

// AdaptInfluencerMotionPromptForStyleVideo augments a planned five-section motion
// prompt when the sidecar also supplies a face-desensitized color style-reference
// clip as @视频2, locking optical style/lighting/transitions while forbidding blur
// patches or letterbox bleed. Returns (prompt, false) when input is blank or
// appending would exceed the 6000-rune prompt guard so callers drop @视频2.
func AdaptInfluencerMotionPromptForStyleVideo(prompt, driverMode string) (string, bool) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return "", false
	}
	_ = driverMode
	const (
		roleAddition  = "@视频2为人脸已柔焦脱敏的彩色光影、风格与转场参考视频，用于整体锁定原片的影像载体、曝光倾向、高光晕染、色温偏色、成像质感与颗粒特征、场景光影推进与转场节奏；成片人物面部须保持清晰自然并贴合镜头光学质感，严禁出现人工模糊块、马赛克或涂抹痕迹，人物五官、脸型骨相与默认发型严格锁定@图片1与其余人物参考图。"
		sceneAddition = "整体影像载体、曝光倾向、高光晕染、色温偏色、镜头光学质感与光影转场氛围同步严格参考@视频2，并与@图片1人物面部及发丝自然融合。"
		lockAddition  = "仅参考@视频2的光学曝光、色调、高光晕染与场景光影转场，严禁出现人工面部模糊块、马赛克或带入@视频2上下黑边。"
	)
	insertBefore := func(src, anchor, addition string) string {
		if strings.Contains(src, addition) {
			return src
		}
		if idx := strings.Index(src, anchor); idx >= 0 {
			prefix := strings.TrimRight(src[:idx], "\n")
			suffix := src[idx:]
			return prefix + "\n" + addition + "\n\n" + suffix
		}
		return src
	}
	out := insertBefore(trimmed, "【主体与服饰】", roleAddition)
	out = insertBefore(out, "【首帧与动作时间轴】", sceneAddition)
	if !strings.Contains(out, lockAddition) {
		out = strings.TrimRight(out, "\n") + "\n" + lockAddition
	}
	if len([]rune(out)) > 6000 {
		return trimmed, false
	}
	return out, true
}
