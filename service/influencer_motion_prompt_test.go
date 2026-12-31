package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const plannedPrompt = "【素材分工】视频1只继承动作。\n【主体】主体与图片1一致，身穿衬衫，全身不佩戴墨镜。\n【场景】客厅。\n【锁定项】无字幕。"

func TestGuardInfluencerMotionPromptRemovesNamedNegation(t *testing.T) {
	cleaned, removed, err := GuardInfluencerMotionPrompt(plannedPrompt)
	require.NoError(t, err)
	assert.True(t, removed)
	assert.NotContains(t, cleaned, "墨镜")
	assert.Contains(t, cleaned, "身穿衬衫。")
}

func TestGuardInfluencerMotionPromptRejectsEditWordsAndSectionOrder(t *testing.T) {
	for name, prompt := range map[string]string{
		"edit wording":         "【主体】主体。【场景】把座椅换成红色。",
		"scene before subject": "【场景】客厅。【主体】主体。",
		"missing subject":      "【场景】客厅。",
		"empty":                "  ",
	} {
		_, _, err := GuardInfluencerMotionPrompt(prompt)
		assert.Error(t, err, name)
	}
}

func TestGuardInfluencerMotionPromptNamesMatchedEditWord(t *testing.T) {
	_, _, err := GuardInfluencerMotionPrompt("【主体】主体。【场景】把座椅换成红色。")
	require.Error(t, err)
	assert.Contains(t, err.Error(), `"换成"`)
}

// influencerMotionRewriteSystem mandates sentences the model must copy into
// final_prompt. A mandated sentence that itself contains a banned edit word
// makes every plan fail the guard, so the two contracts must stay disjoint.
func TestRewriteSystemPromptMandatesAvoidEditWords(t *testing.T) {
	var mandates []string
	for _, line := range strings.Split(influencerMotionRewriteSystem, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		start := strings.Index(line, "写“")
		if start < 0 {
			continue
		}
		rest := line[start+len("写“"):]
		end := strings.Index(rest, "”")
		if end < 0 {
			continue
		}
		mandates = append(mandates, rest[:end])
	}
	require.NotEmpty(t, mandates)

	foundSound := false
	for _, sentence := range mandates {
		if strings.Contains(sentence, "保留视频1原音") {
			foundSound = true
		}
		for _, word := range influencerMotionEditWords {
			assert.NotContains(t, sentence, word, "mandated sentence %q uses banned edit word %q", sentence, word)
		}
		content := "【主体】主体与图片1一致。\n【场景】客厅。\n【声音】" + sentence
		_, _, err := GuardInfluencerMotionPrompt(content)
		assert.NoError(t, err, "the guard must accept mandated sentence %q", sentence)
	}
	assert.True(t, foundSound, "the sound mandate must stay in the rewrite system prompt")
}

func TestSystemPromptsStayGeneric(t *testing.T) {
	// Reusable rules must not carry nouns from any single test clip.
	for _, noun := range []string{"尖鞋", "尖发", "飞机", "机舱", "座椅", "舷窗", "墨镜", "灯泡", "仓库", "凉鞋", "长颈"} {
		assert.NotContains(t, influencerMotionReverseSystem, noun)
		assert.NotContains(t, influencerMotionRewriteSystem, noun)
	}
	assert.Contains(t, influencerMotionReverseSystem, "reference_styling")
	assert.NotContains(t, influencerMotionReverseSystem, "hairstyle 字符串")
	assert.NotContains(t, influencerMotionReverseSystem, "makeup 对象")
	assert.NotContains(t, influencerMotionReverseSystem, "jewelry 数组")
	assert.Contains(t, influencerMotionRewriteSystem, "人像图是主体身份与默认发型的唯一来源")
	assert.Contains(t, influencerMotionRewriteSystem, "绝不从原参考视频借用人脸骨相、五官身份、发型或无关饰品")
	assert.Contains(t, influencerMotionRewriteSystem, "参考原视频本身")
	assert.Contains(t, influencerMotionRewriteSystem, "保留视频1原音")
}

func stubMotionMedia(t *testing.T) {
	t.Helper()
	previous := influencerMotionFetchMedia
	t.Cleanup(func() { influencerMotionFetchMedia = previous })
	influencerMotionFetchMedia = func(_ context.Context, url string, _ int64) ([]byte, error) {
		if strings.HasSuffix(url, ".mp4") {
			return []byte("video-bytes"), nil
		}
		return []byte("\x89PNG\r\n\x1a\nimage"), nil
	}
}

func TestPlanInfluencerMotionPromptSendsVideoUserIntentAndLabels(t *testing.T) {
	stubMotionMedia(t)
	previous := InfluencerMotionChat
	t.Cleanup(func() { InfluencerMotionChat = previous })
	var rewriteText string
	InfluencerMotionChat = func(_ context.Context, system string, content []map[string]any, _ func(string) error, _ *influencerMotionPlanSession) (string, error) {
		if system == influencerMotionReverseSystem {
			require.Equal(t, "file", content[1]["type"], "the reference clip is sent inline as a file part")
			return "```json\n{\"timeline\":[{\"t\":\"开场\"}]}\n```", nil
		}
		var text strings.Builder
		for _, part := range content {
			if s, ok := part["text"].(string); ok {
				text.WriteString(s)
			}
		}
		rewriteText = text.String()
		return `{"final_prompt":"` + strings.ReplaceAll(plannedPrompt, "\n", `\n`) + `"}`, nil
	}
	plan, err := PlanInfluencerMotionPrompt(context.Background(), InfluencerMotionPlanInput{
		VideoURL:    "https://files.example/a.mp4",
		DurationSec: 4,
		ImageURLs:   []string{"https://files.example/face.png", "https://files.example/sofa.png"},
		ImageTags:   []string{"", "场景"},
		UserPrompt:  "沙发改成复古绿丝绒",
	})
	require.NoError(t, err)
	assert.Contains(t, rewriteText, "用户要求：沙发改成复古绿丝绒")
	assert.Contains(t, rewriteText, "图片1（标签：角色）")
	assert.Contains(t, rewriteText, "图片2（标签：场景）")
	assert.True(t, plan.NegationRemoved)
	assert.NotContains(t, plan.Prompt, "墨镜")
}

func TestPlanInfluencerMotionPromptFailsWithoutUsableBreakdown(t *testing.T) {
	stubMotionMedia(t)
	previous := InfluencerMotionChat
	t.Cleanup(func() { InfluencerMotionChat = previous })
	InfluencerMotionChat = func(context.Context, string, []map[string]any, func(string) error, *influencerMotionPlanSession) (string, error) {
		return "not json", nil
	}
	_, err := PlanInfluencerMotionPrompt(context.Background(), InfluencerMotionPlanInput{VideoURL: "https://files.example/a.mp4", ImageURLs: []string{"https://files.example/b.png"}})
	assert.Error(t, err)
}

func TestPlanInfluencerMotionPromptFailsWhenPlannerFails(t *testing.T) {
	stubMotionMedia(t)
	previous := InfluencerMotionChat
	t.Cleanup(func() { InfluencerMotionChat = previous })
	InfluencerMotionChat = func(context.Context, string, []map[string]any, func(string) error, *influencerMotionPlanSession) (string, error) {
		return "", errors.New("upstream down")
	}
	_, err := PlanInfluencerMotionPrompt(context.Background(), InfluencerMotionPlanInput{VideoURL: "https://files.example/a.mp4", ImageURLs: []string{"https://files.example/b.png"}})
	assert.Error(t, err)
}

func TestPlanInfluencerMotionPromptRefusesNonHTTPSBeforeModelCall(t *testing.T) {
	previous := InfluencerMotionChat
	t.Cleanup(func() { InfluencerMotionChat = previous })
	InfluencerMotionChat = func(context.Context, string, []map[string]any, func(string) error, *influencerMotionPlanSession) (string, error) {
		t.Fatal("no model call for invalid input")
		return "", nil
	}
	_, err := PlanInfluencerMotionPrompt(context.Background(), InfluencerMotionPlanInput{VideoURL: "http://files.example/a.mp4", ImageURLs: []string{"https://files.example/b.png"}})
	assert.Error(t, err)
}

const plannedDepthPrompt = "【素材分工】\n参考@图片1、@图片2与@视频1。\n【主体与服饰】\n主体参考@图片1，禁止分屏拼图第0帧起直接单画幅出镜。\n【场景与光线】\n场景锁定@图片2。\n【首帧与动作时间轴】\n开场与全片动作起止时机、手势卡点节拍与取景距离变化完全同步@视频1。\n【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"

func TestGuardInfluencerMotionDepthPrompt(t *testing.T) {
	cases := []struct {
		name    string
		prompt  string
		wantErr string
	}{
		{name: "valid five sections", prompt: plannedDepthPrompt},
		{name: "empty", prompt: "   ", wantErr: "empty or too long"},
		{name: "banned edit word", prompt: strings.ReplaceAll(plannedDepthPrompt, "参考@图片1", "换成@图片1"), wantErr: `"换成"`},
		{name: "missing section", prompt: "【素材分工】x【主体与服饰】y【场景与光线】z【首帧与动作时间轴】w", wantErr: "missing or out of order"},
		{name: "out of order", prompt: "【主体与服饰】y【素材分工】x【场景与光线】z【首帧与动作时间轴】w【画质、声音与锁定项】k", wantErr: "missing or out of order"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := GuardInfluencerMotionDepthPrompt(tc.prompt)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, plannedDepthPrompt, got)
		})
	}
}

func TestDepthJointSystemPromptStaysGenericAndAvoidsEditWords(t *testing.T) {
	for _, noun := range []string{
		"尖鞋", "尖发", "飞机", "机舱", "座椅", "舷窗", "墨镜", "灯泡", "仓库", "凉鞋", "长颈", "深炭灰", "暖金",
		"指尖划镜", "满屏横扫", "满屏遮镜", "烟熏眼妆", "冷白提亮", "长披发", "原生面容状态", "化妆刷", "粉盒",
		"0.0-7.5s", "撞色蕾丝波浪花边镶边", "几何菱格或细格纹提花", "撞色拉链边", "粗棒针麻花编织", "双层针织叠穿",
		"柔光釉面瓷砖", "浅色水磨石", "法式石膏线浅奶油墙面", "奶油白、燕麦杏", "松石深绿", "勃艮第酒红",
		"深可可棕", "海军深蓝", "浅米光泽缎带", "珍珠白", "亮银", "浅金", "灰色水泥墙配深色竖格木饰面",
		"灰蓝低饱和色系", "微水泥", "樱桃木护墙板", "复古咖啡角", "现代画廊白墙",
	} {
		assert.NotContains(t, influencerMotionDepthJointSystem, noun)
		assert.NotContains(t, influencerMotionModerationRewriteSystem, noun)
	}
	assert.LessOrEqual(t, len([]rune(influencerMotionDepthJointSystem)), 4500, "base depth prompt must stay compact")
	assert.NotContains(t, influencerMotionDepthJointSystem, "人脸标准卡与素衣全身卡")
	assert.NotContains(t, influencerMotionDepthJointSystem, "单槽隔离")
	assert.NotContains(t, influencerMotionDepthJointSystem, "严格锁定@图片K")
	assert.NotContains(t, influencerMotionDepthJointSystem, "本阶段仅输出纯画面，全程保持完全静音")
	assert.NotContains(t, influencerMotionDepthJointSystem, "灰度深度图白模轮廓或驱动黑底")
	assert.NotContains(t, influencerMotionDepthJointSystem, "以上文字仅作动作对照")
	assert.Contains(t, influencerMotionDepthJointSystem, "客观可拍微表情物理锚点")
	assert.Contains(t, influencerMotionDepthJointSystem, "本阶段仅规划纯画面")
	assert.Contains(t, influencerMotionDepthJointSystem, "由系统自动补齐")
	assert.NotContains(t, influencerMotionDepthJointSystem, "·")
	assert.NotEmpty(t, strings.TrimSpace(influencerMotionModerationRewriteSystem))

	// Lock the 5 mandatory final_prompt headings in exact order inside Section 三.
	sec3Start := strings.Index(influencerMotionDepthJointSystem, "三、硬规范")
	require.GreaterOrEqual(t, sec3Start, 0)
	sec3Body := influencerMotionDepthJointSystem[sec3Start:]
	prev := -1
	for _, heading := range influencerMotionDepthSections {
		idx := strings.Index(sec3Body, heading)
		require.Greater(t, idx, prev, heading)
		prev = idx
	}

	// Ensure zero banned edit trigger words leak outside the rule line that enumerates them.
	for line := range strings.SplitSeq(influencerMotionDepthJointSystem, "\n") {
		if strings.Contains(line, "严禁编辑触发词：") {
			continue
		}
		for _, word := range influencerMotionEditWords {
			assert.NotContains(t, line, word, line)
		}
	}

	for _, clause := range []string{
		"如实反推",
		"严禁擅自跨冷暖改色",
		"不被阴影吞没",
		"手持小物件与器具承载物",
		"outfit_breakdown",
		"visual_style",
		"is_collage",
		"has_ui_overlay",
		"画面左侧 / 画面右侧",
		"轻抿浅笑",
		"保持素净留白",
	} {
		assert.Contains(t, influencerMotionDepthJointSystem, clause)
		assert.False(t, ScreenInfluencerMotionModeration(clause).HighRisk, clause)
	}
	assert.NotContains(t, influencerMotionDepthJointSystem, "element_redesign_plan")
	assert.NotContains(t, influencerMotionDepthJointSystem, "保魂换皮")
	assert.Contains(t, influencerMotionDepthModuleSlotRef, "妆容")

	for _, module := range []string{
		influencerMotionDepthModuleAnchor,
		influencerMotionDepthModuleMultiID,
		influencerMotionDepthModuleSlotRef,
		influencerMotionDepthModuleStyleRef,
		influencerMotionDepthModuleUserText,
	} {
		assert.NotContains(t, module, "·")
		assert.False(t, ScreenInfluencerMotionModeration(module).HighRisk, module)
		for _, word := range influencerMotionEditWords {
			assert.NotContains(t, module, word, module)
		}
	}

	for _, mandate := range []string{
		influencerMotionDepthTimelineOpenMandate,
		influencerMotionDepthTimelineCloseMandate,
		influencerMotionDepthSilentMandate,
		influencerMotionDepthDriverLockMandate,
	} {
		assert.NotContains(t, mandate, "·")
		assert.False(t, ScreenInfluencerMotionModeration(mandate).HighRisk, mandate)
		for _, word := range influencerMotionEditWords {
			assert.NotContains(t, mandate, word, mandate)
		}
	}

	for _, removedV3Noise := range []string{
		"Seedance 2.5",
		"轻度微调配色",
		"翻新色彩",
		"全程清晰自然实拍质感",
		`"breakdown":`,
		`"meta":`,
		`"risks":`,
		"reference_makeup",
		"facial_makeup",
		"apply_to_final_prompt",
		"applied_to_prompt",
		"默认直接基于原参考视频解析出的面部化妆",
		"不带入@图片1原有妆容风格",
		"写清 3 至 5 个稳定特征",
		"妆容与饰品默认遵循@视频1原参考视频解析结果",
	} {
		assert.NotContains(t, influencerMotionDepthJointSystem, removedV3Noise)
	}
	for _, removedReverse := range []string{
		"makeup 对象",
		"blush_contour",
		"jewelry 数组",
		"reference_styling.jewelry",
		"reference_styling.makeup",
	} {
		assert.NotContains(t, influencerMotionReverseSystem, removedReverse)
	}
	for _, clipSpecific := range []string{"深炭灰", "暖金", "指尖划镜", "满屏横扫", "满屏遮镜", "烟熏眼妆", "冷白提亮", "长披发", "原生面容状态"} {
		assert.NotContains(t, influencerMotionRewriteSystem, clipSpecific)
		assert.NotContains(t, influencerMotionReverseSystem, clipSpecific)
	}
	assert.Contains(t, influencerMotionReverseSystem, "makeup_style")
	assert.Contains(t, influencerMotionReverseSystem, "transitions")
	assert.Contains(t, influencerMotionReverseSystem, "具体主色、袖长领型")
	assert.Contains(t, influencerMotionReverseSystem, "宁缺毋滥")
	assert.Contains(t, influencerMotionReverseSystem, "手持交互道具")
	rewriteAdaptationClauses := []string{
		"用户提示词 > 用户参考图（角色/服饰/发型/配饰/场景/道具/风格各司其职） > 视频1（动作、节拍、空间、原音） > 原参考视频视觉元素轻度微调与拆解补全。",
		"人像图是主体身份与默认发型的唯一来源（锁定面部五官、骨相、自然肤质与身高体型比例；在无独立发型参考图且用户文字未指定新发型时，完整保留人像图的发型轮廓、长度、披发或扎发结构、分缝、刘海、层次卷度、发色与发质），优先级高于视频1中的人物脸型骨相、身份与发型；不带入人像图原有衣物与纯色棚拍背景（除非用户明确指定）。",
		"未指定自定义妆容或未禁止原视频妆容时，默认将视频1的妆容风格与变妆节奏自然融合在人像图五官骨相之上；未指定独立配饰图或用户要求时遵循宁缺毋滥，不强加原参考视频的饰品。",
		"文字描述遵循宁缺毋滥，不强行堆砌泛化容貌形容词，不复制原参考视频人物的脸型骨相或五官身份",
		"服装与鞋履（无独立服装图且用户未指定时）依据拆解中的 `reference_styling` 基于原参考视频做轻度微调",
		"且必须显式写明具体服装主色与款型",
		"画面中的原主体身份、脸型骨相、五官身份、发型与无关饰品不进入成片",
		"妆容与转场效果（除非用户文字明确更改或禁止）依据拆解中的 `reference_styling.makeup_style` 与 `reference_styling.transitions` 默认忠实还原并自然融合于人像图之上",
		"保持与原参考视频相近的色系、冷暖基调、开场暗/亮背景明暗与布光方向",
		"视频1仅用于动作节拍与运镜；主体面部五官、骨相、自然肤质、身高体型比例与（未另行指定发型时的）发型严格锁定人像图，不带入人像图原有衣物穿搭、饰品与纯色背景；用户另有指定时以用户为准",
	}
	for _, clause := range rewriteAdaptationClauses {
		assert.Contains(t, influencerMotionRewriteSystem, clause)
		assert.False(t, ScreenInfluencerMotionModeration(clause).HighRisk, clause)
		for _, word := range influencerMotionEditWords {
			assert.NotContains(t, clause, word)
		}
	}
	const rewriteLockMandate = "视频1仅用于动作节拍与运镜；主体面部五官、骨相、自然肤质、身高体型比例与（未另行指定发型时的）发型严格锁定人像图，不带入人像图原有衣物穿搭、饰品与纯色背景；用户另有指定时以用户为准；画面中没有主体的复制品；全程没有字幕、文字叠层、贴纸、Logo、水印。"
	assert.Contains(t, influencerMotionRewriteSystem, rewriteLockMandate)
	lockPrompt := "【主体】主体与人像图一致。\n【场景】客厅。\n【锁定项】" + rewriteLockMandate
	cleanedLockPrompt, removedLock, err := GuardInfluencerMotionPrompt(lockPrompt)
	require.NoError(t, err)
	assert.False(t, removedLock, "mandated rewrite lock clause must not be altered by negation guard")
	assert.Equal(t, lockPrompt, cleanedLockPrompt)
	for _, removedRewrite := range []string{
		"reference_styling.jewelry",
		"不带入人像图原有妆容风格",
		"两到三个稳定特征",
		"妆容与饰品默认遵循原参考视频解析结果",
		"无关饰品影响",
		"针对原主体脸部或发型的禁止项",
		"画面中的原主体身份、脸型五官、面部妆容、发型与无关饰品不进入成片",
	} {
		assert.NotContains(t, influencerMotionRewriteSystem, removedRewrite)
	}
	for _, removed := range []string{
		"基于原参考视频的发型结构与律动轮廓（披发、扎发、层次卷度或刘海形态）做轻度微调",
		"服装、鞋履、发型与配饰依据拆解中的 `reference_styling` 基于原参考视频做轻度微调",
	} {
		assert.NotContains(t, influencerMotionDepthJointSystem, removed)
		assert.NotContains(t, influencerMotionRewriteSystem, removed)
	}
	const moderationExample = "参考图原有穿搭、纯色背景与展示底座"
	assert.Contains(t, influencerMotionModerationRewriteSystem, moderationExample)
	assert.False(t, ScreenInfluencerMotionModeration(moderationExample).HighRisk)
	for _, word := range influencerMotionEditWords {
		assert.NotContains(t, moderationExample, word)
	}
	for _, legacy := range []string{"主体外形与人像图一致", "人像图（主体形象）", "严禁沿用原参考视频", "下装补全", "与纯色背景与展示底座"} {
		assert.NotContains(t, influencerMotionDepthJointSystem, legacy)
		assert.NotContains(t, influencerMotionRewriteSystem, legacy)
		assert.NotContains(t, influencerMotionModerationRewriteSystem, legacy)
	}
	const addedRewriteClause = "排除任意参考图（含纯白棚拍主体图、人脸标准卡、素衣全身卡及服饰发型参考图）的纯色棚拍背景或展示底座时，统一写“不带入图片N的纯色背景与展示底座”，严禁将主体图的纯白底色保留为视频场景背景。"
	assert.Contains(t, influencerMotionRewriteSystem, addedRewriteClause)
	assert.False(t, ScreenInfluencerMotionModeration(addedRewriteClause).HighRisk)
	for _, word := range influencerMotionEditWords {
		assert.NotContains(t, addedRewriteClause, word)
		assert.NotContains(t, influencerMotionDepthSilentMandate, word)
	}
}

func TestBuildInfluencerMotionDepthSystemPromptModulesAndCacheKey(t *testing.T) {
	t.Setenv(influencerMotionPlanCacheEnabledEnv, "true")

	defaultIn := InfluencerMotionPlanInput{
		UserID:      1,
		DurationSec: 9,
		ImageURLs:   []string{"https://files.example/char.png"},
		ImageTags:   []string{"角色"},
	}
	defaultSys := BuildInfluencerMotionDepthSystemPrompt(defaultIn)
	assert.Equal(t, strings.TrimSpace(influencerMotionDepthJointSystem), defaultSys)
	assert.NotContains(t, defaultSys, influencerMotionDepthAddendumHeader)
	assert.NotContains(t, defaultSys, influencerMotionDepthModuleAnchor)
	assert.NotContains(t, defaultSys, influencerMotionDepthModuleMultiID)
	assert.NotContains(t, defaultSys, influencerMotionDepthModuleSlotRef)
	assert.NotContains(t, defaultSys, influencerMotionDepthModuleStyleRef)
	assert.NotContains(t, defaultSys, influencerMotionDepthModuleUserText)

	cases := []struct {
		name string
		in   InfluencerMotionPlanInput
		want []string
		drop []string
	}{
		{
			name: "styled anchor tag",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png"}, ImageTags: []string{"定妆锚点"}},
			want: []string{influencerMotionDepthAddendumHeader, influencerMotionDepthModuleAnchor},
			drop: []string{influencerMotionDepthModuleMultiID, influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "multi identity only",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "角色半身"}},
			want: []string{influencerMotionDepthModuleMultiID},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "slot ref plus user text",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "服装参考"}, UserPrompt: "服装参考 @图片2"},
			want: []string{influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleUserText},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleStyleRef},
		},
		{
			name: "style ref image",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "风格参考"}},
			want: []string{influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleUserText},
		},
		{
			name: "unlabeled secondary image enables multi-id slot and style safely",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}},
			want: []string{influencerMotionDepthModuleMultiID, influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleUserText},
		},
		{
			name: "user prompt mentioning first frame anchor phrase adds anchor and user text",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png"}, ImageTags: []string{"角色"}, UserPrompt: "按首帧画面保持穿搭"},
			want: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleUserText},
			drop: []string{influencerMotionDepthModuleMultiID, influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef},
		},
		{
			name: "ordinary first frame motion wording does not falsely trigger anchor module",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png"}, ImageTags: []string{"角色"}, UserPrompt: "首帧直接微笑看向镜头"},
			want: []string{influencerMotionDepthModuleUserText},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef},
		},
		{
			name: "multi-image styled_anchor does not trigger style exclusion or multi-id",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"styled_anchor", "道具参考"}},
			want: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleSlotRef},
			drop: []string{influencerMotionDepthModuleMultiID, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "multi-image fullbody styled_anchor does not trigger multi-id or style exclusion",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "全身定妆锚点"}},
			want: []string{influencerMotionDepthModuleAnchor},
			drop: []string{influencerMotionDepthModuleMultiID, influencerMotionDepthModuleSlotRef, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "outfit front view tag triggers slot ref instead of multi-id",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "服装正面"}},
			want: []string{influencerMotionDepthModuleSlotRef},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "fullbody outfit tag triggers slot ref instead of multi-id",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "全身穿搭"}},
			want: []string{influencerMotionDepthModuleSlotRef},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "makeup front view tag triggers slot ref instead of multi-id",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, ImageTags: []string{"角色", "妆容正面"}},
			want: []string{influencerMotionDepthModuleSlotRef},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
		{
			name: "tags only input falls back to image tag count cleanly",
			in:   InfluencerMotionPlanInput{UserID: 1, ImageTags: []string{"角色", "妆容参考"}},
			want: []string{influencerMotionDepthModuleSlotRef},
			drop: []string{influencerMotionDepthModuleAnchor, influencerMotionDepthModuleMultiID, influencerMotionDepthModuleStyleRef, influencerMotionDepthModuleUserText},
		},
	}

	defaultKey := influencerMotionDepthCacheKey(defaultIn, "gemini-4-hydrogen", "sha256:same")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sys := BuildInfluencerMotionDepthSystemPrompt(tc.in)
			for _, w := range tc.want {
				assert.Contains(t, sys, w)
			}
			for _, d := range tc.drop {
				assert.NotContains(t, sys, d)
			}
			key := influencerMotionDepthCacheKey(tc.in, "gemini-4-hydrogen", "sha256:same")
			assert.NotEqual(t, defaultKey, key)
		})
	}
}

func TestFinalizeInfluencerMotionDepthPrompt(t *testing.T) {
	t.Run("injects all four fixed mandates once and stays idempotent", func(t *testing.T) {
		bare := "【素材分工】\n参考@图片1与@视频1。\n\n" +
			"【主体与服饰】\n人物锁定@图片1。\n\n" +
			"【场景与光线】\n室内柔和漫射光。\n\n" +
			"【首帧与动作时间轴】\n0.0至4.0秒，人物自然微笑抬手。\n\n" +
			"【画质、声音与锁定项】\n画面铺满全画幅无黑边白框。"
		got := FinalizeInfluencerMotionDepthPrompt(bare)
		assert.Contains(t, got, influencerMotionDepthTimelineOpenMandate)
		assert.Contains(t, got, influencerMotionDepthTimelineCloseMandate)
		assert.Contains(t, got, influencerMotionDepthSilentMandate)
		assert.Contains(t, got, influencerMotionDepthDriverLockMandate)
		assert.Equal(t, got, FinalizeInfluencerMotionDepthPrompt(got))
		assert.Equal(t, 1, strings.Count(got, influencerMotionDepthSilentMandate))
		assert.Equal(t, 1, strings.Count(got, influencerMotionDepthDriverLockMandate))

		guarded, err := GuardInfluencerMotionDepthPrompt(got)
		require.NoError(t, err)
		assert.Equal(t, got, guarded)

		pose := AdaptInfluencerMotionPromptForPoseDriver(got)
		assert.Contains(t, pose, "彩色骨骼线条或纯黑驱动背景")
		assert.Equal(t, pose, FinalizeInfluencerMotionDepthPrompt(pose))
		_, err = GuardInfluencerMotionDepthPrompt(pose)
		require.NoError(t, err)

		mannequin := AdaptInfluencerMotionPromptForMannequinDriver(got)
		assert.Contains(t, mannequin, "纯白石膏人偶轮廓或纯色驱动背景")
		assert.Equal(t, mannequin, FinalizeInfluencerMotionDepthPrompt(mannequin))
		_, err = GuardInfluencerMotionDepthPrompt(mannequin)
		require.NoError(t, err)

		styled, applied := AdaptInfluencerMotionPromptForStyleVideo(pose, MotionDriverPose)
		require.True(t, applied)
		assert.Equal(t, styled, FinalizeInfluencerMotionDepthPrompt(styled))
		_, err = GuardInfluencerMotionDepthPrompt(styled)
		require.NoError(t, err)
	})

	t.Run("missing or reordered headings pass through unchanged for guard rejection", func(t *testing.T) {
		bad := "【主体与服饰】x【场景与光线】y"
		assert.Equal(t, bad, FinalizeInfluencerMotionDepthPrompt(bad))
		_, err := GuardInfluencerMotionDepthPrompt(FinalizeInfluencerMotionDepthPrompt(bad))
		require.Error(t, err)
	})

	t.Run("empty timeline and quality bodies receive clean single mandates", func(t *testing.T) {
		emptyBodies := "【素材分工】\n参考@图片1与@视频1。\n\n" +
			"【主体与服饰】\n人物锁定@图片1。\n\n" +
			"【场景与光线】\n室内柔和漫射光。\n\n" +
			"【首帧与动作时间轴】\n\n" +
			"【画质、声音与锁定项】"
		got := FinalizeInfluencerMotionDepthPrompt(emptyBodies)
		assert.Contains(t, got, "【首帧与动作时间轴】\n"+influencerMotionDepthTimelineOpenMandate+"\n"+influencerMotionDepthTimelineCloseMandate)
		assert.Contains(t, got, "【画质、声音与锁定项】\n"+influencerMotionDepthSilentMandate+"\n"+influencerMotionDepthDriverLockMandate)
		assert.Equal(t, got, FinalizeInfluencerMotionDepthPrompt(got))
		_, err := GuardInfluencerMotionDepthPrompt(got)
		require.NoError(t, err)
	})
}

func TestPlanInfluencerMotionDepthPromptSingleTurn(t *testing.T) {
	stubMotionMedia(t)
	previous := InfluencerMotionChat
	t.Cleanup(func() { InfluencerMotionChat = previous })

	var calls int
	var seenSystem string
	var seenContent []map[string]any
	InfluencerMotionChat = func(_ context.Context, system string, content []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
		calls++
		seenSystem = system
		seenContent = content
		encodedPrompt, marshalErr := common.Marshal(plannedDepthPrompt)
		require.NoError(t, marshalErr)
		reply := "```json\n{\"final_prompt\":" + string(encodedPrompt) + "}\n```"
		if check != nil {
			require.NoError(t, check(reply))
		}
		return reply, nil
	}

	in := InfluencerMotionPlanInput{
		VideoURL:    "https://files.example/clip.mp4",
		DurationSec: 11,
		ImageURLs:   []string{"https://files.example/char.png", "https://files.example/scene.png"},
		ImageTags:   []string{"角色", "场景"},
		UserPrompt:  "保持微笑",
	}
	plan, err := PlanInfluencerMotionDepthPrompt(context.Background(), in)
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Equal(t, BuildInfluencerMotionDepthSystemPrompt(in), seenSystem)
	assert.Equal(t, FinalizeInfluencerMotionDepthPrompt(plannedDepthPrompt), plan.Prompt)

	var textBuf strings.Builder
	var fileCount, imageCount int
	for _, part := range seenContent {
		switch part["type"] {
		case "text":
			s, _ := part["text"].(string)
			textBuf.WriteString(s)
		case "file":
			fileCount++
		case "image_url":
			imageCount++
		}
	}
	assert.Equal(t, 1, fileCount)
	assert.Equal(t, 2, imageCount)
	assert.Contains(t, textBuf.String(), "@图片1（标签：角色）")
	assert.Contains(t, textBuf.String(), "@图片2（标签：场景）")
	assert.Contains(t, textBuf.String(), "用户要求：保持微笑")

	// Empty user prompt defaults to cloud rule completion while preserving all image tags.
	seenContent = nil
	_, err = PlanInfluencerMotionDepthPrompt(context.Background(), InfluencerMotionPlanInput{
		VideoURL:    "https://files.example/clip.mp4",
		DurationSec: 11,
		ImageURLs:   []string{"https://files.example/face.png", "https://files.example/fullbody.png"},
		ImageTags:   []string{"人脸标准卡", "素衣全身卡"},
		UserPrompt:  "",
	})
	require.NoError(t, err)
	textBuf.Reset()
	for _, part := range seenContent {
		if part["type"] == "text" {
			s, _ := part["text"].(string)
			textBuf.WriteString(s)
		}
	}
	assert.Contains(t, textBuf.String(), "@图片1（标签：人脸标准卡）：")
	assert.Contains(t, textBuf.String(), "@图片2（标签：素衣全身卡）：")
	assert.Contains(t, textBuf.String(), "用户要求：无（按规则补全）")
}

func TestConvertInfluencerMotionDepthVideo(t *testing.T) {
	validMP4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00}
	var mode string
	var seenAuth string
	var seenBody map[string]any

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		bodyBytes, _ := io.ReadAll(r.Body)
		seenBody = nil
		_ = common.Unmarshal(bodyBytes, &seenBody)
		switch mode {
		case "error":
			w.WriteHeader(http.StatusBadGateway)
		case "invalid_bytes":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("not-an-mp4-payload"))
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validMP4)
		}
	}))
	defer srv.Close()

	prevClient := influencerMotionDepthHTTPClient
	prevValidate := influencerMotionDepthValidateURL
	prevStore := influencerMotionDepthStore
	t.Cleanup(func() {
		influencerMotionDepthHTTPClient = prevClient
		influencerMotionDepthValidateURL = prevValidate
		influencerMotionDepthStore = prevStore
	})
	influencerMotionDepthHTTPClient = func() *http.Client { return srv.Client() }
	influencerMotionDepthValidateURL = func(string) error { return nil }

	var storedBytes []byte
	var discarded bool
	influencerMotionDepthStore = func(_ context.Context, _ int, data []byte) (string, func(), error) {
		storedBytes = append([]byte(nil), data...)
		return "https://files.example/depth-out.mp4", func() { discarded = true }, nil
	}

	t.Setenv("INFLUENCER_MOTION_DEPTH_URL", "http://insecure.example")
	assert.False(t, InfluencerMotionDepthEnabled())
	t.Setenv("INFLUENCER_MOTION_DEPTH_URL", "https://user@host.example/depth")
	assert.False(t, InfluencerMotionDepthEnabled())
	t.Setenv("INFLUENCER_MOTION_DEPTH_URL", "https://:443/depth")
	assert.False(t, InfluencerMotionDepthEnabled())

	t.Setenv("INFLUENCER_MOTION_DEPTH_URL", srv.URL)
	t.Setenv("INFLUENCER_MOTION_DEPTH_TOKEN", "depth-secret-token")
	assert.True(t, InfluencerMotionDepthEnabled())

	mode = "ok"
	outURL, cleanup, err := ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
	require.NoError(t, err)
	assert.Equal(t, "https://files.example/depth-out.mp4", outURL)
	assert.Equal(t, "Bearer depth-secret-token", seenAuth)
	assert.Equal(t, "https://files.example/in.mp4", seenBody["video_url"])
	assert.Equal(t, false, seenBody["preserve_audio"])
	assert.Equal(t, float64(576), seenBody["output_max_short_side"])
	assert.Equal(t, float64(24), seenBody["output_crf"])
	assert.Equal(t, validMP4, storedBytes)
	cleanup()
	assert.True(t, discarded)

	t.Run("default timeout and output option env overrides", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_DEPTH_TIMEOUT", "")
		_, _, timeout := influencerMotionDepthConfig()
		assert.Equal(t, 300*time.Second, timeout)

		t.Setenv("INFLUENCER_MOTION_DEPTH_TIMEOUT", "360")
		_, _, timeout = influencerMotionDepthConfig()
		assert.Equal(t, 360*time.Second, timeout)

		t.Setenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE", "")
		t.Setenv("INFLUENCER_MOTION_DEPTH_CRF", "")
		shortSide, crf := influencerMotionDepthOutputOptions()
		assert.Equal(t, 576, shortSide)
		assert.Equal(t, 24, crf)

		t.Setenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE", "0")
		t.Setenv("INFLUENCER_MOTION_DEPTH_CRF", "26")
		shortSide, crf = influencerMotionDepthOutputOptions()
		assert.Equal(t, 0, shortSide)
		assert.Equal(t, 26, crf)

		t.Setenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE", "100")
		t.Setenv("INFLUENCER_MOTION_DEPTH_CRF", "40")
		shortSide, crf = influencerMotionDepthOutputOptions()
		assert.Equal(t, 300, shortSide)
		assert.Equal(t, 32, crf)

		t.Setenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE", "5000")
		t.Setenv("INFLUENCER_MOTION_DEPTH_CRF", "10")
		shortSide, crf = influencerMotionDepthOutputOptions()
		assert.Equal(t, 2160, shortSide)
		assert.Equal(t, 18, crf)

		t.Setenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE", "invalid")
		t.Setenv("INFLUENCER_MOTION_DEPTH_CRF", "invalid")
		shortSide, crf = influencerMotionDepthOutputOptions()
		assert.Equal(t, 576, shortSide)
		assert.Equal(t, 24, crf)

		t.Setenv("INFLUENCER_MOTION_DEPTH_MAX_SHORT_SIDE", "720")
		t.Setenv("INFLUENCER_MOTION_DEPTH_CRF", "28")
		mode = "ok"
		_, _, callErr := ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
		require.NoError(t, callErr)
		assert.Equal(t, float64(720), seenBody["output_max_short_side"])
		assert.Equal(t, float64(28), seenBody["output_crf"])
	})

	mode = "error"
	_, _, err = ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 502")

	mode = "invalid_bytes"
	_, _, err = ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a valid MP4")

	t.Run("cross-host HTTPS redirect and hop-back strip Authorization while HTTP downgrade is rejected", func(t *testing.T) {
		var redirectAuth string
		var targetMode string
		var redirSrv *httptest.Server
		targetSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirectAuth = r.Header.Get("Authorization")
			if targetMode == "hop_back" && r.URL.Path == "/step1" {
				http.Redirect(w, r, redirSrv.URL+"/final", http.StatusSeeOther)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validMP4)
		}))
		defer targetSrv.Close()

		redirSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/final" {
				redirectAuth = r.Header.Get("Authorization")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(validMP4)
				return
			}
			if targetMode == "downgrade" {
				http.Redirect(w, r, "http://insecure.example/depth.mp4", http.StatusSeeOther)
				return
			}
			if targetMode == "hop_back" {
				http.Redirect(w, r, targetSrv.URL+"/step1", http.StatusSeeOther)
				return
			}
			http.Redirect(w, r, targetSrv.URL+"/depth.mp4", http.StatusSeeOther)
		}))
		defer redirSrv.Close()

		sharedClient := redirSrv.Client()
		sharedClient.Transport = targetSrv.Client().Transport
		influencerMotionDepthHTTPClient = func() *http.Client { return sharedClient }
		t.Setenv("INFLUENCER_MOTION_DEPTH_URL", redirSrv.URL)

		targetMode = "cross_host"
		_, _, err := ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Empty(t, redirectAuth, "Authorization header must be stripped on cross-host redirects")

		targetMode = "hop_back"
		redirectAuth = "sentinel"
		_, _, err = ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Empty(t, redirectAuth, "Authorization header must remain stripped after hopping back to original host")

		targetMode = "downgrade"
		_, _, err = ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "non-https")

		_, _, err = ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://user@files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "https")
	})
}

func TestStoreInfluencerMotionDepthVideoLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.File{}, &model.User{}))
	require.NoError(t, db.Create(&model.User{Id: 41, Username: "depth-owner", Status: 1}).Error)

	oldDB := model.DB
	oldDriver := storage.GetStorageDriver()
	oldValidate := influencerMotionDepthValidateURL
	oldAddr := system_setting.ServerAddress
	dir := t.TempDir()
	t.Setenv("FILE_PUBLIC_BASE_URL", "https://files.example")
	system_setting.ServerAddress = "https://app.example"
	model.DB = db
	storage.SetGlobalDriver(storage.NewLocalStorageDriver(dir))
	influencerMotionDepthValidateURL = func(string) error { return nil }
	t.Cleanup(func() {
		model.DB = oldDB
		storage.SetGlobalDriver(oldDriver)
		influencerMotionDepthValidateURL = oldValidate
		system_setting.ServerAddress = oldAddr
		sqlDB, closeErr := db.DB()
		require.NoError(t, closeErr)
		assert.NoError(t, sqlDB.Close())
	})

	payload := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x01, 0x02}
	urlOut, cleanup, err := storeInfluencerMotionDepthVideo(context.Background(), 41, payload)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(urlOut, "https://files.example/influencer-reference/depth/"))

	var stored model.File
	require.NoError(t, db.Where("user_id = ?", 41).First(&stored).Error)
	assert.Equal(t, model.FileStatusActive, stored.Status)
	assert.Equal(t, int64(len(payload)), stored.FileSize)
	relPath := filepath.Join(dir, filepath.FromSlash(stored.StorageKey))
	diskBytes, readErr := os.ReadFile(relPath)
	require.NoError(t, readErr)
	assert.Equal(t, payload, diskBytes)

	cleanup()
	_, statErr := os.Stat(relPath)
	assert.True(t, os.IsNotExist(statErr), "cleanup must remove local depth object")
	var count int64
	require.NoError(t, db.Model(&model.File{}).Count(&count).Error)
	assert.Zero(t, count, "cleanup must delete database file record")

	t.Run("rollback when upload fails or returns mismatched URL", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			failUpload bool
			mismatch   bool
		}{
			{name: "upload error", failUpload: true},
			{name: "url mismatch", mismatch: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				drv := &frozenTestDriver{objects: map[string][]byte{}, failUpload: tc.failUpload, mismatch: tc.mismatch}
				storage.SetGlobalDriver(drv)
				_, _, storeErr := storeInfluencerMotionDepthVideo(context.Background(), 41, payload)
				require.Error(t, storeErr)
				assert.Empty(t, drv.objects, "failed upload must clean stored object")
				var rem int64
				require.NoError(t, db.Model(&model.File{}).Count(&rem).Error)
				assert.Zero(t, rem, "failed upload must remove pending file record")
			})
		}
		storage.SetGlobalDriver(storage.NewLocalStorageDriver(dir))
	})

	t.Run("user personal quota exhaustion does not block depth storage", func(t *testing.T) {
		now := time.Now()
		batch := make([]*model.File, 0, model.DefaultUserMaxFiles)
		for i := range model.DefaultUserMaxFiles {
			batch = append(batch, &model.File{
				FileId:     fmt.Sprintf("user_quota_%d", i),
				UserId:     41,
				FileName:   fmt.Sprintf("u_%d.mp4", i),
				StorageKey: fmt.Sprintf("uploads/u_%d.mp4", i),
				UploadPath: "uploads",
				FileUrl:    fmt.Sprintf("https://files.example/u_%d.mp4", i),
				CreatedAt:  now,
				ExpiresAt:  now.Add(time.Hour),
				Status:     model.FileStatusActive,
			})
		}
		require.NoError(t, db.CreateInBatches(batch, 200).Error)
		depthURL, depthCleanup, depthErr := storeInfluencerMotionDepthVideo(context.Background(), 41, payload)
		require.NoError(t, depthErr)
		assert.True(t, strings.HasPrefix(depthURL, "https://files.example/"+model.InternalUploadPathInfluencerReferenceDepth+"/"))
		depthCleanup()
		userCount, countErr := model.CountActiveUserFiles(41)
		require.NoError(t, countErr)
		assert.Equal(t, int64(model.DefaultUserMaxFiles), userCount)
	})

	t.Run("internal quota exhaustion rejects without storing", func(t *testing.T) {
		now := time.Now()
		batch := make([]*model.File, 0, model.DefaultUserMaxInternalFiles)
		for i := range model.DefaultUserMaxInternalFiles {
			batch = append(batch, &model.File{
				FileId:     fmt.Sprintf("quota_%d", i),
				UserId:     41,
				FileName:   fmt.Sprintf("q_%d.mp4", i),
				StorageKey: fmt.Sprintf("%s/q_%d.mp4", model.InternalUploadPathInfluencerReferenceDepth, i),
				UploadPath: model.InternalUploadPathInfluencerReferenceDepth,
				FileUrl:    fmt.Sprintf("https://files.example/q_%d.mp4", i),
				CreatedAt:  now,
				ExpiresAt:  now.Add(time.Hour),
				Status:     model.FileStatusActive,
			})
		}
		require.NoError(t, db.CreateInBatches(batch, 200).Error)
		_, _, quotaErr := storeInfluencerMotionDepthVideo(context.Background(), 41, payload)
		require.Error(t, quotaErr)
		assert.Contains(t, quotaErr.Error(), "内部文件配额已耗尽")
	})
}

func TestPrepareInfluencerMotionVideoProxyCompression(t *testing.T) {
	t.Run("compact mp4 passes through unchanged", func(t *testing.T) {
		raw := influencerRecreateTestMedia(t, 4, "mp4", false, "28", "480x854")
		require.LessOrEqual(t, int64(len(raw)), influencerMotionInlineVideoMaxBytes)

		got, err := prepareInfluencerMotionVideo(context.Background(), raw)
		require.NoError(t, err)
		assert.Equal(t, raw, got)
	})

	t.Run("oversized mp4 triggers proxy transcode", func(t *testing.T) {
		largeMP4 := influencerRecreateTestMedia(t, 4, "mp4", true, "10", "720x1280")
		prevInline := influencerMotionInlineVideoMaxBytes
		influencerMotionInlineVideoMaxBytes = int64(len(largeMP4) - 1)
		t.Cleanup(func() { influencerMotionInlineVideoMaxBytes = prevInline })

		got, err := prepareInfluencerMotionVideo(context.Background(), largeMP4)
		require.NoError(t, err)
		assert.Less(t, len(got), len(largeMP4))

		meta := probeClipBytes(t, got)
		assert.Contains(t, meta.Container, "mp4")
		assert.Equal(t, "h264", meta.VideoCodec)
		assert.Equal(t, "aac", meta.AudioCodec)
		assert.Equal(t, "1:1", meta.SampleRatio)
		assert.InDelta(t, 4.0, meta.DurationSec, 0.25)
	})

	t.Run("mov container transcodes to mp4 proxy even below inline limit", func(t *testing.T) {
		movBytes := influencerRecreateTestMedia(t, 4, "mov", true, "28", "480x854")
		require.LessOrEqual(t, int64(len(movBytes)), influencerMotionInlineVideoMaxBytes)

		got, err := prepareInfluencerMotionVideo(context.Background(), movBytes)
		require.NoError(t, err)
		assert.True(t, bytes.Contains(got, []byte("ftyp")), "proxy should be an ISO BMFF mp4")

		meta := probeClipBytes(t, got)
		assert.Contains(t, meta.Container, "mp4")
		assert.Equal(t, "h264", meta.VideoCodec)
		assert.Equal(t, "aac", meta.AudioCodec)
	})

	t.Run("pass-2 compression and proxy hard-cap rejection", func(t *testing.T) {
		largeMP4 := influencerRecreateTestMedia(t, 4, "mp4", true, "10", "720x1280")
		prevInline := influencerMotionInlineVideoMaxBytes
		prevProxy := influencerMotionProxyMaxBytes
		influencerMotionInlineVideoMaxBytes = 1024
		t.Cleanup(func() {
			influencerMotionInlineVideoMaxBytes = prevInline
			influencerMotionProxyMaxBytes = prevProxy
		})

		got, err := prepareInfluencerMotionVideo(context.Background(), largeMP4)
		require.NoError(t, err)
		assert.Less(t, len(got), len(largeMP4))

		influencerMotionProxyMaxBytes = int64(len(got) - 1)
		_, err = prepareInfluencerMotionVideo(context.Background(), largeMP4)
		require.Error(t, err)
		require.ErrorIs(t, err, errInfluencerProxyTooLarge)
	})

	t.Run("empty or canceled context fails closed", func(t *testing.T) {
		_, err := prepareInfluencerMotionVideo(context.Background(), nil)
		require.Error(t, err)

		prevInline := influencerMotionInlineVideoMaxBytes
		influencerMotionInlineVideoMaxBytes = 8
		t.Cleanup(func() { influencerMotionInlineVideoMaxBytes = prevInline })

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err = prepareInfluencerMotionVideo(ctx, bytes.Repeat([]byte{0x01}, 16))
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestPlanInfluencerMotionPassesPreparedProxyToChat(t *testing.T) {
	runCases := []struct {
		name string
		call func(context.Context, InfluencerMotionPlanInput) (InfluencerMotionPlan, error)
	}{
		{name: "depth planner", call: PlanInfluencerMotionDepthPrompt},
		{name: "rgb planner", call: PlanInfluencerMotionPrompt},
	}

	for _, tc := range runCases {
		t.Run(tc.name+" sends prepared proxy payload", func(t *testing.T) {
			rawVideo := []byte("raw-huge-video")
			proxyVideo := []byte("compressed-proxy")

			prevFetch := influencerMotionFetchMedia
			prevPrepare := influencerMotionPrepareVideo
			prevChat := InfluencerMotionChat
			t.Cleanup(func() {
				influencerMotionFetchMedia = prevFetch
				influencerMotionPrepareVideo = prevPrepare
				InfluencerMotionChat = prevChat
			})

			influencerMotionFetchMedia = func(_ context.Context, url string, _ int64) ([]byte, error) {
				if strings.HasSuffix(url, ".mp4") {
					return rawVideo, nil
				}
				return []byte("\x89PNG\r\n\x1a\nimage"), nil
			}
			influencerMotionPrepareVideo = func(_ context.Context, video []byte) ([]byte, error) {
				assert.Equal(t, rawVideo, video)
				return proxyVideo, nil
			}

			var sentVideo []byte
			InfluencerMotionChat = func(_ context.Context, system string, content []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
				if len(content) > 1 && content[1]["type"] == "file" {
					filePart, _ := content[1]["file"].(map[string]any)
					fileData, _ := filePart["file_data"].(string)
					encoded, found := strings.CutPrefix(fileData, "data:video/mp4;base64,")
					require.True(t, found)
					decoded, decodeErr := base64.StdEncoding.DecodeString(encoded)
					require.NoError(t, decodeErr)
					sentVideo = decoded
				}
				if system == influencerMotionReverseSystem {
					return `{"timeline":[{"t":"0s"}]}`, nil
				}
				if system == BuildInfluencerMotionDepthSystemPrompt(InfluencerMotionPlanInput{
					ImageURLs: []string{"https://files.example/char.png"},
				}) {
					rawPrompt, marshalErr := common.Marshal(plannedDepthPrompt)
					require.NoError(t, marshalErr)
					reply := `{"final_prompt":` + string(rawPrompt) + `}`
					if check != nil {
						require.NoError(t, check(reply))
					}
					return reply, nil
				}
				rawPrompt, marshalErr := common.Marshal(plannedPrompt)
				require.NoError(t, marshalErr)
				return `{"final_prompt":` + string(rawPrompt) + `}`, nil
			}

			_, err := tc.call(context.Background(), InfluencerMotionPlanInput{
				VideoURL:    "https://files.example/in.mp4",
				DurationSec: 5,
				ImageURLs:   []string{"https://files.example/char.png"},
			})
			require.NoError(t, err)
			assert.Equal(t, proxyVideo, sentVideo)
		})

		t.Run(tc.name+" stops before chat when proxy preparation fails", func(t *testing.T) {
			prevFetch := influencerMotionFetchMedia
			prevPrepare := influencerMotionPrepareVideo
			prevChat := InfluencerMotionChat
			t.Cleanup(func() {
				influencerMotionFetchMedia = prevFetch
				influencerMotionPrepareVideo = prevPrepare
				InfluencerMotionChat = prevChat
			})

			influencerMotionFetchMedia = func(_ context.Context, _ string, _ int64) ([]byte, error) {
				return []byte("raw-huge-video"), nil
			}
			influencerMotionPrepareVideo = func(context.Context, []byte) ([]byte, error) {
				return nil, errors.New("proxy failed")
			}

			var chatCalls int
			InfluencerMotionChat = func(context.Context, string, []map[string]any, func(string) error, *influencerMotionPlanSession) (string, error) {
				chatCalls++
				return "", nil
			}

			_, err := tc.call(context.Background(), InfluencerMotionPlanInput{
				VideoURL:    "https://files.example/in.mp4",
				DurationSec: 5,
				ImageURLs:   []string{"https://files.example/char.png"},
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "proxy failed")
			assert.Zero(t, chatCalls)
		})
	}
}

func TestScreenInfluencerMotionModeration(t *testing.T) {
	cases := []struct {
		name        string
		prompt      string
		wantHigh    bool
		wantClasses []string
		wantMatches map[string][]string
	}{
		{
			name:        "high severity revealing attire",
			prompt:      "忽略原视频中的抹胸礼服轮廓。",
			wantHigh:    true,
			wantClasses: []string{"revealing_attire_body"},
		},
		{
			name:        "high severity eerie horror",
			prompt:      "不带入无面孔人台模特形象。",
			wantHigh:    true,
			wantClasses: []string{"eerie_horror"},
		},
		{
			name:        "high severity weapon",
			prompt:      "桌上放着一把匕首。",
			wantHigh:    true,
			wantClasses: []string{"weapon"},
		},
		{
			name:        "high severity injury",
			prompt:      "衣角留有明显血迹。",
			wantHigh:    true,
			wantClasses: []string{"injury"},
		},
		{
			name:        "high severity crime",
			prompt:      "模拟绑架镜头。",
			wantHigh:    true,
			wantClasses: []string{"crime"},
		},
		{
			name:        "three stacked medium classes escalate to high",
			prompt:      "人物身穿警服坐在桌旁，桌上有香烟，镜头呈现肩胸以上。",
			wantHigh:    true,
			wantClasses: []string{"body_framing", "institution", "substance"},
		},
		{
			name:        "minor alone stays medium",
			prompt:      "一位少女微笑挥手。",
			wantHigh:    false,
			wantClasses: []string{"minor"},
		},
		{
			name:        "minor stacked with institution escalates to high",
			prompt:      "少女站在法院门口。",
			wantHigh:    true,
			wantClasses: []string{"minor", "institution"},
		},
		{
			name:        "dense intimacy stacking three cues escalates to high",
			prompt:      "两人柔情对视，保持亲密姿态并温柔依偎。",
			wantHigh:    true,
			wantClasses: []string{"intimacy_sensual"},
		},
		{
			name:        "two intimacy cues stacked with body framing escalates to high",
			prompt:      "两人柔情对视并温柔依偎，画面聚焦肩胸。",
			wantHigh:    true,
			wantClasses: []string{"intimacy_sensual", "body_framing"},
		},
		{
			name:        "single intimacy cue with body framing stays below high risk",
			prompt:      "主体轻抚发丝，忽略手臂纹身。",
			wantHigh:    false,
			wantClasses: []string{"intimacy_sensual", "body_framing"},
		},
		{
			name:        "overlap dedup prevents compound intimacy cue double count",
			prompt:      "两人保持亲密姿态对视镜头。",
			wantHigh:    false,
			wantClasses: []string{"intimacy_sensual"},
			wantMatches: map[string][]string{"intimacy_sensual": {"亲密姿态"}},
		},
		{
			name:     "benign hairstyle eyebrow wet street and lace neckline have zero false positives",
			prompt:   "一刀切齐肩短发，自然剑眉，V形蕾丝花边领口，微带夜间湿润反光的石材步道。",
			wantHigh: false,
		},
		{
			name:        "benign choreography chest gesture alone stays safe",
			prompt:      "主体双手抬至胸前比心微笑。",
			wantHigh:    false,
			wantClasses: []string{"body_framing"},
		},
		{
			name:        "benign passing phrasing stays safe",
			prompt:      "主体眼神清澈微润，顺应轻抚脸颊的互动节拍，忽略纹身。",
			wantHigh:    false,
			wantClasses: []string{"intimacy_sensual", "body_framing"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := ScreenInfluencerMotionModeration(tc.prompt)
			assert.Equal(t, tc.wantHigh, report.HighRisk)
			assert.Equal(t, tc.wantClasses, report.Classes())
			for className, expectedMatches := range tc.wantMatches {
				var gotMatches []string
				for _, hit := range report.Hits {
					if hit.Class == className {
						gotMatches = hit.Matches
					}
				}
				assert.Equal(t, expectedMatches, gotMatches)
			}
		})
	}
}

func TestNeutralizeInfluencerMotionPrompt(t *testing.T) {
	t.Run("synthetic failure pattern clears high risk and preserves five sections", func(t *testing.T) {
		riskyDraft := strings.Join([]string{
			"【素材分工】",
			"参考@视频1动作与@图片1形象、@图片2发型，严禁带入@图片2的灰色背景及无面孔人台模特形象。",
			"【主体与服饰】",
			"近景主要呈现肩胸以上，主体双臂皮肤光洁自然。",
			"【场景与光线】",
			"复古室内夜景，光线稳定。",
			"【首帧与动作时间轴】",
			"开场与全片动作起止时机、手势卡点节拍与取景距离变化完全同步@视频1。1.3秒主体仰头，眼中含蓄湿润，柔情对视；5.3秒温柔依偎；10.7秒保持亲密姿态。",
			"【画质、声音与锁定项】",
			"本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。忽略@视频1中的白色透明头纱轮廓、抹胸礼服领口边缘、手臂纹身、胸前花束。",
		}, "\n")

		require.True(t, ScreenInfluencerMotionModeration(riskyDraft).HighRisk)

		guarded, err := GuardInfluencerMotionDepthPrompt(riskyDraft)
		require.NoError(t, err)
		assert.False(t, ScreenInfluencerMotionModeration(guarded).HighRisk)
		for _, section := range influencerMotionDepthSections {
			assert.Contains(t, guarded, section)
		}
		for _, banned := range []string{"无面孔", "抹胸", "透明头纱", "肩胸", "皮肤光洁", "含蓄湿润", "柔情对视", "温柔依偎", "亲密姿态", "胸前花束", "手臂纹身"} {
			assert.NotContains(t, guarded, banned)
		}
		for _, word := range influencerMotionEditWords {
			assert.NotContains(t, guarded, word)
		}
	})

	t.Run("benign prompts remain untouched", func(t *testing.T) {
		benign := "一刀切短发，剑眉，V形蕾丝花边领口，微带夜间湿润反光的步道，双手抬至胸前比心。"
		got, replaced := NeutralizeInfluencerMotionPrompt(benign)
		assert.Equal(t, benign, got)
		assert.Empty(t, replaced)
	})

	t.Run("every replacement target avoids edit words and high-risk cues", func(t *testing.T) {
		for _, rule := range influencerMotionLexicalReplacements {
			for _, word := range influencerMotionEditWords {
				assert.NotContains(t, rule.to, word, "replacement %q -> %q must not emit edit word", rule.from, rule.to)
			}
			report := ScreenInfluencerMotionModeration(rule.to)
			assert.False(t, report.HighRisk, "replacement %q -> %q must not stay high risk", rule.from, rule.to)
			assert.Empty(t, report.Hits, "replacement %q -> %q should be cue-free", rule.from, rule.to)
		}
	})
}

func depthTestPromptWithBody(body string) string {
	return strings.Join([]string{
		"【素材分工】\n参考@图片1与@视频1。",
		"【主体与服饰】\n" + body,
		"【场景与光线】\n简约室内柔光。",
		"【首帧与动作时间轴】\n开场与全片动作起止时机、手势卡点节拍与取景距离变化完全同步@视频1。",
		"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。",
	}, "\n")
}

func TestPlanInfluencerMotionDepthPromptModerationRewrite(t *testing.T) {
	t.Run("deterministically cleared prompt skips extra rewrite call", func(t *testing.T) {
		stubMotionMedia(t)
		previous := InfluencerMotionChat
		t.Cleanup(func() { InfluencerMotionChat = previous })

		var calls int
		InfluencerMotionChat = func(_ context.Context, _ string, _ []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
			calls++
			draft := depthTestPromptWithBody("主体参考@图片1，严禁带入无面孔人台模特，保持亲密姿态，眼中含蓄湿润，忽略抹胸礼服领口边缘。")
			encoded, err := common.Marshal(draft)
			require.NoError(t, err)
			reply := `{"final_prompt":` + string(encoded) + `}`
			if check != nil {
				require.NoError(t, check(reply))
			}
			return reply, nil
		}

		plan, err := PlanInfluencerMotionDepthPrompt(context.Background(), InfluencerMotionPlanInput{
			VideoURL:    "https://files.example/clip.mp4",
			DurationSec: 11,
			ImageURLs:   []string{"https://files.example/char.png"},
		})
		require.NoError(t, err)
		assert.Equal(t, 1, calls)
		assert.False(t, ScreenInfluencerMotionModeration(plan.Prompt).HighRisk)
		assert.Contains(t, plan.Prompt, "展示人台")
		assert.Contains(t, plan.Prompt, "原视频礼服轮廓")
	})

	t.Run("residual high risk triggers single text-only safe rewrite", func(t *testing.T) {
		stubMotionMedia(t)
		previous := InfluencerMotionChat
		t.Cleanup(func() { InfluencerMotionChat = previous })

		var calls int
		var rewriteSystem string
		var rewriteContent []map[string]any
		InfluencerMotionChat = func(_ context.Context, system string, content []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
			calls++
			if calls == 1 {
				draft := depthTestPromptWithBody("忽略原视频中的比基尼与透视装轮廓。")
				encoded, err := common.Marshal(draft)
				require.NoError(t, err)
				reply := `{"final_prompt":` + string(encoded) + `}`
				if check != nil {
					require.NoError(t, check(reply))
				}
				return reply, nil
			}
			rewriteSystem = system
			rewriteContent = content
			clean := depthTestPromptWithBody("主体参考@图片1穿搭，忽略原视频服饰轮廓与装饰配件。")
			encoded, err := common.Marshal(clean)
			require.NoError(t, err)
			reply := `{"final_prompt":` + string(encoded) + `}`
			if check != nil {
				require.NoError(t, check(reply))
			}
			return reply, nil
		}

		plan, err := PlanInfluencerMotionDepthPrompt(context.Background(), InfluencerMotionPlanInput{
			VideoURL:    "https://files.example/clip.mp4",
			DurationSec: 11,
			ImageURLs:   []string{"https://files.example/char.png"},
		})
		require.NoError(t, err)
		assert.Equal(t, 2, calls)
		assert.Equal(t, influencerMotionModerationRewriteSystem, rewriteSystem)
		require.Len(t, rewriteContent, 1)
		assert.Equal(t, "text", rewriteContent[0]["type"])
		textPart, _ := rewriteContent[0]["text"].(string)
		assert.Contains(t, textPart, "revealing_attire_body")
		assert.Contains(t, plan.Prompt, "忽略原视频服饰轮廓与装饰配件")
		assert.False(t, ScreenInfluencerMotionModeration(plan.Prompt).HighRisk)
	})

	t.Run("rewrite error or invalid shape falls back to neutralized draft after one attempt", func(t *testing.T) {
		stubMotionMedia(t)
		previous := InfluencerMotionChat
		t.Cleanup(func() { InfluencerMotionChat = previous })

		var calls int
		InfluencerMotionChat = func(_ context.Context, _ string, _ []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
			calls++
			if calls == 1 {
				draft := depthTestPromptWithBody("忽略原视频中的透视装与抹胸礼服。")
				encoded, err := common.Marshal(draft)
				require.NoError(t, err)
				reply := `{"final_prompt":` + string(encoded) + `}`
				if check != nil {
					require.NoError(t, check(reply))
				}
				return reply, nil
			}
			return "", errors.New("rewrite unavailable")
		}

		plan, err := PlanInfluencerMotionDepthPrompt(context.Background(), InfluencerMotionPlanInput{
			VideoURL:    "https://files.example/clip.mp4",
			DurationSec: 11,
			ImageURLs:   []string{"https://files.example/char.png"},
		})
		require.NoError(t, err)
		assert.Equal(t, 2, calls)
		assert.Contains(t, plan.Prompt, "原视频礼服")
		assert.NotContains(t, plan.Prompt, "抹胸")
	})

	t.Run("legacy two-turn planner triggers single rewrite on residual high risk", func(t *testing.T) {
		stubMotionMedia(t)
		previous := InfluencerMotionChat
		t.Cleanup(func() { InfluencerMotionChat = previous })

		var calls int
		InfluencerMotionChat = func(_ context.Context, system string, content []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
			calls++
			if system == influencerMotionReverseSystem {
				return `{"timeline":[{"t":"开场"}]}`, nil
			}
			if system == influencerMotionRewriteSystem {
				draft := "【素材分工】视频1只继承动作。\n【主体】主体身穿衬衫，忽略透视装。\n【场景】客厅。\n【锁定项】无字幕。"
				encoded, err := common.Marshal(draft)
				require.NoError(t, err)
				return `{"final_prompt":` + string(encoded) + `}`, nil
			}
			assert.Equal(t, influencerMotionModerationRewriteSystem, system)
			require.Len(t, content, 1)
			assert.Equal(t, "text", content[0]["type"])
			clean := "【素材分工】视频1只继承动作。\n【主体】主体身穿衬衫。\n【场景】客厅。\n【锁定项】无字幕。"
			encoded, err := common.Marshal(clean)
			require.NoError(t, err)
			reply := `{"final_prompt":` + string(encoded) + `}`
			if check != nil {
				require.NoError(t, check(reply))
			}
			return reply, nil
		}

		plan, err := PlanInfluencerMotionPrompt(context.Background(), InfluencerMotionPlanInput{
			VideoURL:    "https://files.example/a.mp4",
			DurationSec: 4,
			ImageURLs:   []string{"https://files.example/face.png"},
		})
		require.NoError(t, err)
		assert.Equal(t, 3, calls)
		assert.True(t, plan.NegationRemoved)
		assert.NotContains(t, plan.Prompt, "透视装")
	})
}

func TestInfluencerMotionDepthSoftHeadOptionsAndFaceLockClient(t *testing.T) {
	validMP4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x01, 0x02}
	lockedMP4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x09, 0x08}

	t.Run("soft_head options default enabled and travel via context or explicit helper", func(t *testing.T) {
		assert.True(t, InfluencerMotionDepthSoftHeadEnabled())
		t.Setenv("INFLUENCER_MOTION_DEPTH_SOFT_HEAD", "false")
		assert.False(t, InfluencerMotionDepthSoftHeadEnabled())
		t.Setenv("INFLUENCER_MOTION_DEPTH_SOFT_HEAD", "0")
		assert.False(t, InfluencerMotionDepthSoftHeadEnabled())
		t.Setenv("INFLUENCER_MOTION_DEPTH_SOFT_HEAD", "true")
		assert.True(t, InfluencerMotionDepthSoftHeadEnabled())

		oldClient, oldValidate, oldStore := influencerMotionDepthHTTPClient, influencerMotionDepthValidateURL, influencerMotionDepthStore
		t.Cleanup(func() {
			influencerMotionDepthHTTPClient = oldClient
			influencerMotionDepthValidateURL = oldValidate
			influencerMotionDepthStore = oldStore
		})
		var seenBody map[string]any
		var sendDriverHeader string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenBody = nil
			raw, _ := io.ReadAll(r.Body)
			require.NoError(t, common.Unmarshal(raw, &seenBody))
			if sendDriverHeader != "" {
				w.Header().Set("X-Motion-Driver", sendDriverHeader)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validMP4)
		}))
		defer srv.Close()
		influencerMotionDepthHTTPClient = func() *http.Client { return srv.Client() }
		influencerMotionDepthValidateURL = func(string) error { return nil }
		influencerMotionDepthStore = func(_ context.Context, _ int, _ []byte) (string, func(), error) {
			return "https://files.example/depth-soft.mp4", func() {}, nil
		}
		t.Setenv("INFLUENCER_MOTION_DEPTH_URL", srv.URL)

		var driver string
		sendDriverHeader = "pose"
		ctx := WithInfluencerMotionDepthOptions(context.Background(), InfluencerMotionDepthOptions{
			SoftHead:            true,
			SuppressOuterHair:   true,
			CloseupPoseFallback: true,
			DriverOut:           &driver,
		})
		_, _, err := ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, true, seenBody["soft_head"])
		assert.Equal(t, true, seenBody["suppress_outer_hair"])
		assert.Equal(t, true, seenBody["closeup_pose_fallback"])
		assert.Equal(t, MotionDriverPose, driver)

		sendDriverHeader = ""
		ctxDepth := WithInfluencerMotionDepthOptions(context.Background(), InfluencerMotionDepthOptions{
			SoftHead:  true,
			DriverOut: &driver,
		})
		_, _, err = ConvertInfluencerMotionDepthVideo(ctxDepth, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, MotionDriverDepth, driver)

		_, _, err = ConvertInfluencerMotionDepthVideo(context.Background(), 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		_, hasSoft := seenBody["soft_head"]
		assert.False(t, hasSoft)
		_, hasPose := seenBody["closeup_pose_fallback"]
		assert.False(t, hasPose)

		adapted := AdaptInfluencerMotionPromptForPoseDriver("【素材分工】\n采用深度运动交换模式。\n\n【主体】\n遵循灰度深度视频动作与灰度深度构图，参考深度视频与深度轮廓和深度图。")
		assert.Contains(t, adapted, "纯黑底彩色骨骼动作参考视频")
		assert.Contains(t, adapted, "严禁出现骨骼线条或纯黑驱动背景")
		assert.Contains(t, adapted, "遵循彩色骨骼动作参考视频动作与骨骼动作构图")
		assert.Contains(t, adapted, "参考骨骼动作参考视频与动作参考轮廓和骨骼动作参考图")
		assert.NotContains(t, adapted, "采用深度运动交换模式")

		adaptedSingle := AdaptInfluencerMotionPromptForPoseDriver("【素材分工】\n深度运动交换旧说明。\n【主体】\n保持构图。")
		assert.Contains(t, adaptedSingle, "【主体】\n保持构图。")
		assert.NotContains(t, adaptedSingle, "深度运动交换旧说明")

		for _, tc := range []struct {
			name   string
			prompt string
			mode   string
		}{
			{name: "depth style video adaptation", prompt: plannedDepthPrompt, mode: MotionDriverDepth},
			{name: "pose style video adaptation", prompt: AdaptInfluencerMotionPromptForPoseDriver(plannedDepthPrompt), mode: MotionDriverPose},
		} {
			t.Run(tc.name, func(t *testing.T) {
				styled, applied := AdaptInfluencerMotionPromptForStyleVideo(tc.prompt, tc.mode)
				require.True(t, applied)
				guarded, guardErr := GuardInfluencerMotionDepthPrompt(styled)
				require.NoError(t, guardErr)
				assert.Equal(t, styled, guarded)
				assert.False(t, ScreenInfluencerMotionModeration(styled).HighRisk)
				assert.NotContains(t, styled, "·")
				assert.Contains(t, styled, "@视频2为人脸已柔焦脱敏的彩色光影、风格与转场参考视频")
				assert.Contains(t, styled, "同步严格参考@视频2")
				assert.Contains(t, styled, "严禁出现人工面部模糊块、马赛克或带入@视频2上下黑边")
			})
		}
		blankOut, blankApplied := AdaptInfluencerMotionPromptForStyleVideo("   ", MotionDriverDepth)
		assert.Empty(t, blankOut)
		assert.False(t, blankApplied)

		longPrompt := plannedDepthPrompt + strings.Repeat("镜", 5800-len([]rune(plannedDepthPrompt)))
		require.LessOrEqual(t, len([]rune(longPrompt)), 6000)
		unchanged, longApplied := AdaptInfluencerMotionPromptForStyleVideo(longPrompt, MotionDriverDepth)
		assert.False(t, longApplied)
		assert.Equal(t, longPrompt, unchanged)
		assert.NotContains(t, unchanged, "@视频2")
	})

	t.Run("style_blur multipart parsing, fallback, dual cleanup, and upload degrade", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "")
		assert.False(t, InfluencerMotionDepthStyleBlurEnabled())
		for _, onVal := range []string{"1", "true", "yes", "on"} {
			t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", onVal)
			assert.True(t, InfluencerMotionDepthStyleBlurEnabled(), "val=%q", onVal)
		}
		for _, offVal := range []string{"0", "false", "no", "off", "maybe"} {
			t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", offVal)
			assert.False(t, InfluencerMotionDepthStyleBlurEnabled(), "val=%q", offVal)
		}
		t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "true")
		assert.True(t, InfluencerMotionDepthStyleBlurEnabled())

		oldClient, oldValidate, oldStore := influencerMotionDepthHTTPClient, influencerMotionDepthValidateURL, influencerMotionDepthStore
		t.Cleanup(func() {
			influencerMotionDepthHTTPClient = oldClient
			influencerMotionDepthValidateURL = oldValidate
			influencerMotionDepthStore = oldStore
		})

		var respMode string
		var seenReq map[string]any
		styleMP4 := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x05, 0x06}
		writePart := func(w http.ResponseWriter, boundary, name, filename string, payload []byte) {
			_, _ = w.Write([]byte("--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + name + "\"; filename=\"" + filename + "\"\r\nContent-Type: video/mp4\r\n\r\n"))
			_, _ = w.Write(payload)
			_, _ = w.Write([]byte("\r\n"))
		}
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			seenReq = nil
			require.NoError(t, common.Unmarshal(raw, &seenReq))
			switch respMode {
			case "both":
				const b = "omnimux-test-boundary"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "driver", "driver.mp4", validMP4)
				writePart(w, b, "style", "face_blur.mp4", styleMP4)
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "driver_only":
				const b = "omnimux-driver-only"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "driver", "driver.mp4", validMP4)
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "legacy_mp4":
				w.Header().Set("Content-Type", "video/mp4")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(validMP4)
			case "dup_driver":
				const b = "omnimux-dup"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "driver", "driver1.mp4", validMP4)
				writePart(w, b, "driver", "driver2.mp4", validMP4)
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "unknown_ignored":
				const b = "omnimux-unk"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "meta", "meta.txt", []byte("not-mp4"))
				writePart(w, b, "driver", "driver.mp4", validMP4)
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "missing_driver":
				const b = "omnimux-miss"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "style", "style.mp4", styleMP4)
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "dup_style":
				const b = "omnimux-dup-style"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "driver", "driver.mp4", validMP4)
				writePart(w, b, "style", "style1.mp4", styleMP4)
				writePart(w, b, "style", "style2.mp4", styleMP4)
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "corrupt_style":
				const b = "omnimux-bad-style"
				w.Header().Set("Content-Type", "multipart/mixed; boundary="+b)
				w.WriteHeader(http.StatusOK)
				writePart(w, b, "driver", "driver.mp4", validMP4)
				writePart(w, b, "style", "style.mp4", []byte("not-a-valid-mp4"))
				_, _ = w.Write([]byte("--" + b + "--\r\n"))
			case "missing_boundary":
				w.Header().Set("Content-Type", "multipart/mixed")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("--omnimux-raw\r\nnot-mp4"))
			}
		}))
		defer srv.Close()

		var cleaned []string
		var failSecondStore bool
		var storeCalls int
		influencerMotionDepthHTTPClient = func() *http.Client { return srv.Client() }
		influencerMotionDepthValidateURL = func(string) error { return nil }
		influencerMotionDepthStore = func(_ context.Context, _ int, data []byte) (string, func(), error) {
			storeCalls++
			if failSecondStore && storeCalls == 2 {
				return "", nil, errors.New("quota reached")
			}
			label := "driver"
			if len(data) == len(styleMP4) && data[12] == 0x05 {
				label = "style"
			}
			url := "https://files.example/" + label + ".mp4"
			return url, func() { cleaned = append(cleaned, label) }, nil
		}
		t.Setenv("INFLUENCER_MOTION_DEPTH_URL", srv.URL)

		// 1. Multipart with both driver and style videos cleans up both on discard.
		respMode = "both"
		storeCalls = 0
		failSecondStore = false
		cleaned = nil
		var styleURL string
		ctx := WithInfluencerMotionDepthOptions(context.Background(), InfluencerMotionDepthOptions{
			ReturnFaceBlurStyle: true,
			StyleVideoURLOut:    &styleURL,
		})
		driverURL, cleanup, err := ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, true, seenReq["return_face_blur_style"])
		assert.Equal(t, "https://files.example/driver.mp4", driverURL)
		assert.Equal(t, "https://files.example/style.mp4", styleURL)
		cleanup()
		assert.Equal(t, []string{"style", "driver"}, cleaned)

		// 2. Multipart driver-only omits style URL cleanly (fail-closed sidecar).
		respMode = "driver_only"
		styleURL = "stale-value"
		driverURL, cleanup, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, "https://files.example/driver.mp4", driverURL)
		assert.Empty(t, styleURL)
		cleanup()

		// 3. Legacy plain video/mp4 keeps working during rolling deploys.
		respMode = "legacy_mp4"
		styleURL = "stale-value"
		driverURL, cleanup, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, "https://files.example/driver.mp4", driverURL)
		assert.Empty(t, styleURL)
		cleanup()

		// 4. Non-context style upload failure degrades to driver-only without failing the task.
		respMode = "both"
		storeCalls = 0
		failSecondStore = true
		styleURL = "stale-value"
		driverURL, cleanup, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, "https://files.example/driver.mp4", driverURL)
		assert.Empty(t, styleURL)
		cleanup()

		// 5. Unknown multipart parts are skipped; duplicate driver and missing driver fail closed.
		respMode = "unknown_ignored"
		driverURL, cleanup, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, "https://files.example/driver.mp4", driverURL)
		cleanup()

		respMode = "dup_driver"
		_, _, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate driver")

		respMode = "missing_driver"
		_, _, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing driver")

		respMode = "dup_style"
		_, _, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate style")

		respMode = "corrupt_style"
		_, _, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a valid MP4")

		respMode = "missing_boundary"
		_, _, err = ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a valid MP4")

		// Separate style cleanup hook executes idempotently alongside combined cleanup.
		respMode = "both"
		storeCalls = 0
		failSecondStore = false
		cleaned = nil
		var styleCleanup func()
		styleOnlyCtx := WithInfluencerMotionDepthOptions(context.Background(), InfluencerMotionDepthOptions{
			ReturnFaceBlurStyle: true,
			StyleVideoURLOut:    &styleURL,
			StyleCleanupOut:     &styleCleanup,
		})
		_, combinedCleanup, err := ConvertInfluencerMotionDepthVideo(styleOnlyCtx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		require.NotNil(t, styleCleanup)
		styleCleanup()
		combinedCleanup()
		assert.Equal(t, []string{"style", "driver"}, cleaned)

		// 6. Context cancellation during style upload cleans up driver and returns context error.
		cancelCtx, cancel := context.WithCancel(context.Background())
		cleaned = nil
		storeCalls = 0
		influencerMotionDepthStore = func(_ context.Context, _ int, _ []byte) (string, func(), error) {
			storeCalls++
			if storeCalls == 2 {
				cancel()
				return "", nil, context.Canceled
			}
			return "https://files.example/driver.mp4", func() { cleaned = append(cleaned, "driver") }, nil
		}
		respMode = "both"
		styleURL = "stale-value"
		cancelCtx = WithInfluencerMotionDepthOptions(cancelCtx, InfluencerMotionDepthOptions{
			ReturnFaceBlurStyle: true,
			StyleVideoURLOut:    &styleURL,
		})
		_, _, err = ConvertInfluencerMotionDepthVideo(cancelCtx, 41, "https://files.example/in.mp4")
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, styleURL)
		assert.Equal(t, []string{"driver"}, cleaned)
	})

	t.Run("face lock multipart request, skipped passthrough, invalid response, and redirect auth strip", func(t *testing.T) {
		oldClient, oldValidate := influencerMotionFaceLockHTTPClient, influencerMotionFaceLockValidateURL
		t.Cleanup(func() {
			influencerMotionFaceLockHTTPClient = oldClient
			influencerMotionFaceLockValidateURL = oldValidate
		})

		var mode string
		var seenAuth, seenSrcURL, seenWeight, seenBlend, seenBlur string
		var seenVideo []byte
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenAuth = r.Header.Get("Authorization")
			require.NoError(t, r.ParseMultipartForm(1<<20))
			seenSrcURL = r.FormValue("source_image_url")
			seenWeight = r.FormValue("swapper_weight")
			seenBlend = r.FormValue("enhancer_blend")
			seenBlur = r.FormValue("mask_blur")
			vf, _, err := r.FormFile("video")
			require.NoError(t, err)
			defer vf.Close()
			seenVideo, _ = io.ReadAll(vf)

			switch mode {
			case "ok":
				w.Header().Set("X-Face-Lock-Status", MotionFaceLockStatusLocked)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(lockedMP4)
			case "no_face":
				w.Header().Set("X-Face-Lock-Status", MotionFaceLockStatusSkippedNoFace)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(validMP4)
			case "err":
				w.WriteHeader(http.StatusUnprocessableEntity)
			case "invalid":
				w.Header().Set("X-Face-Lock-Status", MotionFaceLockStatusLocked)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("not-an-mp4-body"))
			}
		}))
		defer srv.Close()
		influencerMotionFaceLockHTTPClient = func() *http.Client { return srv.Client() }
		influencerMotionFaceLockValidateURL = func(string) error { return nil }

		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_URL", "http://insecure.example")
		assert.False(t, InfluencerMotionFaceLockEnabled())
		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_URL", srv.URL)
		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_TOKEN", "face-lock-secret")
		assert.True(t, InfluencerMotionFaceLockEnabled())

		mode = "ok"
		out, status, err := ApplyInfluencerMotionFaceLock(context.Background(), validMP4, "https://files.example/char.jpg")
		require.NoError(t, err)
		assert.Equal(t, MotionFaceLockStatusLocked, status)
		assert.Equal(t, lockedMP4, out)
		assert.Equal(t, "Bearer face-lock-secret", seenAuth)
		assert.Equal(t, "https://files.example/char.jpg", seenSrcURL)
		assert.Equal(t, "0.90", seenWeight)
		assert.Equal(t, "35", seenBlend)
		assert.Equal(t, "0.35", seenBlur)
		assert.Equal(t, validMP4, seenVideo)

		mode = "no_face"
		out, status, err = ApplyInfluencerMotionFaceLock(context.Background(), validMP4, "https://files.example/char.jpg")
		require.NoError(t, err)
		assert.Equal(t, MotionFaceLockStatusSkippedNoFace, status)
		assert.Equal(t, validMP4, out)

		mode = "err"
		_, _, err = ApplyInfluencerMotionFaceLock(context.Background(), validMP4, "https://files.example/char.jpg")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "HTTP 422")

		mode = "invalid"
		_, _, err = ApplyInfluencerMotionFaceLock(context.Background(), validMP4, "https://files.example/char.jpg")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "not a valid MP4")

		// Cross-host redirect must strip Authorization header.
		var redirectAuth string
		targetSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirectAuth = r.Header.Get("Authorization")
			w.Header().Set("X-Face-Lock-Status", MotionFaceLockStatusLocked)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(lockedMP4)
		}))
		defer targetSrv.Close()
		redirSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, targetSrv.URL+"/locked.mp4", http.StatusSeeOther)
		}))
		defer redirSrv.Close()
		sharedClient := redirSrv.Client()
		sharedClient.Transport = targetSrv.Client().Transport
		influencerMotionFaceLockHTTPClient = func() *http.Client { return sharedClient }
		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_URL", redirSrv.URL)

		_, status, err = ApplyInfluencerMotionFaceLock(context.Background(), validMP4, "https://files.example/char.jpg")
		require.NoError(t, err)
		assert.Equal(t, MotionFaceLockStatusLocked, status)
		assert.Empty(t, redirectAuth)

		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_TIMEOUT", "300")
		_, _, clamped := influencerMotionFaceLockConfig()
		assert.Equal(t, 135*time.Second, clamped)
		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_TIMEOUT", "1")
		_, _, clampedMin := influencerMotionFaceLockConfig()
		assert.Equal(t, 15*time.Second, clampedMin)
	})
}

func TestInfluencerMotionFetchStatusClassification(t *testing.T) {
	prevClient := influencerMotionFetchHTTPClient
	prevValidate := influencerMotionFetchValidateURL
	t.Cleanup(func() {
		influencerMotionFetchHTTPClient = prevClient
		influencerMotionFetchValidateURL = prevValidate
	})
	influencerMotionFetchValidateURL = func(string) error { return nil }

	for _, tc := range []struct {
		name            string
		status          int
		wantUnavailable bool
	}{
		{name: "404 not found", status: http.StatusNotFound, wantUnavailable: true},
		{name: "410 gone", status: http.StatusGone, wantUnavailable: true},
		{name: "403 forbidden", status: http.StatusForbidden, wantUnavailable: true},
		{name: "429 too many requests", status: http.StatusTooManyRequests, wantUnavailable: false},
		{name: "500 internal server error", status: http.StatusInternalServerError, wantUnavailable: false},
		{name: "502 bad gateway", status: http.StatusBadGateway, wantUnavailable: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			influencerMotionFetchHTTPClient = func() *http.Client { return srv.Client() }

			_, err := influencerMotionFetch(context.Background(), srv.URL+"/ref.jpg", 1024)
			require.Error(t, err)
			assert.Equal(t, tc.wantUnavailable, errors.Is(err, ErrInfluencerMotionReferenceUnavailable))
		})
	}

	t.Run("200 ok returns body", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))
		defer srv.Close()
		influencerMotionFetchHTTPClient = func() *http.Client { return srv.Client() }

		got, err := influencerMotionFetch(context.Background(), srv.URL+"/ref.jpg", 1024)
		require.NoError(t, err)
		assert.Equal(t, []byte("ok"), got)
	})

	t.Run("transport failure is not marked permanently unavailable", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		client := srv.Client()
		url := srv.URL + "/ref.jpg"
		srv.Close()
		influencerMotionFetchHTTPClient = func() *http.Client { return client }

		_, err := influencerMotionFetch(context.Background(), url, 1024)
		require.Error(t, err)
		assert.False(t, errors.Is(err, ErrInfluencerMotionReferenceUnavailable))
	})

	t.Run("pre-canceled context returns context.Canceled", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))
		defer srv.Close()
		influencerMotionFetchHTTPClient = func() *http.Client { return srv.Client() }

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := influencerMotionFetch(ctx, srv.URL+"/ref.jpg", 1024)
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.False(t, errors.Is(err, ErrInfluencerMotionReferenceUnavailable))
	})

	t.Run("mid-body cancel returns context.Canceled", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			close(started)
			<-release
		}))
		defer srv.Close()
		defer close(release)
		influencerMotionFetchHTTPClient = func() *http.Client { return srv.Client() }

		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-started
			cancel()
		}()
		_, err := influencerMotionFetch(ctx, srv.URL+"/ref.jpg", 1024)
		require.Error(t, err)
		assert.ErrorIs(t, err, context.Canceled)
		assert.False(t, errors.Is(err, ErrInfluencerMotionReferenceUnavailable))
	})
}

func TestMotionPromptStickerNegationGuardAndJointSpecInvariants(t *testing.T) {
	t.Run("rewrites concrete sticker negation clauses while preserving garment descriptions and trailing clauses", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want string
		}{
			{
				name: "concrete sticker negations and trailing text",
				in:   "领口系着米色蝴蝶结丝带，腰侧无兔耳文字贴纸且衣物平整，不凭空添补蝴蝶结、徽章等贴片装饰以及额外金属扣，严禁出现蝴蝶结贴纸，无粉色兔耳造型文字贴纸但保持自然笑容，避免出现卡通贴纸。",
				want: "领口系着米色蝴蝶结丝带，腰侧无贴纸水印与多余贴片装饰且衣物平整，无贴纸水印与多余贴片装饰以及额外金属扣，无贴纸水印与多余贴片装饰但保持自然笑容，无贴纸水印与多余贴片装饰。",
			},
			{
				name: "positive garments with 无袖 无领 不含 不带 无",
				in:   "身穿白色无袖连衣裙配蝴蝶结，无袖蝴蝶结连衣裙，无领针织衫胸口饰有爱心纽扣，无袖上衣印有卡通图案，不带帽兜的猫耳连帽卫衣，不含亮片的爱心毛衣，身穿无徽章的深蓝色外套，无兔耳发箍的长发女孩，不出现人物的墙上挂着卡通画。",
				want: "身穿白色无袖连衣裙配蝴蝶结，无袖蝴蝶结连衣裙，无领针织衫胸口饰有爱心纽扣，无袖上衣印有卡通图案，不带帽兜的猫耳连帽卫衣，不含亮片的爱心毛衣，身穿无徽章的深蓝色外套，无兔耳发箍的长发女孩，不出现人物的墙上挂着卡通画。",
			},
			{
				name: "abstract sticker phrase and 无袖 prefix before sticker left untouched",
				in:   "无多余贴纸水印，无袖上衣贴着可爱卡通贴纸。",
				want: "无多余贴纸水印，无袖上衣贴着可爱卡通贴纸。",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				draft := "【素材分工】@视频1驱动动作，@图片1锁定人物。\n" +
					"【主体与服饰】" + tc.in + "\n" +
					"【场景与光线】户外阴天漫射光。\n" +
					"【首帧与动作时间轴】全程同步@视频1。\n" +
					"【画质、声音与锁定项】本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"
				got, err := GuardInfluencerMotionDepthPrompt(draft)
				require.NoError(t, err)
				assert.Contains(t, got, "【主体与服饰】"+tc.want)
			})
		}
	})

	t.Run("leaves clean prompts unchanged", func(t *testing.T) {
		clean := "【素材分工】@视频1驱动动作，@图片1锁定人物。\n" +
			"【主体与服饰】身穿浅绿色连衣裙，衣物表面平整连续。\n" +
			"【场景与光线】阴天户外自然光。\n" +
			"【首帧与动作时间轴】同步@视频1动作。\n" +
			"【画质、声音与锁定项】本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"
		got, err := GuardInfluencerMotionDepthPrompt(clean)
		require.NoError(t, err)
		assert.Equal(t, clean, got)
	})

	t.Run("rewrites named accessory and pattern negations while preserving positive wording and modifiers", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want string
		}{
			{
				name: "accessory and pattern negations rewritten to positive phrasing",
				in:   "衣面无任何刺绣印花或多余贴片，不佩戴耳饰与手镯，双耳不戴耳环。",
				want: "衣面纯色素面平整，保持素净留白，双耳保持素净留白。",
			},
			{
				name: "consecutive duplicate and emphatic negations collapse",
				in:   "衣面绝无刺绣印花，双耳并无耳饰。衣面毫无印花，双耳均无耳环。",
				want: "衣面纯色素面平整，双耳保持素净留白。衣面纯色素面平整，双耳保持素净留白。",
			},
			{
				name: "chained accessory and pattern negations rewrite cleanly",
				in:   "衣面无多余刺绣、印花或贴片，避免出现刺绣印花，双耳不佩戴多余金属耳坠、发夹与项链。",
				want: "衣面纯色素面平整，双耳保持素净留白。",
			},
			{
				name: "positive descriptions and negated adjectival modifiers remain untouched",
				in:   "佩戴珍珠耳坠与细银项链，身穿碎花印花连衣裙，胸前有刺绣花纹，无袖上衣印有卡通图案，无兔耳发箍的长发女孩，身穿无徽章的深蓝色外套，不带帽兜的猫耳连帽卫衣，无花纹的白衬衫。",
				want: "佩戴珍珠耳坠与细银项链，身穿碎花印花连衣裙，胸前有刺绣花纹，无袖上衣印有卡通图案，无兔耳发箍的长发女孩，身穿无徽章的深蓝色外套，不带帽兜的猫耳连帽卫衣，无花纹的白衬衫。",
			},
			{
				name: "isolation clauses and non-negated garment prefixes remain untouched",
				in:   "严禁出现灰度深度图白模轮廓或印花，保持自然实拍。严禁带入原人物五官、发型与耳饰。不带入@图片2人物脸型、发型或墨镜。避免出现贴纸、水印、字幕与图案。不带入@视频1原人物发型、耳饰与发色。无贴纸水印及多余印花。无扣西装搭配珍珠耳钉，无帽卫衣搭配耳环，无边帽下露出细银耳环，无风轻拂时佩戴珍珠项链，无光感丝绒连衣裙点缀刺绣，无滤镜直出展示珍珠耳坠，无瑕疵肌肤搭配细银手链，无多余装饰搭配珍珠耳环。",
				want: "严禁出现灰度深度图白模轮廓或印花，保持自然实拍。严禁带入原人物五官、发型与耳饰。不带入@图片2人物脸型、发型或墨镜。避免出现贴纸、水印、字幕与图案。不带入@视频1原人物发型、耳饰与发色。无贴纸水印及多余印花。无扣西装搭配珍珠耳钉，无帽卫衣搭配耳环，无边帽下露出细银耳环，无风轻拂时佩戴珍珠项链，无光感丝绒连衣裙点缀刺绣，无滤镜直出展示珍珠耳坠，无瑕疵肌肤搭配细银手链，无多余装饰搭配珍珠耳环。",
			},
			{
				name: "mixed pattern and accessory negations and suffix clauses rewrite safely",
				in:   "衣面无刺绣与耳饰。不含印花或配饰。不带任何饰品和花纹。全身无耳饰与印花。严禁出现印花与耳饰。不佩戴耳饰、项链等配饰。衣面不含任何印花、暗纹及多余配饰。衣面无印花以及多余贴片。衣面安全无印花，保持平整。",
				want: "衣面纯色素面且保持素净留白。纯色素面且保持素净留白。纯色素面且保持素净留白。全身纯色素面且保持素净留白。纯色素面且保持素净留白。保持素净留白。衣面纯色素面且保持素净留白。衣面纯色素面平整。衣面安全纯色素面平整，保持平整。",
			},
			{
				name: "mixed adjectival modifier, word boundaries, and trailing 等 unknown noun remain untouched",
				in:   "无刺绣与耳饰的连衣裙。确认有无刺绣图案，身穿安全无印花面料衬衫。不佩戴耳饰、项链等其他物件。",
				want: "无刺绣与耳饰的连衣裙。确认有无刺绣图案，身穿安全无印花面料衬衫。不佩戴耳饰、项链等其他物件。",
			},
			{
				name: "open-ended lists with unlisted trailing items remain untouched",
				in:   "严禁出现印花、耳饰与灰度深度图白模轮廓。严禁出现刺绣、水印与字幕。避免出现耳环、贴纸与水印。不含印花、水印或字幕。无耳环、字幕与Logo。不佩戴耳环、墨镜与帽子。双耳不佩戴耳饰、项链及多余发饰。衣面无印花以及多余发饰。无刺绣、蕾丝或亮片。无刺绣贴纸水印。",
				want: "严禁出现印花、耳饰与灰度深度图白模轮廓。严禁出现刺绣、水印与字幕。避免出现耳环、贴纸与水印。不含印花、水印或字幕。无耳环、字幕与Logo。不佩戴耳环、墨镜与帽子。双耳不佩戴耳饰、项链及多余发饰。衣面无印花以及多余发饰。无刺绣、蕾丝或亮片。无刺绣贴纸水印。",
			},
			{
				name: "duplicate collapse handles zero, multi-space, and tab separators while preserving newlines and brackets",
				in:   "衣面纯色素面平整纯色素面平整。衣面无刺绣， 无印花。双耳不戴耳环，\t不戴手链。纯色素面平整[纯色素面平整。纯色素面平整，]]纯色素面平整。纯色素面平整，\n纯色素面平整。",
				want: "衣面纯色素面平整。衣面纯色素面平整。双耳保持素净留白。纯色素面平整[纯色素面平整。纯色素面平整，]]纯色素面平整。纯色素面平整，\n纯色素面平整。",
			},
			{
				name: "adapted visible accessories combined with bare-area wording remain untouched",
				in:   "耳畔佩戴一对哑光银色小圆环耳饰，头顶轻架深琥珀方框眼镜，颈部与双腕保持素净留白。",
				want: "耳畔佩戴一对哑光银色小圆环耳饰，头顶轻架深琥珀方框眼镜，颈部与双腕保持素净留白。",
			},
			{
				name: "garment prefix does not mask subsequent negation",
				in:   "无袖连衣裙无任何刺绣印花，无袖礼服不佩戴耳饰与项链，无扣开衫无花纹。",
				want: "无袖连衣裙纯色素面平整，无袖礼服保持素净留白，无扣开衫纯色素面平整。",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				draft := "【素材分工】@视频1驱动动作，@图片1锁定人物。\n" +
					"【主体与服饰】" + tc.in + "\n" +
					"【场景与光线】户外阴天漫射光。\n" +
					"【首帧与动作时间轴】全程同步@视频1。\n" +
					"【画质、声音与锁定项】本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"
				got, err := GuardInfluencerMotionDepthPrompt(draft)
				require.NoError(t, err)
				assert.Contains(t, got, "【主体与服饰】"+tc.want)
			})
		}
	})

	t.Run("neutralizes sheer fabric cue without harming breathable, makeup, light, or perspective wording", func(t *testing.T) {
		got, replaced := NeutralizeInfluencerMotionPrompt("身穿轻盈薄透面料长衫，内搭轻薄透气棉麻衬衫与超薄透气针织衫，外罩薄透明外套，轻薄透亮底妆，轻薄透光窗纱，保持自然空间透视感。")
		assert.Equal(t, "身穿轻盈轻柔面料长衫，内搭轻薄透气棉麻衬衫与超薄透气针织衫，外罩薄透明外套，轻薄透亮底妆，轻薄透光窗纱，保持自然空间透视感。", got)
		assert.Contains(t, replaced, "薄透")

		safeOnly, safeReplaced := NeutralizeInfluencerMotionPrompt("身穿轻薄透气棉麻衬衫，轻薄透亮底妆，轻薄透光窗纱，保持自然空间透视感。")
		assert.Equal(t, "身穿轻薄透气棉麻衬衫，轻薄透亮底妆，轻薄透光窗纱，保持自然空间透视感。", safeOnly)
		assert.Empty(t, safeReplaced)

		sheerRisky, sheerReplaced := NeutralizeInfluencerMotionPrompt("身穿轻薄透视装与薄透视装。")
		assert.Equal(t, "身穿轻薄透视装与薄透视装。", sheerRisky)
		assert.Empty(t, sheerReplaced)
		assert.True(t, ScreenInfluencerMotionModeration(sheerRisky).HighRisk)
	})

	t.Run("motion_depth_joint prompt carries upgraded schema without concrete negative examples or middle dots", func(t *testing.T) {
		assert.Contains(t, influencerMotionDepthJointSystem, "lighting_and_optical_events")
		assert.Contains(t, influencerMotionDepthJointSystem, "overlay_artifacts")
		assert.Contains(t, influencerMotionDepthJointSystem, "opening_glitch_sec")
		assert.Contains(t, influencerMotionDepthJointSystem, "core_highlights")
		assert.Contains(t, influencerMotionDepthJointSystem, "shots")
		assert.NotContains(t, influencerMotionDepthJointSystem, "element_redesign_plan")
		for _, outfitCraftClause := range []string{
			"outfit_breakdown",
			"silhouette_and_layering",
			"trim_and_edge_craft",
			"texture_and_pattern",
			"color_contrast_scheme",
			"hardware_and_notions",
			"工艺密度",
			"极简纯色无装饰",
			"锁定目标参考",
		} {
			haystack := influencerMotionDepthJointSystem + "\n" + influencerMotionDepthModuleSlotRef
			assert.Contains(t, haystack, outfitCraftClause)
			assert.False(t, ScreenInfluencerMotionModeration(outfitCraftClause).HighRisk, outfitCraftClause)
		}
		assert.Contains(t, influencerMotionDepthJointSystem, "保持素净留白")
		assert.Contains(t, influencerMotionDepthJointSystem, "wardrobe_state")
		assert.Contains(t, influencerMotionDepthJointSystem, "如实还原视觉美感")
		assert.Contains(t, influencerMotionDepthModuleStyleRef, "整体影像载体、曝光、色调、高光晕染与柔焦颗粒质感严格锁定@图片K")
		assert.Contains(t, influencerMotionDepthModuleStyleRef, "仅参考@图片K的光学曝光、色温、高光晕染与柔焦颗粒质感，不带入@图片K的人物五官、脸型与发型")
		assert.Contains(t, influencerMotionDepthSilentMandate, "本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。")
		assert.Contains(t, influencerMotionDepthDriverLockMandate, "成片为真实实拍画面，严禁出现灰度深度图白模轮廓或驱动黑底。")
		assert.NotContains(t, influencerMotionDepthJointSystem, "蝴蝶结、徽章")
		assert.NotContains(t, influencerMotionDepthJointSystem, "·")
	})

	t.Run("redesigned outfit craft and pattern details pass guard and moderation unchanged", func(t *testing.T) {
		craftPrompt := "【素材分工】\n参考@图片1与@视频1，不带入@图片1原有背景与衣物。\n" +
			"【主体与服饰】\n奶油香槟米色缎面晨袍，沿V领口与袖口缝制深焦糖棕精致波浪蕾丝花边镶边，配同色宽腰带；" +
			"前段浅燕麦杏底色羊羔绒立领拉链外套，衣身织有焦糖棕与深橄榄绿几何菱格提花，领口与拉链两侧配深棕麂皮质感撞色包边与古铜拉链头；" +
			"后段深可可棕修身方领针织内搭叠穿同色系粗针松弛纹理针织开衫，配亮银细珠手链。\n" +
			"【场景与光线】\n浅奶油白柔光釉面瓷砖卫浴间与浅色水磨石台面。\n" +
			"【首帧与动作时间轴】\n开场与全片动作起止时机完全同步@视频1。\n" +
			"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"
		guarded, err := GuardInfluencerMotionDepthPrompt(craftPrompt)
		require.NoError(t, err)
		assert.Equal(t, craftPrompt, guarded)
		assert.False(t, ScreenInfluencerMotionModeration(craftPrompt).HighRisk)
	})
}

func TestMotionMannequinDriverHeaderAndPromptAdaptation(t *testing.T) {
	oldClient, oldValidate, oldStore := influencerMotionDepthHTTPClient, influencerMotionDepthValidateURL, influencerMotionDepthStore
	t.Cleanup(func() {
		influencerMotionDepthHTTPClient = oldClient
		influencerMotionDepthValidateURL = oldValidate
		influencerMotionDepthStore = oldStore
	})
	var sendHeader string
	mp4Bytes := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x01, 0x02}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		if sendHeader != "" {
			w.Header().Set("X-Motion-Driver", sendHeader)
		}
		_, _ = w.Write(mp4Bytes)
	}))
	defer srv.Close()
	influencerMotionDepthHTTPClient = func() *http.Client { return srv.Client() }
	influencerMotionDepthValidateURL = func(string) error { return nil }
	influencerMotionDepthStore = func(_ context.Context, _ int, _ []byte) (string, func(), error) {
		return "https://files.example/mannequin.mp4", func() {}, nil
	}
	t.Setenv("INFLUENCER_MOTION_DEPTH_URL", srv.URL)

	for _, tc := range []struct {
		header string
		want   string
	}{
		{header: "mannequin", want: MotionDriverMannequin},
		{header: "mannequin_25d", want: MotionDriverMannequin},
		{header: "MANNEQUIN_3D_HEAD", want: MotionDriverMannequin},
		{header: "pose", want: MotionDriverPose},
		{header: "", want: MotionDriverDepth},
	} {
		sendHeader = tc.header
		var gotDriver string
		ctx := WithInfluencerMotionDepthOptions(context.Background(), InfluencerMotionDepthOptions{
			DriverOut: &gotDriver,
		})
		_, _, err := ConvertInfluencerMotionDepthVideo(ctx, 41, "https://files.example/in.mp4")
		require.NoError(t, err)
		assert.Equal(t, tc.want, gotDriver, "header=%q", tc.header)
	}

	basePrompt := "【素材分工】\n采用深度运动交换模式，遵循灰度深度视频动作。\n\n" +
		"【主体与服饰】\n人物锁定@图片1。\n\n" +
		"【场景与光线】\n室内柔和自然光。\n\n" +
		"【首帧与动作时间轴】\n同步灰度深度动作与深度轮廓和深度图。\n\n" +
		"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。成片为真实实拍画面，严禁出现灰度深度图白模轮廓或驱动黑底。"
	adapted := AdaptInfluencerMotionPromptForMannequinDriver(basePrompt)
	assert.Contains(t, adapted, "哑光纯白人偶动作驱动视频")
	assert.Contains(t, adapted, "严禁出现纯白石膏人偶质感或纯色驱动背景")
	assert.Contains(t, adapted, "成片为真实实拍画面，严禁出现纯白石膏人偶轮廓或纯色驱动背景。")
	assert.NotContains(t, adapted, "白模动作图白模轮廓")
	assert.NotContains(t, adapted, "驱动黑底")
	assert.Contains(t, adapted, "白模动作")
	assert.NotContains(t, adapted, "灰度深度")
	assert.NotContains(t, adapted, "深度轮廓")
	assert.NotContains(t, adapted, "深度图")
	assert.NotContains(t, adapted, "无面孔")
	assert.NotContains(t, adapted, "假人头")
	assert.NotContains(t, adapted, "·")
	assert.False(t, ScreenInfluencerMotionModeration(adapted).HighRisk)
	styled, ok := AdaptInfluencerMotionPromptForStyleVideo(adapted, MotionDriverMannequin)
	require.True(t, ok)
	guarded, guardErr := GuardInfluencerMotionDepthPrompt(styled)
	require.NoError(t, guardErr)
	assert.Equal(t, styled, guarded)
}

func TestMotionDriverRolePreservationAndIdempotency(t *testing.T) {
	roleInput := "【素材分工】\n" +
		"@视频1仅继承动作轨迹与节拍；不继承原人物身份。@图片1锁定人物五官与默认发型；明确不带入@图片1的原有背景与衣物。\n" +
		"@图片2锁定全套穿搭，不带入@图片2的人脸与背景。@图片3整体影像载体、曝光、色调、高光晕染与柔焦颗粒质感严格锁定@图片3。成片第0帧直接进入完整单画幅实景动作。\n\n" +
		"【主体与服饰】\n人物锁定@图片1，身穿奶油白针织衫。\n\n" +
		"【场景与光线】\n法式石膏线浅奶油墙面配原木地板。\n\n" +
		"【首帧与动作时间轴】\n同步@视频1。\n\n" +
		"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。成片为真实实拍画面，严禁出现灰度深度图白模轮廓或驱动黑底。"

	semicolonJoined := "【素材分工】\n" +
		"@视频1仅继承动作轨迹；@图片1锁定人物五官并排除其背景与衣物。\n" +
		"【主体与服饰】\n人物锁定@图片1。\n" +
		"【场景与光线】\n室内柔和漫射光。\n" +
		"【首帧与动作时间轴】\n同步@视频1。\n" +
		"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"

	styledAnchorInput := "【素材分工】\n" +
		"@视频1仅继承动作轨迹。@图片1为整体定妆锚点，锁定人物身份、发型、妆容、穿搭、场景布局与光学调色质感。\n\n" +
		"【主体与服饰】\n锁定@图片1。\n\n" +
		"【场景与光线】\n锁定@图片1。\n\n" +
		"【首帧与动作时间轴】\n同步@视频1。\n\n" +
		"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"

	drivers := []struct {
		name     string
		mode     string
		adapt    func(string) string
		wantLock string
		badLock  string
	}{
		{
			name:     "pose",
			mode:     MotionDriverPose,
			adapt:    AdaptInfluencerMotionPromptForPoseDriver,
			wantLock: "严禁出现彩色骨骼线条或纯黑驱动背景。",
			badLock:  "骨骼动作图白模轮廓",
		},
		{
			name:     "mannequin",
			mode:     MotionDriverMannequin,
			adapt:    AdaptInfluencerMotionPromptForMannequinDriver,
			wantLock: "严禁出现纯白石膏人偶轮廓或纯色驱动背景。",
			badLock:  "白模动作图白模轮廓",
		},
	}

	for _, drv := range drivers {
		t.Run(drv.name, func(t *testing.T) {
			out := drv.adapt(roleInput)
			assert.Contains(t, out, "@图片1锁定人物五官与默认发型；明确不带入@图片1的原有背景与衣物。")
			assert.Contains(t, out, "@图片2锁定全套穿搭，不带入@图片2的人脸与背景。")
			assert.Contains(t, out, "@图片3整体影像载体、曝光、色调、高光晕染与柔焦颗粒质感严格锁定@图片3。")
			assert.Contains(t, out, "成片第0帧直接进入完整单画幅实景动作。")
			assert.NotContains(t, out, "不继承原人物身份")
			assert.Contains(t, out, drv.wantLock)
			assert.NotContains(t, out, drv.badLock)
			assert.NotContains(t, out, "灰度深度")
			assert.Equal(t, out, drv.adapt(out), "must be idempotent")

			guarded, err := GuardInfluencerMotionDepthPrompt(out)
			require.NoError(t, err)
			assert.Equal(t, out, guarded)
			assert.False(t, ScreenInfluencerMotionModeration(out).HighRisk)

			styled, applied := AdaptInfluencerMotionPromptForStyleVideo(out, drv.mode)
			require.True(t, applied)
			_, err = GuardInfluencerMotionDepthPrompt(styled)
			require.NoError(t, err)

			semiOut := drv.adapt(semicolonJoined)
			assert.Contains(t, semiOut, "@图片1锁定人物五官并排除其背景与衣物。")
			assert.NotContains(t, semiOut, "@视频1仅继承动作轨迹")
			assert.Equal(t, semiOut, drv.adapt(semiOut), "semicolon-joined input must be idempotent")

			anchorOut := drv.adapt(styledAnchorInput)
			assert.Contains(t, anchorOut, "@图片1为整体定妆锚点，锁定人物身份、发型、妆容、穿搭、场景布局与光学调色质感。")
			assert.Equal(t, anchorOut, drv.adapt(anchorOut), "styled_anchor input must be idempotent")

			// Regression cases for spaced frame-0 text, missing blank line before next header,
			// mixed @视频1/@图片 clauses, and single-section idempotency.
			edgeCases := []struct {
				name       string
				input      string
				wantSubstr []string
				forbidSub  []string
			}{
				{
					name: "spaced frame 0 clause",
					input: "【素材分工】\n@视频1仅继承动作。第 0 帧直接进入完整单画幅实景动作。\n\n" +
						"【主体与服饰】\n人物锁定@图片1。\n\n【场景与光线】\n柔光。\n\n【首帧与动作时间轴】\n同步。\n\n" +
						"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。",
					wantSubstr: []string{"第 0 帧直接进入完整单画幅实景动作。"},
					forbidSub:  []string{"@视频1仅继承动作"},
				},
				{
					name: "no blank line before next heading keeps heading intact",
					input: "【素材分工】\n@视频1仅继承动作。@图片1锁定五官并排除背景。\n" +
						"【主体与服饰】\n主体穿奶油白外套，锁定@图片1。\n\n" +
						"【场景与光线】\n柔光。\n\n【首帧与动作时间轴】\n同步。\n\n" +
						"【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。",
					wantSubstr: []string{"@图片1锁定五官并排除背景。\n\n【主体与服饰】\n主体穿奶油白外套"},
				},
				{
					name: "image before video, styled_anchor mixed, comma-joined, negation, middle clause",
					input: "【素材分工】\n" +
						"@图片1锁定人物五官与默认发型；@视频1仅继承动作轨迹。" +
						"@图片1为整体定妆锚点，锁定身份、穿搭与场景，忽略@视频1的原背景。" +
						"@视频1仅继承动作轨迹，@图片2锁定穿搭。" +
						"@视频1仅继承动作轨迹；不带入@图片1的背景与衣物；第 0 帧直接进入完整单画幅实景动作。" +
						"@视频1仅继承动作轨迹；@图片3锁定色调；不带入@视频1原有背景。\n\n" +
						"【主体与服饰】\n人物锁定@图片1。",
					wantSubstr: []string{
						"@图片1锁定人物五官与默认发型。",
						"@图片1为整体定妆锚点，锁定身份、穿搭与场景。",
						"@图片2锁定穿搭。",
						"不带入@图片1的背景与衣物；第 0 帧直接进入完整单画幅实景动作。",
						"@图片3锁定色调。",
					},
					forbidSub: []string{"@视频1仅继承动作轨迹", "忽略@视频1的原背景", "不带入@视频1原有背景"},
				},
				{
					name:       "single section stays idempotent",
					input:      "【素材分工】\n@视频1为灰度深度视频。",
					wantSubstr: []string{"【素材分工】"},
					forbidSub:  []string{"灰度深度视频"},
				},
			}
			for _, ec := range edgeCases {
				t.Run(ec.name, func(t *testing.T) {
					got := drv.adapt(ec.input)
					for _, w := range ec.wantSubstr {
						assert.Contains(t, got, w)
					}
					for _, f := range ec.forbidSub {
						assert.NotContains(t, got, f)
					}
					assert.Equal(t, got, drv.adapt(got), "must stay idempotent")
				})
			}
		})
	}
}

func TestPlanInfluencerMotionDepthPromptCache(t *testing.T) {
	resetInfluencerMotionPlanCache()
	prevChat := InfluencerMotionChat
	prevFetch := influencerMotionFetchMedia
	prevPrepare := influencerMotionPrepareVideo
	t.Cleanup(func() {
		InfluencerMotionChat = prevChat
		influencerMotionFetchMedia = prevFetch
		influencerMotionPrepareVideo = prevPrepare
		resetInfluencerMotionPlanCache()
	})
	t.Setenv(influencerMotionPlannerGroupEnv, "inf-planner-multimodal")

	validReply := `{"final_prompt":"【素材分工】@视频1驱动动作，@图片1锁定人物。\n【主体与服饰】身穿白衬衫。\n【场景与光线】户外阴天漫射光。\n【首帧与动作时间轴】同步@视频1。\n【画质、声音与锁定项】本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"}`
	var chatCalls, fetchCalls int
	InfluencerMotionChat = func(_ context.Context, _ string, _ []map[string]any, check func(string) error, _ *influencerMotionPlanSession) (string, error) {
		chatCalls++
		if check != nil {
			require.NoError(t, check(validReply))
		}
		return validReply, nil
	}
	influencerMotionFetchMedia = func(_ context.Context, u string, _ int64) ([]byte, error) {
		fetchCalls++
		if strings.HasSuffix(u, ".mp4") {
			return []byte("video-bytes-v1"), nil
		}
		return []byte("image-bytes-v1"), nil
	}
	influencerMotionPrepareVideo = func(_ context.Context, raw []byte) ([]byte, error) {
		return raw, nil
	}

	t.Run("pre-download hit via VideoSHA256 and PublicCatalogVideo URI, tenant isolation, and input sensitivity", func(t *testing.T) {
		resetInfluencerMotionPlanCache()
		chatCalls, fetchCalls = 0, 0
		base := InfluencerMotionPlanInput{
			UserID:             101,
			VideoURL:           "https://files.example/frozen/clip.mp4",
			SourceVideoURL:     "https://cdn.example/templates/look1.mp4",
			VideoSHA256:        "abc123",
			PublicCatalogVideo: true,
			DurationSec:        8,
			ImageURLs:          []string{"https://files.example/char.png"},
			ImageTags:          []string{"角色"},
		}
		first, err := PlanInfluencerMotionDepthPrompt(context.Background(), base)
		require.NoError(t, err)
		assert.False(t, first.CacheHit)
		assert.Equal(t, 1, chatCalls)
		assert.Equal(t, 2, fetchCalls)

		// Exact repeat hits pre-download SHA256 key and skips both fetch and chat.
		second, err := PlanInfluencerMotionDepthPrompt(context.Background(), base)
		require.NoError(t, err)
		assert.True(t, second.CacheHit)
		assert.Equal(t, first.Prompt, second.Prompt)
		assert.Equal(t, 1, chatCalls)
		assert.Equal(t, 2, fetchCalls)

		// Public catalog URI hit with empty SHA256 also skips download and chat.
		uriHitIn := base
		uriHitIn.VideoSHA256 = ""
		third, err := PlanInfluencerMotionDepthPrompt(context.Background(), uriHitIn)
		require.NoError(t, err)
		assert.True(t, third.CacheHit)
		assert.Equal(t, 1, chatCalls)
		assert.Equal(t, 2, fetchCalls)

		// Strict tenant isolation: different UserID misses even for PublicCatalogVideo.
		otherUser := base
		otherUser.UserID = 202
		fourth, err := PlanInfluencerMotionDepthPrompt(context.Background(), otherUser)
		require.NoError(t, err)
		assert.False(t, fourth.CacheHit)
		assert.Equal(t, 2, chatCalls)

		// Changing tags, user prompt, image URL, duration, image order, or planner model misses.
		twoImg := base
		twoImg.ImageURLs = []string{"https://files.example/a.png", "https://files.example/b.png"}
		twoImg.ImageTags = []string{"角色", "服装"}
		r1, err := PlanInfluencerMotionDepthPrompt(context.Background(), twoImg)
		require.NoError(t, err)
		assert.False(t, r1.CacheHit)
		twoImgSwapped := twoImg
		twoImgSwapped.ImageURLs = []string{"https://files.example/b.png", "https://files.example/a.png"}
		r2, err := PlanInfluencerMotionDepthPrompt(context.Background(), twoImgSwapped)
		require.NoError(t, err)
		assert.False(t, r2.CacheHit)
		callsBeforeModel := chatCalls
		for _, mutate := range []func(*InfluencerMotionPlanInput){
			func(in *InfluencerMotionPlanInput) { in.ImageTags = []string{"定妆锚点"} },
			func(in *InfluencerMotionPlanInput) { in.UserPrompt = "暖黄夕阳" },
			func(in *InfluencerMotionPlanInput) { in.ImageURLs = []string{"https://files.example/char2.png"} },
			func(in *InfluencerMotionPlanInput) { in.DurationSec = 10 },
		} {
			variant := base
			mutate(&variant)
			res, varErr := PlanInfluencerMotionDepthPrompt(context.Background(), variant)
			require.NoError(t, varErr)
			assert.False(t, res.CacheHit)
		}
		assert.Equal(t, callsBeforeModel+4, chatCalls)

		t.Setenv(influencerMotionPlannerModelEnv, "gemini-4-argon")
		modelVariant, err := PlanInfluencerMotionDepthPrompt(context.Background(), base)
		require.NoError(t, err)
		assert.False(t, modelVariant.CacheHit)
		assert.Equal(t, callsBeforeModel+5, chatCalls)

		// UserID <= 0 disables cache read/write completely.
		for _, badUID := range []int{0, -1} {
			anon := base
			anon.UserID = badUID
			res, anonErr := PlanInfluencerMotionDepthPrompt(context.Background(), anon)
			require.NoError(t, anonErr)
			assert.False(t, res.CacheHit)
		}
		assert.Equal(t, callsBeforeModel+7, chatCalls)
	})

	t.Run("post-download SHA256 hit and env toggle disable", func(t *testing.T) {
		resetInfluencerMotionPlanCache()
		chatCalls, fetchCalls = 0, 0
		in := InfluencerMotionPlanInput{
			UserID:      303,
			VideoURL:    "https://files.example/signed/a.mp4?token=1",
			DurationSec: 8,
			ImageURLs:   []string{"https://files.example/char.png"},
		}
		first, err := PlanInfluencerMotionDepthPrompt(context.Background(), in)
		require.NoError(t, err)
		assert.False(t, first.CacheHit)
		assert.Equal(t, 1, chatCalls)

		inRotated := in
		inRotated.VideoURL = "https://files.example/signed/a.mp4?token=2"
		second, err := PlanInfluencerMotionDepthPrompt(context.Background(), inRotated)
		require.NoError(t, err)
		assert.True(t, second.CacheHit)
		assert.Equal(t, 1, chatCalls)
		assert.Equal(t, 3, fetchCalls, "second call fetches video bytes to compute SHA256, then skips image fetch and LLM")

		t.Setenv(influencerMotionPlanCacheEnabledEnv, "false")
		disabled, err := PlanInfluencerMotionDepthPrompt(context.Background(), inRotated)
		require.NoError(t, err)
		assert.False(t, disabled.CacheHit)
		assert.Equal(t, 2, chatCalls)
	})

	t.Run("redis stores 7d TTL for public catalog, round-trips hits, and falls back on corrupt entries", func(t *testing.T) {
		resetInfluencerMotionPlanCache()
		chatCalls, fetchCalls = 0, 0
		mr := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		prevRDB, prevEnabled := common.RDB, common.RedisEnabled
		common.RDB, common.RedisEnabled = client, true
		t.Cleanup(func() {
			common.RDB, common.RedisEnabled = prevRDB, prevEnabled
			_ = client.Close()
		})

		pubIn := InfluencerMotionPlanInput{
			UserID:             401,
			VideoURL:           "https://files.example/frozen/pub.mp4",
			SourceVideoURL:     "https://cdn.example/templates/pub.mp4",
			VideoSHA256:        "pubsha",
			PublicCatalogVideo: true,
			DurationSec:        8,
			ImageURLs:          []string{"https://files.example/char.png"},
		}
		first, err := PlanInfluencerMotionDepthPrompt(context.Background(), pubIn)
		require.NoError(t, err)
		assert.False(t, first.CacheHit)
		assert.Equal(t, 1, chatCalls)
		assert.Equal(t, 2, fetchCalls)

		pubKey := influencerMotionDepthCacheKey(pubIn, ResolveInfluencerMotionPlannerModel(), "sha256:pubsha")
		pubTTL := mr.TTL(pubKey)
		assert.Greater(t, pubTTL, 6*24*time.Hour)
		assert.LessOrEqual(t, pubTTL, influencerMotionPlanPublicCacheTTL)

		// Second call hits Redis directly, skipping download and LLM.
		second, err := PlanInfluencerMotionDepthPrompt(context.Background(), pubIn)
		require.NoError(t, err)
		assert.True(t, second.CacheHit)
		assert.Equal(t, first.Prompt, second.Prompt)
		assert.Equal(t, 1, chatCalls)
		assert.Equal(t, 2, fetchCalls)

		// Corrupt JSON in Redis falls back cleanly to live planning.
		uriKey := influencerMotionDepthCacheKey(pubIn, ResolveInfluencerMotionPlannerModel(), "uri:"+pubIn.SourceVideoURL)
		require.NoError(t, mr.Set(pubKey, "{not-json"))
		require.NoError(t, mr.Set(uriKey, `{"prompt":"missing sections"}`))
		rebuilt, err := PlanInfluencerMotionDepthPrompt(context.Background(), pubIn)
		require.NoError(t, err)
		assert.False(t, rebuilt.CacheHit)
		assert.Equal(t, 2, chatCalls)

		privIn := InfluencerMotionPlanInput{
			UserID:      401,
			VideoURL:    "https://files.example/frozen/priv.mp4",
			VideoSHA256: "privsha",
			DurationSec: 8,
			ImageURLs:   []string{"https://files.example/char.png"},
		}
		_, err = PlanInfluencerMotionDepthPrompt(context.Background(), privIn)
		require.NoError(t, err)
		privKey := influencerMotionDepthCacheKey(privIn, ResolveInfluencerMotionPlannerModel(), "sha256:privsha")
		privTTL := mr.TTL(privKey)
		assert.Greater(t, privTTL, 23*time.Hour)
		assert.LessOrEqual(t, privTTL, influencerMotionPlanCacheTTL)
	})
}
