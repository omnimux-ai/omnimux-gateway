package controller

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/gin-gonic/gin"
)

const maxTaskPluginAudioArtifactBytes int64 = 50 << 20

// serveTaskPluginAudioSpeechProtocol answers a synchronous OpenAI audio speech
// request (`POST /v1/audio/speech`) claimed by a task plugin. It submits the
// durable task, polls until terminal completion, fetches the primary audio
// artifact from the plugin, and writes the audio bytes to the client.
func serveTaskPluginAudioSpeechProtocol(c *gin.Context, pinned pluginruntime.PinnedEndpoint, deps pluginProtocolBridgeDeps) {
	deps = deps.withDefaults()
	task, _, ok := submitAndAwaitSyncPluginTask(
		c,
		pinned,
		deps,
		"audio generation",
		"audio_generation_failed",
	)
	if !ok {
		return
	}
	payload, mimeType, err := deps.fetchAudioArtifact(c, task)
	if err != nil {
		logger.LogWarn(c, common.LogText("task protocol audio artifact fetch failed for task %s: %s", task.TaskID, common.MaskSensitiveInfo(err.Error())))
		respondPluginProtocolError(c, http.StatusBadGateway, "audio_artifact_fetch_failed", "Failed to retrieve generated audio")
		return
	}
	mimeType, err = resolveSafeAudioMimeType(mimeType, "audio/wav")
	if err != nil {
		logger.LogWarn(c, common.LogText("task protocol audio artifact rejected unsafe mime for task %s: %s", task.TaskID, common.MaskSensitiveInfo(err.Error())))
		respondPluginProtocolError(c, http.StatusBadGateway, "audio_artifact_fetch_failed", "Failed to retrieve generated audio")
		return
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Data(http.StatusOK, mimeType, payload)
}

func resolveSafeAudioMimeType(upstreamMime, declaredMime string) (string, error) {
	normalize := func(raw string) (string, error) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return "", nil
		}
		mediaType, _, err := mime.ParseMediaType(raw)
		if err != nil {
			return "", err
		}
		return strings.ToLower(strings.TrimSpace(mediaType)), nil
	}
	upstream, err := normalize(upstreamMime)
	if err != nil {
		return "", fmt.Errorf("invalid upstream audio content-type %q: %w", upstreamMime, err)
	}
	if strings.HasPrefix(upstream, "audio/") {
		return upstream, nil
	}
	if upstream != "" && upstream != "application/octet-stream" {
		return "", fmt.Errorf("unexpected non-audio content-type %q", upstream)
	}
	declared, err := normalize(declaredMime)
	if err != nil {
		return "", fmt.Errorf("invalid declared audio mimeType %q: %w", declaredMime, err)
	}
	if strings.HasPrefix(declared, "audio/") {
		return declared, nil
	}
	if declared == "" {
		return "audio/wav", nil
	}
	return "", fmt.Errorf("unexpected non-audio mimeType %q", declared)
}

func fetchTaskPluginAudioArtifact(c *gin.Context, task *model.Task) ([]byte, string, error) {
	if task == nil {
		return nil, "", errors.New("task is missing")
	}
	adaptor, err := initTaskArtifactAdaptor(task)
	if err != nil {
		return nil, "", err
	}
	artifactProvider, ok := adaptor.(relaychannel.TaskArtifactProvider)
	if !ok {
		return nil, "", errors.New("task plugin does not provide artifacts")
	}
	artifacts, err := artifactProvider.ListArtifacts(task)
	if err != nil {
		return nil, "", err
	}
	var selected *relaychannel.TaskArtifact
	for i := range artifacts {
		if artifacts[i].Type == "audio" {
			selected = &artifacts[i]
			break
		}
	}
	if selected == nil {
		return nil, "", errors.New("task produced no audio artifact")
	}
	contentProvider, ok := adaptor.(relaychannel.TaskContentRequestProvider)
	if !ok {
		return nil, "", errors.New("task plugin does not provide artifact content")
	}
	descriptor, err := contentProvider.BuildContentRequest(c.Request.Context(), task, selected.Key, relaychannel.TaskArtifactClientRequest{
		Method: http.MethodGet,
	})
	if err != nil || descriptor == nil {
		if err == nil {
			err = errors.New("empty artifact content descriptor")
		}
		return nil, "", err
	}
	buffered, err := fetchTaskMediaForPersistContext(c.Request.Context(), c, task, descriptor, maxTaskPluginAudioArtifactBytes, nil)
	if err != nil {
		return nil, "", err
	}
	if buffered == nil || len(buffered.data) == 0 {
		return nil, "", errors.New("audio artifact payload is empty")
	}
	mimeType, err := resolveSafeAudioMimeType(buffered.mimeType, selected.MimeType)
	if err != nil {
		return nil, "", err
	}
	return buffered.data, mimeType, nil
}
