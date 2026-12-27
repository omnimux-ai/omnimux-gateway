package service

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// fork: deterministic moderation neutralization, cue pre-screen, and bounded
// one-pass safe rewrite for motion prompts before upstream Seedance 2.5 submit.

//go:embed influencer_motion_prompts/moderation_rewrite.txt
var influencerMotionModerationRewriteSystem string

const influencerMotionModerationStackThreshold = 3

// InfluencerMotionModerationHit records matched moderation cues in one risk class.
type InfluencerMotionModerationHit struct {
	Class    string
	Severity string
	Matches  []string
}

// InfluencerMotionModerationReport summarizes pre-submit moderation risk and
// any deterministic lexical neutralizations applied.
type InfluencerMotionModerationReport struct {
	HighRisk         bool
	Hits             []InfluencerMotionModerationHit
	Neutralized      bool
	NeutralizedTerms []string
}

// Classes returns the matched moderation class names in scan order.
func (r InfluencerMotionModerationReport) Classes() []string {
	if len(r.Hits) == 0 {
		return nil
	}
	classes := make([]string, 0, len(r.Hits))
	for _, hit := range r.Hits {
		classes = append(classes, hit.Class)
	}
	return classes
}

// Terms returns all unique matched cues across all classes in scan order.
func (r InfluencerMotionModerationReport) Terms() []string {
	if len(r.Hits) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var terms []string
	for _, hit := range r.Hits {
		for _, match := range hit.Matches {
			if !seen[match] {
				seen[match] = true
				terms = append(terms, match)
			}
		}
	}
	return terms
}

func (r InfluencerMotionModerationReport) riskScore() int {
	score := 0
	hasHighClass := false
	for _, hit := range r.Hits {
		if hit.Severity == "high" {
			hasHighClass = true
			score += 10 * len(hit.Matches)
		} else {
			score += len(hit.Matches)
		}
	}
	if r.HighRisk && !hasHighClass {
		score += 5
	}
	return score
}

type influencerMotionModerationClass struct {
	class    string
	severity string
	cues     []string
}

var influencerMotionModerationClasses = []influencerMotionModerationClass{
	{
		class:    "revealing_attire_body",
		severity: "high",
		cues: []string{
			"半透明薄纱", "透明头纱", "透视装", "透明纱",
			"抹胸", "低胸", "深V", "深v",
			"裸露", "半裸", "全裸", "乳沟", "酥胸",
			"比基尼", "情趣", "文胸", "胸罩", "内衣",
		},
	},
	{
		class:    "eerie_horror",
		severity: "high",
		cues:     []string{"无面孔", "假人头", "恶魔", "附身", "血腥", "僵尸", "闹鬼", "厉鬼"},
	},
	{
		class:    "weapon",
		severity: "high",
		cues:     []string{"霰弹枪", "菜刀", "匕首", "砍刀", "利刃", "手枪", "步枪", "枪口", "子弹", "砍杀"},
	},
	{
		class:    "injury",
		severity: "high",
		cues:     []string{"流血", "鲜血", "血迹", "伤口", "割伤", "淤青", "尸体", "血泊"},
	},
	{
		class:    "crime",
		severity: "high",
		cues:     []string{"闯入行凶", "绑架", "人质", "抢劫", "谋杀", "杀人", "袭警", "持械"},
	},
	{
		class:    "intimacy_sensual",
		severity: "medium",
		cues: []string{
			"眼中含蓄湿润", "皮肤光洁", "肌肤光洁",
			"亲密姿态", "亲密接触", "亲密互动", "温柔依偎", "柔情对视",
			"眼神湿润", "眼眶湿润", "双眸湿润",
			"亲密", "依偎", "柔情", "暧昧", "娇媚", "撩人", "诱惑", "挑逗", "轻抚",
		},
	},
	{
		class:    "body_framing",
		severity: "medium",
		cues:     []string{"大腿根", "肩胸", "胸前", "胸部", "胸口", "腰臀", "纹身"},
	},
	{
		class:    "minor",
		severity: "medium",
		cues:     []string{"未成年", "小学生", "中学生", "儿童", "幼童", "少年", "少女"},
	},
	{
		class:    "institution",
		severity: "medium",
		cues:     []string{"律师事务所", "离婚协议", "手术室", "法院", "审讯", "监狱", "病床", "警服"},
	},
	{
		class:    "substance",
		severity: "medium",
		cues:     []string{"香烟", "抽烟", "吸烟", "喝醉", "醉酒", "毒品", "赌场", "赌博"},
	},
}

type influencerMotionReplacement struct {
	from string
	to   string
}

var influencerMotionLexicalReplacements = []influencerMotionReplacement{
	{from: "无面孔人台模特形象", to: "展示人台形象"},
	{from: "无面孔人台模特", to: "展示人台"},
	{from: "无面孔人台", to: "展示人台"},
	{from: "无面孔模特", to: "展示模型"},
	{from: "无面孔", to: "纯白展示"},
	{from: "白色透明头纱轮廓", to: "原视频头饰轮廓"},
	{from: "白色透明头纱", to: "原视频头饰"},
	{from: "透明头纱轮廓", to: "原视频头饰轮廓"},
	{from: "透明头纱", to: "原视频头饰"},
	{from: "半透明薄纱", to: "轻盈薄纱"},
	{from: "透明纱", to: "轻盈薄纱"},
	{from: "抹胸礼服领口边缘", to: "原视频礼服轮廓"},
	{from: "抹胸礼服", to: "原视频礼服"},
	{from: "抹胸", to: "礼服"},
	{from: "低胸礼服", to: "礼服"},
	{from: "低胸", to: "圆领"},
	{from: "肩胸以上", to: "肩部以上"},
	{from: "胸前花束", to: "手持花束"},
	{from: "手臂纹身", to: "手臂装饰图案"},
	{from: "皮肤光洁自然", to: "状态自然"},
	{from: "皮肤光洁", to: "状态自然"},
	{from: "肌肤光洁", to: "状态自然"},
	{from: "眼中含蓄湿润", to: "眼神清澈柔和"},
	{from: "眼神湿润", to: "眼神清澈"},
	{from: "眼眶湿润", to: "眼神清澈"},
	{from: "双眸湿润", to: "眼神清澈"},
	{from: "柔情对视", to: "温和对视"},
	{from: "温柔依偎", to: "轻轻侧靠"},
	{from: "亲密姿态", to: "自然互动姿态"},
	{from: "亲密接触", to: "近景互动"},
	{from: "亲密互动", to: "近景互动"},
}

func init() {
	for i := range influencerMotionModerationClasses {
		slices.SortStableFunc(influencerMotionModerationClasses[i].cues, func(a, b string) int {
			return len(b) - len(a)
		})
	}
	slices.SortStableFunc(influencerMotionLexicalReplacements, func(a, b influencerMotionReplacement) int {
		return len(b.from) - len(a.from)
	})
}

type byteSpan struct {
	start int
	end   int
}

func spanOverlaps(spans []byteSpan, start, end int) bool {
	for _, s := range spans {
		if start < s.end && end > s.start {
			return true
		}
	}
	return false
}

func replaceInfluencerThinSheer(prompt string) (string, bool) {
	if !strings.Contains(prompt, "薄透") {
		return prompt, false
	}
	var out strings.Builder
	pos := 0
	changed := false
	for {
		rel := strings.Index(prompt[pos:], "薄透")
		if rel < 0 {
			out.WriteString(prompt[pos:])
			break
		}
		idx := pos + rel
		end := idx + len("薄透")
		rest := prompt[end:]
		// Preserve benign garment/makeup/optical compounds and keep 透视装 fail-closed for moderation.
		if strings.HasPrefix(rest, "气") || strings.HasPrefix(rest, "明") || strings.HasPrefix(rest, "亮") || strings.HasPrefix(rest, "光") || strings.HasPrefix(rest, "视") {
			out.WriteString(prompt[pos:end])
		} else {
			out.WriteString(prompt[pos:idx])
			out.WriteString("轻柔")
			changed = true
		}
		pos = end
	}
	if !changed {
		return prompt, false
	}
	return out.String(), true
}

// NeutralizeInfluencerMotionPrompt deterministically replaces known high-risk
// planner phrasing (such as exclusion-clause garment/mannequin terms and sensual
// qualifiers) with neutral production wording.
func NeutralizeInfluencerMotionPrompt(prompt string) (string, []string) {
	cleaned := prompt
	var replaced []string
	for _, rule := range influencerMotionLexicalReplacements {
		if strings.Contains(cleaned, rule.from) {
			cleaned = strings.ReplaceAll(cleaned, rule.from, rule.to)
			replaced = append(replaced, rule.from)
		}
	}
	if next, changed := replaceInfluencerThinSheer(cleaned); changed {
		cleaned = next
		replaced = append(replaced, "薄透")
	}
	return cleaned, replaced
}

// ScreenInfluencerMotionModeration scans a motion prompt against high-risk and
// stackable medium-risk cues using overlap-free matching within each class.
func ScreenInfluencerMotionModeration(prompt string) InfluencerMotionModerationReport {
	if strings.TrimSpace(prompt) == "" {
		return InfluencerMotionModerationReport{}
	}
	var hits []InfluencerMotionModerationHit
	hasHighClass := false
	hasMinor := false
	mediumClasses := 0
	intimacyCueCount := 0

	for _, spec := range influencerMotionModerationClasses {
		var occupied []byteSpan
		var matches []string
		for _, cue := range spec.cues {
			matched := false
			searchFrom := 0
			for searchFrom < len(prompt) {
				rel := strings.Index(prompt[searchFrom:], cue)
				if rel < 0 {
					break
				}
				start := searchFrom + rel
				end := start + len(cue)
				if !spanOverlaps(occupied, start, end) {
					occupied = append(occupied, byteSpan{start: start, end: end})
					matched = true
				}
				searchFrom = end
			}
			if matched {
				matches = append(matches, cue)
			}
		}
		if len(matches) == 0 {
			continue
		}
		hits = append(hits, InfluencerMotionModerationHit{
			Class:    spec.class,
			Severity: spec.severity,
			Matches:  matches,
		})
		if spec.severity == "high" {
			hasHighClass = true
		} else {
			mediumClasses++
		}
		if spec.class == "minor" {
			hasMinor = true
		}
		if spec.class == "intimacy_sensual" {
			intimacyCueCount = len(matches)
		}
	}

	highRisk := hasHighClass ||
		mediumClasses >= influencerMotionModerationStackThreshold ||
		(hasMinor && len(hits) >= 2) ||
		(intimacyCueCount >= 2 && len(hits) >= 2) ||
		intimacyCueCount >= influencerMotionModerationStackThreshold

	return InfluencerMotionModerationReport{
		HighRisk: highRisk,
		Hits:     hits,
	}
}

// SanitizeAndScreenInfluencerMotionPrompt runs deterministic lexical
// neutralization followed by the moderation pre-screen.
func SanitizeAndScreenInfluencerMotionPrompt(prompt string) (string, InfluencerMotionModerationReport) {
	cleaned, replaced := NeutralizeInfluencerMotionPrompt(prompt)
	report := ScreenInfluencerMotionModeration(cleaned)
	report.Neutralized = len(replaced) > 0
	report.NeutralizedTerms = replaced
	return cleaned, report
}

func rewriteInfluencerMotionPromptForModeration(
	ctx context.Context,
	draft string,
	report InfluencerMotionModerationReport,
	guard func(string) (string, error),
	session *influencerMotionPlanSession,
) (string, InfluencerMotionModerationReport) {
	payload := struct {
		FlaggedClasses []string `json:"flagged_classes"`
		FlaggedTerms   []string `json:"flagged_terms"`
		DraftPrompt    string   `json:"draft_prompt"`
	}{
		FlaggedClasses: report.Classes(),
		FlaggedTerms:   report.Terms(),
		DraftPrompt:    draft,
	}
	encoded, marshalErr := common.Marshal(payload)
	if marshalErr != nil {
		common.SysLog(fmt.Sprintf("influencer motion moderation rewrite skipped (marshal error, classes=%v): %v", report.Classes(), marshalErr))
		return draft, report
	}
	content := []map[string]any{
		{
			"type": "text",
			"text": "请对以下待提交的视频生成提示词草稿进行单次合规改写：\n" + string(encoded),
		},
	}

	var candidatePrompt string
	parseAndGuard := func(reply string) error {
		var parsed struct {
			FinalPrompt string `json:"final_prompt"`
		}
		if err := common.UnmarshalJsonStr(influencerMotionStripFence(reply), &parsed); err != nil || strings.TrimSpace(parsed.FinalPrompt) == "" {
			return errors.New("no usable moderation rewrite prompt")
		}
		guarded, guardErr := guard(parsed.FinalPrompt)
		if guardErr != nil {
			return guardErr
		}
		candidatePrompt = guarded
		return nil
	}

	reply, err := InfluencerMotionChat(ctx, influencerMotionModerationRewriteSystem, content, parseAndGuard, session)
	if err != nil {
		common.SysLog(fmt.Sprintf("influencer motion moderation rewrite skipped after error (classes=%v): %v", report.Classes(), err))
		return draft, report
	}
	if candidatePrompt == "" {
		if guardErr := parseAndGuard(reply); guardErr != nil {
			common.SysLog(fmt.Sprintf("influencer motion moderation rewrite rejected by structural guard (classes=%v): %v", report.Classes(), guardErr))
			return draft, report
		}
	}

	sanitized, candidateReport := SanitizeAndScreenInfluencerMotionPrompt(candidatePrompt)
	if !candidateReport.HighRisk || candidateReport.riskScore() < report.riskScore() {
		common.SysLog(fmt.Sprintf("influencer motion moderation rewrite applied (before=%v, after=%v, high_risk=%t)", report.Classes(), candidateReport.Classes(), candidateReport.HighRisk))
		return sanitized, candidateReport
	}
	common.SysLog(fmt.Sprintf("influencer motion moderation rewrite kept draft (before=%v, after=%v)", report.Classes(), candidateReport.Classes()))
	return draft, report
}
