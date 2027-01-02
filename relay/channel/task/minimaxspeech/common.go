package minimaxspeech

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/service"
)

const (
	PublicModelVoiceClone  = "minimax-voice-clone"
	PublicModelVoiceDesign = "minimax-voice-design"

	VoiceClonePrefix  = "omnimux_mm_vc_"
	VoiceDesignPrefix = "omnimux_mm_vd_"

	asyncTTSSubmitPath = "/v1/t2a_async_v2"
	asyncTTSQueryPath  = "/v1/query/t2a_async_query_v2"
	fileUploadPath     = "/v1/files/upload"
	fileContentPath    = "/v1/files/retrieve_content"
	voiceClonePath     = "/v1/voice_clone"
	voiceDesignPath    = "/v1/voice_design"

	voiceIDMinLen = 8
	voiceIDMaxLen = 191

	maxAsyncTTSUploadBytes  = 50 << 20
	maxAsyncZipUncompressed = 10 << 20
	maxAsyncZipEntries      = 500
	maxVoiceCloneAudioBytes = 20 << 20
	maxVoiceCloneTextRunes  = 1000
	maxVoiceDesignTextRunes = 500
	maxTextValidationRunes  = 200
)

type taskMode uint8

const (
	modeAsyncTTS taskMode = iota + 1
	modeVoiceClone
	modeVoiceDesign
)

type miniMaxBaseResp struct {
	StatusCode int64  `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

func resolveBaseURL(raw string) string {
	return minimax.ResolveBaseURL(raw)
}

func generateVoiceID(prefix string) string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return prefix + strconv.FormatInt(common.GetTimestamp(), 36)
	}
	return prefix + hex.EncodeToString(buf)
}

func validateMiniMaxVoiceID(id string) error {
	if len(id) < voiceIDMinLen || len(id) > voiceIDMaxLen {
		return fmt.Errorf("voice_id must be %d~%d characters, got %d", voiceIDMinLen, voiceIDMaxLen, len(id))
	}
	first := id[0]
	if !(first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z') {
		return errors.New("voice_id must start with an English letter")
	}
	last := id[len(id)-1]
	if last == '-' || last == '_' {
		return errors.New("voice_id must not end with '-' or '_'")
	}
	for _, r := range id {
		isAlphaNum := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !isAlphaNum && r != '-' && r != '_' {
			return errors.New("voice_id may only contain letters, digits, '-' and '_'")
		}
	}
	if !strings.HasPrefix(id, model.VoiceCloneNamespacePrefix) {
		return fmt.Errorf("voice_id must start with the platform namespace %q", model.VoiceCloneNamespacePrefix)
	}
	return nil
}

func uploadMiniMaxFile(ctx context.Context, client *http.Client, baseURL, apiKey, purpose, filename string, data []byte) (int64, error) {
	if len(data) == 0 {
		return 0, fmt.Errorf("upload file %q is empty", filename)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("purpose", purpose); err != nil {
		return 0, err
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return 0, err
	}
	if _, err := part.Write(data); err != nil {
		return 0, err
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}

	url := resolveBaseURL(baseURL) + fileUploadPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", writer.FormDataContentType())

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("upload file request failed: %w", err)
	}
	defer service.CloseResponseBodyGracefully(resp)

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return 0, fmt.Errorf("read upload file response failed: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return 0, fmt.Errorf("upload file failed with HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		File struct {
			FileID int64 `json:"file_id"`
		} `json:"file"`
		BaseResp miniMaxBaseResp `json:"base_resp"`
	}
	if err := common.Unmarshal(respBody, &parsed); err != nil {
		return 0, fmt.Errorf("parse upload file response failed: %w", err)
	}
	if parsed.BaseResp.StatusCode != 0 {
		return 0, fmt.Errorf("minimax file upload error %d: %s", parsed.BaseResp.StatusCode, parsed.BaseResp.StatusMsg)
	}
	if parsed.File.FileID <= 0 {
		return 0, errors.New("minimax file upload returned empty file_id")
	}
	return parsed.File.FileID, nil
}

func firstForm(values map[string][]string, key string) string {
	list := values[key]
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
