package influencer

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Supply-loop constants aligned with the women-only M5 flywheel specification.
const (
	ImportChannelPublicLink    = "public_link"
	ImportChannelPrivateRemake = "private_remake_task"

	AnalysisStageL1Text  = "l1_text"
	AnalysisStageL2VLM   = "l2_vlm"
	AnalysisStageSkipped = "skipped"

	GapPriorityP0ZeroSupply = "P0_ZERO_SUPPLY"
	GapPriorityP1HighGap    = "P1_HIGH_GAP"
	GapPriorityP1UserActive = "P1_USER_ACTIVE"
	GapPriorityP2Trending   = "P2_TRENDING"

	GapStatusPending   = "pending"
	GapStatusRunning   = "running"
	GapStatusFulfilled = "fulfilled"
	GapStatusExpired   = "expired"

	SeedTierP0 = "P0"
	SeedTierP1 = "P1"
	SeedTierP2 = "P2"

	SeedStatusActive      = "active"
	SeedStatusEvicted     = "evicted"
	SeedStatusCircuitOpen = "circuit_open"

	CircuitClosed   = "closed"
	CircuitOpen     = "open"
	CircuitHalfOpen = "half_open"

	GateWomenOnly           = "gate_women_only"
	GatePhysicalFeasibility = "gate_physical_feasibility"
	GateVisualDedupe        = "gate_visual_dedupe"
	GateWeeklyCapTaxonomy   = "gate_weekly_cap_and_taxonomy"

	DefaultDailyImportSampleLimit          = 5
	DefaultGapMinUniqueUsers               = 3
	DefaultGapDirectiveTTLHours            = 72
	DefaultGapMaxDirectives                = 100
	DefaultGapUserDailyCap                 = 2
	DefaultSeedP0WeeklyCap                 = 3
	DefaultSeedP1WeeklyCap                 = 2
	DefaultSeedEvictEmptyRounds            = 3
	DefaultSeedEvictLowCVRRounds           = 2
	DefaultQualityMinDurationSec           = 4
	DefaultQualityMaxDurationSec           = 30
	DefaultQualityMinShortEdgePx           = 540
	DefaultQualityMinAspectRatio           = 0.40
	DefaultQualityMaxAspectRatio           = 0.85
	DefaultQualityMinFeasibility           = 0.65
	DefaultQualityMaxCosineSim             = 0.92
	DefaultImportTagBoostBase              = 8.0
	DefaultImportTagBoostConvertedAdd      = 6.0
	DefaultDailyCrawlBudget                = 40
	DefaultBudgetBaseFloor                 = 4
	DefaultBudgetMinFloor                  = 6
	DefaultBudgetMaxCeiling                = 0
	DefaultBudgetPerActiveUser             = 2
	DefaultBudgetHighIntentUserCap         = 3
	DefaultBudgetPerBucketCap              = 24
	DefaultBudgetLinearUserKnee            = 20
	DefaultUserDemandActiveWindowHours     = 24
	DefaultUserDemandFallbackWindowHours   = 72
	DefaultUserDemandMediumWeightThreshold = 4.0
	DefaultUserDemandMaxBucketsPerUser     = 2
	DefaultPendingPushbackMax              = 20
)

var (
	nonFemaleWordPattern = regexp.MustCompile(`\b(male|men|menswear|man|boy|boys|boyfriend|guy|guys|multi_person|pet_only|non_female)\b`)
	nonFemaleCNTerms     = []string{"男装", "男模", "男生", "帅哥", "男士", "男性", "男友", "多人混舞", "群舞", "男女对舞", "情侣双人", "纯宠物", "猫咪主角", "小狗主角"}

	disallowedSubjectTags = []string{"male", "menswear", "multi_person", "pet_only", "non_female"}

	actionKeywordMap = map[string][]string{
		"gesture_dance":     {"gesture_dance", "手势舞", "finger dance", "手指舞", "手势", "gesture"},
		"kpop_beat":         {"kpop_beat", "女团舞", "女团", "卡点舞", "kpop dance", "kpop beat", "kpop", "idol dance", "dance cover"},
		"jazz_groove":       {"jazz_groove", "爵士舞", "爵士", "jazz", "groove", "hiphop", "拉丁舞"},
		"slow_lookback":     {"slow_lookback", "氛围回眸", "回眸", "回头", "lookback", "slow turn", "转身", "转头"},
		"outfit_transition": {"outfit_transition", "变装", "换装", "卡点变装", "氛围变装", "transition", "outfit change"},
		"street_walk":       {"street_walk", "街拍", "走路", "ootd", "穿搭走秀", "walk", "catwalk", "runway", "街走"},
		"seated_tease":      {"seated_tease", "坐姿", "互动", "镜头感", "坐着拍", "seated", "sitting"},
		"lipsync_closeup":   {"lipsync_closeup", "对口型", "口型", "特写", "自拍", "lipsync", "lip sync", "closeup", "表情管理"},
		"makeup_closeup":    {"makeup_closeup", "妆造", "化妆", "妆容", "发型", "编发", "美妆", "makeup", "hairstyle"},
		"daily_candid":      {"daily_candid", "生活随拍", "随拍", "日常", "碎片", "vlog", "candid", "daily life"},
	}

	aestheticKeywordMap = map[string][]string{
		"pure_desire":      {"pure_desire", "纯欲", "清纯", "甜欲", "初恋脸", "软妹"},
		"old_money_gala":   {"old_money_gala", "老钱", "礼服", "晚宴", "名媛", "轻奢晚宴", "old money", "gala"},
		"kpop_idol":        {"kpop_idol", "韩系女团", "韩系", "打歌服", "爱豆", "甜酷女团", "kpop", "idol"},
		"cool_guofeng":     {"cool_guofeng", "清冷国风", "国风", "新中式", "汉服", "古风", "旗袍", "guofeng", "hanfu", "new chinese"},
		"hk_retro":         {"hk_retro", "港风", "复古港风", "港片", "hk retro", "hong kong retro", "复古"},
		"quiet_luxury":     {"quiet_luxury", "静奢", "极简", "高级感", "通勤", "quiet luxury", "minimal", "old money"},
		"sweet_spicy_y2k":  {"sweet_spicy_y2k", "甜酷", "辣妹", "y2k", "千禧", "sweet spicy"},
		"island_sunset":    {"island_sunset", "海岛", "落日", "海边", "度假", "beach", "sunset", "island"},
		"french_chic":      {"french_chic", "法式", "法式复古", "法式慵懒", "慵懒风", "french chic", "french", "parisian"},
		"everyday_natural": {"everyday_natural", "日常自然", "生活感", "随手拍", "松弛感", "自然光", "everyday", "natural"},
	}

	outfitKeywordMap = map[string][]string{
		"knit":              {"针织", "毛衣", "knit"},
		"velvet":            {"丝绒", "天鹅绒", "velvet"},
		"silk":              {"真丝", "缎面", "silk", "satin"},
		"hanfu":             {"汉服", "古装", "hanfu"},
		"new_chinese":       {"新中式", "旗袍", "盘扣", "new chinese"},
		"evening_gown":      {"礼服", "长裙", "晚宴裙", "gown", "dress"},
		"suit":              {"西装", "blazer", "suit"},
		"minimal_office":    {"通勤", "衬衫", "office", "minimal"},
		"streetwear":        {"卫衣", "工装", "streetwear"},
		"vintage_denim":     {"牛仔", "denim", "vintage denim"},
		"sporty_athleisure": {"瑜伽", "运动装", "athleisure", "sporty"},
	}

	sceneKeywordMap = map[string][]string{
		"warm_home":        {"卧室", "居家", "暖光", "室内", "home", "bedroom"},
		"gala_hall":        {"宴会", "礼堂", "酒店", "gala", "ballroom"},
		"stage":            {"舞台", "打歌", "霓虹", "stage"},
		"golden_beach":     {"海边", "沙滩", "落日", "beach", "sunset"},
		"garden_courtyard": {"庭院", "花园", "竹林", "garden", "courtyard"},
		"city_street":      {"街头", "街景", "马路", "street"},
		"sunlit_cafe":      {"咖啡店", "咖啡馆", "cafe", "coffee"},
		"clean_studio":     {"影棚", "白墙", "纯色背景", "studio"},
		"art_gallery":      {"美术馆", "画廊", "gallery"},
	}
)

// ImportTaggingResult is the locked women-only classification payload produced by L1 text or L2 VLM analysis.
type ImportTaggingResult struct {
	IsFemaleSolo      bool     `json:"is_female_solo"`
	ActionTypes       []string `json:"action_types"`
	AestheticStyles   []string `json:"aesthetic_styles"`
	OutfitTags        []string `json:"outfit_tags,omitempty"`
	SceneTags         []string `json:"scene_tags,omitempty"`
	UseCases          []string `json:"use_cases,omitempty"`
	Framing           string   `json:"framing,omitempty"`
	MotionIntensity   string   `json:"motion_intensity,omitempty"`
	DurationBucket    string   `json:"duration_bucket,omitempty"`
	DurationSec       int      `json:"duration_sec,omitempty"`
	RemakeFeasibility float64  `json:"remake_feasibility"`
	Confidence        float64  `json:"confidence"`
	L1Sufficient      bool     `json:"l1_sufficient,omitempty"`
}

func truncateRunesMax(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// NormalizeSourceCreatorKey builds a canonical platform-scoped creator identifier.
func NormalizeSourceCreatorKey(platform, authorHandle string) string {
	p := strings.ToLower(strings.TrimSpace(platform))
	h := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(authorHandle), "@"))
	if p == "" || h == "" {
		return ""
	}
	if p != "douyin" && !strings.HasPrefix(h, "MS4wLjAB") {
		h = strings.ToLower(h)
	}
	return truncateRunesMax(p+":"+h, 191)
}

// ComputeGapDirectiveID builds a deterministic directive ID per (surface, actionType, aestheticStyle).
func ComputeGapDirectiveID(surface, actionType, aestheticStyle string) string {
	s := strings.ToLower(strings.TrimSpace(surface))
	a := strings.ToLower(strings.TrimSpace(actionType))
	e := strings.ToLower(strings.TrimSpace(aestheticStyle))
	return truncateRunesMax("gap_"+s+"_"+a+"_"+e, 64)
}

// ClassifyImportVideoL1 runs deterministic keyword tagging before falling back to L2 VLM.
func ClassifyImportVideoL1(title, platform string, durationSec int) ImportTaggingResult {
	lower := strings.ToLower(strings.TrimSpace(title))
	_ = platform
	res := ImportTaggingResult{
		IsFemaleSolo:      true,
		Framing:           "half_body",
		MotionIntensity:   "medium",
		DurationBucket:    DurationBucketForSeconds(durationSec),
		DurationSec:       max(0, durationSec),
		RemakeFeasibility: 0.80,
		Confidence:        0.20,
	}

	if lower == "" {
		return res
	}

	for _, term := range nonFemaleCNTerms {
		if strings.Contains(lower, term) {
			res.IsFemaleSolo = false
			res.Confidence = 0.95
			res.RemakeFeasibility = 0.0
			res.L1Sufficient = true
			return res
		}
	}
	if nonFemaleWordPattern.MatchString(lower) {
		res.IsFemaleSolo = false
		res.Confidence = 0.95
		res.RemakeFeasibility = 0.0
		res.L1Sufficient = true
		return res
	}

	for _, tag := range ActionTypeTags {
		for _, kw := range actionKeywordMap[tag] {
			if strings.Contains(lower, kw) {
				res.ActionTypes = appendUnique(res.ActionTypes, tag)
				break
			}
		}
	}
	for _, tag := range AestheticStyleTags {
		for _, kw := range aestheticKeywordMap[tag] {
			if strings.Contains(lower, kw) {
				res.AestheticStyles = appendUnique(res.AestheticStyles, tag)
				break
			}
		}
	}
	for tag, kws := range outfitKeywordMap {
		for _, kw := range kws {
			if strings.Contains(lower, kw) {
				res.OutfitTags = appendUnique(res.OutfitTags, tag)
				break
			}
		}
	}
	for tag, kws := range sceneKeywordMap {
		for _, kw := range kws {
			if strings.Contains(lower, kw) {
				res.SceneTags = appendUnique(res.SceneTags, tag)
				break
			}
		}
	}

	if slices.Contains(res.ActionTypes, "street_walk") || slices.Contains(res.ActionTypes, "outfit_transition") {
		res.Framing = "full_body"
	} else if slices.Contains(res.ActionTypes, "lipsync_closeup") || slices.Contains(res.ActionTypes, "seated_tease") || slices.Contains(res.ActionTypes, "makeup_closeup") {
		res.Framing = "closeup"
		res.MotionIntensity = "low"
	}
	if slices.Contains(res.ActionTypes, "kpop_beat") {
		res.MotionIntensity = "high"
	}
	if slices.Contains(res.ActionTypes, "gesture_dance") || slices.Contains(res.ActionTypes, "jazz_groove") {
		res.UseCases = appendUnique(res.UseCases, "pre_live_warmup")
		res.UseCases = appendUnique(res.UseCases, "fan_reward")
	} else if slices.Contains(res.ActionTypes, "street_walk") {
		res.UseCases = appendUnique(res.UseCases, "outfit_testing")
		res.UseCases = appendUnique(res.UseCases, "viral_transform")
	} else if len(res.ActionTypes) > 0 {
		res.UseCases = appendUnique(res.UseCases, "viral_transform")
	}

	switch {
	case len(res.ActionTypes) > 0 && len(res.AestheticStyles) > 0:
		conf := 0.88
		if len(res.OutfitTags) > 0 || len(res.SceneTags) > 0 {
			conf = 0.92
		}
		if durationSec >= DefaultQualityMinDurationSec && durationSec <= DefaultQualityMaxDurationSec {
			conf = min(0.96, conf+0.02)
		}
		res.Confidence = conf
		res.L1Sufficient = conf >= 0.85
	case len(res.ActionTypes) > 0 || len(res.AestheticStyles) > 0:
		res.Confidence = 0.60
		res.L1Sufficient = false
	default:
		res.Confidence = 0.20
		res.L1Sufficient = false
	}
	return res
}

func filterAllowedTags(raw []string, allowed []string) []string {
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		key := strings.ToLower(strings.TrimSpace(entry))
		if slices.Contains(allowed, key) && !slices.Contains(out, key) {
			out = append(out, key)
		}
	}
	return out
}

// NormalizeImportTaggingResult validates and clamps an L1/L2 tagging payload against the locked taxonomy.
func NormalizeImportTaggingResult(in ImportTaggingResult) (ImportTaggingResult, error) {
	if math.IsNaN(in.RemakeFeasibility) || math.IsInf(in.RemakeFeasibility, 0) {
		return ImportTaggingResult{}, errors.New("remake_feasibility must be a finite number")
	}
	if math.IsNaN(in.Confidence) || math.IsInf(in.Confidence, 0) {
		return ImportTaggingResult{}, errors.New("confidence must be a finite number")
	}
	out := ImportTaggingResult{
		IsFemaleSolo:      in.IsFemaleSolo,
		ActionTypes:       filterAllowedTags(in.ActionTypes, ActionTypeTags),
		AestheticStyles:   filterAllowedTags(in.AestheticStyles, AestheticStyleTags),
		OutfitTags:        NormalizeExploreTags(in.OutfitTags),
		SceneTags:         NormalizeExploreTags(in.SceneTags),
		UseCases:          filterAllowedTags(in.UseCases, UseCaseTags),
		Framing:           strings.ToLower(strings.TrimSpace(in.Framing)),
		MotionIntensity:   strings.ToLower(strings.TrimSpace(in.MotionIntensity)),
		DurationBucket:    strings.ToLower(strings.TrimSpace(in.DurationBucket)),
		DurationSec:       max(0, in.DurationSec),
		RemakeFeasibility: max(0.0, min(1.0, in.RemakeFeasibility)),
		Confidence:        max(0.0, min(1.0, in.Confidence)),
	}

	if out.IsFemaleSolo && len(out.ActionTypes) == 0 && len(out.AestheticStyles) == 0 {
		return ImportTaggingResult{}, errors.New("tagging result requires at least one valid women-only action_type or aesthetic_style")
	}
	switch out.Framing {
	case "closeup", "half_body", "full_body":
	default:
		out.Framing = "half_body"
	}
	switch out.MotionIntensity {
	case "low", "medium", "high":
	default:
		out.MotionIntensity = "medium"
	}
	switch out.DurationBucket {
	case DurationBucketShort, DurationBucketStandard, DurationBucketLong:
	default:
		out.DurationBucket = DurationBucketForSeconds(out.DurationSec)
	}
	return out, nil
}

// AllImportTagStrings merges normalized taxonomy tags for user import_tag_boost updates.
func (r ImportTaggingResult) AllImportTagStrings() []string {
	out := make([]string, 0, len(r.ActionTypes)+len(r.AestheticStyles)+len(r.OutfitTags)+len(r.SceneTags))
	for _, src := range [][]string{r.AestheticStyles, r.ActionTypes, r.OutfitTags, r.SceneTags} {
		for _, t := range src {
			out = appendUnique(out, t)
		}
	}
	return out
}

// ComputeSupplyGapScore evaluates supply-demand tension for one (action_type, aesthetic_style) bucket.
func ComputeSupplyGapScore(uniqueUsers7d, importCount7d, remakes7d, activeSupply int) float64 {
	u := float64(max(0, uniqueUsers7d))
	imp := float64(max(0, importCount7d))
	rem := float64(max(0, remakes7d))
	sup := float64(max(0, activeSupply))
	return (u*2.0 + imp*0.5 + rem*3.0) / (sup + 1.0)
}

// ClassifyGapPriority applies anti-noise thresholds and maps zero-supply / high-gap / trending priority.
func ClassifyGapPriority(uniqueUsers7d, importCount7d, remakes7d, activeSupply, minUniqueUsers int) (string, bool) {
	if minUniqueUsers <= 0 {
		minUniqueUsers = DefaultGapMinUniqueUsers
	}
	eligible := uniqueUsers7d >= minUniqueUsers || (minUniqueUsers <= 2 && uniqueUsers7d >= 1 && remakes7d >= 1)
	if !eligible {
		return "", false
	}
	if activeSupply <= 0 && (remakes7d >= 1 || uniqueUsers7d >= minUniqueUsers) {
		return GapPriorityP0ZeroSupply, true
	}
	if ComputeSupplyGapScore(uniqueUsers7d, importCount7d, remakes7d, activeSupply) >= 1.5 {
		return GapPriorityP1HighGap, true
	}
	return GapPriorityP2Trending, true
}

// EvaluateSeedCreatorTier assigns P0/P1/P2 tier and weekly ingestion cap from 14d import/remake signals.
func EvaluateSeedCreatorTier(uniqueRemakeUsers14d, totalRemakes14d int, historicalBeatBaseline bool, p0Cap, p1Cap int) (string, int) {
	if p0Cap <= 0 {
		p0Cap = DefaultSeedP0WeeklyCap
	}
	if p1Cap <= 0 {
		p1Cap = DefaultSeedP1WeeklyCap
	}
	if (uniqueRemakeUsers14d >= 2 && totalRemakes14d >= 1) || historicalBeatBaseline {
		return SeedTierP0, p0Cap
	}
	if totalRemakes14d >= 1 {
		return SeedTierP1, p1Cap
	}
	return SeedTierP2, 0
}

// ShouldEvictSeedCreator reports whether consecutive empty or low-CVR rounds require eviction.
func ShouldEvictSeedCreator(emptyRounds, lowCVRRounds, maxEmpty, maxLowCVR int) bool {
	if maxEmpty <= 0 {
		maxEmpty = DefaultSeedEvictEmptyRounds
	}
	if maxLowCVR <= 0 {
		maxLowCVR = DefaultSeedEvictLowCVRRounds
	}
	return emptyRounds >= maxEmpty || lowCVRRounds >= maxLowCVR
}

// CosineSimilarity computes cosine similarity in [-1, 1], returning 0 on invalid/zero vectors.
func CosineSimilarity(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		if math.IsNaN(a[i]) || math.IsInf(a[i], 0) || math.IsNaN(b[i]) || math.IsInf(b[i], 0) {
			return 0
		}
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA <= 0 || normB <= 0 {
		return 0
	}
	sim := dot / (math.Sqrt(normA) * math.Sqrt(normB))
	if math.IsNaN(sim) || math.IsInf(sim, 0) {
		return 0
	}
	return max(-1.0, min(1.0, sim))
}

// TemplateQualityGateInput carries all metadata required to run the 4-gate admission validator.
type TemplateQualityGateInput struct {
	IsFemaleSolo             bool
	Tags                     []string
	ActionTypes              []string
	AestheticStyles          []string
	DurationSec              int
	Width                    int
	Height                   int
	HeavyFaceOcclusion       bool
	ExcessiveCuts            bool
	RemakeFeasibility        float64
	Embedding                []float64
	PrecomputedMaxSimilarity float64
	SeedCreatorTier          string
	SeedCreatorStatus        string
	SeedCreatorWeeklyIngest  int
	SeedCreatorWeeklyCap     int
}

// TemplateQualityGateResult reports pass/fail status and the exact rejected gate identifier.
type TemplateQualityGateResult struct {
	Passed       bool    `json:"passed"`
	FailedGate   string  `json:"failed_gate,omitempty"`
	Reason       string  `json:"reason,omitempty"`
	MaxCosineSim float64 `json:"max_cosine_sim"`
}

// ValidateTemplateQualityGates runs the 4 strict M5 admission gates in order.
func ValidateTemplateQualityGates(in TemplateQualityGateInput, existingEmbeddings [][]float64) TemplateQualityGateResult {
	// Gate 1: strictly women-only solo subject.
	if !in.IsFemaleSolo {
		return TemplateQualityGateResult{Passed: false, FailedGate: GateWomenOnly, Reason: "subject must be a solo female creator"}
	}
	for _, raw := range in.Tags {
		tag := strings.ToLower(strings.TrimSpace(raw))
		if slices.Contains(disallowedSubjectTags, tag) {
			return TemplateQualityGateResult{Passed: false, FailedGate: GateWomenOnly, Reason: "disallowed subject tag: " + tag}
		}
	}

	// Gate 2: physical video feasibility.
	if in.DurationSec < DefaultQualityMinDurationSec || in.DurationSec > DefaultQualityMaxDurationSec {
		return TemplateQualityGateResult{Passed: false, FailedGate: GatePhysicalFeasibility, Reason: "duration must be between 4 and 30 seconds"}
	}
	if in.Width <= 0 || in.Height <= 0 || min(in.Width, in.Height) < DefaultQualityMinShortEdgePx {
		return TemplateQualityGateResult{Passed: false, FailedGate: GatePhysicalFeasibility, Reason: "video resolution short edge must be at least 540px"}
	}
	if in.Height <= in.Width {
		return TemplateQualityGateResult{Passed: false, FailedGate: GatePhysicalFeasibility, Reason: "video must be vertical portrait (height > width)"}
	}
	aspectRatio := float64(in.Width) / float64(in.Height)
	if aspectRatio < DefaultQualityMinAspectRatio || aspectRatio > DefaultQualityMaxAspectRatio {
		return TemplateQualityGateResult{Passed: false, FailedGate: GatePhysicalFeasibility, Reason: "video portrait aspect ratio must be between 0.40 and 0.85"}
	}
	if in.HeavyFaceOcclusion || in.ExcessiveCuts {
		return TemplateQualityGateResult{Passed: false, FailedGate: GatePhysicalFeasibility, Reason: "video rejected for heavy face occlusion or excessive cuts"}
	}
	if math.IsNaN(in.RemakeFeasibility) || math.IsInf(in.RemakeFeasibility, 0) || in.RemakeFeasibility < DefaultQualityMinFeasibility || in.RemakeFeasibility > 1.0 {
		return TemplateQualityGateResult{Passed: false, FailedGate: GatePhysicalFeasibility, Reason: "remake_feasibility must be between 0.65 and 1.0"}
	}

	// Gate 3: visual embedding deduplication.
	maxSim := 0.0
	if !math.IsNaN(in.PrecomputedMaxSimilarity) && !math.IsInf(in.PrecomputedMaxSimilarity, 0) && in.PrecomputedMaxSimilarity > maxSim {
		maxSim = in.PrecomputedMaxSimilarity
	}
	if len(in.Embedding) > 0 {
		for _, prev := range existingEmbeddings {
			if sim := CosineSimilarity(in.Embedding, prev); sim > maxSim {
				maxSim = sim
			}
		}
	}
	if maxSim > DefaultQualityMaxCosineSim {
		return TemplateQualityGateResult{Passed: false, FailedGate: GateVisualDedupe, Reason: "visual cosine similarity exceeds 0.92 threshold", MaxCosineSim: maxSim}
	}

	// Gate 4: locked taxonomy & seed-creator weekly cap governance.
	actions := filterAllowedTags(in.ActionTypes, ActionTypeTags)
	aesthetics := filterAllowedTags(in.AestheticStyles, AestheticStyleTags)
	if len(actions) == 0 || len(aesthetics) == 0 {
		return TemplateQualityGateResult{Passed: false, FailedGate: GateWeeklyCapTaxonomy, Reason: "valid action_types and aesthetic_styles from locked taxonomy are required", MaxCosineSim: maxSim}
	}
	if in.SeedCreatorStatus == SeedStatusEvicted {
		return TemplateQualityGateResult{Passed: false, FailedGate: GateWeeklyCapTaxonomy, Reason: "seed creator is evicted", MaxCosineSim: maxSim}
	}
	if in.SeedCreatorTier == SeedTierP2 {
		return TemplateQualityGateResult{Passed: false, FailedGate: GateWeeklyCapTaxonomy, Reason: "P2 seed creators are not eligible for profile tracking ingestion", MaxCosineSim: maxSim}
	}
	if in.SeedCreatorWeeklyCap > 0 && in.SeedCreatorWeeklyIngest >= in.SeedCreatorWeeklyCap {
		return TemplateQualityGateResult{Passed: false, FailedGate: GateWeeklyCapTaxonomy, Reason: "seed creator weekly ingestion cap reached", MaxCosineSim: maxSim}
	}

	return TemplateQualityGateResult{Passed: true, MaxCosineSim: maxSim}
}

// DailyCrawlQuotas describes the daily acquisition budget across the 4 supply channels.
type DailyCrawlQuotas struct {
	TotalBudget     int `json:"total_budget"`
	GapDirectives   int `json:"gap_directives"`
	SeedCreators    int `json:"seed_creators"`
	Trending        int `json:"trending"`
	BaselineRefresh int `json:"baseline_refresh"`
	ReallocatedSeed int `json:"reallocated_seed"`
}

// IsSeedCreatorPlatformSupported reports whether platform supports creator profile listing (/api/research/v1/channel).
func IsSeedCreatorPlatformSupported(platform string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "douyin", "dy", "xiaohongshu", "xhs", "rednote", "tiktok", "tt", "youtube", "yt", "instagram", "ig", "x", "twitter":
		return true
	default:
		return false
	}
}

// ComputeDailyCrawlQuotas splits totalBudget 45/25/20/10 and reallocates circuit-open or absent seed share 3:2 (15:10) to gap/trending.
func ComputeDailyCrawlQuotas(totalBudget int, activeSeedPlatforms, openCircuitPlatforms []string) DailyCrawlQuotas {
	if totalBudget <= 0 {
		return DailyCrawlQuotas{}
	}
	baseGap := int(math.Round(float64(totalBudget) * 0.45))
	baseSeed := int(math.Round(float64(totalBudget) * 0.25))
	baseTrending := int(math.Round(float64(totalBudget) * 0.20))
	baseBaseline := max(0, totalBudget-baseGap-baseSeed-baseTrending)

	openSet := make(map[string]bool, len(openCircuitPlatforms))
	for _, p := range openCircuitPlatforms {
		if norm := strings.ToLower(strings.TrimSpace(p)); norm != "" {
			openSet[norm] = true
		}
	}

	openFraction := 1.0
	if len(activeSeedPlatforms) > 0 {
		seen := make(map[string]bool, len(activeSeedPlatforms))
		totalPlatforms := 0
		openCount := 0
		for _, p := range activeSeedPlatforms {
			norm := strings.ToLower(strings.TrimSpace(p))
			if norm == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			totalPlatforms++
			if openSet[norm] {
				openCount++
			}
		}
		if totalPlatforms > 0 {
			openFraction = float64(openCount) / float64(totalPlatforms)
		}
	}

	reallocated := int(math.Round(float64(baseSeed) * openFraction))
	reallocated = max(0, min(baseSeed, reallocated))
	gapBonus := int(math.Round(float64(reallocated) * 0.6))
	trendBonus := reallocated - gapBonus

	return DailyCrawlQuotas{
		TotalBudget:     totalBudget,
		GapDirectives:   baseGap + gapBonus,
		SeedCreators:    baseSeed - reallocated,
		Trending:        baseTrending + trendBonus,
		BaselineRefresh: baseBaseline,
		ReallocatedSeed: reallocated,
	}
}

// IsStrongDemandFeedEvent reports whether eventType qualifies an active user with a single interaction.
func IsStrongDemandFeedEvent(eventType string) bool {
	switch strings.TrimSpace(eventType) {
	case "remake_submit", "work_save", "upscale", "import_video_tag", "template_favorite", "remake_click":
		return true
	default:
		return false
	}
}

// IsMediumDemandFeedEvent reports whether eventType counts toward the cumulative medium-intent activation threshold.
func IsMediumDemandFeedEvent(eventType string) bool {
	switch strings.TrimSpace(eventType) {
	case "preview_loop_ge2", "preview_complete", "template_open", "category_select":
		return true
	default:
		return false
	}
}

// DynamicBudgetInput configures per-active-user daily crawl budget sizing with sublinear dampening.
type DynamicBudgetInput struct {
	ActiveUsers           int
	MergedBucketTargetSum int
	HasExplicitDemand     bool
	BaseFloor             int
	MinFloor              int
	MaxCeiling            int
	PerActiveUser         int
	LinearUserKnee        int
}

// DynamicBudgetResult reports the effective crawl budget and its active-user breakdown.
type DynamicBudgetResult struct {
	EffectiveBudget  int `json:"effective_budget"`
	BaseFloor        int `json:"base_floor"`
	UserDrivenBudget int `json:"user_driven_budget"`
	UserBudgetCap    int `json:"user_budget_cap"`
	ActiveUsers      int `json:"active_users"`
}

// ComputeDynamicDailyCrawlBudget scales daily crawl capacity from qualified active users and merged demand buckets.
// MaxCeiling <= 0 disables the global ceiling while preserving per-user caps and bucket deduplication.
func ComputeDynamicDailyCrawlBudget(in DynamicBudgetInput) DynamicBudgetResult {
	baseFloor := in.BaseFloor
	if baseFloor <= 0 {
		baseFloor = DefaultBudgetBaseFloor
	}
	minFloor := in.MinFloor
	if minFloor <= 0 {
		minFloor = DefaultBudgetMinFloor
	}
	maxCeiling := in.MaxCeiling
	if maxCeiling > 0 && maxCeiling < minFloor {
		maxCeiling = minFloor
	}
	perUser := in.PerActiveUser
	if perUser <= 0 {
		perUser = DefaultBudgetPerActiveUser
	}
	knee := in.LinearUserKnee
	if knee <= 0 {
		knee = DefaultBudgetLinearUserKnee
	}
	activeUsers := max(0, in.ActiveUsers)

	userCap := 0
	if activeUsers > 0 {
		if activeUsers <= knee {
			userCap = activeUsers * perUser
		} else {
			userCap = knee*perUser + int(math.Floor(float64(perUser)*math.Pow(float64(activeUsers-knee), 0.75)))
		}
	}

	rawUserNeed := max(0, in.MergedBucketTargetSum)
	if rawUserNeed == 0 && activeUsers > 0 && !in.HasExplicitDemand {
		rawUserNeed = min(activeUsers*perUser, userCap)
	}
	userBudget := min(rawUserNeed, userCap)
	effective := max(minFloor, baseFloor+userBudget)
	if maxCeiling > 0 {
		effective = min(maxCeiling, effective)
	}
	return DynamicBudgetResult{
		EffectiveBudget:  effective,
		BaseFloor:        baseFloor,
		UserDrivenBudget: userBudget,
		UserBudgetCap:    userCap,
		ActiveUsers:      activeUsers,
	}
}

// ComputeDynamicCrawlQuotas splits totalBudget 55/25/12/8 when user-driven demand is present
// (80% user-driven queues, 20% discovery/baseline) and reallocates circuit-open or absent seed share 3:2.
// Falls back to ComputeDailyCrawlQuotas when userDrivenDemand <= 0.
func ComputeDynamicCrawlQuotas(totalBudget, userDrivenDemand int, activeSeedPlatforms, openCircuitPlatforms []string) DailyCrawlQuotas {
	if totalBudget <= 0 {
		return DailyCrawlQuotas{}
	}
	if userDrivenDemand <= 0 {
		return ComputeDailyCrawlQuotas(totalBudget, activeSeedPlatforms, openCircuitPlatforms)
	}
	baseGap := int(math.Round(float64(totalBudget) * 0.55))
	baseSeed := int(math.Round(float64(totalBudget) * 0.25))
	baseTrending := int(math.Round(float64(totalBudget) * 0.12))
	baseBaseline := max(0, totalBudget-baseGap-baseSeed-baseTrending)

	openSet := make(map[string]bool, len(openCircuitPlatforms))
	for _, p := range openCircuitPlatforms {
		if norm := strings.ToLower(strings.TrimSpace(p)); norm != "" {
			openSet[norm] = true
		}
	}
	openFraction := 1.0
	if len(activeSeedPlatforms) > 0 {
		seen := make(map[string]bool, len(activeSeedPlatforms))
		totalPlatforms := 0
		openCount := 0
		for _, p := range activeSeedPlatforms {
			norm := strings.ToLower(strings.TrimSpace(p))
			if norm == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			totalPlatforms++
			if openSet[norm] {
				openCount++
			}
		}
		if totalPlatforms > 0 {
			openFraction = float64(openCount) / float64(totalPlatforms)
		}
	}

	reallocated := max(0, min(baseSeed, int(math.Round(float64(baseSeed)*openFraction))))
	gapBonus := int(math.Round(float64(reallocated) * 0.6))
	trendBonus := reallocated - gapBonus

	return DailyCrawlQuotas{
		TotalBudget:     totalBudget,
		GapDirectives:   baseGap + gapBonus,
		SeedCreators:    baseSeed - reallocated,
		Trending:        baseTrending + trendBonus,
		BaselineRefresh: baseBaseline,
		ReallocatedSeed: reallocated,
	}
}
