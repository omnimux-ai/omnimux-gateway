package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/task/apimart"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	motionTestImage       = "https://files.omnimux.ai/images/subject.png"
	motionTestVideo       = "https://files.omnimux.ai/influencer/motion/741a2220a4c89289.mp4"
	motionTestFrozenVideo = "https://files.omnimux.ai/influencer-reference/frozen/server-owned.mp4"
)

// motionPrepared mounts the prepare step in front of a probe that records what
// distribution and the submit handler would receive.
type motionPrepared struct {
	reached bool
	body    map[string]any
	meta    map[string]any
	group   string
}

func runMotionPrepare(t *testing.T, payload any, headers ...string) (*httptest.ResponseRecorder, *motionPrepared) {
	t.Helper()
	previous := service.InfluencerBrowserVideoPreparer
	service.InfluencerBrowserVideoPreparer = func(_ context.Context, _ string, _ int, metadata service.InfluencerVideoMetadata, _ func(string) bool) (service.PreparedInfluencerVideo, error) {
		return service.PreparedInfluencerVideo{Metadata: metadata, URL: motionTestFrozenVideo}, nil
	}
	defer func() { service.InfluencerBrowserVideoPreparer = previous }()
	if body, ok := payload.(map[string]any); ok {
		metadata, exists := body["video_metadata"].(service.InfluencerVideoMetadata)
		if exists {
			if ratio, ok := body["aspect_ratio"].(string); ok {
				switch strings.TrimSpace(ratio) {
				case "16:9":
					metadata.Width, metadata.Height = 1280, 720
				case "1:1":
					metadata.Width, metadata.Height = 800, 800
				case "4:3":
					metadata.Width, metadata.Height = 960, 720
				case "3:4":
					metadata.Width, metadata.Height = 960, 1280
				case "21:9":
					metadata.Width, metadata.Height = 1680, 720
				}
			}
			if duration, ok := body["_probe_duration"].(float64); ok {
				metadata.Duration, metadata.VideoDuration = duration, duration
			}
			if width, ok := body["_probe_width"].(int); ok {
				metadata.Width = width
			}
			if height, ok := body["_probe_height"].(int); ok {
				metadata.Height = height
			}
			body["video_metadata"] = metadata
		}
	}
	return runMotionPrepareWithInspector(t, payload, headers...)
}

func runMotionPrepareWithInspector(t *testing.T, payload any, headers ...string) (*httptest.ResponseRecorder, *motionPrepared) {
	t.Helper()
	settings := system_setting.GetFetchSetting()
	previousSettings := *settings
	settings.ApplyIPFilterForDomain = false
	t.Cleanup(func() { *settings = previousSettings })
	gin.SetMode(gin.TestMode)
	probe := &motionPrepared{}
	engine := gin.New()
	engine.POST("/pg/influencer/motion", func(c *gin.Context) { c.Set("id", 41); c.Next() }, PrepareInfluencerMotion, func(c *gin.Context) {
		probe.reached = true
		probe.group = c.GetHeader("X-Omnimux-Group")
		assert.Empty(t, c.GetHeader("New-Api-Group"))
		raw, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &probe.body))
		metaValue, _ := c.Get(ctxInfluencerMotionMeta)
		probe.meta, _ = metaValue.(map[string]any)
		c.Status(http.StatusNoContent)
	})
	var raw []byte
	switch v := payload.(type) {
	case string:
		raw = []byte(v)
	default:
		var err error
		raw, err = json.Marshal(v)
		require.NoError(t, err)
	}
	req := httptest.NewRequest(http.MethodPost, "/pg/influencer/motion", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec, probe
}

func validMotionRequest() map[string]any {
	return map[string]any{
		"mode":              "motion",
		"prompt":            "smile at the end",
		"subject_image_url": motionTestImage,
		"video_url":         motionTestVideo,
		"duration_sec":      5,
		"resolution":        "720p",
		"video_metadata":    service.InfluencerVideoMetadata{Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", Container: "mp4", SizeBytes: 1234},
	}
}

// A rejected form must stop before distribution, which is where a channel is
// picked and billing begins.
func TestPrepareInfluencerMotionRejectsInvalidForms(t *testing.T) {
	cases := map[string]func(map[string]any){
		"unknown mode":           func(r map[string]any) { r["mode"] = "dance" },
		"unsupported resolution": func(r map[string]any) { r["resolution"] = "360p" },
		"too short":              func(r map[string]any) { r["duration_sec"] = 4 },
		"too long":               func(r map[string]any) { r["duration_sec"] = 31 },
		"prompt too long":        func(r map[string]any) { r["prompt"] = strings.Repeat("字", 4001) },
		"missing image":          func(r map[string]any) { delete(r, "subject_image_url") },
		"http image":             func(r map[string]any) { r["subject_image_url"] = "http://files.omnimux.ai/a.png" },
		"data url image":         func(r map[string]any) { r["subject_image_url"] = "data:image/png;base64,AAAA" },
		"too many images": func(r map[string]any) {
			urls := make([]string, 31)
			for i := range urls {
				urls[i] = motionTestImage
			}
			r["subject_image_urls"] = urls
		},
		"http in image list": func(r map[string]any) {
			r["subject_image_urls"] = []string{motionTestImage, "http://bad.png"}
		},
		"blob video":         func(r map[string]any) { r["video_url"] = "blob:https://omnimux.ai/123" },
		"relative video":     func(r map[string]any) { r["video_url"] = "/api/v1/files/download/1" },
		"missing video":      func(r map[string]any) { delete(r, "video_url") },
		"missing resolution": func(r map[string]any) { delete(r, "resolution") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			req := validMotionRequest()
			mutate(req)
			rec, probe := runMotionPrepare(t, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.False(t, probe.reached)
		})
	}

	rec, probe := runMotionPrepare(t, "{not json")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.False(t, probe.reached)
}

// The resolution decides the pinned tier group; the caller cannot pick another.
func TestPrepareInfluencerMotionRewritesToVideoSubmitBody(t *testing.T) {
	req := validMotionRequest()
	req["resolution"] = "720p"
	req["group"] = "other-group"
	req["model"] = "something-else"
	rec, probe := runMotionPrepare(t, req, "X-Omnimux-Group", "other-group", "New-Api-Group", "other-group")
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.True(t, probe.reached)

	assert.Equal(t, "seedance-2-5", probe.body["model"])
	assert.Equal(t, "seedance-2-5-720p-plus", probe.body["group"])
	assert.Equal(t, "seedance-2-5-720p-plus", probe.group, "distribution reads the group from this header")
	assert.Equal(t, "video_multi_ref", probe.body["operation"])
	assert.Equal(t, "5", probe.body["seconds"])
	assert.Equal(t, "9:16", probe.body["aspect_ratio"])
	assert.Equal(t, "720p", probe.body["resolution"])
	assert.Equal(t, []any{motionTestImage}, probe.body["images"])
	assert.Equal(t, []any{motionTestFrozenVideo}, probe.body["video_urls"])
	assert.NotContains(t, probe.body, "duration")
	assert.NotContains(t, probe.body, "generate_audio")
	assert.NotContains(t, probe.body, "image_urls")
	assert.NotContains(t, probe.body, "videos")
	assert.NotContains(t, probe.body, "audios")

	assert.Equal(t, "motion", probe.meta["kind"])
	assert.Equal(t, "smile at the end", probe.meta["prompt"])
	assert.Equal(t, "720p", probe.meta["resolution"])
}

// Browser requests must follow source framing within the Seedance 2.5 output set across all tiers.
func TestPrepareInfluencerMotionAspectRatio(t *testing.T) {
	allowedRatios := []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}
	blockedRatios := []string{"5:4", "auto", "adaptive"}
	for _, res := range []string{"480p", "720p", "1080p"} {
		for _, allowed := range allowedRatios {
			t.Run(res+"/motion/allowed-"+allowed, func(t *testing.T) {
				req := validMotionRequest()
				req["resolution"], req["mode"] = res, "motion"
				req["aspect_ratio"] = allowed
				rec, probe := runMotionPrepare(t, req)
				require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
				require.True(t, probe.reached)
				assert.Equal(t, allowed, probe.body["aspect_ratio"])
				assert.Equal(t, allowed, probe.meta["size"])
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				setInfluencerMotionTaskRequest(c, probe.body)
				value, exists := c.Get("task_request")
				require.True(t, exists)
				request, ok := value.(map[string]any)
				require.True(t, ok)
				assert.Equal(t, allowed, request["aspect_ratio"])
				assert.NotContains(t, request, influencerMotionGroupField)
			})
		}
		for _, blocked := range blockedRatios {
			t.Run(res+"/motion/blocked-"+blocked, func(t *testing.T) {
				req := validMotionRequest()
				req["resolution"], req["mode"] = res, "motion"
				req["aspect_ratio"] = blocked
				rec, probe := runMotionPrepare(t, req)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.False(t, probe.reached, "invalid ratios stop before distribution")
			})
		}
	}
	for name, input := range map[string]any{"empty": "", "whitespace": "   ", "malformed": "16/9", "wrong type": 169} {
		t.Run("invalid/"+name, func(t *testing.T) {
			req := validMotionRequest()
			req["aspect_ratio"] = input
			rec, probe := runMotionPrepare(t, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.False(t, probe.reached)
		})
	}
}

// Reference input validity does not imply source-preserving output support.
func TestPrepareInfluencerMotionNonStandardReferenceRatio(t *testing.T) {
	for _, mode := range []string{"motion", "replace"} {
		t.Run(mode, func(t *testing.T) {
			request := validMotionRequest()
			request["mode"] = mode
			request["_probe_width"], request["_probe_height"] = 800, 640
			response, probe := runMotionPrepare(t, request)
			assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			assert.False(t, probe.reached)
			assert.Contains(t, response.Body.String(), "Current generation service cannot preserve this reference video aspect ratio")
		})
	}
}

// The options surface tells the form exactly which output framings the bound
// lines evidence per resolution; it exposes no channel or vendor details.
func TestInfluencerMotionOptions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/pg/influencer/motion/options", InfluencerMotionOptions)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/pg/influencer/motion/options", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var body struct {
		Success bool `json:"success"`
		Data    struct {
			InputConstraints map[string]service.InfluencerVideoInputConstraints `json:"input_constraints"`
			Resolutions      map[string]struct {
				AspectRatios []string `json:"aspect_ratios"`
			} `json:"resolutions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.True(t, body.Success)
	assert.Len(t, body.Data.Resolutions, 3)
	for _, res := range []string{"480p", "720p", "1080p"} {
		assert.Equal(t, []string{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"}, body.Data.Resolutions[res].AspectRatios)
	}
	assert.Equal(t, 2.0, body.Data.InputConstraints["motion"].MinDurationSeconds)
	assert.Equal(t, 5.0, body.Data.InputConstraints["replace"].MinDurationSeconds)
	assert.Equal(t, 5.0, body.Data.InputConstraints["recreate"].MinDurationSeconds)
	assert.Equal(t, 0.4, body.Data.InputConstraints["replace"].MinAspectRatio)
	assert.Equal(t, 2.5, body.Data.InputConstraints["replace"].MaxAspectRatio)
}

func TestPrepareInfluencerMotionMultiImages(t *testing.T) {
	req := validMotionRequest()
	urls := make([]string, 30)
	for i := range urls {
		urls[i] = motionTestImage
	}
	req["subject_image_urls"] = urls
	rec, probe := runMotionPrepare(t, req)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.True(t, probe.reached)
	assert.Len(t, probe.body["images"], 30)
	assert.Equal(t, motionTestImage, probe.meta["subject_image_url"])
	assert.Len(t, probe.meta["subject_image_urls"], 30)
}

func TestPrepareInfluencerMotionFramesPromptPerMode(t *testing.T) {
	motion := validMotionRequest()
	motion["subject_character_type"] = "human"
	_, probe := runMotionPrepare(t, motion)
	prompt, _ := probe.body["prompt"].(string)
	assert.True(t, strings.HasPrefix(prompt, influencerMotionPrompts["motion"]))
	assert.True(t, strings.HasSuffix(prompt, "\n\nsmile at the end"))

	replace := validMotionRequest()
	replace["subject_character_type"] = "human"
	replace["mode"] = "replace"
	replace["prompt"] = ""
	_, probe = runMotionPrepare(t, replace)
	assert.Equal(t, influencerMotionPrompts["replace"], probe.body["prompt"])
}

func TestInfluencerMotionPromptDescribesVariedSceneForEveryCharacterType(t *testing.T) {
	for _, characterType := range []string{"", "human", "cat", "dog"} {
		t.Run("type="+characterType, func(t *testing.T) {
			prompt := influencerCharacterMotionPrompt("motion", characterType)
			assert.Contains(t, prompt, influencerMotionScene)
			assert.Contains(t, prompt, "movement, gestures, timing and camera movement of reference video 1 in the same order")
			assert.Contains(t, prompt, "lightly adapt")
			assert.Contains(t, prompt, "closely related colour family")
			assert.NotContains(t, prompt, "identical to reference image 1")
			assert.NotContains(t, prompt, "and outfit as reference image 1")
			assert.NotContains(t, prompt, "colours and outfit")
			assert.Contains(t, prompt, influencerMotionAudioRule, "no separate audio reference, so the prompt owns the audio contract")
			assert.NotContains(t, prompt, "camera framing")
			assert.NotContains(t, prompt, "lightly adapt hairstyle")
			if characterType == "" || characterType == "human" {
				assert.Contains(t, prompt, "unless another reference image or explicit instruction specifies a hairstyle")
				assert.Contains(t, prompt, "full hairstyle")
				assert.Contains(t, prompt, "facial appearance")
				assert.Contains(t, prompt, "Reference video 1 provides movement, gestures, timing and camera movement only")
				assert.Contains(t, prompt, "never borrow the face, facial makeup, hairstyle, headwear, or identity")
			}
			assert.NotContains(t, prompt, "lightly adapt facial makeup")
			assert.NotContains(t, prompt, "jewelry and accessories")
			lower := strings.ToLower(prompt)
			for _, editWord := range []string{"replace", "modify", "change", "add ", "remove", "delete", "edit"} {
				assert.NotContains(t, lower, editWord)
			}
			// The framing must hold for any clip: no clip-specific objects or
			// camera styles, and the shot's structure, light and time stay put.
			for _, specific := range []string{"window", "seat", "handheld", "sunset"} {
				assert.NotContains(t, lower, specific)
			}
			for _, kept := range []string{"spatial layout", "time of day", "same number, position, size and distance", "only focal point"} {
				assert.Contains(t, prompt, kept)
			}
		})
	}
}

func TestPrepareInfluencerReplaceUsesAutonomousRulesForAllImageTypes(t *testing.T) {
	for _, characterType := range []string{"", "human", "cat", "dog"} {
		t.Run("type="+characterType, func(t *testing.T) {
			request := validMotionRequest()
			request["mode"], request["prompt"] = "replace", ""
			request["subject_character_type"] = characterType
			images := []string{motionTestImage, "https://files.omnimux.ai/images/product-side.png"}
			request["subject_image_urls"] = images
			recorder, probe := runMotionPrepare(t, request)
			require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
			require.True(t, probe.reached)
			prompt, ok := probe.body["prompt"].(string)
			require.True(t, ok)
			assert.Equal(t, influencerMotionPrompts["replace"], prompt)
			for _, rule := range []string{"综合全部参考图片的核心内容及其与原片的语义、功能和交互关系", "自主确定合理的替换目标与范围", "图片顺序不预设用途，用户补充的明确意图优先", "参考图片定义替换后目标的完整外观与可辨识特征", "原视频定义事件进程、动作时序、空间关系和镜头组织", "完整实现替换，消除与参考目标冲突的原有特征", "不引入图片中无关内容", "只修改完成替换所必需的部分，其余画面与原音沿用原片", "允许自然融合所需的透视、遮挡、接触、光影和运动响应调整", "保持原有交互逻辑与全片连续性", "多张图片可互补同一目标或分别对应不同目标", "对应关系贯穿全片稳定一致", "不重复增添或混合冲突形象，缺乏合理对应的内容不强行加入", "声音与参考视频1保持一致", "不新增、不替换、不重写任何声音"} {
				assert.Contains(t, prompt, rule)
			}
			assert.NotContains(t, prompt, "PRIORITY:")
			for _, specific := range []string{"人物", "角色", "服饰", "衣物", "衣服", "袖长", "裤装", "商品", "类别", "同类", "透明度"} {
				assert.NotContains(t, prompt, specific, "the default instruction must apply without a fixed object taxonomy")
			}
			assert.LessOrEqual(t, utf8.RuneCountInString(prompt), 524)
			assert.NotContains(t, prompt, "已保存角色", "an unverified type cannot assert a saved source")
			assert.NotContains(t, prompt, "用户补充：")
			assert.NotContains(t, prompt, influencerMotionScene)
			assert.Equal(t, []any{images[0], images[1]}, probe.body["images"])
			assert.Equal(t, []any{motionTestFrozenVideo}, probe.body["video_urls"])
			assert.Equal(t, "", probe.meta["prompt"])
		})
	}
}

func TestPrepareInfluencerReplacePreservesFullUserSupplementLast(t *testing.T) {
	request := validMotionRequest()
	request["mode"] = "replace"
	const instruction = "只换衣服，保留原人物的脸。"
	supplement := strings.Repeat("字", influencerMotionMaxPromptLen-utf8.RuneCountInString(instruction)) + instruction
	require.Equal(t, influencerMotionMaxPromptLen, utf8.RuneCountInString(supplement))
	request["prompt"] = supplement
	recorder, probe := runMotionPrepare(t, request)
	require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
	prompt, ok := probe.body["prompt"].(string)
	require.True(t, ok)
	assert.True(t, strings.HasSuffix(prompt, "\n\n用户补充：\n"+supplement))
	assert.Equal(t, supplement, probe.meta["prompt"])
	assert.LessOrEqual(t, utf8.RuneCountInString(prompt), 4600, "the existing 4000-character supplement fits the current line")
}

// The queued body strips internal routing keys and preserves every Seedance 2.5 field.
func TestSetInfluencerMotionTaskRequestKeepsReferences(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	out := map[string]any{
		"model":        influencerMotionModel,
		"group":        influencerMotionGroups["720p"],
		"operation":    "video_multi_ref",
		"prompt":       "p",
		"seconds":      "5",
		"aspect_ratio": influencerMotionAspectRatio,
		"resolution":   "720p",
		"images":       []string{motionTestImage},
		"video_urls":   []string{motionTestVideo},
	}
	setInfluencerMotionTaskRequest(c, out)
	value, ok := c.Get("task_request")
	require.True(t, ok)
	request, ok := value.(map[string]any)
	require.True(t, ok)
	want := make(map[string]any, len(out))
	for key, field := range out {
		want[key] = field
	}
	// The tier group rides in the X-Omnimux-Group header. Providers reject an
	// unknown top-level group field, so it must not reach the provider body.
	delete(want, influencerMotionGroupField)
	assert.Equal(t, want, request)
	assert.NotContains(t, request, influencerMotionGroupField)

	request["prompt"] = "changed"
	assert.Equal(t, "p", out["prompt"], "the task request is a copy")
}

func TestPrepareInfluencerMotionRejectsIndependentOutputDuration(t *testing.T) {
	request := validMotionRequest()
	request["duration_sec"] = 12
	response, probe := runMotionPrepare(t, request)
	assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	assert.False(t, probe.reached)
	assert.Contains(t, response.Body.String(), "Video duration must follow the reference video")
}

func TestPrepareInfluencerReplaceFollowsIntegerReferenceAndAccurateSourceMetadata(t *testing.T) {
	request := validMotionRequest()
	request["mode"], request["duration_sec"], request["aspect_ratio"] = "replace", 10, "16:9"
	request["_probe_duration"] = 10.000001
	response, probe := runMotionPrepare(t, request)
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	require.True(t, probe.reached)
	assert.Equal(t, "10", probe.body["seconds"])
	assert.NotContains(t, probe.body, "duration")
	assert.Equal(t, "16:9", probe.body["aspect_ratio"])
	assert.Equal(t, 10.000001, probe.meta["source_duration_sec"])
	assert.Equal(t, 10.0, probe.meta["request_duration_sec"])
	assert.NotContains(t, probe.body, "auto_duration")
}

func TestPrepareInfluencerReplaceRejectsActualShortReference(t *testing.T) {
	req := validMotionRequest()
	req["mode"], req["duration_sec"] = "replace", 0
	req["_probe_duration"] = 4.999
	rec, probe := runMotionPrepare(t, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.False(t, probe.reached)
	assert.Contains(t, rec.Body.String(), "4.999")
	assert.Contains(t, rec.Body.String(), "5至30")
}

func TestPrepareInfluencerReplaceToleratesOneFrameContainerDifference(t *testing.T) {
	for _, tc := range []struct {
		source  float64
		seconds int
	}{
		{5, 5},
		{9.000001, 9},
		{9.041666667, 9},
		{30, 30},
	} {
		t.Run(strconv.Itoa(tc.seconds), func(t *testing.T) {
			req := validMotionRequest()
			req["mode"], req["duration_sec"] = "replace", 0
			req["_probe_duration"] = tc.source
			rec, probe := runMotionPrepare(t, req)
			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
			require.True(t, probe.reached)
			assert.Equal(t, strconv.Itoa(tc.seconds), probe.body["seconds"])
			assert.NotContains(t, probe.body, "duration")
			assert.Equal(t, float64(tc.seconds), probe.meta["request_duration_sec"])
			assert.Equal(t, tc.source, probe.meta["source_duration_sec"])
		})
	}
	req := validMotionRequest()
	req["mode"], req["duration_sec"] = "replace", 0
	req["_probe_duration"] = 30.001
	rec, probe := runMotionPrepare(t, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.False(t, probe.reached)
}

func TestPrepareInfluencerReplaceMatchesOnlySupportedSourceFraming(t *testing.T) {
	for _, tc := range []struct {
		name, resolution, ratio string
		width, height           int
		allowed                 bool
	}{
		{"landscape-16x9", "720p", "16:9", 1280, 720, true},
		{"portrait-9x16", "480p", "9:16", 720, 1280, true},
		{"square-1x1", "1080p", "1:1", 800, 800, true},
		{"classic-4x3", "720p", "4:3", 960, 720, true},
		{"three-four-3x4", "480p", "3:4", 960, 1280, true},
		{"ultrawide-21x9", "1080p", "21:9", 1680, 720, true},
		{"legacy-pixel-tolerance", "720p", "16:9", 854, 480, true},
		{"outside-legacy-pixel-tolerance", "720p", "", 855, 480, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := validMotionRequest()
			req["mode"], req["duration_sec"] = "replace", 0
			req["resolution"] = tc.resolution
			req["_probe_duration"] = 10.000001
			req["_probe_width"], req["_probe_height"] = tc.width, tc.height
			rec, probe := runMotionPrepare(t, req)
			if !tc.allowed {
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				assert.False(t, probe.reached)
				assert.Contains(t, rec.Body.String(), "Current generation service cannot preserve this reference video aspect ratio")
				return
			}
			require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
			require.True(t, probe.reached)
			assert.Equal(t, tc.ratio, probe.body["aspect_ratio"])
			assert.Equal(t, "10", probe.body["seconds"])
			assert.NotContains(t, probe.body, "duration")
			assert.NotContains(t, probe.body, "auto_duration")
			assert.NotContains(t, probe.body, "omni_reference_task_type")
		})
	}
}

func TestLegacyInspectionAcceptsFiveByFourBeforeBrowserCapabilityRejection(t *testing.T) {
	db := referenceInspectionTestDB(t)
	const source = "https://8.8.8.8/own-five-four-reference.mp4"
	require.NoError(t, db.Create(&model.User{Id: 41, Username: "five-four-owner", Quota: 12345}).Error)
	require.NoError(t, db.Create(&model.File{FileId: "five-four-reference", FileUrl: source, UserId: 41, Status: model.FileStatusActive, ExpiresAt: time.Now().Add(time.Hour)}).Error)
	previousInspector := influencerVideoReferenceInspector
	t.Cleanup(func() { influencerVideoReferenceInspector = previousInspector })
	influencerVideoReferenceInspector = func(_ context.Context, raw, mode string) (service.InfluencerVideoMetadata, error) {
		assert.Equal(t, source, raw)
		assert.Equal(t, "replace", mode)
		return service.InfluencerVideoMetadata{Duration: 5, Width: 800, Height: 640, FrameRate: 24, VideoCodec: "h264", Container: "mp4"}, nil
	}
	engine := gin.New()
	engine.POST("/inspect", func(c *gin.Context) { c.Set("id", 41) }, InspectInfluencerMotionVideo)
	payload, err := common.Marshal(map[string]any{"video_url": source, "mode": "replace"})
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/inspect", bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	selection := httptest.NewRecorder()
	engine.ServeHTTP(selection, request)
	require.Equal(t, http.StatusOK, selection.Code, selection.Body.String())

	submit := validMotionRequest()
	submit["mode"], submit["duration_sec"] = "replace", 0
	submit["video_url"] = source
	submit["_probe_width"], submit["_probe_height"] = 800, 640
	rejected, probe := runMotionPrepare(t, submit)
	assert.Equal(t, http.StatusBadRequest, rejected.Code, rejected.Body.String())
	assert.Contains(t, rejected.Body.String(), "Current generation service cannot preserve this reference video aspect ratio")
	assert.False(t, probe.reached, "the capability rejection precedes distribution and billing")
	var user model.User
	require.NoError(t, db.First(&user, 41).Error)
	assert.Equal(t, 12345, user.Quota)
	var files, tasks int64
	require.NoError(t, db.Model(&model.File{}).Count(&files).Error)
	require.NoError(t, db.Model(&model.Task{}).Count(&tasks).Error)
	assert.Equal(t, int64(1), files, "the selected source upload is retained")
	assert.Zero(t, tasks)
}

func TestInfluencerSeedance25PayloadSurvivesSoraPluginDecodeAndBuild(t *testing.T) {
	source, err := os.ReadFile("../plugins/tasks/sora/plugin.js")
	require.NoError(t, err)
	plugin, err := pluginruntime.CompilePlugin(string(source), pluginruntime.Options{})
	require.NoError(t, err)

	verifyPipeline := func(t *testing.T, wireBody map[string]any, expectVideo bool) {
		t.Helper()
		rawDecoded, err := plugin.Engine.CallPath(context.Background(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"model":         "seedance-2-5",
			"upstreamModel": "seedance-multimodal-openai-decoder",
			"body":          map[string]any{"kind": "json", "value": wireBody},
		})
		require.NoError(t, err)
		decoded, ok := rawDecoded.(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "video_multi_ref", decoded["action"])
		decodedReq, ok := decoded["requestBody"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, []any{motionTestImage}, decodedReq["images"])
		assert.EqualValues(t, 5, decodedReq["seconds"])
		assert.Equal(t, "720p", decodedReq["resolution"])
		assert.Equal(t, "9:16", decodedReq["aspect_ratio"])
		if expectVideo {
			assert.Equal(t, []any{motionTestFrozenVideo}, decodedReq["video_urls"])
		} else {
			assert.NotContains(t, decodedReq, "video_urls")
		}

		for _, candidate := range []map[string]any{decodedReq, influencerMotionTaskRequestBody(wireBody)} {
			rawSubmit, err := plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
				"baseUrl":       "https://upstream.example",
				"apiKey":        "test-key",
				"model":         "seedance-2-5",
				"upstreamModel": "sd-2.5-720p-plus",
				"action":        "video_multi_ref",
				"requestBody":   candidate,
			})
			require.NoError(t, err)
			submitDesc, ok := rawSubmit.(map[string]any)
			require.True(t, ok)
			submitBody, ok := submitDesc["body"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "sd-2.5-720p-plus", submitBody["model"])
			assert.Equal(t, "720p", submitBody["resolution"])
			assert.EqualValues(t, 5, submitBody["seconds"])
			assert.Equal(t, "9:16", submitBody["aspect_ratio"])
			assert.Equal(t, []any{motionTestImage}, submitBody["images"])
			assert.NotContains(t, submitBody, "group")
			assert.NotContains(t, submitBody, "operation")
			assert.NotContains(t, submitBody, "videos")
			if expectVideo {
				assert.Equal(t, []any{motionTestFrozenVideo}, submitBody["video_urls"])
			} else {
				assert.NotContains(t, submitBody, "video_urls")
			}
		}
	}

	for _, mode := range []string{"motion", "replace"} {
		t.Run(mode, func(t *testing.T) {
			req := validMotionRequest()
			req["mode"] = mode
			recorder, probe := runMotionPrepare(t, req)
			require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
			require.True(t, probe.reached)
			verifyPipeline(t, probe.body, true)
		})
	}

	t.Run("recreate", func(t *testing.T) {
		const validPrompt = "Reference image 1 shows the hero product cleanly. The frame stays free of captions, lettering, logos and watermarks."
		out, _, _, reason := influencerRecreateGenerationOut(influencerMotionRequest{DurationSec: 5}, "720p", validPrompt, []string{motionTestImage}, nil)
		require.Empty(t, reason)
		encoded, err := common.Marshal(out)
		require.NoError(t, err)
		var wireBody map[string]any
		require.NoError(t, common.Unmarshal(encoded, &wireBody))
		verifyPipeline(t, wireBody, false)
	})
}

// End-to-end verification through real dispatchInfluencerGeneration,
// PinTaskPluginEndpoint, PrepareTaskPluginEndpoint, Distribute, and RelayTask
// with the real Sora plugin handling seedance-2-5 on seedance-2-5-720p-plus.
func TestDispatchInfluencerSeedance25EndToEndThroughSoraPlugin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("TEST_TASK_DB_DIALECT", string(common.DatabaseTypeSQLite))
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, i18n.Init())
	allowPrivateTaskMediaTest(t)
	service.InitHttpClient()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "seedance25-e2e.sqlite")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.Log{}, &model.SystemTask{}, &model.SystemTaskLock{}, &model.UserSubscription{}, &model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{}, &model.File{}, &model.Option{}, &model.Model{}, &model.Vendor{}))

	oldDB, oldLog := model.DB, model.LOG_DB
	oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldBatch, oldConsume := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	oldMaster := common.IsMasterNode
	oldRDB := common.RDB
	oldRegistry := pluginruntime.DefaultRegistry
	oldCapabilities := modelcontracts.ActiveVideoCapabilities()
	oldGroups := ratio_setting.GroupRatio2JSONString()
	oldUsable := setting.UserUsableGroups2JSONString()
	oldRetry := common.RetryTimes

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(oldMain, oldLogType)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = oldRedis, oldMemory, oldBatch, oldConsume
		common.IsMasterNode = oldMaster
		common.RDB = oldRDB
		pluginruntime.DefaultRegistry = oldRegistry
		modelcontracts.SetVideoCapabilities(oldCapabilities)
		common.RetryTimes = oldRetry
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(oldUsable))
		model.InitChannelCache()
		model.InvalidatePricingCache()
		require.NoError(t, redisClient.Close())
	})

	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	common.RDB = redisClient
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = false, false, false, true
	common.RetryTimes = 1

	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"seedance-2-5-720p-plus":0.266544}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","seedance-2-5-720p-plus":"seedance-2-5-720p-plus"}`))
	withTieredBillingConfig(t, map[string]string{"seedance-2-5": "tiered_expr"}, map[string]string{
		"seedance-2-5": `tier("duration", u("seconds") * 0.8)`,
	})

	var upstreamCalls atomic.Int32
	var upstreamMu sync.Mutex
	var upstreamBodies []map[string]any
	var upstreamPaths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		var decoded map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &decoded))
		upstreamMu.Lock()
		upstreamPaths = append(upstreamPaths, r.URL.Path)
		upstreamBodies = append(upstreamBodies, decoded)
		upstreamMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"sd25-accepted"}`)
	}))
	t.Cleanup(upstream.Close)

	source, err := os.ReadFile("../plugins/tasks/sora/plugin.js")
	require.NoError(t, err)
	pluginruntime.DefaultRegistry = pluginruntime.NewRegistry()
	_, err = pluginruntime.DefaultRegistry.RegisterFactory(string(source), pluginruntime.Options{Key: "sora"})
	require.NoError(t, err)

	mapping, err := common.Marshal(map[string]string{"seedance-2-5": "sd-2.5-720p-plus"})
	require.NoError(t, err)
	ch := model.Channel{
		Type:         constant.ChannelTypeOpenAI,
		Key:          "seedance-e2e-key",
		Name:         "seedance-e2e",
		Models:       "seedance-2-5",
		Group:        "seedance-2-5-720p-plus",
		BaseURL:      &upstream.URL,
		Status:       common.ChannelStatusEnabled,
		AutoBan:      common.GetPointer(0),
		ModelMapping: common.GetPointer(string(mapping)),
	}
	require.NoError(t, db.Create(&ch).Error)
	require.NoError(t, ch.AddAbilities(nil))

	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-720p-plus","base_url":%q,"evidence":"fixture","operations":[{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16","1:1","4:3","3:4","21:9"]}]},{"id":"first_frame","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},{"id":"first_last_frame","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10},{"slot":"reference_audios","max":10}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16","1:1","4:3","3:4","21:9"]}]}]}]}}`,
		ch.Id, constant.ChannelTypeOpenAI, upstream.URL)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	user := model.User{
		Username: "sd25_e2e",
		AffCode:  "sd25_e2e",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		Quota:    10_000_000,
		Setting:  `{"billing_preference":"wallet_only"}`,
	}
	require.NoError(t, db.Create(&user).Error)
	scanner, err := model.CreateSystemTask(model.SystemTaskTypeGenerationQueue, nil, nil)
	require.NoError(t, err)
	scanner, claimedOK, err := model.ClaimSystemTask(scanner.ID, scanner.Type, "e2e-seedance25", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimedOK)

	driver := generationMaterialStore(t)
	precharged := generationMaterialObservePrecharge(t, db)
	t.Cleanup(func() { requireBackgroundJobsDrained(t) })

	queueTask := func(t *testing.T, id string, out, meta map[string]any) *model.Task {
		t.Helper()
		rawOut, err := common.Marshal(out)
		require.NoError(t, err)
		rawMeta, err := common.Marshal(meta)
		require.NoError(t, err)
		task := &model.Task{
			TaskID:     id,
			UserId:     user.Id,
			Group:      "seedance-2-5-720p-plus",
			Action:     ActionInfluencerMotion,
			Status:     model.TaskStatusWaiting,
			Progress:   "0%",
			Properties: model.Properties{Input: string(rawMeta), OriginModelName: "seedance-2-5"},
			PrivateData: model.TaskPrivateData{
				GenerationQueue: &model.GenerationQueueRequest{
					Path:    "/pg/video/generations",
					Body:    rawOut,
					Routing: &model.GenerationRoutingPolicy{Mode: model.GenerationRoutingGroup, Groups: []string{"seedance-2-5-720p-plus"}, MaxAttempts: 1},
				},
			},
		}
		require.NoError(t, task.Insert())
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		return claimed[0]
	}

	t.Run("web_recreate_plans_prompt_and_submits", func(t *testing.T) {
		beforeCalls := upstreamCalls.Load()
		const plannedPrompt = "Reference image 1 shows the matte perfume bottle cleanly. Keep the frame free of captions, lettering, logos and watermarks."
		origPlanner := influencerRecreatePlanner
		t.Cleanup(func() { influencerRecreatePlanner = origPlanner })
		influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			assert.Equal(t, "720p", in.Resolution)
			return service.InfluencerRecreatePlan{Prompt: plannedPrompt, DurationSec: 7}, nil
		}

		queued := queueTask(t, "sd25-recreate-ok", map[string]any{
			"model":        "seedance-2-5",
			"group":        "seedance-2-5-720p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "",
			"seconds":      "5",
			"aspect_ratio": "9:16",
			"resolution":   "720p",
			"images":       []string{motionTestImage},
		}, map[string]any{
			"kind":               "motion",
			"mode":               "recreate",
			"prompt":             "keep pacing",
			"video_url":          motionTestVideo,
			"subject_image_urls": []string{motionTestImage},
			"resolution":         "720p",
			"duration_sec":       5,
		})
		dispatchInfluencerGeneration(context.Background(), queued, scanner, "e2e-seedance25")
		var stored model.Task
		require.NoError(t, db.First(&stored, queued.ID).Error)
		require.Equal(t, beforeCalls+1, upstreamCalls.Load(), "status=%s fail_reason=%s", stored.Status, stored.FailReason)
		upstreamMu.Lock()
		path := upstreamPaths[len(upstreamPaths)-1]
		body := upstreamBodies[len(upstreamBodies)-1]
		upstreamMu.Unlock()
		assert.Equal(t, "/v1/videos", path)
		assert.Equal(t, "sd-2.5-720p-plus", body["model"])
		assert.Equal(t, plannedPrompt, body["prompt"])
		assert.EqualValues(t, 7, body["seconds"])
		assert.Equal(t, "720p", body["resolution"])
		assert.Equal(t, "9:16", body["aspect_ratio"])
		assert.Equal(t, []any{motionTestImage}, body["images"])
		assert.NotContains(t, body, "video_urls")
		assert.NotContains(t, body, "videos")
		assert.NotContains(t, body, "operation")
		assert.NotContains(t, body, "group")

		assert.Equal(t, "sd25-accepted", stored.PrivateData.UpstreamTaskID)
		assert.NotEqual(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		requireBackgroundJobsDrained(t)
		require.NoError(t, db.Model(&stored).Updates(map[string]any{"status": model.TaskStatusSuccess}).Error)
	})

	t.Run("web_recreate_planner_failure_never_sends_placeholder", func(t *testing.T) {
		beforeCalls := upstreamCalls.Load()
		var acctBefore model.User
		require.NoError(t, db.First(&acctBefore, user.Id).Error)
		precharged.Store(false)
		origPlanner := influencerRecreatePlanner
		t.Cleanup(func() { influencerRecreatePlanner = origPlanner })
		influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			return service.InfluencerRecreatePlan{}, os.ErrInvalid
		}

		queued := queueTask(t, "sd25-recreate-fail", map[string]any{
			"model":        "seedance-2-5",
			"group":        "seedance-2-5-720p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "",
			"seconds":      "5",
			"aspect_ratio": "9:16",
			"resolution":   "720p",
			"images":       []string{motionTestImage},
		}, map[string]any{
			"kind":               "motion",
			"mode":               "recreate",
			"prompt":             "keep pacing",
			"video_url":          motionTestVideo,
			"subject_image_urls": []string{motionTestImage},
			"resolution":         "720p",
			"duration_sec":       5,
		})
		dispatchInfluencerGeneration(context.Background(), queued, scanner, "e2e-seedance25")
		assert.Equal(t, beforeCalls, upstreamCalls.Load(), "placeholder prompt must never reach upstream")
		assert.False(t, precharged.Load(), "native balance must not be reserved on planning failure")

		var stored model.Task
		require.NoError(t, db.First(&stored, queued.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		var acctAfter model.User
		require.NoError(t, db.First(&acctAfter, user.Id).Error)
		assert.Equal(t, acctBefore.Quota, acctAfter.Quota)
	})

	t.Run("motion_depth_pipeline_replaces_prompt_and_video_urls", func(t *testing.T) {
		beforeCalls := upstreamCalls.Load()
		frozenKey := "influencer-reference/frozen/motion-e2e.bin"
		frozenURL, err := driver.Upload(context.Background(), frozenKey, []byte("frozen-motion-bytes"), "application/octet-stream")
		require.NoError(t, err)
		require.NoError(t, model.CreateFile(&model.File{
			FileId:     "sd25_motion_frozen",
			UserId:     user.Id,
			StorageKey: frozenKey,
			FileUrl:    frozenURL,
			Status:     model.FileStatusActive,
			ExpiresAt:  time.Now().Add(time.Hour),
		}))

		const (
			depthPrompt = "【主体】图1主角保持外观，动作与深度视频一致。【声音】保持视频原音。"
			depthURL    = "https://files.omnimux.ai/influencer-reference/depth/depth-v1.mp4"
		)
		prevEnabled := influencerMotionDepthEnabled
		prevPlanner := influencerMotionDepthPlanner
		prevConverter := influencerMotionDepthConverter
		t.Cleanup(func() {
			influencerMotionDepthEnabled = prevEnabled
			influencerMotionDepthPlanner = prevPlanner
			influencerMotionDepthConverter = prevConverter
		})
		influencerMotionDepthEnabled = func() bool { return true }
		influencerMotionDepthPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
			return service.InfluencerMotionPlan{Prompt: depthPrompt}, nil
		}
		influencerMotionDepthConverter = func(_ context.Context, uid int, rawVideo string) (string, func(), error) {
			assert.Equal(t, user.Id, uid)
			assert.Equal(t, frozenURL, rawVideo)
			return depthURL, nil, nil
		}

		queued := queueTask(t, "sd25-motion-depth", map[string]any{
			"model":        "seedance-2-5",
			"group":        "seedance-2-5-720p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "fallback motion prompt",
			"seconds":      "5",
			"aspect_ratio": "9:16",
			"resolution":   "720p",
			"images":       []string{motionTestImage},
			"video_urls":   []string{frozenURL},
		}, map[string]any{
			"kind":              "motion",
			"mode":              "motion",
			"prompt":            "walk forward",
			"subject_image_url": motionTestImage,
			"duration_sec":      5,
			"resolution":        "720p",
		})
		dispatchInfluencerGeneration(context.Background(), queued, scanner, "e2e-seedance25")
		var stored model.Task
		require.NoError(t, db.First(&stored, queued.ID).Error)
		require.Equal(t, beforeCalls+1, upstreamCalls.Load(), "status=%s fail_reason=%s", stored.Status, stored.FailReason)
		upstreamMu.Lock()
		body := upstreamBodies[len(upstreamBodies)-1]
		upstreamMu.Unlock()
		assert.Equal(t, "sd-2.5-720p-plus", body["model"])
		assert.Equal(t, depthPrompt, body["prompt"])
		assert.Equal(t, []any{depthURL}, body["video_urls"])
		assert.Equal(t, []any{motionTestImage}, body["images"])
		assert.EqualValues(t, 5, body["seconds"])
		assert.Equal(t, "720p", body["resolution"])
		assert.Equal(t, "9:16", body["aspect_ratio"])
		assert.NotContains(t, body, "operation")
		assert.NotContains(t, body, "group")
		assert.NotContains(t, body, "videos")

		requireBackgroundJobsDrained(t)
		require.NoError(t, db.Model(&stored).Updates(map[string]any{"status": model.TaskStatusSuccess}).Error)
	})

	t.Run("replace_planner_replaces_prompt_and_keeps_frozen_video", func(t *testing.T) {
		beforeCalls := upstreamCalls.Load()
		frozenKey := "influencer-reference/frozen/replace-e2e.bin"
		frozenURL, err := driver.Upload(context.Background(), frozenKey, []byte("frozen-replace-bytes"), "application/octet-stream")
		require.NoError(t, err)
		require.NoError(t, model.CreateFile(&model.File{
			FileId:     "sd25_replace_frozen",
			UserId:     user.Id,
			StorageKey: frozenKey,
			FileUrl:    frozenURL,
			Status:     model.FileStatusActive,
			ExpiresAt:  time.Now().Add(time.Hour),
		}))

		const swapPrompt = "编辑@视频1，以@图片1替换主角产品，其余内容与原音保持不变。"
		prevSwap := influencerObjectSwapPlanner
		t.Cleanup(func() { influencerObjectSwapPlanner = prevSwap })
		influencerObjectSwapPlanner = func(_ context.Context, in service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
			assert.Equal(t, frozenURL, in.VideoURL)
			return service.InfluencerObjectSwapPlan{
				Prompt: swapPrompt,
				Audit:  []byte(`{"status":"ready"}`),
				Trace:  service.InfluencerObjectSwapPlanTrace{Outcome: "completed", RequestID: "sd25-swap-1"},
			}, nil
		}

		queued := queueTask(t, "sd25-replace-ok", map[string]any{
			"model":        "seedance-2-5",
			"group":        "seedance-2-5-720p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "fallback replace prompt",
			"seconds":      "5",
			"aspect_ratio": "9:16",
			"resolution":   "720p",
			"images":       []string{motionTestImage},
			"video_urls":   []string{frozenURL},
		}, map[string]any{
			"kind":         "motion",
			"mode":         "replace",
			"prompt":       "swap product",
			"duration_sec": 5,
			"resolution":   "720p",
		})
		dispatchInfluencerGeneration(context.Background(), queued, scanner, "e2e-seedance25")
		var stored model.Task
		require.NoError(t, db.First(&stored, queued.ID).Error)
		require.Equal(t, beforeCalls+1, upstreamCalls.Load(), "status=%s fail_reason=%s", stored.Status, stored.FailReason)
		upstreamMu.Lock()
		body := upstreamBodies[len(upstreamBodies)-1]
		upstreamMu.Unlock()
		assert.Equal(t, "sd-2.5-720p-plus", body["model"])
		assert.Equal(t, swapPrompt, body["prompt"])
		assert.Equal(t, []any{frozenURL}, body["video_urls"])
		assert.Equal(t, []any{motionTestImage}, body["images"])
		assert.EqualValues(t, 5, body["seconds"])
		assert.Equal(t, "720p", body["resolution"])
		assert.NotContains(t, body, "operation")
		assert.NotContains(t, body, "group")
		assert.NotContains(t, body, "videos")
	})
}

func TestInfluencerSeedance25PayloadPassesAPIMartManagedVideoProfile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	withTieredBillingConfig(t, map[string]string{"seedance-2-5": "tiered_expr"}, map[string]string{
		"seedance-2-5": `tier("duration", u("seconds") * 0.8)`,
	})
	oldGroups := ratio_setting.GroupRatio2JSONString()
	oldCapabilities := modelcontracts.ActiveVideoCapabilities()
	t.Cleanup(func() {
		modelcontracts.SetVideoCapabilities(oldCapabilities)
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"seedance-2-5-720p-plus":0.266544}`))
	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":1,"channel_type":%d,"profile":"apimart_video","request_model":"seedance-2-5","upstream_model":"seedance-2-5","base_url":"https://api.apimart.ai","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images"},{"slot":"reference_videos"}],"parameters":[{"name":"duration"},{"name":"resolution","fixed":"720p"},{"name":"aspect_ratio"}]}]}]}}`, constant.ChannelTypeApiMart)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)

	runCheck := func(t *testing.T, out map[string]any, expectVideo bool) {
		t.Helper()
		taskReq := influencerMotionTaskRequestBody(out)
		raw, err := common.Marshal(taskReq)
		require.NoError(t, err)
		bodyStorage, err := common.CreateBodyStorage(raw)
		require.NoError(t, err)
		t.Cleanup(func() { _ = bodyStorage.Close() })

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", bytes.NewReader(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set(common.KeyBodyStorage, bodyStorage)
		service.GetChannelConstraints(c).AddFilter(dto.ChannelFilter{
			Kind: dto.FilterVideoCapability,
			VideoRequest: &modelcontracts.VideoRequest{
				Protocol:  modelcontracts.VideoProtocolGenerations,
				Operation: "video_multi_ref",
			},
		})

		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5",
			TokenGroup:      "seedance-2-5-720p-plus",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "seedance-2-5"},
		}
		adaptor := &apimart.TaskAdaptor{}
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info), "apimart_video managed profile must accept controller payload")
		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		builtRaw, err := io.ReadAll(reader)
		require.NoError(t, err)
		var providerBody map[string]any
		require.NoError(t, common.Unmarshal(builtRaw, &providerBody))
		assert.Equal(t, []any{motionTestImage}, providerBody["image_urls"])
		assert.EqualValues(t, 5, providerBody["duration"])
		assert.Equal(t, "720p", providerBody["resolution"])
		assert.Equal(t, "9:16", providerBody["size"])
		assert.NotContains(t, providerBody, "aspect_ratio")
		assert.NotContains(t, providerBody, "seconds")
		assert.NotContains(t, providerBody, "images")
		assert.NotContains(t, providerBody, "operation")
		if expectVideo {
			assert.Equal(t, []any{motionTestFrozenVideo}, providerBody["video_urls"])
			assert.Equal(t, "reference", providerBody["omni_reference_task_type"])
		} else {
			assert.NotContains(t, providerBody, "video_urls")
			assert.NotContains(t, providerBody, "omni_reference_task_type")
		}
	}

	for _, mode := range []string{"motion", "replace"} {
		t.Run(mode, func(t *testing.T) {
			req := validMotionRequest()
			req["mode"] = mode
			recorder, probe := runMotionPrepare(t, req)
			require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
			require.True(t, probe.reached)
			runCheck(t, probe.body, true)
		})
	}

	t.Run("recreate", func(t *testing.T) {
		const validPrompt = "Reference image 1 shows the hero product cleanly. The frame stays free of captions, lettering, logos and watermarks."
		out, _, _, reason := influencerRecreateGenerationOut(influencerMotionRequest{DurationSec: 5}, "720p", validPrompt, []string{motionTestImage}, nil)
		require.Empty(t, reason)
		runCheck(t, out, false)
	})
}
