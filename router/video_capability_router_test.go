package router

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVideoCapabilityRoutesSelectAndRetryCompatibleChannels(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	images := videoCapabilityReferenceImages(t, 10)

	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("channel-cache=%t", cached), func(t *testing.T) {
			common.MemoryCacheEnabled = cached
			model.InitChannelCache()

			t.Run("catalog publishes each verified reference limit", func(t *testing.T) {
				view := h.musePricing(t)
				for group, expected := range map[string][]int{"default": {2, 10}, "narrow": {2}} {
					var limits []int
					for _, variant := range view.Groups[group] {
						if variant.ID != "video_multi_ref" {
							continue
						}
						durationIndex := slices.IndexFunc(variant.Parameters, func(parameter modelcontracts.Parameter) bool {
							return parameter.Name == "duration"
						})
						require.NotEqual(t, -1, durationIndex)
						assert.EqualValues(t, 5, variant.Parameters[durationIndex].Default)
						if group == "narrow" {
							assert.Equal(t, "image_reference", variant.ModeKind)
						}
						for _, input := range variant.Inputs {
							switch input.Slot {
							case "reference_images":
								if variant.ModeKind == "image_reference" {
									assert.Equal(t, "first_frame", input.FirstItemRole)
								} else {
									assert.Equal(t, "multimodal_reference", variant.ModeKind)
									assert.Empty(t, input.FirstItemRole)
								}
								require.NotNil(t, input.Max)
								limits = append(limits, *input.Max)
							case "reference_videos", "reference_audios":
								assert.Equal(t, "multimodal_reference", variant.ModeKind)
								require.NotNil(t, input.Max)
								assert.Equal(t, 10, *input.Max)
							}
						}
					}
					assert.ElementsMatch(t, expected, limits, group)
				}
			})

			t.Run("unconfigured model omits the effective view", func(t *testing.T) {
				request := httptest.NewRequest(http.MethodGet, "/api/model_contract/wan-3.0", nil)
				request.Header.Set("Authorization", "Bearer "+h.browserToken)
				response := httptest.NewRecorder()
				h.engine.ServeHTTP(response, request)
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				var result struct {
					Data map[string]any `json:"data"`
				}
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				assert.Contains(t, result.Data, "contract")
				assert.NotContains(t, result.Data, "effective_video")
			})

			for _, entry := range []struct{ path, imageField string }{
				{"/v1/videos", "images"},
				{"/v1/video/generations", "image_urls"},
				{"/pg/video/generations", "image_urls"},
			} {
				t.Run(entry.path, func(t *testing.T) {
					ordered := slices.Clone(images)
					if entry.imageField == "image_urls" {
						slices.Reverse(ordered)
					}
					before := h.attemptCount()
					response := h.submit(t, entry.path, "", map[string]any{
						"model": "muse-video", "operation": "video_multi_ref", "prompt": "Animate the ordered images",
						"aspect_ratio": "16:9", entry.imageField: ordered,
					})
					require.Equal(t, http.StatusOK, response.Code, response.Body.String())
					attempts := h.attemptsFrom(before)
					require.Len(t, attempts, 2, "the incompatible channel must receive zero requests")
					for index, key := range []string{"muse-primary", "muse-backup"} {
						assert.Equal(t, key, attempts[index].key)
						assert.Equal(t, "/v1/videos", attempts[index].path)
						body := attempts[index].body
						assert.Equal(t, "muse-video", body["model"])
						assert.EqualValues(t, 5, body["duration"])
						wireImages, ok := body["images"].([]any)
						require.True(t, ok)
						require.Len(t, wireImages, len(ordered))
						for imageIndex, expected := range ordered {
							assert.Equal(t, expected, wireImages[imageIndex], "image at position %d", imageIndex)
						}
						assert.NotContains(t, body, "image")
						assert.NotContains(t, body, "image_urls")
						assert.NotContains(t, body, "operation")
					}
					task := h.latestTask(t)
					assert.Equal(t, h.channels["muse-backup"], task.ChannelId)
					assert.Equal(t, "video_multi_ref", task.Action)
					assert.Equal(t, "default", task.Group)
				})
			}

			t.Run("multimodal video audio and image references skip narrow group and normalize slots", func(t *testing.T) {
				const (
					mp4DataURL = "data:video/mp4;base64,AAAAGGZ0eXBtcDQyAAAAAG1wNDJpc29t"
					mp3DataURL = "data:audio/mpeg;base64,SUQzBAAAAAAAAA=="
				)
				before := h.attemptCount()
				response := h.submit(t, "/v1/videos", "", map[string]any{
					"model":        "muse-video",
					"prompt":       "Combine subject image with reference motion video and soundtrack",
					"aspect_ratio": "9:16",
					"images":       []string{images[0]},
					"videos":       []string{mp4DataURL},
					"audios":       []string{mp3DataURL},
				})
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				attempts := h.attemptsFrom(before)
				require.Len(t, attempts, 2, "the image-only narrow channel must receive zero requests")
				for _, key := range []string{"muse-primary", "muse-backup"} {
					idx := 0
					if key == "muse-backup" {
						idx = 1
					}
					assert.Equal(t, key, attempts[idx].key)
					assert.Equal(t, "/v1/videos", attempts[idx].path)
					assert.Equal(t, []any{images[0]}, attempts[idx].body["images"])
					assert.Equal(t, []any{mp4DataURL}, attempts[idx].body["videos"])
					assert.Equal(t, []any{mp3DataURL}, attempts[idx].body["audios"])
					assert.NotContains(t, attempts[idx].body, "operation")
				}
				assert.Equal(t, "video_multi_ref", h.latestTask(t).Action)
				for _, rejected := range []map[string]any{
					{"model": "muse-video@narrow", "prompt": "Video reference on narrow image-only channel", "videos": []string{mp4DataURL}},
					{"model": "muse-video@narrow", "prompt": "Audio reference on narrow image-only channel", "audios": []string{mp3DataURL}},
				} {
					h.requireMismatch(t, "/v1/videos", "", rejected)
				}
			})

			t.Run("changed upstream requires a new verified binding", func(t *testing.T) {
				channel := model.Channel{Id: h.channels["muse-primary"]}
				require.NoError(t, model.DB.Model(&channel).UpdateColumn("base_url", h.upstreamURL+"/repointed").Error)
				model.InitChannelCache()
				t.Cleanup(func() {
					assert.NoError(t, model.DB.Model(&channel).UpdateColumn("base_url", h.upstreamURL).Error)
					model.InitChannelCache()
				})
				before := h.attemptCount()
				response := h.submit(t, "/v1/videos", "", map[string]any{
					"model": "muse-video", "prompt": "Animate the ordered images", "images": images,
				})
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				attempts := h.attemptsFrom(before)
				require.Len(t, attempts, 1)
				assert.Equal(t, "muse-backup", attempts[0].key)
			})

			t.Run("single first frame uses the same highest-priority channel", func(t *testing.T) {
				before := h.attemptCount()
				response := h.submit(t, "/v1/videos", "", map[string]any{
					"model": "muse-video", "prompt": "Animate the first frame", "input_reference": images[0],
				})
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				attempts := h.attemptsFrom(before)
				require.Len(t, attempts, 1)
				assert.Equal(t, "muse-narrow", attempts[0].key)
				assert.Equal(t, images[0], attempts[0].body["image"])
				assert.NotContains(t, attempts[0].body, "images")
				assert.Equal(t, "first_frame", h.latestTask(t).Action)
			})

			t.Run("auto skips an incompatible group within the token pool", func(t *testing.T) {
				before := h.attemptCount()
				response := h.submit(t, "/v1/videos", "auto", map[string]any{
					"model": "muse-video", "prompt": "Animate the ordered images", "images": images,
				})
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				attempts := h.attemptsFrom(before)
				require.Len(t, attempts, 2)
				assert.Equal(t, "muse-primary", attempts[0].key)
				assert.Equal(t, "muse-backup", attempts[1].key)
				assert.Equal(t, "default", h.latestTask(t).Group)
			})

			t.Run("auto exhaustion preserves the last upstream rate limit", func(t *testing.T) {
				before := h.musePricing(t)
				t.Cleanup(func() {
					for _, key := range []string{"muse-primary", "muse-backup"} {
						channel, err := model.GetChannelById(h.channels[key], true)
						require.NoError(t, err)
						if channel.Status != common.ChannelStatusEnabled {
							assert.True(t, model.UpdateChannelStatus(channel.Id, "", common.ChannelStatusEnabled, "fixture restored"))
						}
					}
					model.InitChannelCache()
				})
				require.True(t, model.UpdateChannelStatus(h.channels["muse-backup"], "", common.ChannelStatusManuallyDisabled, "fixture backup disabled"))
				const path, token = "/v1/videos", "auto"
				balances, err := h.readBalances(path, token)
				require.NoError(t, err)
				// A failed submission refunds asynchronously. Wait for both refunds before the next subtest reads this wallet.
				t.Cleanup(func() {
					require.EventuallyWithT(t, func(c *assert.CollectT) {
						after, err := h.readBalances(path, token)
						if assert.NoError(c, err) {
							assert.Equal(c, balances, after)
						}
					}, time.Second, 5*time.Millisecond, "failed submission must restore the wallet and token balances")
				})
				start := h.attemptCount()
				response := h.submit(t, path, token, map[string]any{
					"model": "muse-video", "prompt": pauseMusePrimaryPrompt, "images": images,
				})
				require.Equal(t, http.StatusTooManyRequests, response.Code, response.Body.String())
				attempts := h.attemptsFrom(start)
				require.Len(t, attempts, 1)
				assert.Equal(t, "muse-primary", attempts[0].key)
				after := h.musePricing(t)
				assert.NotEqual(t, before.Version, after.Version)
				assert.Equal(t, after.Groups["narrow"], after.Groups["default"])
			})

			for _, selection := range []struct{ name, model, token string }{
				{"explicit group", "muse-video@narrow", ""},
				{"token auto pool", "muse-video", "restricted"},
				{"admin channel pin", "muse-video", "pin"},
			} {
				t.Run(selection.name+" rejects before submission", func(t *testing.T) {
					h.requireMismatch(t, "/v1/videos", selection.token, map[string]any{
						"model": selection.model, "prompt": "Animate all references", "images": images,
					})
				})
			}

			t.Run("Seedance variants preserve frame and reference roles", func(t *testing.T) {
				for _, path := range []string{"/v1/video/generations", "/pg/video/generations"} {
					firstLastFrames := []map[string]any{
						{"role": "first_frame", "url": "https://media.example/first.png"},
						{"role": "last_frame", "url": "https://media.example/last.png"},
					}
					referenceImages := []string{"https://media.example/reference.png"}
					referenceVideos := []string{"https://media.example/source.mp4"}
					for _, tc := range []struct {
						mode, taskType, resolution string
						duration                   int
						media                      map[string]any
						want                       map[string]any
					}{
						{
							mode: "first_last_frame", resolution: "720p", duration: 5,
							media: map[string]any{"image_with_roles": firstLastFrames},
							want:  map[string]any{"image_with_roles": []any{firstLastFrames[0], firstLastFrames[1]}},
						},
						{
							mode: "video_multi_ref", taskType: "reference", resolution: "480p", duration: 5,
							media: map[string]any{"images": referenceImages, "video_urls": referenceVideos},
							want:  map[string]any{"image_urls": []any{referenceImages[0]}, "video_urls": []any{referenceVideos[0]}},
						},
					} {
						t.Run(path+"/"+tc.mode, func(t *testing.T) {
							before := h.attemptCount()
							request := tc.media
							request["model"] = "seedance-2-5"
							request["prompt"] = "Make a video"
							request["operation"] = tc.mode
							request["resolution"] = tc.resolution
							request["seconds"] = tc.duration
							response := h.submit(t, path, "", request)
							require.Equal(t, http.StatusOK, response.Code, response.Body.String())
							attempts := h.attemptsFrom(before)
							require.Len(t, attempts, 1)
							assert.Equal(t, "seedance", attempts[0].key)
							assert.Equal(t, "/v1/videos/generations", attempts[0].path)
							body := attempts[0].body
							assert.Equal(t, "seedance-2.5", body["model"])
							assert.Equal(t, tc.resolution, body["resolution"])
							assert.EqualValues(t, tc.duration, body["duration"])
							assert.NotContains(t, body, "operation")
							assert.NotContains(t, body, "seconds")
							if tc.taskType != "" {
								assert.Equal(t, tc.taskType, body["omni_reference_task_type"])
							}
							for field, value := range tc.want {
								assert.Equal(t, value, body[field])
							}
						})
					}

					t.Run(path+"/reject a combination across variants", func(t *testing.T) {
						h.requireMismatch(t, path, "", map[string]any{
							"model": "seedance-2-5", "operation": "video_multi_ref", "prompt": "Make a video", "duration": 5,
							"resolution": "720p", "omni_reference_task_type": "reference", "image_urls": referenceImages, "video_urls": referenceVideos,
						})
					})
				}
			})

			t.Run("plugin override cannot inherit verified capabilities", func(t *testing.T) {
				before := h.musePricing(t)
				source, err := builtinplugins.Source("sora")
				require.NoError(t, err)
				_, err = jsplugin.DefaultRegistry.Register(source, jsplugin.Options{Key: "sora"})
				require.NoError(t, err)
				t.Cleanup(func() { assert.NoError(t, jsplugin.DefaultRegistry.Unregister("sora")) })
				start := h.attemptCount()
				response := h.submit(t, "/v1/videos", "", map[string]any{
					"model": "muse-video", "prompt": "Animate the ordered images", "images": images,
				})
				require.Equal(t, http.StatusServiceUnavailable, response.Code, response.Body.String())
				assert.Equal(t, start, h.attemptCount())
				after := h.musePricing(t)
				assert.NotEqual(t, before.Version, after.Version)
				assert.Equal(t, []modelcontracts.Operation{}, after.Groups["default"])
				assert.Equal(t, []modelcontracts.Operation{}, after.Groups["narrow"])
			})
		})
	}
}

const pauseMusePrimaryPrompt = "Pause the only compatible upstream"

const (
	syntheticGroupedVideoModel = "example-group-video"
	syntheticMixedVideoModel   = "example-mixed-video"
	syntheticVideoBytes        = "synthetic video artifact"
)

func TestRegisteredVideoProtocolCatalogAndRoutes(t *testing.T) {
	// Loading a spec directory is a startup-only operation that cannot be
	// restored through the public API. Keep the synthetic spec process-local.
	const childEnv = "OMNIMUX_TEST_GROUPED_VIDEO_CHILD"
	if os.Getenv(childEnv) != "1" {
		command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRegisteredVideoProtocolCatalogAndRoutes$")
		command.Env = append(os.Environ(), childEnv+"=1")
		output, err := command.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	h := newVideoCapabilityRouteHarness(t)
	t.Run("native", func(t *testing.T) { assertNativeGroupedVideoRoutes(t, h) })
	t.Run("mixed", func(t *testing.T) { assertMixedGroupedVideoRoutes(t, h) })
}

func TestFiveVideoGroups(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	// The shared harness also seeds default-group channels for other tests.
	// Isolate this catalog so its only memberships are the five fixtures below.
	require.NoError(t, model.DB.Where("model IN ?", []string{"muse-video", "seedance-2-5"}).Delete(&model.Ability{}).Error)
	bin := os.Getenv("OMNIMUX_TEST_GATEWAY_BINARY")
	rulesPath, err := filepath.Abs(filepath.Join("testdata", "issue-74", "five-group-rules.json"))
	require.NoError(t, err)
	raw, err := os.ReadFile(rulesPath)
	require.NoError(t, err)
	raw = bytes.ReplaceAll(raw, []byte("http://127.0.0.1:3211"), []byte(h.upstreamURL))

	const openAIPath, nativePath = "/v1/videos", "/v1/video/generations"
	groups := []struct {
		id, channelType                         int
		group, model, mapped, resolution, ratio string
		multiplier                              float64
		quota                                   int
	}{
		{1001, constant.ChannelTypeOpenAI, "pool", "muse-video", "muse-video", "", "16:9", 0.5, 2500},
		{1002, constant.ChannelTypeOpenAI, "seedance-2-5-480p", "seedance-2-5", "fixture-video-image-480p", "480p", "9:16", 0.25, 37500},
		{1003, constant.ChannelTypeOpenAI, "seedance-2-5-720p", "seedance-2-5", "fixture-video-720p", "720p", "9:16", 0.125, 18750},
		{1004, constant.ChannelTypeApiMart, "seedance-2-5-480p-pro", "seedance-2-5", "fixture-seedance-2.5-pro", "480p", "9:16", 0.75, 15000},
		{1005, constant.ChannelTypeApiMart, "seedance-2-5-720p-pro", "seedance-2-5", "fixture-seedance-2.5-pro", "720p", "16:9", 1.5, 30000},
	}
	pricing := map[string]float64{"default": 1, "fixture-hidden": 1}
	usable := map[string]string{"default": "Default"}
	for _, group := range groups {
		pricing[group.group] = group.multiplier
		usable[group.group] = group.group
		mapping, err := common.Marshal(map[string]string{group.model: group.mapped})
		require.NoError(t, err)
		channel := model.Channel{
			Id: group.id, Type: group.channelType, Key: group.group, Name: group.group,
			Models: group.model, Group: group.group, BaseURL: &h.upstreamURL, Status: common.ChannelStatusEnabled,
			Priority: common.GetPointer(int64(10)), AutoBan: common.GetPointer(0), ModelMapping: common.GetPointer(string(mapping)),
		}
		if group.id == 1002 {
			channel.Group += ",fixture-hidden"
		}
		require.NoError(t, model.DB.Create(&channel).Error)
		require.NoError(t, channel.AddAbilities(nil))
	}

	// One extra physical channel in the same group forces a same-group retry.
	// Its variants deduplicate to the same public rule as the fallback channel.
	retryID := h.addSyntheticChannel(t, "fixture-economy-retry", "seedance-2-5", groups[1].group, groups[1].mapped, 1, 30)
	var ruleDocument struct {
		Models map[string][]common.RawMessage `json:"models"`
	}
	require.NoError(t, common.Unmarshal(raw, &ruleDocument))
	seedance := ruleDocument.Models["seedance-2-5"]
	retryRule := bytes.Replace(seedance[0], []byte(`"channel_id": 1002`), []byte(fmt.Sprintf(`"channel_id": %d`, retryID)), 1)
	require.NotEqual(t, seedance[0], common.RawMessage(retryRule))
	ruleDocument.Models["seedance-2-5"] = append(seedance, retryRule)
	raw, err = common.Marshal(ruleDocument)
	require.NoError(t, err)
	rules, err := modelcontracts.ReadVideoCapabilities(bytes.NewReader(raw))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InvalidatePricingCache()

	fetch := system_setting.GetFetchSetting()
	previousFetch := *fetch
	t.Cleanup(func() { *fetch = previousFetch })
	fetch.AllowPrivateIp = true
	mockURL, err := url.Parse(h.upstreamURL)
	require.NoError(t, err)
	fetch.AllowedPorts = []string{mockURL.Port()}
	groupRatios, err := common.Marshal(pricing)
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(groupRatios)))
	usableGroups, err := common.Marshal(usable)
	require.NoError(t, err)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(string(usableGroups)))
	if bin != "" {
		file := filepath.Join(t.TempDir(), "rules.json")
		require.NoError(t, os.WriteFile(file, raw, 0o600))
		allowedPorts, err := common.Marshal(fetch.AllowedPorts)
		require.NoError(t, err)
		modesJSON, err := common.Marshal(billing_setting.GetBillingModeCopy())
		require.NoError(t, err)
		exprsJSON, err := common.Marshal(billing_setting.GetBillingExprCopy())
		require.NoError(t, err)
		for key, value := range map[string]string{
			"GroupRatio": string(groupRatios), "UserUsableGroups": string(usableGroups),
			"billing_setting.billing_mode": string(modesJSON),
			"billing_setting.billing_expr": string(exprsJSON), "RetryTimes": "1",
			"fetch_setting.allow_private_ip": "true", "fetch_setting.allowed_ports": string(allowedPorts),
			// The fixture exercises routing independently of the test host's load.
			"performance_setting.monitor_enabled": "false",
		} {
			require.NoError(t, model.DB.Create(&model.Option{Key: key, Value: value}).Error)
		}
		h.gateway = startFiveGroupGateway(t, bin, file)
	}

	var pricingRows []map[string]any
	catalog := make(map[string]any, 3)
	for _, name := range []string{"muse-video", "seedance-2-5"} {
		pricingResponse, contractResponse := h.syntheticCatalogResponses(t, name)
		row := pricingResponse["data"].([]map[string]any)[0]
		pricingRows = append(pricingRows, row)
		pricingResponse["data"] = pricingRows
		catalog["/api/pricing"] = pricingResponse
		catalog["/api/model_contract/"+name] = contractResponse
		data := contractResponse["data"].(map[string]any)
		view := data["effective_video"].(map[string]any)
		assert.Equal(t, view, row["effective_video"])
		assert.NotEmpty(t, view["version"])
		published := view["groups"].(map[string]any)
		assert.NotContains(t, published, "fixture-hidden")
		assert.NotContains(t, row["enable_groups"], "fixture-hidden")
		assert.NotContains(t, row["group_order"], "fixture-hidden")
		var wantGroups []string
		for _, group := range groups {
			if group.model != name {
				continue
			}
			wantGroups = append(wantGroups, group.group)
			variants := published[group.group].([]any)
			if name == "muse-video" {
				assert.Len(t, variants, 3)
				assert.Equal(t, "openai_video", data["contract"].(map[string]any)["gateway_protocol"])
				continue
			}
			require.Len(t, variants, 1)
			variant := variants[0].(map[string]any)
			assert.Equal(t, group.resolution, videoFixtureParameter(variant, "resolution")["fixed"])
			assert.Equal(t, group.ratio, videoFixtureParameter(variant, "aspect_ratio")["fixed"])
			if group.channelType == constant.ChannelTypeApiMart {
				assert.Equal(t, "video_generations", variant["gateway_protocol"])
				assert.Equal(t, "text_to_video", variant["id"])
				assert.EqualValues(t, 4, videoFixtureParameter(variant, "duration")["fixed"])
				assert.Len(t, variant["inputs"], 1)
				continue
			}
			assert.Equal(t, "openai_video", variant["gateway_protocol"])
			assert.Equal(t, "video_multi_ref", variant["id"])
			assert.Equal(t, "image_reference", variant["modeKind"])
			assert.EqualValues(t, 30, videoFixtureParameter(variant, "duration")["fixed"])
			resolution := videoFixtureParameter(variant, "resolution")
			assert.Equal(t, group.resolution, resolution["default"])
			assert.NotContains(t, resolution, "required")
			inputs := variant["inputs"].([]any)
			require.Len(t, inputs, 2)
			image := inputs[1].(map[string]any)
			assert.Equal(t, "reference_images", image["slot"])
			assert.EqualValues(t, 1, image["min"])
			assert.EqualValues(t, 1, image["max"])
			assert.NotContains(t, image, "firstItemRole")
			assert.NotContains(t, image, "allowedMimes")
			assert.NotContains(t, image, "maxSizeMb")
			assert.NotContains(t, variant["output"], "formats")
		}
		assert.ElementsMatch(t, wantGroups, slices.Collect(maps.Keys(published)))
		encoded, err := common.Marshal(view)
		require.NoError(t, err)
		for _, private := range []string{"fixture-video-", "fixture-seedance-", h.upstreamURL, "Synthetic", "1002"} {
			assert.NotContains(t, string(encoded), private)
		}
	}

	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}
	const imageURL = "https://media.example/reference.png"
	for _, group := range groups {
		t.Run(group.group, func(t *testing.T) {
			path, protocol, operation, duration := openAIPath, "", "text_to_video", 1
			if group.channelType == constant.ChannelTypeApiMart {
				path, duration = nativePath, 4
				if group.resolution == "480p" {
					protocol = "video_generations"
				}
			} else if group.model == "seedance-2-5" {
				operation, duration = "video_multi_ref", 30
			}
			body := map[string]any{
				"model": group.model + "@" + group.group, "prompt": "Animate the fixture", "operation": operation,
				"duration": duration, "aspect_ratio": group.ratio,
			}
			if group.resolution != "" && group.channelType == constant.ChannelTypeApiMart {
				body["resolution"] = group.resolution
			}
			if operation == "video_multi_ref" {
				body["images"] = []string{imageURL}
				if group.id == 1002 {
					// The legacy shared path has neither an operation nor a protocol
					// header. The explicit group determines its decoder and resolution.
					path = nativePath
					delete(body, "operation")
					delete(body, "duration")
					body["seconds"] = "30"
				}
			}
			start := h.attemptCount()
			before, err := h.readBalances(path, "")
			require.NoError(t, err)
			rejected := maps.Clone(body)
			rejected["duration"] = duration + 1
			if group.model == "muse-video" {
				rejected["images"] = []string{imageURL}
			}
			response := h.submitWithProtocol(t, path, "", protocol, rejected)
			require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			if operation == "video_multi_ref" {
				shorter := maps.Clone(body)
				delete(shorter, "seconds")
				shorter["duration"] = 4
				h.requireMismatch(t, path, "", shorter)
				for field, value := range map[string]any{
					"images": []string{imageURL, imageURL}, "image_urls": []string{imageURL},
					"image_with_roles": []map[string]string{{"role": "first_frame", "url": imageURL}},
					"resolution":       map[string]string{"480p": "720p", "720p": "480p"}[group.resolution],
					"size":             "16:9", "generate_audio": false,
				} {
					invalid := maps.Clone(body)
					invalid[field] = value
					response := h.submit(t, path, "", invalid)
					assert.Equal(t, http.StatusBadRequest, response.Code, "%s: %s", field, response.Body.String())
				}
			}
			if group.id == 1002 {
				unauthorized := maps.Clone(body)
				unauthorized["model"] = group.model + "@fixture-hidden"
				response := h.submit(t, path, "", unauthorized)
				assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
			}
			assert.Equal(t, start, h.attemptCount())
			uncharged, err := h.readBalances(path, "")
			require.NoError(t, err)
			assert.Equal(t, before, uncharged)

			response = h.submitWithProtocol(t, path, "", protocol, body)
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			attempts := h.attemptsFrom(start)
			keys := []string{group.group}
			if group.id == 1002 {
				keys = append([]string{"fixture-economy-retry"}, keys...)
			}
			require.Len(t, attempts, len(keys))
			for i, attempt := range attempts {
				assert.Equal(t, keys[i], attempt.key)
				assert.Equal(t, group.mapped, attempt.body["model"])
				assert.NotContains(t, attempt.body, "operation")
				if operation == "video_multi_ref" {
					assert.Equal(t, openAIPath, attempt.path)
					assert.Equal(t, []any{imageURL}, attempt.body["images"])
					assert.Equal(t, group.resolution, attempt.body["resolution"])
					assert.Equal(t, group.ratio, attempt.body["aspect_ratio"])
					assert.EqualValues(t, duration, attempt.body["seconds"])
					assert.NotContains(t, attempt.body, "duration")
				} else {
					assert.EqualValues(t, duration, attempt.body["duration"])
					assert.NotContains(t, attempt.body, "images")
					if group.channelType == constant.ChannelTypeApiMart {
						assert.Equal(t, openAIPath+"/generations", attempt.path)
						assert.Equal(t, group.resolution, attempt.body["resolution"])
						assert.Equal(t, group.ratio, attempt.body["size"])
					}
				}
			}
			task := h.latestTask(t)
			assert.Equal(t, group.id, task.ChannelId)
			assert.Equal(t, group.group, task.Group)
			if group.channelType != constant.ChannelTypeApiMart {
				assert.Equal(t, operation, task.Action)
			}
			assert.Equal(t, group.quota, task.Quota)
			require.NotNil(t, task.PrivateData.BillingContext)
			assert.Equal(t, group.multiplier, task.PrivateData.BillingContext.GroupRatio)
			require.NotNil(t, task.PrivateData.BillingContext.TieredSnapshot)
			assert.EqualValues(t, duration, task.PrivateData.BillingContext.TieredSnapshot.UsageFacts["seconds"])

			upstreamID := task.GetUpstreamTaskID()
			pollStart := h.attemptCount()
			require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform, map[int][]string{task.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: &task}))
			polls := h.attemptsFrom(pollStart)
			require.Len(t, polls, 1)
			assert.Equal(t, group.group, polls[0].key)
			queryPath := openAIPath
			upstreamQuery := openAIPath
			if group.channelType == constant.ChannelTypeApiMart {
				queryPath = nativePath
				upstreamQuery = "/v1/tasks"
			}
			assert.Equal(t, upstreamQuery+"/"+upstreamID, polls[0].path)
			query := h.get(t, queryPath+"/"+task.TaskID, h.tokens[""].bearer)
			require.Equal(t, http.StatusOK, query.Code, query.Body.String())
			if queryPath == nativePath {
				var result dto.TaskResponse[dto.TaskDto]
				require.NoError(t, common.Unmarshal(query.Body.Bytes(), &result))
				assert.True(t, result.IsSuccess())
				assert.Equal(t, task.TaskID, result.Data.TaskID)
				assert.Equal(t, string(model.TaskStatusSuccess), result.Data.Status)
			} else {
				var result kitdto.OpenAIVideo
				require.NoError(t, common.Unmarshal(query.Body.Bytes(), &result))
				assert.Equal(t, task.TaskID, result.ID)
				assert.Equal(t, kitdto.VideoStatusCompleted, result.Status)
				assert.Equal(t, group.model, result.Model)
			}
			settledQuota := group.quota
			if group.id == 1002 {
				// The fixture upstream reports 28 seconds on completion vs 30s pre-charge.
				settledQuota = 35000
			}
			assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), h.latestTask(t).Status)
			clip := h.get(t, openAIPath+"/"+task.TaskID+"/content", h.tokens[""].bearer)
			require.Equal(t, http.StatusOK, clip.Code, clip.Body.String())
			assert.Equal(t, "video/mp4", clip.Header().Get("Content-Type"))
			assert.Equal(t, syntheticVideoBytes, clip.Body.String())
			settled, err := h.readBalances(path, "")
			require.NoError(t, err)
			assert.Equal(t, settledQuota, before.wallet-settled.wallet)
			assert.Equal(t, settledQuota, before.tokenRemaining-settled.tokenRemaining)
			assert.Equal(t, settledQuota, settled.tokenUsed-before.tokenUsed)
		})
	}
	if h.gateway == "" {
		t.Run("economy expression reserves and settles reported usage", func(t *testing.T) {
			h.assertEconomyExpressionSettlement(t, nativePath, groups[1].group, imageURL)
		})
		t.Run("economy group with two resolutions requires an explicit choice", func(t *testing.T) {
			h.assertEconomyGroupResolutionRequired(t, nativePath, groups[1].group, groups[2].group, groups[2].id, imageURL)
		})
	}
	if path := os.Getenv("OMNIMUX_TEST_FIVE_GROUP_CATALOG"); path != "" && !t.Failed() {
		raw, err := common.Marshal(catalog)
		require.NoError(t, err)
		formatted, err := common.IndentJson(raw)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, append(formatted, '\n'), 0o600))
	}
}

func (h *videoCapabilityRouteHarness) assertEconomyExpressionSettlement(t *testing.T, path, group, imageURL string) {
	t.Helper()
	const expression = `u("size") == "720x1280" ? tier("reported_size", u("seconds") * 0.002) : tier("duration", u("seconds") * 0.001)`
	previous, err := common.Marshal(billing_setting.GetPluginBillingExprCopy())
	require.NoError(t, err)
	loadExpression := func(raw []byte) {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: string(raw)}))
	}
	t.Cleanup(func() { loadExpression(previous) })
	configured, err := common.Marshal(map[string]string{billing_setting.PluginBillingExprKey("sora", "seedance-2-5"): expression})
	require.NoError(t, err)
	loadExpression(configured)

	before, err := h.readBalances(path, "")
	require.NoError(t, err)
	response := h.submit(t, path, "", map[string]any{
		"model": "seedance-2-5@" + group, "prompt": "Animate the fixture", "duration": 30, "aspect_ratio": "9:16", "images": []string{imageURL},
	})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	task := h.latestTask(t)
	require.NotNil(t, task.PrivateData.BillingContext)
	snapshot := task.PrivateData.BillingContext.TieredSnapshot
	require.NotNil(t, snapshot)
	assert.True(t, snapshot.TaskUsageBilling)
	assert.Equal(t, expression, snapshot.ExprString)
	assert.Equal(t, map[string]any{"seconds": float64(30), "resolution": "480p"}, snapshot.UsageFacts)
	// The fixture group ratio is 0.25. Submission reserves 30 seconds at the
	// duration tier. The mock reports 28 seconds on completion without a size.
	const reservedQuota, settledQuota = 3750, 3500
	assert.Equal(t, reservedQuota, snapshot.EstimatedQuotaAfterGroup)
	assert.Equal(t, reservedQuota, task.Quota)
	reserved, err := h.readBalances(path, "")
	require.NoError(t, err)
	assert.Equal(t, reservedQuota, before.wallet-reserved.wallet)
	assert.Equal(t, reservedQuota, before.tokenRemaining-reserved.tokenRemaining)

	// Poll from the persisted task after the capability file has been withdrawn.
	rules := modelcontracts.SetVideoCapabilities(nil)
	t.Cleanup(func() { modelcontracts.SetVideoCapabilities(rules) })
	upstreamID := task.GetUpstreamTaskID()
	require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform, map[int][]string{task.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: &task}))
	completed := h.latestTask(t)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), completed.Status)
	assert.Equal(t, settledQuota, completed.Quota)
	settled, err := h.readBalances(path, "")
	require.NoError(t, err)
	assert.Equal(t, settledQuota, before.wallet-settled.wallet)
	assert.Equal(t, settledQuota, before.tokenRemaining-settled.tokenRemaining)
	assert.Equal(t, settledQuota, settled.tokenUsed-before.tokenUsed)
}

func (h *videoCapabilityRouteHarness) assertEconomyGroupResolutionRequired(t *testing.T, path, mixedGroup, singleGroup string, secondChannelID int, imageURL string) {
	t.Helper()
	var channel model.Channel
	require.NoError(t, model.DB.First(&channel, secondChannelID).Error)
	channel.Group += "," + mixedGroup
	require.NoError(t, channel.AddAbilities(nil))
	model.InvalidatePricingCache()

	pricing, contract := h.syntheticCatalogResponses(t, "seedance-2-5")
	view := contract["data"].(map[string]any)["effective_video"].(map[string]any)
	assert.Equal(t, view, pricing["data"].([]map[string]any)[0]["effective_video"])
	groups := view["groups"].(map[string]any)
	variants := groups[mixedGroup].([]any)
	require.Len(t, variants, 2)
	var observed []any
	for _, value := range variants {
		resolution := videoFixtureParameter(value.(map[string]any), "resolution")
		observed = append(observed, resolution["fixed"])
		assert.Equal(t, true, resolution["required"])
		assert.NotContains(t, resolution, "default")
	}
	assert.ElementsMatch(t, []string{"480p", "720p"}, observed)
	remaining := groups[singleGroup].([]any)
	require.Len(t, remaining, 1)
	resolution := videoFixtureParameter(remaining[0].(map[string]any), "resolution")
	assert.Equal(t, "720p", resolution["default"])
	assert.NotContains(t, resolution, "required")

	body := map[string]any{
		"model": "seedance-2-5@" + mixedGroup, "prompt": "Animate the fixture", "duration": 30, "aspect_ratio": "9:16", "images": []string{imageURL},
	}
	start := h.attemptCount()
	before, err := h.readBalances(path, "")
	require.NoError(t, err)
	rejected := h.submit(t, path, "", body)
	require.Equal(t, http.StatusBadRequest, rejected.Code, rejected.Body.String())
	assert.Equal(t, start, h.attemptCount())
	uncharged, err := h.readBalances(path, "")
	require.NoError(t, err)
	assert.Equal(t, before, uncharged)
	body["resolution"] = "720p"
	accepted := h.submit(t, path, "", body)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	attempts := h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, singleGroup, attempts[0].key)
	assert.Equal(t, "720p", attempts[0].body["resolution"])
	task := h.latestTask(t)
	assert.Equal(t, secondChannelID, task.ChannelId)
	assert.Equal(t, mixedGroup, task.Group)
}

func startFiveGroupGateway(t *testing.T, binary, rules string) string {
	t.Helper()
	binary, err := filepath.Abs(binary)
	require.NoError(t, err)
	dir := t.TempDir()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	require.NoError(t, listener.Close())
	log, err := os.Create(filepath.Join(dir, "gateway.log"))
	require.NoError(t, err)
	defer log.Close()
	cmd := exec.Command(binary, "-log-dir", dir)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir, "LISTEN_HOST=127.0.0.1", "PORT=" + port,
		"SQLITE_PATH=" + common.SQLitePath, "SESSION_SECRET=" + common.SessionSecret,
		"OMNIMUX_VIDEO_CAPABILITIES_FILE=" + rules, "UPDATE_TASK=false", "SHUTDOWN_TIMEOUT_SECONDS=2",
	}
	cmd.Stdout, cmd.Stderr = log, log
	require.NoError(t, cmd.Start())
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	t.Cleanup(func() {
		signalErr := cmd.Process.Signal(syscall.SIGTERM)
		select {
		case err := <-finished:
			if signalErr != nil {
				t.Errorf("could not send SIGTERM to local gateway: %v (wait: %v)", signalErr, err)
				break
			}
			// The HTTP listener can serve requests before the signal handler is installed.
			if exitErr, ok := err.(*exec.ExitError); ok {
				if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGTERM {
					break
				}
			}
			assert.NoError(t, err, "wait for local gateway shutdown")
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-finished
			t.Error("local gateway did not shut down")
		}
		if t.Failed() {
			output, err := os.ReadFile(log.Name())
			if err == nil {
				t.Logf("local gateway log:\n%s", output)
			}
		}
	})
	address := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: time.Second}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		resp, err := client.Get(address + "/api/status")
		if assert.NoError(c, err) {
			resp.Body.Close()
			assert.Equal(c, http.StatusOK, resp.StatusCode)
		}
	}, 15*time.Second, 50*time.Millisecond)
	return address
}

func videoFixtureParameter(variant map[string]any, name string) map[string]any {
	for _, value := range variant["parameters"].([]any) {
		parameter := value.(map[string]any)
		if parameter["name"] == name {
			return parameter
		}
	}
	return nil
}

func assertNativeGroupedVideoRoutes(t *testing.T, h *videoCapabilityRouteHarness) {
	t.Helper()
	specDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(specDir, syntheticGroupedVideoModel+".json"), []byte(`{
		"model_id":"example-group-video","family":"video","vendor":"Example","status":"partial",
		"gateway":{"profile":"apimart_video","request_model":"seedance-2-5","operations":["first_frame","video_multi_ref"],
			"mode_kinds":{"first_frame":"first_frame","video_multi_ref":"image_reference"}},
		"reference_images":{"min":1,"max":4,"formats":["image/png"]},
		"durations_seconds":{"min":4,"max":6},"resolutions":["480p","720p"],
		"aspect_ratios":["adaptive","16:9"],"output_formats":["mp4"]
	}`), 0o600))
	require.NoError(t, modelcontracts.ApplySpecDir(specDir))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video":"tiered_expr","seedance-2-5":"tiered_expr","example-group-video":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.01)","example-group-video":"tier(\"duration\", u(\"seconds\") * 0.001)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"narrow":1,"fixture-hidden":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","narrow":"Narrow","auto":"Automatic"}`))

	const firstFrame = `{"id":"first_frame"}`
	const multiRef = `{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":%d}],
		"parameters":[{"name":"duration"},{"name":"resolution","enum":[%q]}]}`
	twoReferences := fmt.Sprintf(multiRef, 2, "720p")
	fourReferences := fmt.Sprintf(multiRef, 4, "480p")
	var channelRules []common.RawMessage
	for _, item := range []struct {
		key, group, variants string
		priority             int64
	}{
		{"example-default", "default", firstFrame + "," + twoReferences + "," + fourReferences, 100},
		{"example-narrow-primary", "narrow", firstFrame + "," + twoReferences, 20},
		{"example-narrow-backup", "narrow", firstFrame + "," + twoReferences, 10},
		{"example-hidden", "fixture-hidden", firstFrame, 50},
	} {
		id := h.addSyntheticChannel(t, item.key, syntheticGroupedVideoModel, item.group, "example-upstream-video", constant.ChannelTypeApiMart, item.priority)
		channelRules = append(channelRules, common.RawMessage(fmt.Sprintf(`{
			"channel_id":%d,"channel_type":%d,"profile":"apimart_video","request_model":"seedance-2-5",
			"upstream_model":"example-upstream-video","base_url":%q,"evidence":"synthetic upstream",
			"operations":[%s]}`, id, constant.ChannelTypeApiMart, h.upstreamURL, item.variants)))
	}
	rawRules, err := common.Marshal(map[string]any{"models": map[string][]common.RawMessage{syntheticGroupedVideoModel: channelRules}})
	require.NoError(t, err)
	rules, err := modelcontracts.ReadVideoCapabilities(bytes.NewReader(rawRules))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	assertCatalog := func() {
		t.Helper()
		pricing, contract := h.syntheticCatalogResponses(t, syntheticGroupedVideoModel)
		data := contract["data"].(map[string]any)
		row := pricing["data"].([]map[string]any)[0]
		assert.Equal(t, "video_generations", data["contract"].(map[string]any)["gateway_protocol"])
		assert.Equal(t, data["effective_video"], row["effective_video"])
		groups := data["effective_video"].(map[string]any)["groups"].(map[string]any)
		require.Len(t, groups, 2)
		assert.NotContains(t, groups, "fixture-hidden")
		assert.NotContains(t, row["enable_groups"], "fixture-hidden")
		assert.NotContains(t, row["group_order"], "fixture-hidden")
		for groupName, expected := range map[string]map[string]float64{"default": {"480p": 4, "720p": 2}, "narrow": {"720p": 2}} {
			require.Contains(t, groups, groupName)
			variants := groups[groupName].([]any)
			limits := map[string]float64{}
			firstFrames := 0
			for _, value := range variants {
				operation := value.(map[string]any)
				if operation["id"] == "first_frame" {
					firstFrames++
					continue
				}
				assert.Equal(t, "video_multi_ref", operation["id"])
				input := operation["inputs"].([]any)[1].(map[string]any)
				assert.Equal(t, "reference_images", input["slot"])
				resolution := operation["parameters"].([]any)[1].(map[string]any)
				assert.Equal(t, "resolution", resolution["name"])
				limits[resolution["enum"].([]any)[0].(string)] = input["max"].(float64)
			}
			assert.Equal(t, 1, firstFrames)
			assert.Equal(t, expected, limits)
		}
		writeGroupedVideoCatalogFixture(t, "catalog.json", map[string]any{
			"/api/pricing": pricing, "/api/model_contract/" + syntheticGroupedVideoModel: contract,
		})
	}
	assertCatalog()
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	assertCatalog()

	const path = "/v1/video/generations"
	references := []string{"https://media.example/first.png", "https://media.example/second.png", "https://media.example/third.png"}
	frames := []map[string]any{{"role": "first_frame", "url": references[0]}}
	beforeFrame := h.attemptCount()
	first := h.submit(t, path, "", map[string]any{
		"model": syntheticGroupedVideoModel + "@default", "prompt": "Animate the first frame",
		"operation": "first_frame", "duration": 5, "resolution": "720p", "image_with_roles": frames,
	})
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	frameAttempts := h.attemptsFrom(beforeFrame)
	require.Len(t, frameAttempts, 1)
	assert.Equal(t, "example-default", frameAttempts[0].key)
	assert.Equal(t, []any{frames[0]}, frameAttempts[0].body["image_with_roles"])
	submission := func(group, resolution string, images []string) map[string]any {
		return map[string]any{"model": syntheticGroupedVideoModel + "@" + group, "prompt": "Animate the examples",
			"operation": "video_multi_ref", "duration": 5, "resolution": resolution, "images": images}
	}
	h.requireMismatch(t, path, "", submission("default", "720p", references))
	missingDuration := submission("default", "720p", references[:2])
	delete(missingDuration, "duration")
	h.requireMismatch(t, path, "", missingDuration)
	wideStart := h.attemptCount()
	wide := h.submit(t, path, "", submission("default", "480p", references))
	require.Equal(t, http.StatusOK, wide.Code, wide.Body.String())
	wideAttempts := h.attemptsFrom(wideStart)
	require.Len(t, wideAttempts, 1)
	assert.Equal(t, "example-default", wideAttempts[0].key)
	assert.Equal(t, []any{references[0], references[1], references[2]}, wideAttempts[0].body["image_urls"])
	before := h.attemptCount()
	forbidden := h.submit(t, path, "", submission("fixture-hidden", "720p", references[:2]))
	require.Equal(t, http.StatusForbidden, forbidden.Code, forbidden.Body.String())
	assert.Equal(t, before, h.attemptCount())

	// The token's default group also has a compatible channel. An explicit
	// suffix must still pin both attempts to the narrow group.
	response := h.submit(t, path, "", submission("narrow", "720p", references[:2]))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	attempts := h.attemptsFrom(before)
	require.Len(t, attempts, 2, "both attempts must stay in the selected group")
	for i, key := range []string{"example-narrow-primary", "example-narrow-backup"} {
		assert.Equal(t, key, attempts[i].key)
		assert.Equal(t, "/v1/videos/generations", attempts[i].path)
		assert.Equal(t, "example-upstream-video", attempts[i].body["model"])
		assert.Equal(t, []any{references[0], references[1]}, attempts[i].body["image_urls"])
		assert.Equal(t, "720p", attempts[i].body["resolution"])
	}
	task := h.latestTask(t)
	require.NotEmpty(t, task.TaskID)
	assert.Equal(t, "narrow", task.Group)
	assert.Equal(t, h.channels["example-narrow-backup"], task.ChannelId)

	// Revoke future route variants while preserving the accepted task. The
	// worker must poll its saved upstream ID/channel and the public endpoints
	// must retrieve the original result.
	modelcontracts.SetVideoCapabilities(nil)
	model.InvalidatePricingCache()
	beforeRevoked := h.attemptCount()
	revoked := h.submit(t, path, "", submission("narrow", "720p", references[:2]))
	require.Equal(t, http.StatusServiceUnavailable, revoked.Code, revoked.Body.String())
	assert.Equal(t, beforeRevoked, h.attemptCount())
	pollStart := h.attemptCount()
	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		adaptor := relay.GetTaskAdaptor(platform)
		if adaptor == nil {
			return nil
		}
		return adaptor
	}
	upstreamID := task.GetUpstreamTaskID()
	require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform, map[int][]string{task.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: &task}))
	polls := h.attemptsFrom(pollStart)
	require.Len(t, polls, 1)
	assert.Equal(t, "example-narrow-backup", polls[0].key)
	assert.Equal(t, "/v1/tasks/"+upstreamID, polls[0].path)

	query := h.get(t, path+"/"+task.TaskID, h.tokens[""].bearer)
	require.Equal(t, http.StatusOK, query.Code, query.Body.String())
	var result struct {
		Data struct {
			TaskID string `json:"task_id"`
			Group  string `json:"group"`
			Status string `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(query.Body.Bytes(), &result))
	assert.Equal(t, task.TaskID, result.Data.TaskID)
	assert.Equal(t, "narrow", result.Data.Group)
	assert.Equal(t, string(model.TaskStatusSuccess), result.Data.Status)

	// The fixture clip is served by httptest on localhost with no credentials.
	upstream, err := url.Parse(h.upstreamURL)
	require.NoError(t, err)
	require.NotEmpty(t, upstream.Port())
	fetch := system_setting.GetFetchSetting()
	previousFetchSetting := *fetch
	fetch.AllowPrivateIp = true
	fetch.AllowedPorts = []string{upstream.Port()}
	t.Cleanup(func() { *fetch = previousFetchSetting })
	clip := h.get(t, "/v1/videos/"+task.TaskID+"/content", h.tokens[""].bearer)
	require.Equal(t, http.StatusOK, clip.Code, clip.Body.String())
	assert.Equal(t, "video/mp4", clip.Header().Get("Content-Type"))
	assert.Equal(t, syntheticVideoBytes, clip.Body.String())
}

func assertMixedGroupedVideoRoutes(t *testing.T, h *videoCapabilityRouteHarness) {
	t.Helper()
	specDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(specDir, syntheticMixedVideoModel+".json"), []byte(`{
		"model_id":"example-mixed-video","family":"video","vendor":"Example","status":"partial",
		"gateway":{"profile":"openai_video","operations":["first_frame","video_multi_ref"],
			"mode_kinds":{"first_frame":"first_frame","video_multi_ref":"image_reference"}},
		"reference_images":{"min":2,"max":4,"formats":["image/png"]},
		"durations_seconds":{"min":4,"max":6},"aspect_ratios":["16:9","adaptive"],"output_formats":["mp4"]
	}`), 0o600))
	require.NoError(t, modelcontracts.ApplySpecDir(specDir))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video":"tiered_expr","seedance-2-5":"tiered_expr","example-mixed-video":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.01)","example-mixed-video":"tier(\"duration\", u(\"seconds\") * 0.001)"}`,
	}))
	nativeID := h.addSyntheticChannel(t, "example-mixed-native", syntheticMixedVideoModel, "default", "example-upstream-video", constant.ChannelTypeApiMart, 10)
	openAIID := h.addSyntheticChannel(t, "example-mixed-ordered", syntheticMixedVideoModel, "narrow", "muse-video", constant.ChannelTypeSora, 10)
	rawRules := fmt.Sprintf(`{"models":{"example-mixed-video":[
		{"channel_id":%d,"channel_type":%d,"profile":"apimart_video","request_model":"seedance-2-5","upstream_model":"example-upstream-video",
		 "base_url":%q,"evidence":"synthetic upstream","operations":[{"id":"first_frame"}]},
		{"channel_id":%d,"channel_type":%d,"profile":"openai_video","upstream_model":"muse-video","base_url":%q,"evidence":"synthetic upstream",
		 "operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","max":2}]}]}
	]}}`, nativeID, constant.ChannelTypeApiMart, h.upstreamURL, openAIID, constant.ChannelTypeSora, h.upstreamURL)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rawRules))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	pricing, contract := h.syntheticCatalogResponses(t, syntheticMixedVideoModel)
	row := pricing["data"].([]map[string]any)[0]
	data := contract["data"].(map[string]any)
	assert.Equal(t, "openai_video", data["contract"].(map[string]any)["gateway_protocol"])
	assert.Equal(t, data["effective_video"], row["effective_video"])
	groups := data["effective_video"].(map[string]any)["groups"].(map[string]any)
	require.Len(t, groups, 2)
	for _, item := range []struct{ group, protocol, operation string }{
		{"default", "video_generations", "first_frame"},
		{"narrow", "openai_video", "video_multi_ref"},
	} {
		variants := groups[item.group].([]any)
		require.Len(t, variants, 1)
		variant := variants[0].(map[string]any)
		assert.Equal(t, item.protocol, variant["gateway_protocol"])
		assert.Equal(t, item.operation, variant["id"])
	}
	writeGroupedVideoCatalogFixture(t, "mixed-catalog.json", map[string]any{
		"/api/pricing": pricing, "/api/model_contract/" + syntheticMixedVideoModel: contract,
	})

	const nativePath = "/v1/video/generations"
	before := h.attemptCount()
	nativeResponse := h.submitWithProtocol(t, nativePath, "", "video_generations", map[string]any{
		"model": syntheticMixedVideoModel + "@default", "prompt": "Animate the first frame", "operation": "first_frame",
		"duration": 5, "image_with_roles": []map[string]string{{"role": "first_frame", "url": "https://media.example/first.png"}},
	})
	require.Equal(t, http.StatusOK, nativeResponse.Code, nativeResponse.Body.String())
	attempts := h.attemptsFrom(before)
	require.Len(t, attempts, 1)
	assert.Equal(t, "example-mixed-native", attempts[0].key)
	assert.Equal(t, "/v1/videos/generations", attempts[0].path)

	images := videoCapabilityReferenceImages(t, 2)
	wrongEndpoint := h.submitWithProtocol(t, "/v1/videos", "", "video_generations", map[string]any{
		"model": syntheticMixedVideoModel + "@default", "prompt": "Use an unsupported protocol on this endpoint",
	})
	require.Equal(t, http.StatusBadRequest, wrongEndpoint.Code, wrongEndpoint.Body.String())
	assert.Equal(t, before+1, h.attemptCount())
	for _, path := range []string{"/v1/videos", nativePath} {
		before = h.attemptCount()
		// The older shared-path caller omits the protocol header and inherits the
		// model-level OpenAI wire format, even with a native group present.
		response := h.submit(t, path, "", map[string]any{
			"model": syntheticMixedVideoModel + "@narrow", "prompt": "Animate both references", "images": images,
		})
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		attempts = h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "example-mixed-ordered", attempts[0].key)
		assert.Equal(t, "/v1/videos", attempts[0].path)
		assert.Equal(t, []any{images[0], images[1]}, attempts[0].body["images"])
		task := h.latestTask(t)
		assert.Equal(t, "narrow", task.Group)
		query := h.get(t, "/v1/videos/"+task.TaskID, h.tokens[""].bearer)
		require.Equal(t, http.StatusOK, query.Code, query.Body.String())
		var result struct {
			ID string `json:"id"`
		}
		require.NoError(t, common.Unmarshal(query.Body.Bytes(), &result))
		assert.Equal(t, task.TaskID, result.ID)
	}
}

func videoCapabilityReferenceImages(t *testing.T, count int) []string {
	t.Helper()
	images := make([]string, count)
	for index := range images {
		pixel := image.NewRGBA(image.Rect(0, 0, 2, 2))
		pixel.Set(0, 0, color.RGBA{R: uint8(index + 1), A: 255})
		var data bytes.Buffer
		require.NoError(t, png.Encode(&data, pixel))
		images[index] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data.Bytes())
	}
	return images
}

func (h *videoCapabilityRouteHarness) addSyntheticChannel(t *testing.T, key, publicModel, group, upstreamModel string, channelType int, priority int64) int {
	t.Helper()
	mapping, err := common.Marshal(map[string]string{publicModel: upstreamModel})
	require.NoError(t, err)
	channel := model.Channel{
		Type: channelType, Key: key, Name: key, Models: publicModel, Group: group,
		BaseURL: &h.upstreamURL, Status: common.ChannelStatusEnabled, Priority: &priority, AutoBan: common.GetPointer(0),
		ModelMapping: common.GetPointer(string(mapping)),
	}
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	h.channels[key] = channel.Id
	return channel.Id
}

func (h *videoCapabilityRouteHarness) syntheticCatalogResponses(t *testing.T, modelID string) (map[string]any, map[string]any) {
	t.Helper()
	var pricing, contract map[string]any
	for path, target := range map[string]*map[string]any{"/api/pricing": &pricing, "/api/model_contract/" + modelID: &contract} {
		reply := h.get(t, path, h.browserToken)
		require.Equal(t, http.StatusOK, reply.Code, reply.Body.String())
		assert.Equal(t, "private, no-store", reply.Header().Get("Cache-Control"))
		for _, private := range []string{h.upstreamURL, "example-upstream-video", "example-narrow-primary", "example-mixed-native", "synthetic upstream"} {
			assert.NotContains(t, reply.Body.String(), private)
		}
		require.NoError(t, common.Unmarshal(reply.Body.Bytes(), target))
	}
	var rows []map[string]any
	for _, value := range pricing["data"].([]any) {
		row := value.(map[string]any)
		if row["model_name"] == modelID {
			// The legacy pricing marker belongs to the first row before
			// filtering and can land on a model outside this fixture.
			delete(row, "pricing_version")
			// These capability fixtures have no display configuration. Verify
			// the fallback before normalizing the legacy order for comparison.
			groups := row["enable_groups"].([]any)
			require.Equal(t, groups, row["group_order"])
			slices.SortFunc(groups, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
			row["group_order"] = groups
			rows = append(rows, row)
		}
	}
	require.Len(t, rows, 1)
	pricing["data"] = rows
	return pricing, contract
}

func writeGroupedVideoCatalogFixture(t *testing.T, name string, responses map[string]any) {
	t.Helper()
	raw, err := common.Marshal(responses)
	require.NoError(t, err)
	formatted, err := common.IndentJson(raw)
	require.NoError(t, err)
	path := filepath.Join("testdata", "issue-74", name)
	// Keep regular test runs read-only. Regeneration uses the same handlers and
	// assertions as verification.
	if os.Getenv("OMNIMUX_UPDATE_GROUPED_VIDEO_FIXTURES") == "1" {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, append(formatted, '\n'), 0o644))
		return
	}
	expected, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(formatted), "synthetic fixture must agree with the HTTP catalog")
}

type videoCapabilityAttempt struct {
	key  string
	path string
	body map[string]any
}

type videoCapabilityRouteToken struct {
	id     int
	bearer string
}

type videoCapabilityRouteBalances struct {
	wallet         int
	tokenRemaining int
	tokenUsed      int
}

type videoCapabilityRouteHarness struct {
	engine       *gin.Engine
	gateway      string
	userID       int
	browserToken string
	upstreamURL  string
	tokens       map[string]videoCapabilityRouteToken
	channels     map[string]int
	mu           sync.Mutex
	attempts     []videoCapabilityAttempt
}

func newVideoCapabilityRouteHarness(t *testing.T) *videoCapabilityRouteHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())

	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldDBType, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldMaster, oldRedis := common.IsMasterNode, common.RedisEnabled
	oldMemory, oldBatch := common.MemoryCacheEnabled, common.BatchUpdateEnabled
	oldSQLitePath, oldSessionSecret := common.SQLitePath, common.SessionSecret
	oldRetry, oldRegistry := common.RetryTimes, jsplugin.DefaultRegistry
	oldConfig := config.GlobalConfig.ExportAllConfigs()
	oldRatios := ratio_setting.GroupRatio2JSONString()
	oldGroups := setting.UserUsableGroups2JSONString()
	oldCapabilities := modelcontracts.ActiveVideoCapabilities()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldDBType, oldLogType)
		common.IsMasterNode, common.RedisEnabled = oldMaster, oldRedis
		common.MemoryCacheEnabled, common.BatchUpdateEnabled = oldMemory, oldBatch
		common.SQLitePath, common.SessionSecret = oldSQLitePath, oldSessionSecret
		common.RetryTimes, jsplugin.DefaultRegistry = oldRetry, oldRegistry
		modelcontracts.SetVideoCapabilities(oldCapabilities)
		model.InvalidatePricingCache()
		assert.NoError(t, config.GlobalConfig.LoadFromDB(oldConfig))
		assert.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldRatios))
		assert.NoError(t, setting.UpdateUserUsableGroupsByJSONString(oldGroups))
	})

	common.IsMasterNode, common.RedisEnabled = false, false
	common.MemoryCacheEnabled, common.BatchUpdateEnabled = false, false
	common.SQLitePath = t.TempDir() + "/video-capabilities.db"
	common.SessionSecret = "video-capability-route-test-secret"
	common.RetryTimes = 1
	// This variable is reserved for disposable integration test databases.
	t.Setenv("SQL_DSN", os.Getenv("OMNIMUX_VIDEO_TEST_SQL_DSN"))
	t.Setenv("LOG_SQL_DSN", "")
	require.NoError(t, model.InitDB())
	db := model.DB
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	require.NoError(t, model.InitLogDB())
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.UserSession{}, &model.Channel{},
		&model.Ability{}, &model.Task{}, &model.Log{}, &model.UserSubscription{}, &model.SubscriptionPlan{}, &model.Option{}, &model.Model{}, &model.Vendor{}))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video":"tiered_expr","seedance-2-5":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.01)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"narrow":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","narrow":"Narrow","auto":"Automatic"}`))

	service.InitHttpClient()
	source, err := builtinplugins.Source("sora")
	require.NoError(t, err)
	jsplugin.DefaultRegistry = jsplugin.NewRegistry()
	_, err = jsplugin.DefaultRegistry.RegisterFactory(source, jsplugin.Options{Key: "sora"})
	require.NoError(t, err)

	suffix := common.GetRandomString(10)
	user := model.User{
		Username: "video-" + suffix, Role: common.RoleAdminUser, Group: "default",
		Status: common.UserStatusEnabled, Quota: 10000000, AuthVersion: 1, AffCode: suffix,
	}
	require.NoError(t, db.Create(&user).Error)
	session := model.UserSession{
		SID: "video-session-" + suffix, UserID: user.Id, Version: 1, UserAuthVersion: 1, LoginMethod: "password",
		Status: model.UserSessionStatusActive, RefreshHash: "video-refresh-" + suffix,
		LastActiveAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}
	require.NoError(t, model.CreateUserSession(&session))
	browserToken, _, err := service.IssueAccessToken(service.AuthIdentity{
		UserID: user.Id, SessionID: session.SID, UserAuthVersion: 1, SessionVersion: 1,
	})
	require.NoError(t, err)
	h := &videoCapabilityRouteHarness{
		engine: gin.New(), userID: user.Id, browserToken: browserToken, tokens: map[string]videoCapabilityRouteToken{}, channels: map[string]int{},
	}
	for _, tc := range []struct{ name, group, autoGroups string }{
		{"", "default", ""}, {"auto", "auto", `["narrow","default"]`}, {"restricted", "auto", `["narrow"]`},
	} {
		token := model.Token{
			Name: "video test", Key: "video" + tc.name + suffix, UserId: user.Id, Status: common.TokenStatusEnabled,
			ExpiredTime: -1, RemainQuota: user.Quota, Group: tc.group, AutoGroups: tc.autoGroups,
		}
		require.NoError(t, db.Create(&token).Error)
		h.tokens[tc.name] = videoCapabilityRouteToken{id: token.Id, bearer: "sk-" + token.Key}
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.Method == http.MethodGet && (key == "pool" || strings.HasPrefix(key, "seedance-2-5-") || key == "wan-1080") {
			h.mu.Lock()
			h.attempts = append(h.attempts, videoCapabilityAttempt{key: key, path: r.URL.Path})
			h.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			clip := "http://" + r.Host + "/fixtures/clip.mp4"
			if strings.HasSuffix(key, "-pro") {
				_, _ = fmt.Fprintf(w, `{"code":200,"data":{"status":"completed","result":{"videos":[{"url":%q}]}}}`, clip)
			} else if key == "seedance-2-5-480p" {
				_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q,"seconds":"28"}`, clip)
			} else if key == "wan-1080" {
				if strings.HasSuffix(r.URL.Path, "/wan-1080-8s") {
					_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q,"seconds":8,"duration":153.8}`, clip)
				} else {
					_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q,"duration":153.8}`, clip)
				}
			} else {
				_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q}`, clip)
			}
			return
		}
		if r.Method == http.MethodGet && key == "example-narrow-backup" {
			h.mu.Lock()
			h.attempts = append(h.attempts, videoCapabilityAttempt{key: key, path: r.URL.Path})
			h.mu.Unlock()
			assert.Equal(t, "/v1/tasks/synthetic-video-task", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"code":200,"data":{"id":"synthetic-video-task","status":"completed","result":{"videos":[{"url":%q}]}}}`,
				"http://"+r.Host+"/fixtures/clip.mp4")
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/fixtures/clip.mp4" {
			assert.Empty(t, key, "artifact retrieval must not send an upstream credential")
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = io.WriteString(w, syntheticVideoBytes)
			return
		}
		var body map[string]any
		if err := common.DecodeJson(r.Body, &body); err != nil {
			t.Errorf("mock upstream got an invalid JSON request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		h.attempts = append(h.attempts, videoCapabilityAttempt{key: key, path: r.URL.Path, body: body})
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if key == "muse-narrow" {
			if images, _ := body["images"].([]any); len(images) > 2 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"message":"At most two references accepted"}}`)
				return
			}
		}
		if key == "muse-primary" || key == "example-narrow-primary" || key == "fixture-economy-retry" {
			if key == "muse-primary" && body["prompt"] == pauseMusePrimaryPrompt {
				assert.True(t, model.UpdateChannelStatus(h.channels[key], "", common.ChannelStatusManuallyDisabled, "fixture primary disabled"))
			}
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"Retry on a compatible channel"}}`)
			return
		}
		if key == "wan-1080" && body["prompt"] == "wan 1080 actual seconds" {
			_, _ = io.WriteString(w, `{"id":"wan-1080-8s","status":"queued"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"synthetic-video-task","status":"queued"}`)
	}))
	t.Cleanup(upstream.Close)
	h.upstreamURL = upstream.URL

	for _, tc := range []struct {
		key, publicModel, group string
		channelType             int
		priority                int64
	}{
		{"muse-narrow", "muse-video", "default,narrow", constant.ChannelTypeSora, 30},
		{"muse-primary", "muse-video", "default", constant.ChannelTypeSora, 20},
		{"muse-backup", "muse-video", "default", constant.ChannelTypeSora, 10},
		{"seedance", "seedance-2-5", "default", constant.ChannelTypeApiMart, 10},
	} {
		channel := model.Channel{
			Type: tc.channelType, Key: tc.key, Name: tc.key, Models: tc.publicModel, Group: tc.group,
			BaseURL: &upstream.URL, Status: common.ChannelStatusEnabled, Priority: &tc.priority, AutoBan: common.GetPointer(0),
		}
		require.NoError(t, db.Create(&channel).Error)
		require.NoError(t, channel.AddAbilities(nil))
		h.channels[tc.key] = channel.Id
	}
	pinned := h.tokens[""]
	pinned.bearer += "-" + fmt.Sprint(h.channels["muse-narrow"])
	h.tokens["pin"] = pinned
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(fmt.Sprintf(`{"models":{
		"muse-video":[
			{"channel_id":%[2]d,"channel_type":%[6]d,"profile":"openai_video","upstream_model":"muse-video","base_url":%[1]q,"evidence":"synthetic upstream",
			 "operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":2,"max":2}]},{"id":"first_frame"}]},
			{"channel_id":%[3]d,"channel_type":%[6]d,"profile":"openai_video","upstream_model":"muse-video","base_url":%[1]q,"evidence":"synthetic upstream",
			 "operations":[{"id":"video_multi_ref"}]},
			{"channel_id":%[4]d,"channel_type":%[6]d,"profile":"openai_video","upstream_model":"muse-video","base_url":%[1]q,"evidence":"synthetic upstream",
			 "operations":[{"id":"video_multi_ref"}]}
		],
		"seedance-2-5":[
			{"channel_id":%[5]d,"channel_type":%[7]d,"profile":"apimart_video","upstream_model":"seedance-2-5","base_url":%[1]q,"evidence":"synthetic upstream",
			 "operations":[{"id":"first_last_frame"},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true}],
				 "parameters":[{"name":"duration"},{"name":"resolution","enum":["720p"]},{"name":"aspect_ratio"},{"name":"generate_audio"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true},{"slot":"reference_videos","min":1,"required":true}],
				 "parameters":[{"name":"duration"},{"name":"resolution","enum":["480p"]},{"name":"aspect_ratio"},{"name":"generate_audio"}]}]}
		]
	}}`, upstream.URL, h.channels["muse-narrow"], h.channels["muse-primary"], h.channels["muse-backup"], h.channels["seedance"], constant.ChannelTypeSora, constant.ChannelTypeApiMart)))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)

	SetRelayRouter(h.engine)
	SetApiRouter(h.engine)
	SetVideoRouter(h.engine)
	SetTaskPluginProtocolRouter(h.engine)
	return h
}

func (h *videoCapabilityRouteHarness) submit(t *testing.T, path, token string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return h.submitWithProtocol(t, path, token, "", body)
}

func (h *videoCapabilityRouteHarness) submitWithProtocol(t *testing.T, path, token, protocol string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := common.Marshal(body)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
	credential := h.tokens[token].bearer
	if strings.HasPrefix(path, "/pg/") {
		credential = h.browserToken
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	request.Header.Set("Content-Type", "application/json")
	if protocol != "" {
		request.Header.Set("X-OmniMux-Video-Protocol", protocol)
	}
	return h.serve(t, request)
}

func (h *videoCapabilityRouteHarness) serve(t *testing.T, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	if h.gateway == "" {
		h.engine.ServeHTTP(recorder, request)
		return recorder
	}
	outgoing, err := http.NewRequestWithContext(t.Context(), request.Method, h.gateway+request.URL.RequestURI(), request.Body)
	require.NoError(t, err)
	outgoing.Header = request.Header
	outgoing.ContentLength = request.ContentLength
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(outgoing)
	require.NoError(t, err)
	defer response.Body.Close()
	maps.Copy(recorder.Header(), response.Header)
	recorder.WriteHeader(response.StatusCode)
	_, err = io.Copy(recorder, response.Body)
	require.NoError(t, err)
	return recorder
}

func (h *videoCapabilityRouteHarness) musePricing(t *testing.T) *model.EffectiveVideo {
	t.Helper()
	response := h.get(t, "/api/pricing", h.browserToken)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var catalog struct {
		Data []model.Pricing `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &catalog))
	index := slices.IndexFunc(catalog.Data, func(row model.Pricing) bool { return row.ModelName == "muse-video" })
	require.NotEqual(t, -1, index)
	view := catalog.Data[index].EffectiveVideo
	require.NotNil(t, view)
	return view
}

func (h *videoCapabilityRouteHarness) get(t *testing.T, path, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer "+bearer)
	return h.serve(t, request)
}

func (h *videoCapabilityRouteHarness) attemptCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.attempts)
}

func (h *videoCapabilityRouteHarness) attemptsFrom(start int) []videoCapabilityAttempt {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.attempts[start:])
}

func (h *videoCapabilityRouteHarness) latestTask(t *testing.T) model.Task {
	t.Helper()
	var task model.Task
	require.NoError(t, model.DB.Where("user_id = ?", h.userID).Last(&task).Error)
	return task
}

func (h *videoCapabilityRouteHarness) readBalances(path, token string) (videoCapabilityRouteBalances, error) {
	wallet, err := model.GetUserQuota(h.userID, true)
	balances := videoCapabilityRouteBalances{wallet: wallet}
	if err != nil || strings.HasPrefix(path, "/pg/") {
		return balances, err
	}
	storedToken, err := model.GetTokenByIds(h.tokens[token].id, h.userID)
	if err != nil {
		return balances, err
	}
	balances.tokenRemaining = storedToken.RemainQuota
	balances.tokenUsed = storedToken.UsedQuota
	return balances, nil
}

func (h *videoCapabilityRouteHarness) requireMismatch(t *testing.T, path, token string, request map[string]any) {
	t.Helper()
	attempts := h.attemptCount()
	before, err := h.readBalances(path, token)
	require.NoError(t, err)
	var tasksBefore int64
	require.NoError(t, model.DB.Model(&model.Task{}).Where("user_id = ?", h.userID).Count(&tasksBefore).Error)
	response := h.submit(t, path, token, request)
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	var result struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.Equal(t, "video_capability_mismatch", result.Error.Code)
	assert.Equal(t, attempts, h.attemptCount(), "incompatible work must not reach an upstream")
	after, err := h.readBalances(path, token)
	require.NoError(t, err)
	assert.Equal(t, before, after, "rejected requests must leave wallet and token balances unchanged")
	var tasksAfter int64
	require.NoError(t, model.DB.Model(&model.Task{}).Where("user_id = ?", h.userID).Count(&tasksAfter).Error)
	assert.Equal(t, tasksBefore, tasksAfter)
}

func TestApiMartVideoTierBillingPolicyAndAutoDurationSettlement(t *testing.T) {
	t.Run("channel save validation enforces video_tier_billing_policy", func(t *testing.T) {
		for _, raw := range []string{"", kitdto.VideoTierBillingPolicyPreset, kitdto.VideoTierBillingPolicyNone} {
			ch := &model.Channel{Type: constant.ChannelTypeApiMart}
			ch.SetOtherSettings(kitdto.ChannelOtherSettings{VideoTierBillingPolicy: raw})
			require.NoError(t, ch.ValidateSettings(), raw)
		}
		for _, invalid := range []string{"custom", "flat", "NONE", " "} {
			ch := &model.Channel{Type: constant.ChannelTypeApiMart}
			ch.SetOtherSettings(kitdto.ChannelOtherSettings{VideoTierBillingPolicy: invalid})
			err := ch.ValidateSettings()
			require.Error(t, err, invalid)
			assert.Contains(t, err.Error(), "video_tier_billing_policy")
		}
	})

	h := newVideoCapabilityRouteHarness(t)
	// Disable managed video rules for this test so phase-one apimart routing
	// exercises seedance-2-5 directly across 480p, 720p, 1080p, and duration=-1.
	modelcontracts.SetVideoCapabilities(nil)
	require.NoError(t, model.DB.Where("model = ?", "seedance-2-5").Delete(&model.Ability{}).Error)

	var (
		pollMu   sync.Mutex
		pollBody = `{"code":200,"data":{"id":"auto-task","status":"completed","result":{"videos":[{"url":"http://127.0.0.1/clip.mp4","duration":8}]}}}`
		nextID   int
	)
	setPollBody := func(body string) {
		pollMu.Lock()
		pollBody = body
		pollMu.Unlock()
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			pollMu.Lock()
			body := pollBody
			pollMu.Unlock()
			_, _ = io.WriteString(w, body)
			return
		}
		var req map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &req))
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		h.mu.Lock()
		h.attempts = append(h.attempts, videoCapabilityAttempt{key: key, path: r.URL.Path, body: req})
		nextID++
		taskID := fmt.Sprintf("auto-task-%d", nextID)
		h.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"code":200,"data":[{"status":"submitted","task_id":%q}]}`, taskID)
	}))
	t.Cleanup(upstream.Close)

	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}
	// Keep async perf_metrics Redis sampling off so t.Cleanup restoring RedisEnabled stays race-free under -race.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"perf_metrics_setting.enabled": "false"}))
	t.Cleanup(func() {
		assert.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"perf_metrics_setting.enabled": "true"}))
	})

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"seedance-2-5":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.01)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"tier-preset":0.75,"tier-none":0.75,"tier-invalid":0.75,"tier-free":0}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","tier-preset":"Preset","tier-none":"None","tier-invalid":"Invalid","tier-free":"Free"}`))

	addChannel := func(group, policy string) int {
		ch := model.Channel{
			Type:     constant.ChannelTypeApiMart,
			Key:      group,
			Name:     group,
			Models:   "seedance-2-5",
			Group:    group,
			BaseURL:  &upstream.URL,
			Status:   common.ChannelStatusEnabled,
			Priority: common.GetPointer(int64(10)),
			AutoBan:  common.GetPointer(0),
		}
		if policy != "" {
			ch.SetOtherSettings(kitdto.ChannelOtherSettings{VideoTierBillingPolicy: policy})
		}
		require.NoError(t, model.DB.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(nil))
		return ch.Id
	}

	presetChannelID := addChannel("tier-preset", kitdto.VideoTierBillingPolicyPreset)
	noneChannelID := addChannel("tier-none", kitdto.VideoTierBillingPolicyNone)
	addChannel("tier-invalid", "bogus")
	addChannel("tier-free", kitdto.VideoTierBillingPolicyNone)

	const submitPath = "/v1/video/generations"
	const imageURL = "https://cdn.example.com/ref.png"

	t.Run("preset and none channels isolate tier multipliers without double discount", func(t *testing.T) {
		// Under tiered_expr (0.01/s * GroupRatio=0.75 * duration=4 => 15000 quota)
		// neither preset nor none applies hidden legacy OtherRatios["tier"] multipliers.
		presetResp := h.submit(t, submitPath, "", map[string]any{
			"model":      "seedance-2-5@tier-preset",
			"operation":  "first_frame",
			"prompt":     "animate",
			"duration":   4,
			"resolution": "480p",
			"image_with_roles": []map[string]string{
				{"url": imageURL, "role": "first_frame"},
			},
		})
		require.Equal(t, http.StatusOK, presetResp.Code, presetResp.Body.String())
		presetTask := h.latestTask(t)
		assert.Equal(t, presetChannelID, presetTask.ChannelId)
		assert.Equal(t, 15000, presetTask.Quota)
		require.NotNil(t, presetTask.PrivateData.BillingContext)
		assert.False(t, presetTask.PrivateData.BillingContext.AutoDurationBilling)
		assert.Empty(t, presetTask.PrivateData.BillingContext.OtherRatios)
		require.NotNil(t, presetTask.PrivateData.BillingContext.TieredSnapshot)
		assert.Equal(t, map[string]any{
			"seconds":     float64(4),
			"resolution":  "480p",
			"input_media": "with_input",
		}, presetTask.PrivateData.BillingContext.TieredSnapshot.UsageFacts)

		// None policy evaluates identically without double discount or tier override.
		noneResp := h.submit(t, submitPath, "", map[string]any{
			"model":      "seedance-2-5@tier-none",
			"operation":  "first_frame",
			"prompt":     "animate",
			"duration":   4,
			"resolution": "480p",
			"image_with_roles": []map[string]string{
				{"url": imageURL, "role": "first_frame"},
			},
		})
		require.Equal(t, http.StatusOK, noneResp.Code, noneResp.Body.String())
		noneTask := h.latestTask(t)
		assert.Equal(t, noneChannelID, noneTask.ChannelId)
		assert.Equal(t, 15000, noneTask.Quota)
		require.NotNil(t, noneTask.PrivateData.BillingContext)
		assert.False(t, noneTask.PrivateData.BillingContext.AutoDurationBilling)
		assert.Empty(t, noneTask.PrivateData.BillingContext.OtherRatios)
		require.NotNil(t, noneTask.PrivateData.BillingContext.TieredSnapshot)
		assert.Equal(t, map[string]any{
			"seconds":     float64(4),
			"resolution":  "480p",
			"input_media": "with_input",
		}, noneTask.PrivateData.BillingContext.TieredSnapshot.UsageFacts)
	})

	t.Run("seedance-2-5 1080p allowed under none and rejected under preset or invalid policy", func(t *testing.T) {
		beforeAttempts := h.attemptCount()
		beforeBalances, err := h.readBalances(submitPath, "")
		require.NoError(t, err)

		preset1080 := h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-preset", "operation": "text_to_video",
			"prompt": "city", "duration": 4, "resolution": "1080p",
		})
		assert.Equal(t, http.StatusBadRequest, preset1080.Code, preset1080.Body.String())

		invalidPolicyResp := h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-invalid", "operation": "text_to_video",
			"prompt": "city", "duration": 4, "resolution": "720p",
		})
		assert.Equal(t, http.StatusBadRequest, invalidPolicyResp.Code, invalidPolicyResp.Body.String())

		assert.Equal(t, beforeAttempts, h.attemptCount(), "rejected billing policy/tier must never hit upstream")
		afterReject, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, beforeBalances, afterReject)

		none1080 := h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-none", "operation": "text_to_video",
			"prompt": "city", "duration": 4, "resolution": "1080p",
		})
		require.Equal(t, http.StatusOK, none1080.Code, none1080.Body.String())
		assert.Equal(t, 15000, h.latestTask(t).Quota)
	})

	t.Run("duration -1 tiered_expr path settles actual duration, enforces cap, refunds failures, and stays idempotent", func(t *testing.T) {
		// 1) Actual 8s < 30s pre-charge (112500 -> 30000, refund 82500)
		before, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		resp := h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-none", "operation": "text_to_video",
			"prompt": "auto length", "duration": -1, "resolution": "1080p",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		task := h.latestTask(t)
		require.NotNil(t, task.PrivateData.BillingContext)
		require.NotNil(t, task.PrivateData.BillingContext.TieredSnapshot)
		assert.True(t, task.PrivateData.BillingContext.AutoDurationBilling)
		assert.Equal(t, 112500, task.Quota)

		upstreamID := task.GetUpstreamTaskID()
		setPollBody(fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"completed","result":{"videos":[{"url":"%s/clip.mp4","duration":8}]}}}`, upstreamID, upstream.URL))
		require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform, map[int][]string{task.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: &task}))

		completed := h.latestTask(t)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), completed.Status)
		assert.Equal(t, 30000, completed.Quota)
		settled, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, 30000, before.wallet-settled.wallet)
		assert.Equal(t, 30000, before.tokenRemaining-settled.tokenRemaining)
		assert.Equal(t, 30000, settled.tokenUsed-before.tokenUsed)

		// Replay poll must be a CAS no-op (no duplicate refund).
		stale := task
		stale.Status = model.TaskStatusSubmitted
		stale.Quota = 112500
		require.NoError(t, service.UpdateVideoTasks(t.Context(), stale.Platform, map[int][]string{stale.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: &stale}))
		afterReplay, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, settled, afterReplay)

		// 2) Upstream reports duration exceeding pre-charge (45s > 30s) => keeps 30s hold (no overcharge)
		beforeOver, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		resp = h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-none", "operation": "text_to_video",
			"prompt": "over duration", "duration": -1, "resolution": "720p",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		overTask := h.latestTask(t)
		overUpstreamID := overTask.GetUpstreamTaskID()
		setPollBody(fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"completed","result":{"videos":[{"url":"%s/clip.mp4","duration":45}]}}}`, overUpstreamID, upstream.URL))
		require.NoError(t, service.UpdateVideoTasks(t.Context(), overTask.Platform, map[int][]string{overTask.ChannelId: {overUpstreamID}}, map[string]*model.Task{overUpstreamID: &overTask}))
		assert.Equal(t, 112500, h.latestTask(t).Quota)
		afterOver, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, 112500, beforeOver.wallet-afterOver.wallet)

		// 3) Upstream fails => full refund
		beforeFail, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		resp = h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-none", "operation": "text_to_video",
			"prompt": "will fail", "duration": -1, "resolution": "720p",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		failTask := h.latestTask(t)
		failUpstreamID := failTask.GetUpstreamTaskID()
		setPollBody(fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"failed","error":{"message":"render failed"}}}`, failUpstreamID))
		require.NoError(t, service.UpdateVideoTasks(t.Context(), failTask.Platform, map[int][]string{failTask.ChannelId: {failUpstreamID}}, map[string]*model.Task{failUpstreamID: &failTask}))
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), h.latestTask(t).Status)
		assert.Equal(t, 0, h.latestTask(t).Quota)
		afterFail, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, beforeFail, afterFail)

		// 4) Free group (GroupRatio=0) => stays 0 charge
		beforeFree, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		resp = h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-free", "operation": "text_to_video",
			"prompt": "free run", "duration": -1, "resolution": "720p",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		freeTask := h.latestTask(t)
		assert.Equal(t, 0, freeTask.Quota)
		freeUpstreamID := freeTask.GetUpstreamTaskID()
		setPollBody(fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"completed","result":{"videos":[{"url":"%s/clip.mp4","duration":8}]}}}`, freeUpstreamID, upstream.URL))
		require.NoError(t, service.UpdateVideoTasks(t.Context(), freeTask.Platform, map[int][]string{freeTask.ChannelId: {freeUpstreamID}}, map[string]*model.Task{freeUpstreamID: &freeTask}))
		assert.Equal(t, 0, h.latestTask(t).Quota)
		afterFree, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, beforeFree, afterFree)
	})

	t.Run("duration -1 TieredSnapshot path settles actual duration and caps oversized reports", func(t *testing.T) {
		prevModes, err := common.Marshal(billing_setting.GetBillingModeCopy())
		require.NoError(t, err)
		prevExprs, err := common.Marshal(billing_setting.GetBillingExprCopy())
		require.NoError(t, err)
		loadBilling := func(modes, exprs []byte) {
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": string(modes),
				"billing_setting.billing_expr": string(exprs),
			}))
		}
		t.Cleanup(func() { loadBilling(prevModes, prevExprs) })

		modesJSON, err := common.Marshal(map[string]string{"seedance-2-5": billing_setting.BillingModeTieredExpr})
		require.NoError(t, err)
		exprsJSON, err := common.Marshal(map[string]string{"seedance-2-5": `tier("duration", u("seconds") * 0.01)`})
		require.NoError(t, err)
		loadBilling(modesJSON, exprsJSON)

		// 1) Actual 8s < 30s pre-charge (112500 -> 30000)
		before, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		resp := h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-none", "operation": "text_to_video",
			"prompt": "tiered auto", "duration": -1, "resolution": "1080p",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		task := h.latestTask(t)
		require.NotNil(t, task.PrivateData.BillingContext)
		require.NotNil(t, task.PrivateData.BillingContext.TieredSnapshot)
		assert.True(t, task.PrivateData.BillingContext.AutoDurationBilling)
		assert.Equal(t, 112500, task.Quota)

		upstreamID := task.GetUpstreamTaskID()
		setPollBody(fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"completed","result":{"videos":[{"url":"%s/clip.mp4","duration":8}]}}}`, upstreamID, upstream.URL))
		require.NoError(t, service.UpdateVideoTasks(t.Context(), task.Platform, map[int][]string{task.ChannelId: {upstreamID}}, map[string]*model.Task{upstreamID: &task}))

		completed := h.latestTask(t)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), completed.Status)
		assert.Equal(t, 30000, completed.Quota)
		settled, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, 30000, before.wallet-settled.wallet)
		assert.Equal(t, 30000, before.tokenRemaining-settled.tokenRemaining)

		// 2) Upstream reports 45s (> 30s pre-charge) => keeps 30s pre-charge
		beforeOver, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		resp = h.submit(t, submitPath, "", map[string]any{
			"model": "seedance-2-5@tier-none", "operation": "text_to_video",
			"prompt": "tiered over", "duration": -1, "resolution": "1080p",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		overTask := h.latestTask(t)
		overUpstreamID := overTask.GetUpstreamTaskID()
		setPollBody(fmt.Sprintf(`{"code":200,"data":{"id":%q,"status":"completed","result":{"videos":[{"url":"%s/clip.mp4","duration":45}]}}}`, overUpstreamID, upstream.URL))
		require.NoError(t, service.UpdateVideoTasks(t.Context(), overTask.Platform, map[int][]string{overTask.ChannelId: {overUpstreamID}}, map[string]*model.Task{overUpstreamID: &overTask}))
		assert.Equal(t, 112500, h.latestTask(t).Quota)
		afterOver, err := h.readBalances(submitPath, "")
		require.NoError(t, err)
		assert.Equal(t, 112500, beforeOver.wallet-afterOver.wallet)
	})
}

func TestSeedance25AndFlashMultiGroupCapabilities(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	require.NoError(t, model.DB.Where("model IN ?", []string{"seedance-2-5", "seedance-2-5-flash"}).Delete(&model.Ability{}).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video":"tiered_expr","seedance-2-5":"tiered_expr","seedance-2-5-flash":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.283)","seedance-2-5-flash":"tier(\"duration\", u(\"seconds\") * 0.145588)"}`,
	}))

	groupRatioMap := map[string]float64{
		"default":                     1,
		"seedance-2-5-480p-eco":       0.2,
		"seedance-2-5-720p":           0.55,
		"seedance-2-5-1080p-plus":     1.05,
		"seedance-2-5-flash-480p":     0.75,
		"seedance-2-5-flash-480p-eco": 0.25,
		"seedance-2-5-flash-720p-eco": 0.4,
	}
	usableGroupMap := map[string]string{"default": "Default"}
	for groupName := range groupRatioMap {
		if groupName != "default" {
			usableGroupMap[groupName] = groupName
		}
	}
	groupRatiosJSON, err := common.Marshal(groupRatioMap)
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(groupRatiosJSON)))
	usableGroupsJSON, err := common.Marshal(usableGroupMap)
	require.NoError(t, err)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(string(usableGroupsJSON)))

	ch480Eco := h.addSyntheticChannel(t, "s25-480p-eco", "seedance-2-5", "seedance-2-5-480p-eco", "BT-2.5-480p", constant.ChannelTypeOpenAI, 10)
	ch720Std := h.addSyntheticChannel(t, "s25-720p", "seedance-2-5", "seedance-2-5-720p", "sd-2.5-720p-pro", constant.ChannelTypeOpenAI, 10)
	ch1080Plus := h.addSyntheticChannel(t, "s25-1080p-plus", "seedance-2-5", "seedance-2-5-1080p-plus", "sd-2.5-1080p-plus", constant.ChannelTypeOpenAI, 10)
	chFlashNative := h.addSyntheticChannel(t, "flash-480p-native", "seedance-2-5-flash", "seedance-2-5-flash-480p", "seedance-2-5-flash", constant.ChannelTypeApiMart, 10)
	chFlash480Eco := h.addSyntheticChannel(t, "flash-480p-eco", "seedance-2-5-flash", "seedance-2-5-flash-480p-eco", "jiuyue-sd25-flash-480p", constant.ChannelTypeOpenAI, 10)
	chFlash720Eco := h.addSyntheticChannel(t, "flash-720p-eco", "seedance-2-5-flash", "seedance-2-5-flash-720p-eco", "jiuyue-sd25-flash-720p", constant.ChannelTypeOpenAI, 10)

	seedanceOpenAIOps := func(resolution string, minSec int, allowVideos bool) string {
		const ratios = `["16:9","9:16","1:1","4:3","3:4","21:9"]`
		dur := fmt.Sprintf(`{"name":"duration","type":"integer","minimum":%d,"maximum":30}`, minSec)
		res := fmt.Sprintf(`{"name":"resolution","type":"enum","enum":[%q],"fixed":%q}`, resolution, resolution)
		multiRef := `[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":30},{"slot":"reference_audios","max":10}]`
		if allowVideos {
			multiRef = `[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10},{"slot":"reference_audios","max":10}]`
		}
		return fmt.Sprintf(`[
			{"id":"text_to_video","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":%s}]},
			{"id":"first_frame","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"first_last_frame","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"video_multi_ref","inputs":%s,"parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":%s}]}
		]`, dur, res, ratios, dur, res, dur, res, multiRef, dur, res, ratios)
	}
	flashEcoOps := func(resolution string) string {
		const ratios = `["16:9","9:16","1:1","4:3","3:4","21:9"]`
		const dur = `{"name":"duration","type":"integer","minimum":4,"maximum":30}`
		res := fmt.Sprintf(`{"name":"resolution","type":"enum","enum":[%q],"fixed":%q}`, resolution, resolution)
		const multiRef = `[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":10},{"slot":"reference_audios","max":5}]`
		return fmt.Sprintf(`[
			{"id":"text_to_video","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":%s}]},
			{"id":"first_frame","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"first_last_frame","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"video_multi_ref","inputs":%s,"parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":%s}]}
		]`, dur, res, ratios, dur, res, dur, res, multiRef, dur, res, ratios)
	}

	rulesDoc := fmt.Sprintf(`{"models":{
		"seedance-2-5":[
			{"channel_id":%[2]d,"channel_type":%[8]d,"profile":"seedance_openai_video","upstream_model":"BT-2.5-480p","base_url":%[1]q,"evidence":"fixture","operations":%[10]s},
			{"channel_id":%[3]d,"channel_type":%[8]d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-720p-pro","base_url":%[1]q,"evidence":"fixture","operations":%[11]s},
			{"channel_id":%[4]d,"channel_type":%[8]d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-1080p-plus","base_url":%[1]q,"evidence":"fixture","operations":%[12]s}
		],
		"seedance-2-5-flash":[
			{"channel_id":%[5]d,"channel_type":%[9]d,"profile":"apimart_video","request_model":"seedance-2-5-flash","upstream_model":"seedance-2-5-flash","base_url":%[1]q,"evidence":"fixture",
			 "operations":[
				{"id":"text_to_video","parameters":[{"name":"duration"},{"name":"resolution","fixed":"480p"},{"name":"aspect_ratio"}]},
				{"id":"first_frame","parameters":[{"name":"duration"},{"name":"resolution","fixed":"480p"}]},
				{"id":"first_last_frame","parameters":[{"name":"duration"},{"name":"resolution","fixed":"480p"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true},{"slot":"reference_videos"},{"slot":"reference_audios"}],"parameters":[{"name":"duration"},{"name":"resolution","fixed":"480p"},{"name":"aspect_ratio"}]},
				{"id":"video_edit","parameters":[{"name":"duration","fixed":-1},{"name":"resolution","fixed":"480p"}]},
				{"id":"video_extend","parameters":[{"name":"duration"},{"name":"resolution","fixed":"480p"}]}
			 ]},
			{"channel_id":%[6]d,"channel_type":%[8]d,"profile":"seedance_openai_video","upstream_model":"jiuyue-sd25-flash-480p","base_url":%[1]q,"evidence":"fixture","operations":%[13]s},
			{"channel_id":%[7]d,"channel_type":%[8]d,"profile":"seedance_openai_video","upstream_model":"jiuyue-sd25-flash-720p","base_url":%[1]q,"evidence":"fixture","operations":%[14]s}
		]
	}}`, h.upstreamURL, ch480Eco, ch720Std, ch1080Plus, chFlashNative, chFlash480Eco, chFlash720Eco,
		constant.ChannelTypeOpenAI, constant.ChannelTypeApiMart,
		seedanceOpenAIOps("480p", 5, false), seedanceOpenAIOps("720p", 5, false), seedanceOpenAIOps("1080p", 5, true),
		flashEcoOps("480p"), flashEcoOps("720p"))

	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	for _, tc := range []struct {
		modelID     string
		openAIGroup map[string]string
		allGroups   []string
	}{
		{
			modelID:     "seedance-2-5",
			openAIGroup: map[string]string{"seedance-2-5-480p-eco": "480p", "seedance-2-5-720p": "720p", "seedance-2-5-1080p-plus": "1080p"},
			allGroups:   []string{"seedance-2-5-480p-eco", "seedance-2-5-720p", "seedance-2-5-1080p-plus"},
		},
		{
			modelID:     "seedance-2-5-flash",
			openAIGroup: map[string]string{"seedance-2-5-flash-480p-eco": "480p", "seedance-2-5-flash-720p-eco": "720p"},
			allGroups:   []string{"seedance-2-5-flash-480p", "seedance-2-5-flash-480p-eco", "seedance-2-5-flash-720p-eco"},
		},
	} {
		pricingResp, contractResp := h.syntheticCatalogResponses(t, tc.modelID)
		data := contractResp["data"].(map[string]any)
		view := data["effective_video"].(map[string]any)
		row := pricingResp["data"].([]map[string]any)[0]
		assert.Equal(t, view, row["effective_video"])
		published := view["groups"].(map[string]any)
		assert.ElementsMatch(t, tc.allGroups, slices.Collect(maps.Keys(published)))
		for groupName, wantRes := range tc.openAIGroup {
			variants := published[groupName].([]any)
			require.Len(t, variants, 4, groupName)
			for _, rawVariant := range variants {
				resParam := videoFixtureParameter(rawVariant.(map[string]any), "resolution")
				require.NotNil(t, resParam)
				assert.Equal(t, wantRes, resParam["default"], groupName)
				assert.NotContains(t, resParam, "required", groupName)
			}
		}
		for _, payload := range []any{view, pricingResp, contractResp} {
			encoded, err := common.Marshal(payload)
			require.NoError(t, err)
			for _, private := range []string{"BT-2.5-480p", "sd-2.5-720p-pro", "sd-2.5-1080p-plus", "jiuyue-sd25-flash-", h.upstreamURL} {
				assert.NotContains(t, string(encoded), private)
			}
		}
		if tc.modelID == "seedance-2-5" {
			assert.Equal(t, "Seedance 2.5", row["display_name"])
			assert.Equal(t, "Seedance 2.5", data["contract"].(map[string]any)["display_name"])
			quote, ok := row["billing_quote"].(map[string]any)
			require.True(t, ok, "seedance-2-5 should publish billing_quote")
			assert.Equal(t, "linear", quote["kind"])
			assert.Equal(t, "second", quote["unit"])
			assert.Equal(t, "seconds", quote["quantity_field"])
			assert.Equal(t, 0.283, quote["base_usd"])
			quoteGroups := quote["groups"].(map[string]any)
			assert.Len(t, quoteGroups, 3)
			assert.NotContains(t, quoteGroups, "auto")
			assert.Equal(t, 0.0566, quoteGroups["seedance-2-5-480p-eco"].(map[string]any)["unit_usd"])
			assert.Equal(t, 0.15565, quoteGroups["seedance-2-5-720p"].(map[string]any)["unit_usd"])
			assert.Equal(t, 0.29715, quoteGroups["seedance-2-5-1080p-plus"].(map[string]any)["unit_usd"])
			writeGroupedVideoCatalogFixture(t, "seedance-openai-catalog.json", map[string]any{
				"/api/pricing":                     pricingResp,
				"/api/model_contract/seedance-2-5": contractResp,
			})
		}
		if tc.modelID == "seedance-2-5-flash" {
			assert.Equal(t, "Seedance 2.5 Flash", row["display_name"])
			assert.Equal(t, "Seedance 2.5 Flash", data["contract"].(map[string]any)["display_name"])
		}
	}

	t.Run("seedance-2-5-flash resolution-tiered billing_quote emits only 480p and 720p tiers", func(t *testing.T) {
		prevExpr := config.GlobalConfig.ExportAllConfigs()["billing_setting.billing_expr"]
		t.Cleanup(func() {
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_expr": prevExpr,
			}))
			model.InvalidatePricingCache()
		})
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.283)","seedance-2-5-flash":"u(\"resolution\") == \"480p\" ? tier(\"480p\", u(\"seconds\") * 0.080056) : tier(\"720p\", u(\"seconds\") * 0.18)"}`,
		}))
		model.InvalidatePricingCache()
		pricingResp, _ := h.syntheticCatalogResponses(t, "seedance-2-5-flash")
		quote := pricingResp["data"].([]map[string]any)[0]["billing_quote"].(map[string]any)
		assert.Equal(t, "tiered", quote["kind"])
		assert.Equal(t, "second", quote["unit"])
		assert.Equal(t, []any{"resolution"}, quote["dimensions"])
		tiers := quote["tiers"].([]any)
		require.Len(t, tiers, 2)
		assert.Equal(t, "480p", tiers[0].(map[string]any)["when"].(map[string]any)["resolution"])
		assert.Equal(t, 0.080056, tiers[0].(map[string]any)["base_usd"])
		assert.Equal(t, "720p", tiers[1].(map[string]any)["when"].(map[string]any)["resolution"])
		assert.Equal(t, 0.18, tiers[1].(map[string]any)["base_usd"])
		eco720 := quote["groups"].(map[string]any)["seedance-2-5-flash-720p-eco"].(map[string]any)["tiers"].([]any)
		require.Len(t, eco720, 1)
		assert.Equal(t, "720p", eco720[0].(map[string]any)["when"].(map[string]any)["resolution"])
		assert.Equal(t, 0.072, eco720[0].(map[string]any)["unit_usd"])
		eco480 := quote["groups"].(map[string]any)["seedance-2-5-flash-480p-eco"].(map[string]any)["tiers"].([]any)
		require.Len(t, eco480, 1)
		assert.Equal(t, "480p", eco480[0].(map[string]any)["when"].(map[string]any)["resolution"])
	})

	const refImage = "https://media.example/reference.png"
	const refVideo = "https://media.example/clip.mp4"
	const refAudio = "https://media.example/voice.mp3"

	t.Run("seedance-2-5 480p-eco omits resolution and forwards image+audio", func(t *testing.T) {
		before := h.attemptCount()
		resp := h.submit(t, "/v1/video/generations", "", map[string]any{
			"model":        "seedance-2-5@seedance-2-5-480p-eco",
			"operation":    "video_multi_ref",
			"prompt":       "lantern light",
			"duration":     6,
			"aspect_ratio": "16:9",
			"images":       []string{refImage},
			"audio_urls":   []string{refAudio},
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		attempts := h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "s25-480p-eco", attempts[0].key)
		assert.Equal(t, "/v1/videos", attempts[0].path)
		assert.Equal(t, "BT-2.5-480p", attempts[0].body["model"])
		assert.Equal(t, "480p", attempts[0].body["resolution"])
		assert.EqualValues(t, 6, attempts[0].body["seconds"])
		assert.Equal(t, []any{refImage}, attempts[0].body["images"])
		assert.Equal(t, []any{refAudio}, attempts[0].body["audio_urls"])
		assert.NotContains(t, attempts[0].body, "operation")
	})

	t.Run("seedance-2-5 480p-eco rejects video_urls capability mismatch", func(t *testing.T) {
		h.requireMismatch(t, "/v1/video/generations", "", map[string]any{
			"model":        "seedance-2-5@seedance-2-5-480p-eco",
			"operation":    "video_multi_ref",
			"prompt":       "lantern light",
			"duration":     6,
			"aspect_ratio": "16:9",
			"images":       []string{refImage},
			"video_urls":   []string{refVideo},
		})
	})

	t.Run("seedance-2-5 1080p-plus forwards multimodal images, video_urls, and audio_urls", func(t *testing.T) {
		before := h.attemptCount()
		resp := h.submit(t, "/v1/videos", "", map[string]any{
			"model":        "seedance-2-5@seedance-2-5-1080p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "rainstorm",
			"duration":     8,
			"aspect_ratio": "16:9",
			"images":       []string{refImage},
			"video_urls":   []string{refVideo},
			"audio_urls":   []string{refAudio},
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		attempts := h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "s25-1080p-plus", attempts[0].key)
		assert.Equal(t, "/v1/videos", attempts[0].path)
		assert.Equal(t, "sd-2.5-1080p-plus", attempts[0].body["model"])
		assert.Equal(t, "1080p", attempts[0].body["resolution"])
		assert.EqualValues(t, 8, attempts[0].body["seconds"])
		assert.Equal(t, []any{refVideo}, attempts[0].body["video_urls"])
		assert.Equal(t, []any{refAudio}, attempts[0].body["audio_urls"])
	})

	t.Run("seedance-2-5 1080p-plus forwards pure video_urls without images and rejects zero references", func(t *testing.T) {
		before := h.attemptCount()
		resp := h.submit(t, "/v1/videos", "", map[string]any{
			"model":        "seedance-2-5@seedance-2-5-1080p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "recolor jacket blue",
			"duration":     5,
			"aspect_ratio": "9:16",
			"video_urls":   []string{refVideo},
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		attempts := h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "s25-1080p-plus", attempts[0].key)
		assert.Equal(t, []any{refVideo}, attempts[0].body["video_urls"])
		assert.NotContains(t, attempts[0].body, "images")

		start := h.attemptCount()
		beforeBal, err := h.readBalances("/v1/videos", "")
		require.NoError(t, err)
		emptyResp := h.submit(t, "/v1/videos", "", map[string]any{
			"model":        "seedance-2-5@seedance-2-5-1080p-plus",
			"operation":    "video_multi_ref",
			"prompt":       "empty ref",
			"duration":     5,
			"aspect_ratio": "9:16",
		})
		require.Equal(t, http.StatusBadRequest, emptyResp.Code, emptyResp.Body.String())
		assert.Equal(t, start, h.attemptCount())
		afterBal, err := h.readBalances("/v1/videos", "")
		require.NoError(t, err)
		assert.Equal(t, beforeBal, afterBal)
	})

	t.Run("seedance-2-5-flash native 480p route executes video_edit and video_extend", func(t *testing.T) {
		for _, tc := range []struct {
			op, taskType string
			dur          int
		}{
			{"video_edit", "edit", -1},
			{"video_extend", "extend", 5},
		} {
			before := h.attemptCount()
			resp := h.submit(t, "/v1/video/generations", "", map[string]any{
				"model":      "seedance-2-5-flash@seedance-2-5-flash-480p",
				"operation":  tc.op,
				"prompt":     tc.op + " source clip",
				"duration":   tc.dur,
				"resolution": "480p",
				"video_urls": []string{refVideo},
			})
			require.Equal(t, http.StatusOK, resp.Code, "%s: %s", tc.op, resp.Body.String())
			attempts := h.attemptsFrom(before)
			require.Len(t, attempts, 1)
			assert.Equal(t, "flash-480p-native", attempts[0].key)
			assert.Equal(t, "/v1/videos/generations", attempts[0].path)
			assert.Equal(t, tc.taskType, attempts[0].body["omni_reference_task_type"])
			assert.EqualValues(t, tc.dur, attempts[0].body["duration"])
			assert.Equal(t, []any{refVideo}, attempts[0].body["video_urls"])
		}
	})

	t.Run("seedance-2-5 720p accepts image alias for first_frame on /v1/videos", func(t *testing.T) {
		before := h.attemptCount()
		resp := h.submit(t, "/v1/videos", "", map[string]any{
			"model":        "seedance-2-5@seedance-2-5-720p",
			"operation":    "first_frame",
			"prompt":       "animate frame",
			"duration":     6,
			"aspect_ratio": "adaptive",
			"image":        refImage,
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		attempts := h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "s25-720p", attempts[0].key)
		assert.Equal(t, "/v1/videos", attempts[0].path)
		assert.Equal(t, "sd-2.5-720p-pro", attempts[0].body["model"])
		assert.Equal(t, "720p", attempts[0].body["resolution"])
		assert.EqualValues(t, 6, attempts[0].body["seconds"])
		assert.Equal(t, refImage, attempts[0].body["input_reference"])
		assert.NotContains(t, attempts[0].body, "image")
	})

	t.Run("seedance-2-5 720p rejects conflicting image and input_reference with zero upstream calls", func(t *testing.T) {
		start := h.attemptCount()
		beforeBal, err := h.readBalances("/v1/videos", "")
		require.NoError(t, err)
		resp := h.submit(t, "/v1/videos", "", map[string]any{
			"model":           "seedance-2-5@seedance-2-5-720p",
			"operation":       "first_frame",
			"prompt":          "conflict",
			"duration":        6,
			"image":           refImage,
			"input_reference": refImage,
		})
		require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
		assert.Equal(t, start, h.attemptCount())
		afterBal, err := h.readBalances("/v1/videos", "")
		require.NoError(t, err)
		assert.Equal(t, beforeBal, afterBal)
	})

	t.Run("seedance-2-5-flash without explicit group selects tier group on /v1/video/generations", func(t *testing.T) {
		before := h.attemptCount()
		resp := h.submit(t, "/v1/video/generations", "", map[string]any{
			"model":        "seedance-2-5-flash",
			"operation":    "text_to_video",
			"prompt":       "mountain sunrise",
			"duration":     5,
			"resolution":   "480p",
			"aspect_ratio": "16:9",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		attempts := h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "flash-480p-native", attempts[0].key)
		assert.Equal(t, "/v1/videos/generations", attempts[0].path)
		assert.Equal(t, "seedance-2-5-flash", attempts[0].body["model"])
		assert.Equal(t, "480p", attempts[0].body["resolution"])
		assert.Equal(t, "seedance-2-5-flash-480p", h.latestTask(t).Group)
	})

	t.Run("seedance-2-5-flash explicit eco group bypasses tier selector and injects resolution", func(t *testing.T) {
		before := h.attemptCount()
		resp := h.submit(t, "/v1/video/generations", "", map[string]any{
			"model":        "seedance-2-5-flash@seedance-2-5-flash-480p-eco",
			"operation":    "text_to_video",
			"prompt":       "desert dune",
			"duration":     5,
			"aspect_ratio": "16:9",
		})
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		attempts := h.attemptsFrom(before)
		require.Len(t, attempts, 1)
		assert.Equal(t, "flash-480p-eco", attempts[0].key)
		assert.Equal(t, "/v1/videos", attempts[0].path)
		assert.Equal(t, "jiuyue-sd25-flash-480p", attempts[0].body["model"])
		assert.Equal(t, "480p", attempts[0].body["resolution"])
		assert.Equal(t, "seedance-2-5-flash-480p-eco", h.latestTask(t).Group)
	})

	t.Run("seedance-2-5-flash 720p-eco rejects video_edit, 1080p, and 480p mismatch with zero upstream calls", func(t *testing.T) {
		h.requireMismatch(t, "/v1/videos", "", map[string]any{
			"model":        "seedance-2-5-flash@seedance-2-5-flash-720p-eco",
			"operation":    "text_to_video",
			"prompt":       "mismatched resolution",
			"duration":     5,
			"resolution":   "480p",
			"aspect_ratio": "16:9",
		})
		for _, payload := range []map[string]any{
			{
				"model":      "seedance-2-5-flash@seedance-2-5-flash-720p-eco",
				"operation":  "video_edit",
				"prompt":     "edit clip",
				"duration":   5,
				"video_urls": []string{refVideo},
			},
			{
				"model":        "seedance-2-5-flash@seedance-2-5-flash-720p-eco",
				"operation":    "text_to_video",
				"prompt":       "too high res",
				"duration":     5,
				"resolution":   "1080p",
				"aspect_ratio": "16:9",
			},
		} {
			start := h.attemptCount()
			beforeBal, err := h.readBalances("/v1/videos", "")
			require.NoError(t, err)
			resp := h.submit(t, "/v1/videos", "", payload)
			require.Equal(t, http.StatusBadRequest, resp.Code, resp.Body.String())
			assert.Equal(t, start, h.attemptCount())
			afterBal, err := h.readBalances("/v1/videos", "")
			require.NoError(t, err)
			assert.Equal(t, beforeBal, afterBal)
		}
	})
}

func TestSeedance25MixedProtocolGroupSelectsMultimodalDecoder(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	require.NoError(t, model.DB.Where("model = ?", "seedance-2-5").Delete(&model.Ability{}).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video":"tiered_expr","seedance-2-5":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.283)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"legacy-eco":0.2,"mixed-pro":0.55}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","legacy-eco":"Legacy Eco","mixed-pro":"Mixed Pro"}`))

	legacyEcoID := h.addSyntheticChannel(t, "legacy-eco-ch", "seedance-2-5", "legacy-eco", "fixture-eco-480p", constant.ChannelTypeOpenAI, 10)
	mixedNativeID := h.addSyntheticChannel(t, "mixed-native-ch", "seedance-2-5", "mixed-pro", "seedance-2-5", constant.ChannelTypeApiMart, 20)
	mixedOpenAIID := h.addSyntheticChannel(t, "mixed-openai-ch", "seedance-2-5", "mixed-pro", "sd-2.5-720p-pro", constant.ChannelTypeOpenAI, 10)

	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[
		{"channel_id":%[2]d,"channel_type":%[5]d,"profile":"seedance25_openai_video","upstream_model":"fixture-eco-480p","base_url":%[1]q,"evidence":"fixture",
		 "operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"min":1,"max":1}],
		  "parameters":[{"name":"duration","fixed":30},{"name":"aspect_ratio","fixed":"9:16"},{"name":"resolution","fixed":"480p"}]}]},
		{"channel_id":%[3]d,"channel_type":%[6]d,"profile":"apimart_video","request_model":"seedance-2-5","upstream_model":"seedance-2-5","base_url":%[1]q,"evidence":"fixture",
		 "operations":[{"id":"text_to_video","parameters":[{"name":"duration"},{"name":"resolution","fixed":"720p"},{"name":"aspect_ratio"}]}]},
		{"channel_id":%[4]d,"channel_type":%[5]d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-720p-pro","base_url":%[1]q,"evidence":"fixture",
		 "operations":[{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}]}
	]}}`, h.upstreamURL, legacyEcoID, mixedNativeID, mixedOpenAIID, constant.ChannelTypeOpenAI, constant.ChannelTypeApiMart)

	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	// Unheaded /v1/video/generations stays on native apimart_video for the mixed group.
	start := h.attemptCount()
	nativeResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":        "seedance-2-5@mixed-pro",
		"operation":    "text_to_video",
		"prompt":       "native route",
		"duration":     6,
		"resolution":   "720p",
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, nativeResp.Code, nativeResp.Body.String())
	attempts := h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "mixed-native-ch", attempts[0].key)
	assert.Equal(t, "/v1/videos/generations", attempts[0].path)

	// /v1/videos and explicit openai_video header must select SeedanceMultimodalOpenAIDecoder
	// instead of falling back to legacy Seedance25OpenAIDecoder even though legacyEco is configured.
	for _, tc := range []struct {
		path, protocol string
	}{
		{"/v1/videos", ""},
		{"/v1/video/generations", modelcontracts.VideoProtocolOpenAI},
	} {
		before := h.attemptCount()
		resp := h.submitWithProtocol(t, tc.path, "", tc.protocol, map[string]any{
			"model":        "seedance-2-5@mixed-pro",
			"operation":    "text_to_video",
			"prompt":       "multimodal openai route",
			"duration":     6,
			"aspect_ratio": "16:9",
		})
		require.Equal(t, http.StatusOK, resp.Code, "%s: %s", tc.path, resp.Body.String())
		got := h.attemptsFrom(before)
		require.Len(t, got, 1)
		assert.Equal(t, "mixed-openai-ch", got[0].key)
		assert.Equal(t, "/v1/videos", got[0].path)
		assert.Equal(t, "sd-2.5-720p-pro", got[0].body["model"])
		assert.Equal(t, "720p", got[0].body["resolution"])
		assert.Equal(t, "16:9", got[0].body["aspect_ratio"])
		assert.EqualValues(t, 6, got[0].body["seconds"])
	}
}

func TestWan30AndMiniMaxH3MultiGroupCapabilities(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}
	autodlSource, err := builtinplugins.Source("autodl")
	require.NoError(t, err)
	_, err = jsplugin.DefaultRegistry.RegisterFactory(autodlSource, jsplugin.Options{Key: "autodl"})
	require.NoError(t, err)

	type stubAutodlResponse struct {
		status      int
		contentType string
		body        string
	}
	var autodlMu sync.Mutex
	var autodlPaths []string
	var autodlQueue []stubAutodlResponse
	autodlServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		autodlMu.Lock()
		autodlPaths = append(autodlPaths, r.URL.Path)
		var next *stubAutodlResponse
		if len(autodlQueue) > 0 {
			item := autodlQueue[0]
			autodlQueue = autodlQueue[1:]
			next = &item
		}
		autodlMu.Unlock()
		if next != nil {
			if next.contentType != "" {
				w.Header().Set("Content-Type", next.contentType)
			}
			w.WriteHeader(next.status)
			_, _ = io.WriteString(w, next.body)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"code":0,"data":{"task_id":"autodl-task-1","status":"QUEUED"}}`)
	}))
	t.Cleanup(autodlServer.Close)

	require.NoError(t, model.DB.Where("model IN ?", []string{"seedance-2-5-flash", "wan-3.0", "minimax-h3-video"}).Delete(&model.Ability{}).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video":"tiered_expr","seedance-2-5":"tiered_expr","seedance-2-5-flash":"tiered_expr","wan-3.0":"tiered_expr","minimax-h3-video":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video":"tier(\"duration\", u(\"seconds\") * 0.01)","seedance-2-5":"tier(\"duration\", u(\"seconds\") * 0.283)","seedance-2-5-flash":"u(\"resolution\") == \"480p\" ? tier(\"480p\", u(\"seconds\") * 0.080056) : tier(\"720p\", u(\"seconds\") * 0.18)","wan-3.0":"u(\"resolution\") == \"480P\" ? tier(\"480P\", u(\"seconds\") * 0.044118) : u(\"resolution\") == \"1080P\" ? tier(\"1080P\", u(\"seconds\") * 0.176471) : tier(\"720P\", u(\"seconds\") * 0.088235)","minimax-h3-video":"u(\"resolution\") == \"1440p\" ? tier(\"1440p\", u(\"seconds\") * 0.035) : u(\"resolution\") == \"1088p\" ? tier(\"1088p\", u(\"seconds\") * 0.03) : u(\"resolution\") == \"768p\" ? tier(\"768p\", u(\"seconds\") * 0.025) : u(\"resolution\") == \"736p\" ? tier(\"736p\", u(\"seconds\") * 0.025) : tier(\"480p\", u(\"seconds\") * 0.025)"}`,
	}))
	groupRatioMap := map[string]float64{
		"default":                        1,
		"seedance-2-5-flash-480p":        0.45,
		"wan-3.0-720p":                   1,
		"wan-3.0-1080p":                  1.5,
		"wan-3.0-standard":               1,
		"minimax-h3-video-creative":      1,
		"minimax-h3-video-digital-human": 1,
		"minimax-h3-video-short-drama":   1,
	}
	usableGroupMap := map[string]string{
		"default":                        "Default",
		"seedance-2-5-flash-480p":        "Seedance 2.5 Flash 480p 档",
		"wan-3.0-720p":                   "Wan 3.0 720p 档",
		"wan-3.0-1080p":                  "Wan 3.0 1080p 档",
		"wan-3.0-standard":               "Wan 3.0 标准档",
		"minimax-h3-video-creative":      "H3 文生创意",
		"minimax-h3-video-digital-human": "H3 数字人口播",
		"minimax-h3-video-short-drama":   "H3 短剧分镜",
	}
	ratioBytes, err := common.Marshal(groupRatioMap)
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(ratioBytes)))
	usableBytes, err := common.Marshal(usableGroupMap)
	require.NoError(t, err)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(string(usableBytes)))

	chFlashDefault := h.addSyntheticChannel(t, "flash-default", "seedance-2-5-flash", "default", "seedance-2-5-flash", constant.ChannelTypeApiMart, 10)
	chFlash480 := h.addSyntheticChannel(t, "flash-tier-480", "seedance-2-5-flash", "seedance-2-5-flash-480p", "jiuyue-sd25-flash-480p", constant.ChannelTypeOpenAI, 10)
	chWan720 := h.addSyntheticChannel(t, "wan-720", "wan-3.0", "wan-3.0-720p", "wan30-720p", constant.ChannelTypeOpenAI, 10)
	chWan1080 := h.addSyntheticChannel(t, "wan-1080", "wan-3.0", "wan-3.0-1080p", "wan30-1080p-fast", constant.ChannelTypeOpenAI, 10)
	chWanStd := h.addSyntheticChannel(t, "wan-std", "wan-3.0", "wan-3.0-standard", "wan3.0-text-to-video", constant.ChannelTypeApiMart, 10)

	addAutoDLChannel := func(key, group, workflow string) int {
		mapping, err := common.Marshal(map[string]string{"minimax-h3-video": workflow})
		require.NoError(t, err)
		pluginSetting := `{"task_plugin_key":"autodl"}`
		priority := int64(10)
		ch := model.Channel{
			Type: constant.ChannelTypeTaskPlugin, Key: key, Name: key, Models: "minimax-h3-video", Group: group,
			BaseURL: &autodlServer.URL, Status: common.ChannelStatusEnabled, Priority: &priority, AutoBan: common.GetPointer(0),
			ModelMapping: common.GetPointer(string(mapping)), Setting: &pluginSetting,
		}
		require.NoError(t, model.DB.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(nil))
		return ch.Id
	}
	chH3Creative := addAutoDLChannel("h3-creative", "minimax-h3-video-creative", "minimax_h3_lightx2v_no_pic")
	chH3Digital := addAutoDLChannel("h3-digital", "minimax-h3-video-digital-human", "minimax_h3_image_audio_to_video")
	chH3Drama := addAutoDLChannel("h3-drama", "minimax-h3-video-short-drama", "minimax_h3_802")

	rulesDoc := fmt.Sprintf(`{"models":{
		"seedance-2-5-flash":[
			{"channel_id":%[4]d,"channel_type":%[3]d,"profile":"apimart_video","request_model":"seedance-2-5-flash","upstream_model":"seedance-2-5-flash","base_url":%[1]q,"evidence":"fixture","operations":[
				{"id":"text_to_video"},{"id":"video_edit","parameters":[{"name":"duration","fixed":-1},{"name":"resolution"},{"name":"aspect_ratio"}]}
			]},
			{"channel_id":%[5]d,"channel_type":%[2]d,"profile":"seedance_openai_video","upstream_model":"jiuyue-sd25-flash-480p","base_url":%[1]q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16","1:1"]}]}
			]}
		],
		"wan-3.0":[
			{"channel_id":%[6]d,"channel_type":%[2]d,"profile":"wan_openai_video","upstream_model":"wan30-720p","base_url":%[1]q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]},
				{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]}
			]},
			{"channel_id":%[7]d,"channel_type":%[2]d,"profile":"wan_openai_video","upstream_model":"wan30-1080p-fast","base_url":%[1]q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["1080P"],"fixed":"1080P"},{"name":"aspect_ratio"}]}
			]},
			{"channel_id":%[8]d,"channel_type":%[3]d,"profile":"apimart_video","upstream_model":"wan3.0-text-to-video","base_url":%[1]q,"evidence":"fixture","operations":[
				{"id":"text_to_video"},{"id":"first_last_frame"}
			]}
		],
		"minimax-h3-video":[
			{"channel_id":%[10]d,"channel_type":%[9]d,"profile":"autodl_h3_video","upstream_model":"minimax_h3_lightx2v_no_pic","base_url":%[13]q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":1,"maximum":15},{"name":"resolution","type":"enum","enum":["480p","768p"]},{"name":"aspect_ratio"}]}
			]},
			{"channel_id":%[11]d,"channel_type":%[9]d,"profile":"autodl_h3_video","upstream_model":"minimax_h3_image_audio_to_video","base_url":%[13]q,"evidence":"fixture","operations":[
				{"id":"digital_human","parameters":[{"name":"duration","minimum":1,"maximum":15},{"name":"resolution","type":"enum","enum":["480p","768p"]},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]},
			{"channel_id":%[12]d,"channel_type":%[9]d,"profile":"autodl_h3_video","upstream_model":"minimax_h3_802","base_url":%[13]q,"evidence":"fixture","operations":[
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":9}],"parameters":[{"name":"duration","minimum":1,"maximum":15},{"name":"resolution","type":"enum","enum":["480p","768p","1088p","1440p"]},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		]
	}}`, h.upstreamURL, constant.ChannelTypeOpenAI, constant.ChannelTypeApiMart,
		chFlashDefault, chFlash480, chWan720, chWan1080, chWanStd,
		constant.ChannelTypeTaskPlugin, chH3Creative, chH3Digital, chH3Drama, autodlServer.URL)

	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	flashPricingResp, wanContractResp := h.syntheticCatalogResponses(t, "wan-3.0")
	wanRow := flashPricingResp["data"].([]map[string]any)[0]
	for _, row := range flashPricingResp["data"].([]map[string]any) {
		switch row["model_name"] {
		case "seedance-2-5-flash":
			flashQuoteGroups := row["billing_quote"].(map[string]any)["groups"].(map[string]any)
			assert.Len(t, flashQuoteGroups["seedance-2-5-flash-480p"].(map[string]any)["tiers"].([]any), 1)
			assert.Len(t, flashQuoteGroups["default"].(map[string]any)["tiers"].([]any), 2)
		case "wan-3.0":
			wanRow = row
		}
	}
	wanQuoteGroups := wanRow["billing_quote"].(map[string]any)["groups"].(map[string]any)
	wan720Tiers := wanQuoteGroups["wan-3.0-720p"].(map[string]any)["tiers"].([]any)
	require.Len(t, wan720Tiers, 1)
	assert.Equal(t, "720P", wan720Tiers[0].(map[string]any)["when"].(map[string]any)["resolution"])
	wan1080Tiers := wanQuoteGroups["wan-3.0-1080p"].(map[string]any)["tiers"].([]any)
	require.Len(t, wan1080Tiers, 1)
	assert.Equal(t, "1080P", wan1080Tiers[0].(map[string]any)["when"].(map[string]any)["resolution"])
	assert.Len(t, wanQuoteGroups["wan-3.0-standard"].(map[string]any)["tiers"].([]any), 3)
	wanView := wanContractResp["data"].(map[string]any)["effective_video"].(map[string]any)
	wanGroups := wanView["groups"].(map[string]any)
	assert.ElementsMatch(t, []string{"wan-3.0-720p", "wan-3.0-1080p", "wan-3.0-standard"}, slices.Collect(maps.Keys(wanGroups)))

	h3PricingResp, h3ContractResp := h.syntheticCatalogResponses(t, "minimax-h3-video")
	var h3Row map[string]any
	for _, row := range h3PricingResp["data"].([]map[string]any) {
		if row["model_name"] == "minimax-h3-video" {
			h3Row = row
			break
		}
	}
	require.NotNil(t, h3Row)
	h3View := h3ContractResp["data"].(map[string]any)["effective_video"].(map[string]any)
	assert.Equal(t, h3View, h3Row["effective_video"])
	h3Groups := h3View["groups"].(map[string]any)
	assert.Equal(t, modelcontracts.VideoProtocolOpenAI, h3Groups["minimax-h3-video-creative"].([]any)[0].(map[string]any)["gateway_protocol"])
	h3QuoteGroups := h3Row["billing_quote"].(map[string]any)["groups"].(map[string]any)
	assert.Len(t, h3QuoteGroups["minimax-h3-video-creative"].(map[string]any)["tiers"].([]any), 2)
	assert.Len(t, h3QuoteGroups["minimax-h3-video-short-drama"].(map[string]any)["tiers"].([]any), 4)

	// Flash without explicit group + resolution 480p routes automatically to OpenAI 480p tier and bills at the 480p tier.
	beforeFlash, err := h.readBalances("/v1/video/generations", "")
	require.NoError(t, err)
	start := h.attemptCount()
	flashResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":        "seedance-2-5-flash",
		"operation":    "text_to_video",
		"prompt":       "flash tier",
		"duration":     5,
		"resolution":   "480p",
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, flashResp.Code, flashResp.Body.String())
	attempts := h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "flash-tier-480", attempts[0].key)
	assert.Equal(t, "/v1/videos", attempts[0].path)
	afterFlash, err := h.readBalances("/v1/video/generations", "")
	require.NoError(t, err)
	expectedFlashQuota := common.QuotaRound(5 * 0.080056 * 0.45 * common.QuotaPerUnit)
	assert.Equal(t, expectedFlashQuota, beforeFlash.wallet-afterFlash.wallet)
	taskFlash := h.latestTask(t)
	require.NotNil(t, taskFlash.PrivateData.BillingContext)
	require.NotNil(t, taskFlash.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, "480p", taskFlash.PrivateData.BillingContext.TieredSnapshot.UsageFacts["resolution"])
	assert.Equal(t, "480p", taskFlash.PrivateData.BillingContext.TieredSnapshot.EstimatedTier)

	// Wan 3.0 auto-tier routes 720p on /v1/video/generations and 1080p on /v1/videos to OpenAI.
	beforeWan720, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	start = h.attemptCount()
	wan720Resp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":      "wan-3.0",
		"prompt":     "wan 720",
		"duration":   5,
		"resolution": "720p",
	})
	require.Equal(t, http.StatusOK, wan720Resp.Code, wan720Resp.Body.String())
	attempts = h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "wan-720", attempts[0].key)
	assert.Equal(t, "/v1/videos", attempts[0].path)
	afterWan720, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	expectedWan720Quota := common.QuotaRound(5 * 0.088235 * 1 * common.QuotaPerUnit)
	assert.Equal(t, expectedWan720Quota, beforeWan720.wallet-afterWan720.wallet)
	taskWan720 := h.latestTask(t)
	require.NotNil(t, taskWan720.PrivateData.BillingContext)
	require.NotNil(t, taskWan720.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, "720P", taskWan720.PrivateData.BillingContext.TieredSnapshot.UsageFacts["resolution"])

	start = h.attemptCount()
	wanStdResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":            "wan-3.0@wan-3.0-standard",
		"operation":        "first_last_frame",
		"prompt":           "morph",
		"duration":         5,
		"resolution":       "480p",
		"image_with_roles": []any{map[string]any{"url": "https://media.example/1.png", "role": "first"}, map[string]any{"url": "https://media.example/2.png", "role": "last"}},
	})
	require.Equal(t, http.StatusOK, wanStdResp.Code, wanStdResp.Body.String())
	attempts = h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "wan-std", attempts[0].key)
	assert.Equal(t, "/v1/videos/generations", attempts[0].path)

	// OpenAI Wan 3.0 1080p group must bill against the 1080P expression branch and preserve quota after poll.
	beforeWan1080, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	start = h.attemptCount()
	wan1080Resp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":    "wan-3.0@wan-3.0-1080p",
		"prompt":   "wan 1080",
		"duration": 5,
	})
	require.Equal(t, http.StatusOK, wan1080Resp.Code, wan1080Resp.Body.String())
	attempts = h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "wan-1080", attempts[0].key)
	assert.Equal(t, "/v1/videos", attempts[0].path)
	assert.Equal(t, "1080p", attempts[0].body["resolution"])
	assert.EqualValues(t, 5, attempts[0].body["seconds"])
	afterWan1080, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	expectedWan1080Quota := common.QuotaRound(5 * 0.176471 * 1.5 * common.QuotaPerUnit)
	assert.Equal(t, expectedWan1080Quota, beforeWan1080.wallet-afterWan1080.wallet)
	taskWan1080 := h.latestTask(t)
	assert.Equal(t, expectedWan1080Quota, taskWan1080.Quota)
	require.NotNil(t, taskWan1080.PrivateData.BillingContext)
	require.NotNil(t, taskWan1080.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, "1080P", taskWan1080.PrivateData.BillingContext.TieredSnapshot.UsageFacts["resolution"])
	assert.EqualValues(t, 5, taskWan1080.PrivateData.BillingContext.TieredSnapshot.UsageFacts["seconds"])
	require.NoError(t, service.UpdateVideoTasks(t.Context(), taskWan1080.Platform, map[int][]string{taskWan1080.ChannelId: {taskWan1080.GetUpstreamTaskID()}}, map[string]*model.Task{taskWan1080.GetUpstreamTaskID(): &taskWan1080}))
	afterPollWan1080, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	assert.Equal(t, afterWan1080.wallet, afterPollWan1080.wallet)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), h.latestTask(t).Status)

	// Explicit completion seconds settle at the preserved 1080P rate while still ignoring wall-clock duration.
	beforeWan1080Actual, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	wan1080ActualResp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":    "wan-3.0@wan-3.0-1080p",
		"prompt":   "wan 1080 actual seconds",
		"duration": 5,
	})
	require.Equal(t, http.StatusOK, wan1080ActualResp.Code, wan1080ActualResp.Body.String())
	taskWan1080Actual := h.latestTask(t)
	require.NoError(t, service.UpdateVideoTasks(t.Context(), taskWan1080Actual.Platform, map[int][]string{taskWan1080Actual.ChannelId: {taskWan1080Actual.GetUpstreamTaskID()}}, map[string]*model.Task{taskWan1080Actual.GetUpstreamTaskID(): &taskWan1080Actual}))
	afterPollWan1080Actual, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	expectedWan1080ActualQuota := common.QuotaRound(8 * 0.176471 * 1.5 * common.QuotaPerUnit)
	assert.Equal(t, expectedWan1080ActualQuota, beforeWan1080Actual.wallet-afterPollWan1080Actual.wallet)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), h.latestTask(t).Status)

	// OpenAI Wan 3.0 720p decoder rejects last_frame, while 1080p fails capability filtering on first_frame.
	wanLastFrameResp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":           "wan-3.0@wan-3.0-720p",
		"prompt":          "bad frames",
		"duration":        5,
		"input_reference": "https://media.example/1.png",
		"last_frame":      "https://media.example/2.png",
	})
	require.Equal(t, http.StatusBadRequest, wanLastFrameResp.Code, wanLastFrameResp.Body.String())
	assert.Contains(t, wanLastFrameResp.Body.String(), "first_last_frame is not supported on this Wan 3.0 OpenAI route")

	h.requireMismatch(t, "/v1/videos", "", map[string]any{
		"model":           "wan-3.0@wan-3.0-1080p",
		"prompt":          "first frame unsupported on 1080p fixture",
		"duration":        5,
		"input_reference": "https://media.example/1.png",
	})

	// MiniMax H3 AutoDL routes text_to_video and promptless digital_human, and rejects
	// mismatched capabilities or wrong protocol headers before calling upstream.
	h3CreativeResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":      "minimax-h3-video@minimax-h3-video-creative",
		"prompt":     "lantern night",
		"duration":   5,
		"resolution": "768p",
	})
	require.Equal(t, http.StatusOK, h3CreativeResp.Code, h3CreativeResp.Body.String())

	h3DigitalResp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "minimax-h3-video@minimax-h3-video-digital-human",
		"ref_image_0":  "https://media.example/portrait.png",
		"ref_audio_0":  "https://media.example/voice.mp3",
		"resolution":   "480p",
		"aspect_ratio": "9:16",
		"seconds":      5,
	})
	require.Equal(t, http.StatusOK, h3DigitalResp.Code, h3DigitalResp.Body.String())

	autodlMu.Lock()
	recordedPaths := slices.Clone(autodlPaths)
	autodlMu.Unlock()
	require.Len(t, recordedPaths, 2)
	assert.Contains(t, recordedPaths[0], "minimax_h3_lightx2v_no_pic")
	assert.Contains(t, recordedPaths[1], "minimax_h3_image_audio_to_video")

	h.requireMismatch(t, "/v1/video/generations", "", map[string]any{
		"model":      "minimax-h3-video@minimax-h3-video-creative",
		"prompt":     "too high res",
		"duration":   5,
		"resolution": "1088p",
	})

	h3WrongProtoResp := h.submitWithProtocol(t, "/v1/video/generations", "", modelcontracts.VideoProtocolGenerations, map[string]any{
		"model":      "minimax-h3-video@minimax-h3-video-creative",
		"prompt":     "wrong proto header",
		"duration":   5,
		"resolution": "768p",
	})
	require.Equal(t, http.StatusServiceUnavailable, h3WrongProtoResp.Code, h3WrongProtoResp.Body.String())

	// Digital-human transient HTML 502 recovers on retry and charges once.
	beforeRecoverBal, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	autodlMu.Lock()
	autodlPaths = nil
	autodlQueue = []stubAutodlResponse{
		{status: http.StatusBadGateway, contentType: "text/html; charset=utf-8", body: "<html><body><h1>502 Bad Gateway</h1>cloudflare</body></html>"},
		{status: http.StatusOK, contentType: "application/json", body: `{"code":0,"data":{"task_id":"autodl-task-recovered","status":"QUEUED"}}`},
	}
	autodlMu.Unlock()
	recoveredResp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "minimax-h3-video@minimax-h3-video-digital-human",
		"ref_image_0":  "https://media.example/portrait.png",
		"ref_audio_0":  "https://media.example/voice.mp3",
		"resolution":   "480p",
		"aspect_ratio": "9:16",
		"seconds":      5,
	})
	require.Equal(t, http.StatusOK, recoveredResp.Code, recoveredResp.Body.String())
	autodlMu.Lock()
	assert.Len(t, autodlPaths, 2)
	autodlMu.Unlock()
	afterRecoverBal, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	expectedH3Charge := common.QuotaRound(5 * 0.025 * common.QuotaPerUnit)
	assert.Equal(t, beforeRecoverBal.wallet-expectedH3Charge, afterRecoverBal.wallet)
	assert.Equal(t, beforeRecoverBal.tokenRemaining-expectedH3Charge, afterRecoverBal.tokenRemaining)

	// Persistent HTML 502 returns a sanitized gateway error and refunds the pre-consumed quota.
	var tasksBefore502 int64
	require.NoError(t, model.DB.Model(&model.Task{}).Where("user_id = ?", h.userID).Count(&tasksBefore502).Error)
	autodlMu.Lock()
	autodlPaths = nil
	autodlQueue = []stubAutodlResponse{
		{status: http.StatusBadGateway, contentType: "text/html; charset=utf-8", body: "<html><body><h1>502 Bad Gateway</h1>cloudflare</body></html>"},
		{status: http.StatusBadGateway, contentType: "text/html; charset=utf-8", body: "<html><body><h1>502 Bad Gateway</h1>cloudflare</body></html>"},
	}
	autodlMu.Unlock()
	failed502Resp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "minimax-h3-video@minimax-h3-video-digital-human",
		"ref_image_0":  "https://media.example/portrait.png",
		"ref_audio_0":  "https://media.example/voice.mp3",
		"resolution":   "480p",
		"aspect_ratio": "9:16",
		"seconds":      5,
	})
	require.Equal(t, http.StatusBadGateway, failed502Resp.Code, failed502Resp.Body.String())
	assert.Contains(t, failed502Resp.Body.String(), "upstream gateway error (HTTP 502 Bad Gateway)")
	assert.NotContains(t, failed502Resp.Body.String(), "<html")
	assert.NotContains(t, failed502Resp.Body.String(), "cloudflare")
	autodlMu.Lock()
	assert.Len(t, autodlPaths, 2)
	autodlMu.Unlock()
	require.Eventually(t, func() bool {
		afterFailBal, balErr := h.readBalances("/v1/videos", "")
		return balErr == nil && afterFailBal == afterRecoverBal
	}, 2*time.Second, 10*time.Millisecond, "failed 502 submission must refund pre-consumed wallet and token quota")
	var tasksAfter502 int64
	require.NoError(t, model.DB.Model(&model.Task{}).Where("user_id = ?", h.userID).Count(&tasksAfter502).Error)
	assert.Equal(t, tasksBefore502, tasksAfter502)
}

func TestHappyWanManagedCapabilityRoutingAndPricingDisplay(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	// Raise fixture balance so the 90s conservative video_edit pre-consume ($21.60 at 1080P $0.24/s) succeeds.
	const richQuota = 50000000
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", richQuota).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", h.userID).Update("remain_quota", richQuota).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"happywan":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"happywan":"u(\"resolution\") == \"480P\" ? tier(\"480P\", u(\"seconds\") * 0.06) : u(\"resolution\") == \"720P\" ? tier(\"720P\", u(\"seconds\") * 0.12) : tier(\"1080P\", u(\"seconds\") * 0.24)"}`,
	}))
	chID := h.addSyntheticChannel(t, "happywan-native", "happywan", "default", "happywan", constant.ChannelTypeApiMart, 20)

	rulesDoc := fmt.Sprintf(`{"models":{"happywan":[
		{"channel_id":%d,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":%q,"evidence":"happywan route fixture","operations":[
			{"id":"text_to_video"},
			{"id":"end_frame"},
			{"id":"video_edit","parameters":[{"name":"duration","fixed":-1},{"name":"resolution"},{"name":"aspect_ratio"},{"name":"generate_audio"}]}
		]}
	]}}`, chID, constant.ChannelTypeApiMart, h.upstreamURL)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	start := h.attemptCount()
	endFrameResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":            "happywan",
		"prompt":           "arrive at harbor",
		"duration":         5,
		"resolution":       "720p",
		"aspect_ratio":     "9:16",
		"generate_audio":   false,
		"image_with_roles": []any{map[string]any{"url": "https://media.example/end.png", "role": "last"}},
	})
	require.Equal(t, http.StatusOK, endFrameResp.Code, endFrameResp.Body.String())
	attempts := h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "happywan-native", attempts[0].key)
	assert.Equal(t, "/v1/videos/generations", attempts[0].path)
	assert.Equal(t, "happywan", attempts[0].body["model"])
	assert.Equal(t, "720P", attempts[0].body["resolution"])
	assert.Equal(t, "9:16", attempts[0].body["aspect_ratio"])
	assert.Equal(t, false, attempts[0].body["audio"])
	assert.NotContains(t, attempts[0].body, "operation")

	// Omitted duration on text_to_video holds the 45s smart-duration cap with AutoDurationBilling enabled.
	start = h.attemptCount()
	omittedDurResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":      "happywan",
		"prompt":     "slow cloud drift",
		"resolution": "480P",
	})
	require.Equal(t, http.StatusOK, omittedDurResp.Code, omittedDurResp.Body.String())
	attempts = h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.NotContains(t, attempts[0].body, "duration")
	omittedTask := h.latestTask(t)
	assert.Equal(t, 45*30000, omittedTask.Quota)
	require.NotNil(t, omittedTask.PrivateData.BillingContext)
	assert.True(t, omittedTask.PrivateData.BillingContext.AutoDurationBilling)
	require.NotNil(t, omittedTask.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, float64(45), omittedTask.PrivateData.BillingContext.TieredSnapshot.UsageFacts["seconds"])
	assert.Equal(t, "480P", omittedTask.PrivateData.BillingContext.TieredSnapshot.UsageFacts["resolution"])

	start = h.attemptCount()
	editResp := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":      "happywan",
		"operation":  "video_edit",
		"prompt":     "watercolor look",
		"video_urls": []any{"https://media.example/src.mp4"},
	})
	require.Equal(t, http.StatusOK, editResp.Code, editResp.Body.String())
	attempts = h.attemptsFrom(start)
	require.Len(t, attempts, 1)
	assert.Equal(t, "edit", attempts[0].body["omni_reference_task_type"])
	assert.Equal(t, float64(-1), attempts[0].body["duration"])
	editTask := h.latestTask(t)
	assert.Equal(t, 90*120000, editTask.Quota)
	require.NotNil(t, editTask.PrivateData.BillingContext)
	assert.True(t, editTask.PrivateData.BillingContext.AutoDurationBilling)
	require.NotNil(t, editTask.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, float64(90), editTask.PrivateData.BillingContext.TieredSnapshot.UsageFacts["seconds"])
	assert.Equal(t, "1080P", editTask.PrivateData.BillingContext.TieredSnapshot.UsageFacts["resolution"])

	// Excluded operations (first_frame is absent in this channel rule) must fail capability routing.
	h.requireMismatch(t, "/v1/video/generations", "", map[string]any{
		"model":            "happywan",
		"prompt":           "first frame",
		"image_with_roles": []any{map[string]any{"url": "https://media.example/first.png", "role": "first"}},
	})

	assert.Equal(t, "HappyWan", pricingModelDisplayName(model.Pricing{ModelName: "happywan"}))
	assert.Equal(t, "Image-to-Video (End Frame)", formatPricingOperationLabel("end_frame"))
	modality, category := pricingModelModality(model.Pricing{
		ModelName: "happywan",
		Contract: &modelcontracts.Contract{
			Operations: []modelcontracts.Operation{{ID: "end_frame"}},
		},
	})
	assert.Equal(t, "Video Generation", modality)
	assert.Equal(t, "MultimediaApplication", category)
}

func TestHappyWanOpenAIAndTaskGroupedRoutingAndBilling(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}

	const richQuota = 50000000
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", richQuota).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", h.userID).Update("remain_quota", richQuota).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"happywan":"tiered_expr","happywan-task":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"happywan":"u(\"resolution\") == \"480P\" ? tier(\"480P\", u(\"seconds\") * 0.05) : u(\"resolution\") == \"720P\" ? tier(\"720P\", u(\"seconds\") * 0.1) : tier(\"1080P\", u(\"seconds\") * 0.2)","happywan-task":"u(\"resolution\") == \"480P\" ? tier(\"480P\", u(\"units\") * 0.915033) : u(\"resolution\") == \"720P\" ? tier(\"720P\", u(\"units\") * 1.715686) : tier(\"1080P\", u(\"units\") * 2.859477)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
		"default": 1,
		"happywan-480p": 0.6536,
		"happywan-720p": 0.4085,
		"happywan-1080p": 0.473855,
		"happywan-task-480p": 1,
		"happywan-task-720p": 1,
		"happywan-task-1080p": 1
	}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{
		"default": "Default",
		"happywan-480p": "HappyWan 480P",
		"happywan-720p": "HappyWan 720P",
		"happywan-1080p": "HappyWan 1080P",
		"happywan-task-480p": "HappyWan Task 480P",
		"happywan-task-720p": "HappyWan Task 720P",
		"happywan-task-1080p": "HappyWan Task 1080P"
	}`))

	var mu sync.Mutex
	var hwAttempts []videoCapabilityAttempt
	taskByKey := map[string]string{
		"hw-openai-480":  "hw-task-480",
		"hw-openai-1080": "hw-task-1080",
		"hwt-openai-720": "hwt-task-720",
	}
	hwUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			mu.Lock()
			hwAttempts = append(hwAttempts, videoCapabilityAttempt{key: key, path: r.URL.Path})
			mu.Unlock()
			clip := "http://" + r.Host + "/fixtures/clip.mp4"
			switch key {
			case "hw-openai-1080":
				// Simulate upstreams omitting `seconds` in completed poll payloads.
				_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q}`, clip)
			case "hwt-openai-720":
				// Fixed-price SKU poll still echoing seconds must not switch billing to per-second.
				_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q,"seconds":5}`, clip)
			default:
				_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q,"seconds":4}`, clip)
			}
			return
		}
		var body map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &body))
		mu.Lock()
		hwAttempts = append(hwAttempts, videoCapabilityAttempt{key: key, path: r.URL.Path, body: body})
		mu.Unlock()
		taskID := taskByKey[key]
		if taskID == "" {
			taskID = "hw-task-generic"
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, taskID)
	}))
	t.Cleanup(hwUpstream.Close)

	addHappyWanOpenAIChannel := func(key, publicModel, group, upstreamModel string) int {
		mapping, err := common.Marshal(map[string]string{publicModel: upstreamModel})
		require.NoError(t, err)
		priority := int64(20)
		ch := model.Channel{
			Type: constant.ChannelTypeOpenAI, Key: key, Name: key, Models: publicModel, Group: group,
			BaseURL: &hwUpstream.URL, Status: common.ChannelStatusEnabled, Priority: &priority, AutoBan: common.GetPointer(0),
			ModelMapping: common.GetPointer(string(mapping)),
		}
		require.NoError(t, model.DB.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(nil))
		return ch.Id
	}

	chNative := h.addSyntheticChannel(t, "hw-native-default", "happywan", "default", "happywan", constant.ChannelTypeApiMart, 20)
	ch480 := addHappyWanOpenAIChannel("hw-openai-480", "happywan", "happywan-480p", "happywan-480-nv")
	ch1080 := addHappyWanOpenAIChannel("hw-openai-1080", "happywan", "happywan-1080p", "happywan-1080-nv")
	chTask480 := addHappyWanOpenAIChannel("hwt-openai-480", "happywan-task", "happywan-task-480p", "happywan-480-fixed-nv")
	chTask720 := addHappyWanOpenAIChannel("hwt-openai-720", "happywan-task", "happywan-task-720p", "happywan-720-fixed-nv")
	chTask1080 := addHappyWanOpenAIChannel("hwt-openai-1080", "happywan-task", "happywan-task-1080p", "happywan-1080-fixed-nv")

	openAIOps := func(res string) string {
		return fmt.Sprintf(`[
			{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["21:9","16:9","4:3","1:1","3:4","9:16"]}]},
			{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"first_last_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":0,"max":50},{"slot":"reference_audios","min":0,"max":10}],"parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["21:9","16:9","4:3","1:1","3:4","9:16"]}]}
		]`, res)
	}

	rulesDoc := fmt.Sprintf(`{"models":{
		"happywan":[
			{"channel_id":%d,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":%q,"evidence":"native","operations":[{"id":"text_to_video"},{"id":"video_edit","parameters":[{"name":"duration","fixed":-1},{"name":"resolution"},{"name":"aspect_ratio"},{"name":"generate_audio"}]}]},
			{"channel_id":%d,"channel_type":%d,"profile":"happywan_openai_video","upstream_model":"happywan-480-nv","base_url":%q,"evidence":"openai-480p","operations":%s},
			{"channel_id":%d,"channel_type":%d,"profile":"happywan_openai_video","upstream_model":"happywan-1080-nv","base_url":%q,"evidence":"openai-1080p","operations":%s}
		],
		"happywan-task":[
			{"channel_id":%d,"channel_type":%d,"profile":"happywan_openai_video","upstream_model":"happywan-480-fixed-nv","base_url":%q,"evidence":"task-480p","operations":%s},
			{"channel_id":%d,"channel_type":%d,"profile":"happywan_openai_video","upstream_model":"happywan-720-fixed-nv","base_url":%q,"evidence":"task-720p","operations":%s},
			{"channel_id":%d,"channel_type":%d,"profile":"happywan_openai_video","upstream_model":"happywan-1080-fixed-nv","base_url":%q,"evidence":"task-1080p","operations":%s}
		]
	}}`,
		chNative, constant.ChannelTypeApiMart, h.upstreamURL,
		ch480, constant.ChannelTypeOpenAI, hwUpstream.URL, openAIOps("480P"),
		ch1080, constant.ChannelTypeOpenAI, hwUpstream.URL, openAIOps("1080P"),
		chTask480, constant.ChannelTypeOpenAI, hwUpstream.URL, openAIOps("480P"),
		chTask720, constant.ChannelTypeOpenAI, hwUpstream.URL, openAIOps("720P"),
		chTask1080, constant.ChannelTypeOpenAI, hwUpstream.URL, openAIOps("1080P"),
	)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	// 1. Pricing & effective_video catalog projection for happywan-task.
	assert.Equal(t, "HappyWan Task", pricingModelDisplayName(model.Pricing{ModelName: "happywan-task"}))
	taskPricingResp, taskContractResp := h.syntheticCatalogResponses(t, "happywan-task")
	taskRow := taskPricingResp["data"].([]map[string]any)[0]
	taskQuote := taskRow["billing_quote"].(map[string]any)
	assert.Equal(t, "tiered", taskQuote["kind"])
	assert.Equal(t, "count", taskQuote["unit"])
	assert.Equal(t, "units", taskQuote["quantity_field"])
	taskQuoteGroups := taskQuote["groups"].(map[string]any)
	assert.Equal(t, 1.715686, taskQuoteGroups["happywan-task-720p"].(map[string]any)["tiers"].([]any)[0].(map[string]any)["unit_usd"])
	taskGroups := taskContractResp["data"].(map[string]any)["effective_video"].(map[string]any)["groups"].(map[string]any)
	res720 := videoFixtureParameter(taskGroups["happywan-task-720p"].([]any)[0].(map[string]any), "resolution")
	assert.Equal(t, "720P", res720["default"])
	assert.NotContains(t, res720, "required")

	// 2. happywan@happywan-480p first_frame with aspect_ratio="adaptive" omits aspect_ratio upstream.
	before480, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	resp480 := h.submit(t, "/v1/videos", "", map[string]any{
		"model":           "happywan@happywan-480p",
		"prompt":          "open the door",
		"duration":        4,
		"input_reference": "https://media.example/first.png",
		"aspect_ratio":    "adaptive",
	})
	require.Equal(t, http.StatusOK, resp480.Code, resp480.Body.String())
	mu.Lock()
	require.Len(t, hwAttempts, 1)
	attempt480 := hwAttempts[0]
	hwAttempts = nil
	mu.Unlock()
	assert.Equal(t, "hw-openai-480", attempt480.key)
	assert.Equal(t, "/v1/videos", attempt480.path)
	assert.Equal(t, "happywan-480-nv", attempt480.body["model"])
	assert.Equal(t, "480p", attempt480.body["resolution"])
	assert.EqualValues(t, 4, attempt480.body["seconds"])
	assert.Equal(t, "https://media.example/first.png", attempt480.body["input_reference"])
	assert.NotContains(t, attempt480.body, "aspect_ratio")
	after480, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	expected480Quota := common.QuotaRound(4 * 0.05 * 0.6536 * common.QuotaPerUnit)
	assert.Equal(t, expected480Quota, before480.wallet-after480.wallet)

	// 3. happywan@happywan-1080p omits seconds on completion poll and preserves submit quota.
	resp1080 := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "happywan@happywan-1080p",
		"prompt":       "golden hour crane shot",
		"seconds":      6,
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, resp1080.Code, resp1080.Body.String())
	task1080 := h.latestTask(t)
	expected1080Quota := common.QuotaRound(6 * 0.2 * 0.473855 * common.QuotaPerUnit)
	assert.Equal(t, expected1080Quota, task1080.Quota)
	balBeforePoll1080, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	require.NoError(t, service.UpdateVideoTasks(t.Context(), task1080.Platform, map[int][]string{task1080.ChannelId: {task1080.GetUpstreamTaskID()}}, map[string]*model.Task{task1080.GetUpstreamTaskID(): &task1080}))
	balAfterPoll1080, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	assert.Equal(t, balBeforePoll1080.wallet, balAfterPoll1080.wallet)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), h.latestTask(t).Status)

	// 4. Reject adaptive on T2V, duration < 4, and video_urls on happywan OpenAI route.
	for _, invalidReq := range []map[string]any{
		{"model": "happywan@happywan-480p", "prompt": "t2v", "duration": 4, "aspect_ratio": "adaptive"},
		{"model": "happywan@happywan-480p", "prompt": "short", "duration": 3, "aspect_ratio": "16:9"},
		{"model": "happywan@happywan-480p", "prompt": "ref vid", "duration": 4, "aspect_ratio": "16:9", "video_urls": []string{"https://media.example/v.mp4"}},
	} {
		badResp := h.submit(t, "/v1/videos", "", invalidReq)
		assert.Equal(t, http.StatusBadRequest, badResp.Code, badResp.Body.String())
	}

	// 5. happywan-task ungrouped auto-tier routes by resolution, skips prepareOrderedVideoImages on video_multi_ref,
	// bills fixed per-request units, and does not re-bill when completion echoes seconds.
	mu.Lock()
	hwAttempts = nil
	mu.Unlock()
	beforeTask, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	taskResp := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "happywan-task",
		"prompt":       "product showcase",
		"duration":     8,
		"resolution":   "720P",
		"aspect_ratio": "16:9",
		"images":       []string{"https://media.example/ref1.png", "https://media.example/ref2.png"},
		"audio_urls":   []string{"https://media.example/voice.mp3"},
	})
	require.Equal(t, http.StatusOK, taskResp.Code, taskResp.Body.String())
	mu.Lock()
	require.Len(t, hwAttempts, 1)
	attemptTask := hwAttempts[0]
	hwAttempts = nil
	mu.Unlock()
	assert.Equal(t, "hwt-openai-720", attemptTask.key)
	assert.Equal(t, "/v1/videos", attemptTask.path)
	assert.Equal(t, "happywan-720-fixed-nv", attemptTask.body["model"])
	assert.Equal(t, "720p", attemptTask.body["resolution"])
	assert.EqualValues(t, 8, attemptTask.body["seconds"])
	assert.Equal(t, []any{"https://media.example/ref1.png", "https://media.example/ref2.png"}, attemptTask.body["images"])
	assert.Equal(t, []any{"https://media.example/voice.mp3"}, attemptTask.body["audio_urls"])

	task720 := h.latestTask(t)
	assert.Equal(t, "happywan-task-720p", task720.Group)
	assert.Equal(t, "video_multi_ref", task720.Action)
	expected720FixedQuota := common.QuotaRound(1.715686 * common.QuotaPerUnit)
	assert.Equal(t, expected720FixedQuota, task720.Quota)
	require.NotNil(t, task720.PrivateData.BillingContext)
	require.NotNil(t, task720.PrivateData.BillingContext.TieredSnapshot)
	assert.EqualValues(t, 1, task720.PrivateData.BillingContext.TieredSnapshot.UsageFacts["units"])
	assert.Equal(t, "720P", task720.PrivateData.BillingContext.TieredSnapshot.UsageFacts["resolution"])
	assert.NotContains(t, task720.PrivateData.BillingContext.TieredSnapshot.UsageFacts, "seconds")

	require.NoError(t, service.UpdateVideoTasks(t.Context(), task720.Platform, map[int][]string{task720.ChannelId: {task720.GetUpstreamTaskID()}}, map[string]*model.Task{task720.GetUpstreamTaskID(): &task720}))
	afterTask, err := h.readBalances("/v1/videos", "")
	require.NoError(t, err)
	assert.Equal(t, expected720FixedQuota, beforeTask.wallet-afterTask.wallet)
	assert.Equal(t, expected720FixedQuota, beforeTask.tokenRemaining-afterTask.tokenRemaining)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), h.latestTask(t).Status)

	// 6. Explicit X-OmniMux-Video-Protocol: openai_video without explicit group still auto-tiers by resolution.
	mu.Lock()
	hwAttempts = nil
	mu.Unlock()
	headerProtoResp := h.submitWithProtocol(t, "/v1/videos", "", modelcontracts.VideoProtocolOpenAI, map[string]any{
		"model":        "happywan-task",
		"prompt":       "protocol header tier routing",
		"duration":     5,
		"resolution":   "720P",
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, headerProtoResp.Code, headerProtoResp.Body.String())
	mu.Lock()
	require.Len(t, hwAttempts, 1)
	attemptHeaderProto := hwAttempts[0]
	hwAttempts = nil
	mu.Unlock()
	assert.Equal(t, "hwt-openai-720", attemptHeaderProto.key)
	assert.Equal(t, "happywan-720-fixed-nv", attemptHeaderProto.body["model"])
	assert.Equal(t, "720p", attemptHeaderProto.body["resolution"])
	assert.Equal(t, "happywan-task-720p", h.latestTask(t).Group)
}

func TestKling45GroupedRoutingAndBilling(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}

	const richQuota = 50000000
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", richQuota).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", h.userID).Update("remain_quota", richQuota).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"kling-4-5":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"kling-4-5":"u(\"resolution\") == \"480p\" ? tier(\"480p\", u(\"seconds\") * 0.075) : tier(\"1080p\", u(\"seconds\") * 0.28)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
		"default": 1,
		"kling-4-5-480p-eco": 0.56,
		"kling-4-5-1080p-eco": 0.225
	}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{
		"default": "Default",
		"kling-4-5-480p-eco": "Kling 4.5 480p Eco",
		"kling-4-5-1080p-eco": "Kling 4.5 1080p Eco"
	}`))

	var mu sync.Mutex
	var attempts []videoCapabilityAttempt
	openAIUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			mu.Lock()
			attempts = append(attempts, videoCapabilityAttempt{key: key, path: r.URL.Path})
			mu.Unlock()
			clip := "http://" + r.Host + "/fixtures/clip.mp4"
			_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q}`, clip)
			return
		}
		var body map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &body))
		mu.Lock()
		attempts = append(attempts, videoCapabilityAttempt{key: key, path: r.URL.Path, body: body})
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, "k45-"+key)
	}))
	t.Cleanup(openAIUpstream.Close)

	addOpenAIChannel := func(key, group, upstreamModel string) int {
		mapping, err := common.Marshal(map[string]string{"kling-4-5": upstreamModel})
		require.NoError(t, err)
		priority := int64(20)
		ch := model.Channel{
			Type: constant.ChannelTypeOpenAI, Key: key, Name: key, Models: "kling-4-5", Group: group,
			BaseURL: &openAIUpstream.URL, Status: common.ChannelStatusEnabled, Priority: &priority, AutoBan: common.GetPointer(0),
			ModelMapping: common.GetPointer(string(mapping)),
		}
		require.NoError(t, model.DB.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(nil))
		return ch.Id
	}

	chNative := h.addSyntheticChannel(t, "k45-native-default", "kling-4-5", "default", "kling-v4.5-preview", constant.ChannelTypeApiMart, 20)
	chEco480 := addOpenAIChannel("k45-eco-480", "kling-4-5-480p-eco", "kling-v4.5-j-480p")
	chEco1080 := addOpenAIChannel("k45-eco-1080", "kling-4-5-1080p-eco", "kling-4.5")

	ecoOps := func(res string) string {
		return fmt.Sprintf(`[
			{"id":"text_to_video","parameters":[{"name":"duration","minimum":10,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["21:9","16:9","4:3","1:1","3:4","9:16"]},{"name":"generate_audio","type":"boolean","fixed":true}]},
			{"id":"first_frame","parameters":[{"name":"duration","minimum":10,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"},{"name":"generate_audio","type":"boolean","fixed":true}]},
			{"id":"first_last_frame","parameters":[{"name":"duration","minimum":10,"maximum":45},{"name":"resolution","enum":[%[1]q],"fixed":%[1]q},{"name":"aspect_ratio","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"},{"name":"generate_audio","type":"boolean","fixed":true}]}
		]`, res)
	}
	rulesDoc := fmt.Sprintf(`{"models":{"kling-4-5":[
		{"channel_id":%d,"channel_type":%d,"profile":"apimart_video","upstream_model":"kling-v4.5-preview","base_url":%q,"evidence":"native","operations":[{"id":"text_to_video"},{"id":"first_frame"},{"id":"first_last_frame"}]},
		{"channel_id":%d,"channel_type":%d,"profile":"kling45_openai_video","upstream_model":"kling-v4.5-j-480p","base_url":%q,"evidence":"eco-480p","operations":%s},
		{"channel_id":%d,"channel_type":%d,"profile":"kling45_openai_video","upstream_model":"kling-4.5","base_url":%q,"evidence":"eco-1080p","operations":%s}
	]}}`,
		chNative, constant.ChannelTypeApiMart, h.upstreamURL,
		chEco480, constant.ChannelTypeOpenAI, openAIUpstream.URL, ecoOps("480p"),
		chEco1080, constant.ChannelTypeOpenAI, openAIUpstream.URL, ecoOps("1080p"),
	)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	// 1. default group routes to APIMart and charges 112500 quota for 480p 3s.
	respDefault := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":        "kling-4-5@default",
		"prompt":       "calm lake",
		"duration":     3,
		"resolution":   "480p",
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, respDefault.Code, respDefault.Body.String())
	taskDefault := h.latestTask(t)
	assert.Equal(t, "default", taskDefault.Group)
	assert.Equal(t, 112500, taskDefault.Quota)

	// 2. kling-4-5-480p-eco routes to fixed-res OpenAI SKU (omits resolution) and charges 210000 quota for 10s.
	resp480 := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "kling-4-5@kling-4-5-480p-eco",
		"prompt":       "morning breeze",
		"seconds":      10,
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, resp480.Code, resp480.Body.String())
	mu.Lock()
	require.Len(t, attempts, 1)
	att480 := attempts[0]
	attempts = nil
	mu.Unlock()
	assert.Equal(t, "k45-eco-480", att480.key)
	assert.Equal(t, "kling-v4.5-j-480p", att480.body["model"])
	assert.NotContains(t, att480.body, "resolution")
	assert.EqualValues(t, 10, att480.body["seconds"])
	task480 := h.latestTask(t)
	assert.Equal(t, "kling-4-5-480p-eco", task480.Group)
	assert.Equal(t, 210000, task480.Quota)

	// 3. kling-4-5-1080p-eco routes to unified OpenAI SKU (includes resolution + first_frame/last_frame) and charges 315000 quota for 10s.
	resp1080 := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "kling-4-5@kling-4-5-1080p-eco",
		"prompt":       "transition",
		"seconds":      10,
		"first_frame":  "https://media.example/f.png",
		"last_frame":   "https://media.example/l.png",
		"aspect_ratio": "adaptive",
	})
	require.Equal(t, http.StatusOK, resp1080.Code, resp1080.Body.String())
	mu.Lock()
	require.Len(t, attempts, 1)
	att1080 := attempts[0]
	attempts = nil
	mu.Unlock()
	assert.Equal(t, "k45-eco-1080", att1080.key)
	assert.Equal(t, "kling-4.5", att1080.body["model"])
	assert.Equal(t, "1080p", att1080.body["resolution"])
	assert.Equal(t, "https://media.example/f.png", att1080.body["first_frame"])
	assert.Equal(t, "https://media.example/l.png", att1080.body["last_frame"])
	assert.NotContains(t, att1080.body, "aspect_ratio")
	task1080 := h.latestTask(t)
	assert.Equal(t, "kling-4-5-1080p-eco", task1080.Group)
	assert.Equal(t, 315000, task1080.Quota)
}

func TestMuse20GroupedRoutingAndBilling(t *testing.T) {
	h := newVideoCapabilityRouteHarness(t)
	originalResolver := service.GetTaskAdaptorFunc
	t.Cleanup(func() { service.GetTaskAdaptorFunc = originalResolver })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}

	assert.Equal(t, "Muse Video 2.0", pricingModelDisplayName(model.Pricing{ModelName: "muse-video-2-0"}))

	const richQuota = 50000000
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", h.userID).Update("quota", richQuota).Error)
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", h.userID).Update("remain_quota", richQuota).Error)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"muse-video-2-0":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"muse-video-2-0":"tier(\"720p\", u(\"seconds\") * 0.08)"}`,
	}))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
		"default": 1,
		"muse-video-2-0-pool": 0.11,
		"muse-video-2-0-eco": 0.16,
		"muse-video-2-0-plus": 0.22,
		"muse-video-2-0-pro": 0.375
	}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{
		"default": "Default",
		"muse-video-2-0-pool": "Muse Video 2.0 Pool",
		"muse-video-2-0-eco": "Muse Video 2.0 Eco",
		"muse-video-2-0-plus": "Muse Video 2.0 Plus",
		"muse-video-2-0-pro": "Muse Video 2.0 Pro"
	}`))

	var mu sync.Mutex
	var attempts []videoCapabilityAttempt
	openAIUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			mu.Lock()
			attempts = append(attempts, videoCapabilityAttempt{key: key, path: r.URL.Path})
			mu.Unlock()
			clip := "http://" + r.Host + "/fixtures/clip.mp4"
			_, _ = fmt.Fprintf(w, `{"status":"completed","video_url":%q}`, clip)
			return
		}
		var body map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &body))
		mu.Lock()
		attempts = append(attempts, videoCapabilityAttempt{key: key, path: r.URL.Path, body: body})
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, "m20-"+key)
	}))
	t.Cleanup(openAIUpstream.Close)

	addOpenAIChannel := func(key, group, upstreamModel string) int {
		mapping, err := common.Marshal(map[string]string{"muse-video-2-0": upstreamModel})
		require.NoError(t, err)
		priority := int64(20)
		ch := model.Channel{
			Type: constant.ChannelTypeOpenAI, Key: key, Name: key, Models: "muse-video-2-0", Group: group,
			BaseURL: &openAIUpstream.URL, Status: common.ChannelStatusEnabled, Priority: &priority, AutoBan: common.GetPointer(0),
			ModelMapping: common.GetPointer(string(mapping)),
		}
		require.NoError(t, model.DB.Create(&ch).Error)
		require.NoError(t, ch.AddAbilities(nil))
		return ch.Id
	}

	chPool := addOpenAIChannel("m20-pool", "muse-video-2-0-pool", "muse-video")
	chEco := addOpenAIChannel("m20-eco", "muse-video-2-0-eco", "muse-video-2.0")
	chPlus := h.addSyntheticChannel(t, "m20-plus", "muse-video-2-0", "muse-video-2-0-plus", "muse-video-2-ext", constant.ChannelTypeApiMart, 20)
	chPro := addOpenAIChannel("m20-pro", "muse-video-2-0-pro", "muse-2.0-m9-720p")

	extOps := `[
		{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["1:1","16:9","9:16","4:3","3:4","2:3","3:2"]}]},
		{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":20},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["1:1","16:9","9:16","4:3","3:4","2:3","3:2"]}]}
	]`
	poolOps := `[
		{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["16:9","9:16","1:1"]}]},
		{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["adaptive"],"fixed":"adaptive"}]},
		{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["16:9","9:16","1:1"]}]}
	]`
	rulesDoc := fmt.Sprintf(`{"models":{"muse-video-2-0":[
		{"channel_id":%d,"channel_type":%d,"profile":"muse20_openai_video","upstream_model":"muse-video","base_url":%q,"evidence":"pool","operations":%s},
		{"channel_id":%d,"channel_type":%d,"profile":"muse20_openai_video","upstream_model":"muse-video-2.0","base_url":%q,"evidence":"eco","operations":%s},
		{"channel_id":%d,"channel_type":%d,"profile":"apimart_video","upstream_model":"muse-video-2-ext","base_url":%q,"evidence":"plus","operations":[{"id":"text_to_video"},{"id":"first_frame"},{"id":"first_last_frame"},{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}]}]},
		{"channel_id":%d,"channel_type":%d,"profile":"muse20_openai_video","upstream_model":"muse-2.0-m9-720p","base_url":%q,"evidence":"pro","operations":%s}
	]}}`,
		chPool, constant.ChannelTypeOpenAI, openAIUpstream.URL, poolOps,
		chEco, constant.ChannelTypeOpenAI, openAIUpstream.URL, extOps,
		chPlus, constant.ChannelTypeApiMart, h.upstreamURL,
		chPro, constant.ChannelTypeOpenAI, openAIUpstream.URL, extOps,
	)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	// 1. pool routes to legacy muse-video wire shape and charges 22000 quota for 5s.
	respPool := h.submit(t, "/v1/videos", "", map[string]any{
		"model":        "muse-video-2-0@muse-video-2-0-pool",
		"prompt":       "calm lake",
		"seconds":      5,
		"aspect_ratio": "16:9",
	})
	require.Equal(t, http.StatusOK, respPool.Code, respPool.Body.String())
	mu.Lock()
	require.Len(t, attempts, 1)
	attPool := attempts[0]
	attempts = nil
	mu.Unlock()
	assert.Equal(t, "m20-pool", attPool.key)
	assert.Equal(t, "muse-video", attPool.body["model"])
	assert.EqualValues(t, 5, attPool.body["duration"])
	assert.Equal(t, "1280x720", attPool.body["size"])
	taskPool := h.latestTask(t)
	assert.Equal(t, "muse-video-2-0-pool", taskPool.Group)
	assert.Equal(t, 22000, taskPool.Quota)

	// 2. eco emits string seconds, mandatory 720p, reference_image_urls and charges 25600 quota for 4s.
	respEco := h.submit(t, "/v1/videos", "", map[string]any{
		"model":                "muse-video-2-0@muse-video-2-0-eco",
		"prompt":               "drift",
		"seconds":              4,
		"aspect_ratio":         "16:9",
		"reference_image_urls": []string{"https://media.example/r.png"},
	})
	require.Equal(t, http.StatusOK, respEco.Code, respEco.Body.String())
	mu.Lock()
	require.Len(t, attempts, 1)
	attEco := attempts[0]
	attempts = nil
	mu.Unlock()
	assert.Equal(t, "m20-eco", attEco.key)
	assert.Equal(t, "muse-video-2.0", attEco.body["model"])
	assert.Equal(t, "4", attEco.body["seconds"])
	assert.Equal(t, "720p", attEco.body["resolution"])
	assert.Equal(t, []any{"https://media.example/r.png"}, attEco.body["reference_image_urls"])
	taskEco := h.latestTask(t)
	assert.Equal(t, "muse-video-2-0-eco", taskEco.Group)
	assert.Equal(t, 25600, taskEco.Quota)

	// 3. plus routes to APIMart native with generate_audio=false, strips aspect_ratio on FLF, charges 35200 quota for 4s.
	beforePlus := h.attemptCount()
	respPlus := h.submit(t, "/v1/video/generations", "", map[string]any{
		"model":          "muse-video-2-0@muse-video-2-0-plus",
		"prompt":         "morph",
		"duration":       4,
		"resolution":     "720p",
		"generate_audio": false,
		"image_with_roles": []map[string]any{
			{"url": "https://media.example/f.png", "role": "first_frame"},
			{"url": "https://media.example/l.png", "role": "last_frame"},
		},
	})
	require.Equal(t, http.StatusOK, respPlus.Code, respPlus.Body.String())
	plusAttempts := h.attemptsFrom(beforePlus)
	require.Len(t, plusAttempts, 1)
	assert.Equal(t, "muse-video-2-ext", plusAttempts[0].body["model"])
	assert.Equal(t, false, plusAttempts[0].body["generate_audio"])
	assert.NotContains(t, plusAttempts[0].body, "aspect_ratio")
	taskPlus := h.latestTask(t)
	assert.Equal(t, "muse-video-2-0-plus", taskPlus.Group)
	assert.Equal(t, 35200, taskPlus.Quota)

	// 4. pro emits integer seconds, images array, no mode, charges 60000 quota for 4s.
	respPro := h.submit(t, "/v1/videos", "", map[string]any{
		"model":                "muse-video-2-0@muse-video-2-0-pro",
		"prompt":               "drift",
		"seconds":              4,
		"aspect_ratio":         "9:16",
		"reference_image_urls": []string{"https://media.example/r.png"},
	})
	require.Equal(t, http.StatusOK, respPro.Code, respPro.Body.String())
	mu.Lock()
	require.Len(t, attempts, 1)
	attPro := attempts[0]
	attempts = nil
	mu.Unlock()
	assert.Equal(t, "m20-pro", attPro.key)
	assert.Equal(t, "muse-2.0-m9-720p", attPro.body["model"])
	assert.EqualValues(t, 4, attPro.body["seconds"])
	assert.Equal(t, []any{"https://media.example/r.png"}, attPro.body["images"])
	assert.NotContains(t, attPro.body, "mode")
	taskPro := h.latestTask(t)
	assert.Equal(t, "muse-video-2-0-pro", taskPro.Group)
	assert.Equal(t, 60000, taskPro.Quota)

	// 5. Negative capability rejections return HTTP 400.
	for _, bad := range []map[string]any{
		{"model": "muse-video-2-0@muse-video-2-0-eco", "prompt": "p", "seconds": 4, "first_frame": "https://media.example/f.png"},
		{"model": "muse-video-2-0@muse-video-2-0-pro", "prompt": "p", "seconds": 4, "first_frame": "https://media.example/f.png"},
		{"model": "muse-video-2-0@muse-video-2-0-eco", "prompt": "p", "seconds": 4, "aspect_ratio": "21:9"},
		{"model": "muse-video-2-0@muse-video-2-0-pro", "prompt": "p", "seconds": 4, "aspect_ratio": "21:9"},
		{"model": "muse-video-2-0@muse-video-2-0-pool", "prompt": "p", "seconds": 4, "aspect_ratio": "21:9"},
		{"model": "muse-video-2-0@muse-video-2-0-pro", "prompt": "p", "seconds": 31},
	} {
		resp := h.submit(t, "/v1/videos", "", bad)
		assert.Equal(t, http.StatusBadRequest, resp.Code, "body=%s", resp.Body.String())
	}
}
