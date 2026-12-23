package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service/influencer"
)

// fork: influencer-screenshot-jev — fast women-only live-screenshot persona/framing
// analysis backed by TypeSafe System One (default model alias "jev", mapped to jev-1.16.0).
const (
	InfluencerScreenshotAnalyzerDefaultModel = "jev"
	InfluencerScreenshotAnalyzerDefaultGroup = "default"
	influencerScreenshotAnalyzerModelEnv     = "INFLUENCER_SCREENSHOT_ANALYZER_MODEL"
	influencerScreenshotAnalyzerGroupEnv     = "INFLUENCER_SCREENSHOT_ANALYZER_GROUP"

	influencerScreenshotAnalyzeTimeout   = 2500 * time.Millisecond
	influencerScreenshotMaxEdge          = 768
	influencerScreenshotMaxReplyBytes    = 256 * 1024
	influencerScreenshotMaxRoutes        = 3
	influencerScreenshotUsableMinNoul    = 0.70
	influencerScreenshotSecondaryMinProb = 0.15
)

var (
	// InfluencerAnalyzeScreenshot classifies one uploaded creator screenshot into
	// usable_female_subject, framing, and aesthetic_styles. Tests may replace it.
	InfluencerAnalyzeScreenshot = analyzeInfluencerScreenshotViaJev
	// InfluencerScreenshotSelectChannel selects one candidate channel for screenshot analysis.
	InfluencerScreenshotSelectChannel = model.GetRandomSatisfiedChannel
	// InfluencerScreenshotFetchJPEG fetches and normalizes one screenshot URL to JPEG bytes.
	InfluencerScreenshotFetchJPEG = FetchInfluencerScreenshotJPEG
)

// InfluencerScreenshotAnalysisInput describes a single live-stream screenshot analysis request.
type InfluencerScreenshotAnalysisInput struct {
	ImageURL     string
	CreatorRole  string
	CreatorTrack string
}

// InfluencerScreenshotAnalysisResult matches the App POST /api/influencer/v1/profile/analyze-screenshot contract.
type InfluencerScreenshotAnalysisResult struct {
	UsableFemaleSubject bool     `json:"usable_female_subject"`
	Framing             *string  `json:"framing"`
	AestheticStyles     []string `json:"aesthetic_styles"`
	Source              string   `json:"source"`
	Model               string   `json:"model,omitempty"`
}

// ResolveInfluencerScreenshotAnalyzerModel returns the configured System One model alias (defaults to "jev").
func ResolveInfluencerScreenshotAnalyzerModel() string {
	if raw := strings.TrimSpace(os.Getenv(influencerScreenshotAnalyzerModelEnv)); raw != "" {
		return raw
	}
	return InfluencerScreenshotAnalyzerDefaultModel
}

// ResolveInfluencerScreenshotAnalyzerGroup returns the single configured group for screenshot analysis.
func ResolveInfluencerScreenshotAnalyzerGroup() (string, error) {
	return resolveInfluencerPlannerGroup(InfluencerScreenshotAnalyzerDefaultGroup, influencerScreenshotAnalyzerGroupEnv)
}

var jevScreenshotTrackNotes = map[string]string{
	"talent_streamer":      "秀场才艺女主播（舞蹈/唱见）",
	"chat_beauty_streamer": "颜值聊天女主播（坐播近景互动）",
	"group_streamer":       "团播女主播（女团卡点/多人舞台取中心主位）",
	"commerce_streamer":    "女装带货店播主播（穿搭展示/测款）",
	"short_video_creator":  "颜值穿搭短视频女博主",
	"mcn_operator":         "MCN/公会女主播运营",
}

var jevScreenshotAestheticCriteria = map[string]string{
	"pure_desire":      "纯欲氛围：必须同时具备柔媚/微醺眼神或水光淡甜妆容与暖柔居家氛围；黑灰极简低饱和露肩属 quiet_luxury，红唇大波浪成熟气场属 old_money_gala，暗色酷飒露腰属 sweet_spicy_y2k",
	"old_money_gala":   "轻奢晚宴/气场御姐：精致红唇或高质感浓妆、大波浪或利落盘发、礼服/丝绒/西装/珍珠金属配饰、成熟笃定气场",
	"kpop_idol":        "韩系女团：女团打歌服、韩系舞台妆发、偶像感亮片或学院打歌造型、活力舞台灯或舞蹈房背景",
	"cool_guofeng":     "清冷国风：汉服、旗袍、新中式盘扣立领刺绣马面裙、古风发簪流苏或古典妆容与中式布景",
	"hk_retro":         "复古港风：浓郁眉眼、复古正红或砖红唇、蓬松大波浪黑发/羊毛卷、垫肩西装/牛仔/丝绒与胶片复古高对比光影",
	"quiet_luxury":     "静奢极简：黑白灰大地色低饱和素色极简穿搭、清透雾面克制妆容、黑长直/低马尾/利落剪裁西装或羊绒针织、留白高级感",
	"sweet_spicy_y2k":  "甜酷辣妹/Y2K：短上衣露腰、工装皮衣金属链条、choker、撞色街头辣妹风、挑眉酷飒或热辣舞姿",
	"island_sunset":    "海岛落日/度假风：吊带度假裙、草帽墨镜、海边沙滩落日金光或户外度假背景",
	"french_chic":      "法式慵懒：波点碎花茶歇裙、柔顺微卷发、咖啡馆法式优雅松弛氛围",
	"everyday_natural": "日常自然/邻家亲和：自然浅笑、伪素颜淡妆、T恤卫衣家居服等生活化舒适穿搭、亲切聊天或生活房间背景",
}

const jevScreenshotAntiOverlayInstruction = "请忽略直播间公屏弹幕、礼物特效、PK血条、左上角头像、右下角贴纸或平台水印等UI元素，仅依据画面中的女性主播主体判断；若为团播多人画面，以视觉中心主位女主播及整体团队视觉风格为准。"

type jevScreenshotState struct {
	Screenshot   string `json:"screenshot"`
	CreatorTrack string `json:"creator_track,omitempty"`
	TrackNote    string `json:"track_note,omitempty"`
	CreatorRole  string `json:"creator_role,omitempty"`
	Instruction  string `json:"instruction"`
}

func buildJevScreenshotAnalysisPayload(upstreamModel, imageBase64, creatorTrack, creatorRole string) map[string]any {
	normTrack := influencer.NormalizeCreatorTrack(creatorTrack)
	normRole := influencer.ToGatewayCreatorRole(creatorRole)
	if normRole == "" && normTrack != "" {
		normRole = influencer.ToGatewayCreatorRole(normTrack)
	}
	state := jevScreenshotState{
		Screenshot:   "<screenshot>",
		CreatorTrack: normTrack,
		TrackNote:    jevScreenshotTrackNotes[normTrack],
		CreatorRole:  normRole,
		Instruction:  jevScreenshotAntiOverlayInstruction,
	}
	return map[string]any{
		"model": upstreamModel,
		"state": state,
		"assets": map[string]any{
			"<screenshot>": map[string]any{
				"type":        "image",
				"format":      "jpeg",
				"data_base64": imageBase64,
			},
		},
		"questions": map[string]any{
			"usable_female_subject": map[string]any{
				"type":         "noul",
				"instructions": "忽略直播间UI贴纸和弹幕，画面中是否存在清晰可辨认的真人女性主播主体（非黑屏、非纯游戏/纯商品无真人、非男性、非二次元虚拟形象、非严重模糊或全脸遮挡）？",
				"criteria": map[string]any{
					"true":  "存在清晰可辨认的真人女性主播主体（含以主位女性为核心的团播画面）",
					"false": "黑屏、无真人出镜、男性主体、纯宠物、二次元虚拟形象、严重模糊或全脸遮挡",
				},
			},
			"framing": map[string]any{
				"type":         "choice",
				"instructions": "判断画面中女性主播主体的主要景别：",
				"criteria": map[string]any{
					"closeup":   "肩颈以上或胸口以上近景特写",
					"half_body": "腰部以上半身坐播或半身展示",
					"full_body": "膝盖以上或全身出镜（含站姿穿搭或全身舞蹈舞台）",
				},
			},
			"aesthetic_style": map[string]any{
				"type":         "choice",
				"instructions": "忽略直播间UI贴纸和弹幕，结合主播穿搭、妆发与整体氛围，选择最贴合女性主播主体的人设风格（如为团播取中心主位及整体风格）：",
				"criteria":     jevScreenshotAestheticCriteria,
			},
		},
	}
}

type jevSystemOneAnswer struct {
	Type          string             `json:"type"`
	Noul          *float64           `json:"noul"`
	Answer        *bool              `json:"answer"`
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
}

type jevSystemOneResponse struct {
	Model   string                        `json:"model"`
	Answers map[string]jevSystemOneAnswer `json:"answers"`
}

func parseJevScreenshotResponse(raw []byte) (*InfluencerScreenshotAnalysisResult, error) {
	var resp jevSystemOneResponse
	if err := common.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("failed to decode Jev response: %w", err)
	}
	if len(resp.Answers) == 0 {
		return nil, errors.New("Jev response missing answers")
	}
	usableAns, ok := resp.Answers["usable_female_subject"]
	if !ok {
		return nil, errors.New("Jev response missing usable_female_subject")
	}
	usable := false
	if usableAns.Noul != nil {
		usable = *usableAns.Noul >= influencerScreenshotUsableMinNoul
	} else if usableAns.Answer != nil {
		usable = *usableAns.Answer
	} else {
		return nil, errors.New("Jev usable_female_subject answer is missing probability or boolean")
	}
	returnedModel := strings.TrimSpace(resp.Model)
	if !usable {
		return &InfluencerScreenshotAnalysisResult{
			UsableFemaleSubject: false,
			Framing:             nil,
			AestheticStyles:     []string{},
			Source:              "ai",
			Model:               returnedModel,
		}, nil
	}

	var framingPtr *string
	if frmAns, ok := resp.Answers["framing"]; ok {
		if f := pickBestChoice(frmAns, influencer.TemplateFramingTags); f != "" {
			framingPtr = &f
		}
	}

	styles := pickTopChoices(resp.Answers["aesthetic_style"], influencer.AestheticStyleTags, influencer.MaxInferredAestheticStyles, influencerScreenshotSecondaryMinProb)
	if styles == nil {
		styles = []string{}
	}
	return &InfluencerScreenshotAnalysisResult{
		UsableFemaleSubject: true,
		Framing:             framingPtr,
		AestheticStyles:     styles,
		Source:              "ai",
		Model:               returnedModel,
	}, nil
}

func pickBestChoice(ans jevSystemOneAnswer, allowed []string) string {
	choices := pickTopChoices(ans, allowed, 1, 0)
	if len(choices) == 0 {
		return ""
	}
	return choices[0]
}

func pickTopChoices(ans jevSystemOneAnswer, allowed []string, maxItems int, minSecondaryProb float64) []string {
	if maxItems <= 0 {
		return nil
	}
	type scored struct {
		key  string
		prob float64
	}
	ranked := make([]scored, 0, len(ans.Probabilities))
	for rawKey, prob := range ans.Probabilities {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		if !slices.Contains(allowed, key) {
			continue
		}
		ranked = append(ranked, scored{key: key, prob: prob})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].prob != ranked[j].prob {
			return ranked[i].prob > ranked[j].prob
		}
		return ranked[i].key < ranked[j].key
	})
	if len(ranked) == 0 {
		chosen := strings.ToLower(strings.TrimSpace(ans.Choice))
		if slices.Contains(allowed, chosen) {
			return []string{chosen}
		}
		return nil
	}
	out := []string{ranked[0].key}
	for i := 1; i < len(ranked) && len(out) < maxItems; i++ {
		if ranked[i].prob >= minSecondaryProb {
			out = append(out, ranked[i].key)
		}
	}
	return out
}

func analyzeInfluencerScreenshotViaJev(ctx context.Context, input InfluencerScreenshotAnalysisInput) (*InfluencerScreenshotAnalysisResult, error) {
	modelName := ResolveInfluencerScreenshotAnalyzerModel()
	group, err := ResolveInfluencerScreenshotAnalyzerGroup()
	if err != nil {
		return nil, err
	}
	analyzeCtx, cancel := context.WithTimeout(ctx, influencerScreenshotAnalyzeTimeout)
	defer cancel()

	jpegBytes, err := InfluencerScreenshotFetchJPEG(analyzeCtx, input.ImageURL, nil, influencerScreenshotMaxEdge)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch screenshot image: %w", err)
	}
	b64 := base64.StdEncoding.EncodeToString(jpegBytes)

	excludedSet := make(map[int]bool, influencerScreenshotMaxRoutes)
	var lastErr error
	for range influencerScreenshotMaxRoutes {
		var filters []appdto.ChannelFilter
		if len(excludedSet) > 0 {
			ids := make([]int, 0, len(excludedSet))
			for id := range excludedSet {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			filters = []appdto.ChannelFilter{{
				Kind:              appdto.FilterExcludeChannels,
				ExcludeChannelIDs: ids,
			}}
		}
		channel, selectErr := InfluencerScreenshotSelectChannel(group, modelName, 0, filters)
		if selectErr != nil {
			lastErr = selectErr
			break
		}
		if channel == nil {
			break
		}
		if channel.Id > 0 && excludedSet[channel.Id] {
			break
		}
		key, _, keyErr := channel.GetNextEnabledKey()
		if keyErr != nil || key == "" {
			lastErr = errors.New("screenshot analyzer channel has no usable key")
			if channel.Id > 0 {
				excludedSet[channel.Id] = true
			}
			continue
		}

		baseURL := resolveInfluencerPlannerBaseURL(channel)
		if baseURL == "" && channel.Type == constant.ChannelTypeTaskPlugin {
			baseURL = "https://api.typesafe.ai"
		}
		baseURL = strings.TrimRight(baseURL, "/")
		baseURL = strings.TrimSuffix(baseURL, "/v1")
		if baseURL == "" || (!strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://")) {
			lastErr = errors.New("screenshot analyzer channel has invalid base url")
			if channel.Id > 0 {
				excludedSet[channel.Id] = true
			}
			continue
		}
		prefix := ""
		if channel.Type == constant.ChannelTypeNewAPI {
			prefix = "/typesafe"
		}
		endpoint := baseURL + prefix + "/v1/systemone"
		upstreamModel := resolveInfluencerPlannerUpstreamModel(channel, modelName)
		payload := buildJevScreenshotAnalysisPayload(upstreamModel, b64, input.CreatorTrack, input.CreatorRole)
		encoded, mErr := common.Marshal(payload)
		if mErr != nil {
			return nil, mErr
		}

		req, rErr := http.NewRequestWithContext(analyzeCtx, http.MethodPost, endpoint, bytes.NewReader(encoded))
		if rErr != nil {
			lastErr = rErr
			if channel.Id > 0 {
				excludedSet[channel.Id] = true
			}
			continue
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("TypeSafe-Danger-Zone-Images", "true")
		applyInfluencerPlannerHeaderOverrides(req, channel, key)

		client, cErr := GetHttpClientWithProxySettings(channel.GetSetting().Proxy, channel.GetSetting())
		if cErr != nil {
			lastErr = cErr
			if channel.Id > 0 {
				excludedSet[channel.Id] = true
			}
			continue
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			cause := unwrapInfluencerPlannerURLError(doErr)
			sanitized := relaycommon.SanitizeURLForLog(endpoint)
			common.SysError(common.LogText("screenshot analyzer request failed on channel %d (%s): %v", channel.Id, sanitized, cause))
			if analyzeCtx.Err() != nil {
				return nil, analyzeCtx.Err()
			}
			lastErr = cause
			if isInfluencerPlannerPreSendTransportError(analyzeCtx, doErr) && channel.Id > 0 {
				excludedSet[channel.Id] = true
				continue
			}
			return nil, lastErr
		}

		limitReader := &io.LimitedReader{R: resp.Body, N: influencerScreenshotMaxReplyBytes + 1}
		raw, readErr := io.ReadAll(limitReader)
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = readErr
			if analyzeCtx.Err() != nil {
				return nil, analyzeCtx.Err()
			}
			return nil, lastErr
		}
		if limitReader.N <= 0 {
			return nil, errors.New("screenshot analyzer reply exceeded size limit")
		}
		if resp.StatusCode != http.StatusOK {
			handOff := influencerPlannerShouldHandOffStatus(resp.StatusCode, raw, influencerPlannerProtocolOpenAIChat)
			upstreamErr := newInfluencerPlannerUpstreamError(resp.StatusCode, raw)
			handleInfluencerPlannerAttemptHealth(channel, key, handOff, upstreamErr)
			common.SysError(common.LogText("screenshot analyzer answered status %d on channel %d", resp.StatusCode, channel.Id))
			lastErr = fmt.Errorf("screenshot analyzer returned HTTP %d", resp.StatusCode)
			if handOff && channel.Id > 0 {
				excludedSet[channel.Id] = true
				continue
			}
			return nil, lastErr
		}

		parsed, pErr := parseJevScreenshotResponse(raw)
		if pErr != nil {
			common.SysError(common.LogText("screenshot analyzer reply rejected on channel %d: %v", channel.Id, pErr))
			lastErr = pErr
			if channel.Id > 0 {
				excludedSet[channel.Id] = true
				continue
			}
			return nil, lastErr
		}
		resetInfluencerPlannerFailureStreak(channel.Id)
		return parsed, nil
	}

	if lastErr == nil {
		lastErr = errors.New("no screenshot analyzer channel is available")
	}
	return nil, lastErr
}
