package plugins_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	taskplugin "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSoraVideoContentPreservesAuthenticatedFallback(t *testing.T) {
	plugin := loadSoraPlugin(t)
	for _, tc := range []struct {
		name     string
		data     map[string]any
		upstream map[string]any
	}{
		{"official without delivery", map[string]any{"object": "video"}, nil},
		{"metadata is user input", map[string]any{"metadata": map[string]any{"url": "https://user.example/not-a-video"}}, nil},
		{"gateway requires its token", map[string]any{"url": "https://gateway.example/v1/videos/upstream/content"}, map[string]any{"kind": "new_api"}},
		{"same-origin content delivery requires token", map[string]any{"video_url": "https://provider.example/v1/videos/upstream-task/content"}, map[string]any{"kind": "vendor"}},
		{"same-origin content with query requires token", map[string]any{"url": "https://provider.example/v1/videos/upstream-task/content?download=1"}, map[string]any{"kind": "vendor"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			value, err := plugin.Engine.Call(t.Context(), "buildContentRequest", map[string]any{"baseUrl": "https://provider.example", "apiKey": "provider-key", "upstreamTaskId": "upstream-task", "artifactKey": "video", "data": tc.data, "upstream": tc.upstream, "clientRequest": map[string]any{"method": "HEAD"}})
			require.NoError(t, err)
			request, ok := value.(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "https://provider.example/v1/videos/upstream-task/content", request["url"])
			assert.Equal(t, map[string]any{"Authorization": "Bearer provider-key"}, request["headers"])
			assert.Equal(t, "HEAD", request["method"])
		})
	}
}

func TestSoraGatewayImageKeepsImageArtifact(t *testing.T) {
	plugin := loadSoraPlugin(t)
	adaptor := taskplugin.New(plugin)
	for _, tc := range []struct {
		url      string
		wantMime string
	}{
		{"https://cdn.example/image.png", "image/png"},
		{"https://cdn.example/image.webp?sig=1", "image/webp"},
		{"https://cdn.example/image.jpg", "image/jpeg"},
		{"https://cdn.example/artifact", "image/jpeg"},
	} {
		t.Run(tc.wantMime, func(t *testing.T) {
			task := &model.Task{TaskID: "image-task", Status: model.TaskStatusSuccess}
			task.SetData(map[string]any{"object": "video", "model": "gpt-image-2.6", "results": []string{tc.url}})
			artifacts, err := adaptor.ListArtifacts(task)
			require.NoError(t, err)
			require.Len(t, artifacts, 1)
			assert.Equal(t, "image", artifacts[0].Key)
			assert.Equal(t, tc.wantMime, artifacts[0].MimeType)
		})
	}
}

func TestSoraCompletedVideoUsesPersistedDeliveryURL(t *testing.T) {
	for _, field := range []string{"url", "video_url", "result_url", "data", "outer", "cover", "lookalike"} {
		t.Run(field, func(t *testing.T) {
			delivery := "https://cdn.example/video.mp4?signature=delivery"
			if field == "lookalike" {
				delivery = "https://provider.example.evil/v1/videos/upstream-task/content"
			}
			data := map[string]any{"id": "upstream-task", "object": "video", "status": "completed"}
			if field == "cover" {
				data["video_url"] = delivery
				data["images"] = []string{"https://cdn.example/cover.jpg"}
			} else if field == "data" {
				data = map[string]any{"data": map[string]any{"object": "video", "status": "completed", "url": delivery}}
			} else if field == "outer" {
				data = map[string]any{"data": map[string]any{"object": "video", "status": "completed"}, "url": delivery}
			} else if field == "lookalike" {
				data["video_url"] = delivery
			} else {
				data[field] = delivery
			}
			plugin := loadSoraPlugin(t)
			adaptor := taskplugin.New(plugin)
			adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: 1, ChannelBaseUrl: "https://provider.example", ApiKey: "provider-key"}})
			task := &model.Task{TaskID: "task_public", Status: model.TaskStatusSuccess, Action: "influencer_motion", PrivateData: model.TaskPrivateData{UpstreamTaskID: "upstream-task"}}
			task.SetData(data)
			artifacts, err := adaptor.ListArtifacts(task)
			require.NoError(t, err)
			require.Len(t, artifacts, 1)
			assert.Equal(t, "video", artifacts[0].Key)
			body, err := common.Marshal(data)
			require.NoError(t, err)
			result, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: 200, Header: make(http.Header)}, body)
			require.NoError(t, err)
			assert.Equal(t, delivery, result.Url)
			request, err := adaptor.BuildContentRequest(t.Context(), task, "video", relaychannel.TaskArtifactClientRequest{Method: http.MethodGet})
			require.NoError(t, err)
			assert.Equal(t, delivery, request.URL)
			assert.True(t, request.Credentialless)
			assert.Empty(t, request.Headers, "provider credentials must not reach the delivery host")
		})
	}
}

func TestMuseVideoReferencesReachSubmitInOrder(t *testing.T) {
	plugin := loadSoraPlugin(t)
	first, second := "https://example.com/first.png", "https://example.com/second.png"
	vid, vidAlt := "https://example.com/ref.mp4", "https://example.com/ref2.mov"
	aud, doc := "https://example.com/bgm.mp3", "https://example.com/brief.pdf"
	for _, test := range []struct {
		name    string
		request map[string]any
		want    map[string]any
		wantErr string
	}{
		{name: "page order", request: map[string]any{"operation": "video_multi_ref", "image_urls": []string{first, second}}, want: map[string]any{"images": []any{first, second}}},
		{name: "page reversed", request: map[string]any{"operation": "video_multi_ref", "image_urls": []string{second, first}}, want: map[string]any{"images": []any{second, first}}},
		{name: "API native order", request: map[string]any{"images": []any{map[string]any{"url": second}, first}}, want: map[string]any{"images": []any{second, first}}},
		{name: "page first frame", request: map[string]any{"operation": "first_frame", "image_with_roles": []map[string]any{{"role": "first_frame", "url": first}}}, want: map[string]any{"image": first}},
		{name: "API single input", request: map[string]any{"input_reference": first}, want: map[string]any{"image": first}},
		{name: "text mode", request: map[string]any{"operation": "text_to_video"}, want: map[string]any{}},
		{name: "videos slot infer multi ref", request: map[string]any{"videos": []string{vid}}, want: map[string]any{"videos": []any{vid}}},
		{name: "video_urls alias", request: map[string]any{"video_urls": []string{vid, vidAlt}}, want: map[string]any{"videos": []any{vid, vidAlt}}},
		{name: "reference_videos alias", request: map[string]any{"reference_videos": []any{map[string]any{"video_url": vid}}}, want: map[string]any{"videos": []any{vid}}},
		{name: "audios alias with image", request: map[string]any{"images": []string{first}, "audio_urls": []string{aud}}, want: map[string]any{"images": []any{first}, "audios": []any{aud}}},
		{name: "reference_audios alias", request: map[string]any{"reference_audios": []string{aud}}, want: map[string]any{"audios": []any{aud}}},
		{name: "files rejected cleanly", request: map[string]any{"videos": []string{vid}, "files": []string{doc}}, wantErr: "does not support document file references"},
		{name: "empty image", request: map[string]any{"operation": "video_multi_ref", "image_urls": []string{first, " "}}, wantErr: "must be non-empty"},
		{name: "explicit multi ref single image", request: map[string]any{"operation": "video_multi_ref", "images": []string{first}}, want: map[string]any{"images": []any{first}}},
		{name: "empty multi ref rejected early", request: map[string]any{"operation": "video_multi_ref"}, wantErr: "1 to 10 total references"},
		{name: "eleven pure images rejected early", request: map[string]any{"operation": "video_multi_ref", "images": []string{first, second, first, second, first, second, first, second, first, second, first}}, wantErr: "1 to 10 total references"},
		{name: "mixed image fields", request: map[string]any{"image": first, "image_urls": []string{first, second}}, wantErr: "only one set"},
		{name: "mixed video alias fields", request: map[string]any{"videos": []string{vid}, "video_urls": []string{vidAlt}}, wantErr: "only one set"},
		{name: "over 10 multimodal refs", request: map[string]any{"images": []string{first, second, first, second, first, second}, "videos": []string{vid, vidAlt, vid}, "audios": []string{aud, aud}}, wantErr: "1 to 10 total references"},
		{name: "first frame rejects video", request: map[string]any{"operation": "first_frame", "image": first, "videos": []string{vid}}, wantErr: "only accepts a single image"},
		{name: "text mode rejects video", request: map[string]any{"operation": "text_to_video", "videos": []string{vid}}, wantErr: "does not accept reference media"},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.request["prompt"] = "Create a video"
			test.request["aspect_ratio"] = "16:9"
			decoded, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model": "muse-video", "body": map[string]any{"kind": "json", "value": test.request},
			})
			if test.wantErr != "" {
				require.ErrorContains(t, err, test.wantErr)
				return
			}
			require.NoError(t, err)
			intent, ok := decoded.(map[string]any)
			require.True(t, ok)
			descriptor, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
				"baseUrl": "https://example.com", "upstreamModel": "muse-video", "requestBody": intent["requestBody"], "action": intent["action"],
			})
			require.NoError(t, err)
			request, ok := descriptor.(map[string]any)
			require.True(t, ok)
			body, ok := request["body"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "1280x720", body["size"])
			assert.NotContains(t, body, "image_urls")
			assert.NotContains(t, body, "image_with_roles")
			assert.NotContains(t, body, "video_urls")
			assert.NotContains(t, body, "reference_videos")
			assert.NotContains(t, body, "audio_urls")
			assert.NotContains(t, body, "reference_audios")
			assert.NotContains(t, body, "operation")
			for _, field := range []string{"image", "images", "videos", "audios"} {
				assert.Equal(t, test.want[field], body[field])
			}
		})
	}
}

func TestMuseVideoSubmitSnapshotsOnlyImageBytes(t *testing.T) {
	service.InitHttpClient()
	plugin := loadSoraPlugin(t)
	images := make([]string, 11)
	for index := range images {
		picture := image.NewRGBA(image.Rect(0, 0, 2, 2))
		picture.Set(0, 0, color.RGBA{R: uint8(index + 1), A: 255})
		var buffer bytes.Buffer
		require.NoError(t, png.Encode(&buffer, picture))
		images[index] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes())
	}
	mp4Header := base64.StdEncoding.EncodeToString([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"))
	for _, test := range []struct {
		name    string
		model   string
		mode    string
		inputs  []string
		wantErr string
	}{
		{name: "first frame", mode: "first_frame", inputs: images[:1]},
		{name: "one reference", inputs: images[:1]},
		{name: "reversed images", inputs: []string{images[1], images[0]}},
		{name: "three references", inputs: []string{images[2], images[0], images[1]}},
		{name: "ten references through mapped alias", model: "muse-public-alias", inputs: images[:10]},
		{name: "eleven references", inputs: images, wantErr: "rejected"},
		{name: "video data URL", inputs: []string{images[0], "data:video/mp4;base64," + mp4Header}, wantErr: "reference image 2"},
		{name: "video mislabeled as image", inputs: []string{images[0], "data:image/png;base64," + mp4Header}, wantErr: "reference image 2"},
		{name: "video through mapped alias", model: "muse-public-alias", inputs: []string{images[0], "data:video/mp4;base64," + mp4Header}, wantErr: "reference image 2"},
	} {
		t.Run(test.name, func(t *testing.T) {
			bodies := make(chan []byte, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/v1/videos", r.URL.Path)
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				bodies <- body
				_, _ = io.WriteString(w, `{"id":"mock-task","status":"queued"}`)
			}))
			defer server.Close()
			publicModel := test.model
			if publicModel == "" {
				publicModel = "muse-video"
			}
			operation := test.mode
			if operation == "" {
				operation = "video_multi_ref"
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			ctx.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_video", Model: publicModel, MappedModel: "muse-video"})
			ctx.Set(pluginruntime.ContextKeyProtocolRequest, pluginruntime.ProtocolRequestContext{
				Protocol: "openai_video", Model: publicModel, UpstreamModel: "muse-video",
				RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": map[string]any{
					"model": publicModel, "operation": operation, "image_urls": test.inputs, "prompt": "Create a video",
				}}},
			})
			info := &relaycommon.RelayInfo{
				OriginModelName: publicModel, TaskRelayInfo: &relaycommon.TaskRelayInfo{},
				ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, UpstreamModelName: "muse-video"},
			}
			adaptor := taskplugin.New(plugin)
			adaptor.Init(info)
			taskErr := adaptor.ValidateRequestAndSetAction(ctx, info)
			if test.wantErr != "" {
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				assert.Contains(t, taskErr.Message, test.wantErr)
				assert.Empty(t, bodies)
				return
			}
			require.Nil(t, taskErr)
			reader, err := adaptor.BuildRequestBody(ctx, info)
			require.NoError(t, err)
			response, err := adaptor.DoRequest(ctx, info, reader)
			require.NoError(t, err)
			defer response.Body.Close()
			assert.Equal(t, http.StatusOK, response.StatusCode)
			require.Len(t, bodies, 1)
			var upstream map[string]any
			require.NoError(t, common.Unmarshal(<-bodies, &upstream))
			assert.NotContains(t, upstream, "operation")
			assert.NotContains(t, upstream, "image_urls")
			for _, field := range []string{"image", "images"} {
				assert.Equal(t, expectedOrNil(test.inputs, operation, field), upstream[field])
			}
		})
	}
}

func expectedOrNil(inputs []string, operation, field string) any {
	if operation == "first_frame" && field == "image" {
		return inputs[0]
	}
	if operation != "first_frame" && field == "images" {
		ordered := make([]any, len(inputs))
		for i, ref := range inputs {
			ordered[i] = ref
		}
		return ordered
	}
	return nil
}

func TestMuseVideoSubmitMultimodalMedia(t *testing.T) {
	service.InitHttpClient()
	plugin := loadSoraPlugin(t)

	picture := image.NewRGBA(image.Rect(0, 0, 2, 2))
	picture.Set(0, 0, color.RGBA{R: 12, A: 255})
	var imgBuf bytes.Buffer
	require.NoError(t, png.Encode(&imgBuf, picture))
	imgURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(imgBuf.Bytes())

	const (
		mp4URL  = "data:video/mp4;base64,AAAAGGZ0eXBtcDQyAAAAAG1wNDJpc29t"
		webmURL = "data:video/webm;base64,GkXfo59ChoEBQoKEd2VibQ=="
		mp3URL  = "data:audio/mpeg;base64,SUQzBAAAAAAAAA=="
		wavURL  = "data:audio/wav;base64,UklGRiQAAABXQVZFZm10IA=="
	)

	for _, test := range []struct {
		name    string
		payload map[string]any
		wantErr string
	}{
		{
			name:    "single video only",
			payload: map[string]any{"videos": []string{mp4URL}},
		},
		{
			name:    "one image plus webm video",
			payload: map[string]any{"images": []string{imgURL}, "videos": []string{webmURL}},
		},
		{
			name:    "images videos and audios",
			payload: map[string]any{"images": []string{imgURL}, "videos": []string{mp4URL, webmURL}, "audios": []string{mp3URL, wavURL}},
		},
		{
			name:    "invalid video magic bytes",
			payload: map[string]any{"videos": []string{"data:video/mp4;base64,bm90LWEtdmlkZW8="}},
			wantErr: "reference video 1",
		},
		{
			name:    "invalid audio magic bytes",
			payload: map[string]any{"audios": []string{"data:audio/mpeg;base64,bm90LWF1ZGlv"}},
			wantErr: "reference audio 1",
		},
		{
			name:    "mime vs magic mismatch",
			payload: map[string]any{"videos": []string{"data:video/webm;base64,AAAAGGZ0eXBtcDQyAAAAAG1wNDJpc29t"}},
			wantErr: "reference video 1",
		},
		{
			name:    "document files rejected",
			payload: map[string]any{"videos": []string{mp4URL}, "files": []string{"data:application/pdf;base64,JVBERi0xLjQKJXRlc3QK"}},
			wantErr: "rejected",
		},
		{
			name:    "ssrf private ip video url is sanitized",
			payload: map[string]any{"videos": []string{"http://127.0.0.1/clip.mp4"}},
			wantErr: "blocked by the fetch policy",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			bodies := make(chan []byte, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				bodies <- body
				_, _ = io.WriteString(w, `{"id":"mock-task","status":"queued"}`)
			}))
			defer server.Close()

			bodyVal := map[string]any{"model": "muse-video", "prompt": "Create multimodal video"}
			for k, v := range test.payload {
				bodyVal[k] = v
			}
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
			ctx.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_video", Model: "muse-video", MappedModel: "muse-video"})
			ctx.Set(pluginruntime.ContextKeyProtocolRequest, pluginruntime.ProtocolRequestContext{
				Protocol: "openai_video", Model: "muse-video", UpstreamModel: "muse-video",
				RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": bodyVal}},
			})
			info := &relaycommon.RelayInfo{
				OriginModelName: "muse-video", TaskRelayInfo: &relaycommon.TaskRelayInfo{},
				ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, UpstreamModelName: "muse-video"},
			}
			adaptor := taskplugin.New(plugin)
			adaptor.Init(info)
			taskErr := adaptor.ValidateRequestAndSetAction(ctx, info)
			if test.wantErr != "" {
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				assert.Contains(t, taskErr.Message, test.wantErr)
				assert.Empty(t, bodies)
				return
			}
			require.Nil(t, taskErr)
			reader, err := adaptor.BuildRequestBody(ctx, info)
			require.NoError(t, err)
			response, err := adaptor.DoRequest(ctx, info, reader)
			require.NoError(t, err)
			defer response.Body.Close()
			require.Len(t, bodies, 1)
			var upstream map[string]any
			require.NoError(t, common.Unmarshal(<-bodies, &upstream))
			assert.Equal(t, "video_multi_ref", info.Action)
			assert.NotContains(t, upstream, "operation")
		})
	}

	t.Run("cross-host managed download url does not hit local managed storage and retry reuses snapshot cache", func(t *testing.T) {
		fetchSetting := system_setting.GetFetchSetting()
		original := *fetchSetting
		t.Cleanup(func() { *fetchSetting = original })
		fetchSetting.EnableSSRFProtection = true
		fetchSetting.AllowPrivateIp = true

		fetches := make(chan string, 4)
		mediaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fetches <- r.URL.Path
			if r.URL.Path == "/clip.mp4" {
				w.Header().Set("Content-Type", "video/mp4")
				_, _ = w.Write([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"))
				return
			}
			http.NotFound(w, r)
		}))
		defer mediaServer.Close()
		fetchSetting.AllowedPorts = append([]string{"80", "443"}, mediaServer.URL[len("http://127.0.0.1:"):])

		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		ctx.Request.Host = "gateway.example"

		_, _, crossHostErr := service.PrepareVideoReferenceMedia(ctx, "video", mediaServer.URL+"/api/v1/files/download/file_1", 40<<20)
		require.ErrorContains(t, crossHostErr, "returned HTTP 404")

		retryCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
		retryCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		retryCtx.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_video", Model: "muse-video", MappedModel: "muse-video"})
		retryCtx.Set(pluginruntime.ContextKeyProtocolRequest, pluginruntime.ProtocolRequestContext{
			Protocol: "openai_video", Model: "muse-video", UpstreamModel: "muse-video",
			RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": map[string]any{
				"model": "muse-video", "prompt": "Retry cache", "videos": []string{mediaServer.URL + "/clip.mp4"},
			}}},
		})
		info1 := &relaycommon.RelayInfo{OriginModelName: "muse-video", TaskRelayInfo: &relaycommon.TaskRelayInfo{}, ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://example.com", UpstreamModelName: "muse-video"}}
		adaptor1 := taskplugin.New(plugin)
		adaptor1.Init(info1)
		require.Nil(t, adaptor1.ValidateRequestAndSetAction(retryCtx, info1))

		info2 := &relaycommon.RelayInfo{OriginModelName: "muse-video", TaskRelayInfo: &relaycommon.TaskRelayInfo{}, ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://example.com", UpstreamModelName: "muse-video"}}
		adaptor2 := taskplugin.New(plugin)
		adaptor2.Init(info2)
		require.Nil(t, adaptor2.ValidateRequestAndSetAction(retryCtx, info2))
		assert.Len(t, fetches, 2, "cross-host download probes once plus single snapshot fetch across retries")
	})

	t.Run("channel-level narrowing and multi-variant rules govern prepareOrderedVideoMedia", func(t *testing.T) {
		prevCaps := modelcontracts.ActiveVideoCapabilities()
		t.Cleanup(func() { modelcontracts.SetVideoCapabilities(prevCaps) })

		rules, err := modelcontracts.ReadVideoCapabilities(bytes.NewReader([]byte(fmt.Sprintf(`{"models":{"muse-video":[
			{"channel_id":101,"channel_type":%d,"profile":"openai_video","upstream_model":"muse-video","base_url":"https://example.com","evidence":"narrow image rule",
			 "operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","max":2}]}]},
			{"channel_id":102,"channel_type":%d,"profile":"openai_video","upstream_model":"muse-video","base_url":"https://example.com","evidence":"multi-variant rule",
			 "operations":[
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":2,"max":2}]},
				{"id":"video_multi_ref"}
			 ]}
		]}}`, constant.ChannelTypeSora, constant.ChannelTypeSora))))
		require.NoError(t, err)
		modelcontracts.SetVideoCapabilities(rules)

		for _, tc := range []struct {
			name      string
			channelID int
			body      map[string]any
			wantErr   string
		}{
			{
				name:      "narrow rejects single image",
				channelID: 101,
				body:      map[string]any{"model": "muse-video", "operation": "video_multi_ref", "prompt": "Narrow", "images": []string{imgURL}},
				wantErr:   "between 2 and 2 images",
			},
			{
				name:      "narrow rejects videos",
				channelID: 101,
				body:      map[string]any{"model": "muse-video", "prompt": "Narrow", "videos": []string{mp4URL}},
				wantErr:   "do not match",
			},
			{
				name:      "narrow accepts two images",
				channelID: 101,
				body:      map[string]any{"model": "muse-video", "operation": "video_multi_ref", "prompt": "Narrow", "images": []string{imgURL, imgURL}},
			},
			{
				name:      "multi-variant matches variant 2 video",
				channelID: 102,
				body:      map[string]any{"model": "muse-video", "prompt": "Variant 2 video", "videos": []string{mp4URL}},
			},
			{
				name:      "multi-variant matches variant 2 single image",
				channelID: 102,
				body:      map[string]any{"model": "muse-video", "operation": "video_multi_ref", "prompt": "Variant 2 single img", "images": []string{imgURL}},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
				ctx.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_video", Model: "muse-video", MappedModel: "muse-video"})
				ctx.Set(pluginruntime.ContextKeyProtocolRequest, pluginruntime.ProtocolRequestContext{
					Protocol: "openai_video", Model: "muse-video", UpstreamModel: "muse-video",
					RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": tc.body}},
				})
				info := &relaycommon.RelayInfo{
					OriginModelName: "muse-video", TaskRelayInfo: &relaycommon.TaskRelayInfo{},
					ChannelMeta: &relaycommon.ChannelMeta{ChannelId: tc.channelID, ChannelBaseUrl: "https://example.com", UpstreamModelName: "muse-video"},
				}
				adaptor := taskplugin.New(plugin)
				adaptor.Init(info)
				taskErr := adaptor.ValidateRequestAndSetAction(ctx, info)
				if tc.wantErr != "" {
					require.NotNil(t, taskErr)
					assert.Contains(t, taskErr.Message, tc.wantErr)
					return
				}
				require.Nil(t, taskErr)
			})
		}
	})
}

func TestSoraSeedanceGenerateAudioForwardingAndHappyWanStrip(t *testing.T) {
	plugin := loadSoraPlugin(t)

	t.Run("seedance fixed-res preserves boolean generate_audio=false", func(t *testing.T) {
		decodedRaw, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"protocol":      "openai_video",
			"model":         "seedance-2-5",
			"upstreamModel": "seedance-multimodal-openai-decoder",
			"body": map[string]any{
				"kind": "json",
				"value": map[string]any{
					"model":          "seedance-2-5",
					"prompt":         "Silent motion test prompt",
					"seconds":        15,
					"resolution":     "720p",
					"aspect_ratio":   "9:16",
					"images":         []string{"https://files.example/sub.jpg"},
					"video_urls":     []string{"https://files.example/depth.mp4"},
					"generate_audio": false,
				},
			},
		})
		require.NoError(t, err)
		decoded := decodedRaw.(map[string]any)
		reqBody := decoded["requestBody"].(map[string]any)
		assert.Equal(t, false, reqBody["generate_audio"])

		builtRaw, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl":       "https://provider.example",
			"apiKey":        "provider-key",
			"model":         "seedance-2-5",
			"upstreamModel": "sd-2.5-720p-pro-cx",
			"action":        "video_multi_ref",
			"requestBody":   reqBody,
		})
		require.NoError(t, err)
		built := builtRaw.(map[string]any)
		upstreamBody := built["body"].(map[string]any)
		assert.Equal(t, false, upstreamBody["generate_audio"])
		assert.Equal(t, "720p", upstreamBody["resolution"])
	})

	t.Run("seedance rejects non-boolean generate_audio", func(t *testing.T) {
		_, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
			"protocol":      "openai_video",
			"model":         "seedance-2-5",
			"upstreamModel": "seedance-multimodal-openai-decoder",
			"body": map[string]any{
				"kind": "json",
				"value": map[string]any{
					"model":          "seedance-2-5",
					"prompt":         "Bad flag",
					"seconds":        10,
					"resolution":     "720p",
					"generate_audio": "false",
				},
			},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "generate_audio must be a boolean")
	})

	t.Run("happywan still deletes generate_audio", func(t *testing.T) {
		builtRaw, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl":       "https://provider.example",
			"apiKey":        "provider-key",
			"model":         "happywan-2-2",
			"upstreamModel": "happywan-720-nv",
			"action":        "text_to_video",
			"requestBody": map[string]any{
				"prompt":         "Test prompt",
				"seconds":        5,
				"resolution":     "720p",
				"generate_audio": false,
			},
		})
		require.NoError(t, err)
		built := builtRaw.(map[string]any)
		upstreamBody := built["body"].(map[string]any)
		assert.NotContains(t, upstreamBody, "generate_audio")
	})
}
