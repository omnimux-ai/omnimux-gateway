package monid

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const ChannelName = "monid"

// Adaptor bridges OmniMux /v1/reader and curated data-api chat-completions
// endpoints to Monid's POST /v1/run protocol.
type Adaptor struct {
	httpClient *http.Client
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	if info == nil || info.ChannelMeta == nil {
		return DefaultBaseURL + "/v1/run?output=inline", nil
	}
	return resolveBaseURL(info.ChannelBaseUrl) + "/v1/run?output=inline", nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	if req == nil || info == nil || info.ChannelMeta == nil {
		return errors.New("missing request header or relay metadata")
	}
	req.Set("Authorization", "Bearer "+info.ApiKey)
	req.Set("Content-Type", "application/json")
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	// Defer social plan validation to DoRequest so both default and pass-through
	// channels return HTTP 400 via syntheticErrorResponse instead of TextHelper's
	// 500 convert_request_failed wrapper.
	return request, nil
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, errors.New("data channel does not support rerank requests")
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, errors.New("data channel does not support embedding requests")
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	return nil, errors.New("data channel does not support audio requests")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	return nil, errors.New("data channel does not support image requests")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, errors.New("data channel does not support responses requests")
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	return nil, errors.New("data channel does not support claude messages requests")
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	return nil, errors.New("data channel does not support gemini requests")
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	if c == nil || c.Request == nil || info == nil || info.ChannelMeta == nil {
		return syntheticErrorResponse(newCallError(http.StatusBadRequest, "invalid_request", "missing request context or channel metadata")), nil
	}
	client := a.httpClient
	if client == nil {
		client = service.GetHttpClient()
	}

	var plan *ExecutionPlan
	var callErr *CallError

	switch info.RelayMode {
	case relayconstant.RelayModeReader:
		readerReq, ok := info.Request.(*dto.ReaderRequest)
		if !ok {
			return syntheticErrorResponse(newCallError(http.StatusBadRequest, "invalid_request", "invalid reader request")), nil
		}
		model := info.UpstreamModelName
		if model == "" {
			model = info.OriginModelName
		}
		plan, callErr = buildReaderPlan(model, readerReq)
	case relayconstant.RelayModeChatCompletions:
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return syntheticErrorResponse(newCallError(http.StatusBadRequest, "invalid_request", "failed to read request body")), nil
		}
		raw, err := storage.Bytes()
		if err != nil {
			return syntheticErrorResponse(newCallError(http.StatusBadRequest, "invalid_request", "failed to read request body")), nil
		}
		model := info.UpstreamModelName
		if model == "" {
			model = info.OriginModelName
		}
		plan, callErr = buildSocialPlan(model, raw)
	default:
		return syntheticErrorResponse(newCallError(http.StatusBadRequest, "invalid_request", "unsupported relay mode for data channel")), nil
	}

	if callErr != nil {
		return syntheticErrorResponse(callErr), nil
	}

	ctx := c.Request.Context()
	result, callErr := ExecuteRun(ctx, client, info.ChannelBaseUrl, info.ApiKey, plan.Primary, plan.PrimaryOpts)
	if callErr != nil && plan.Fallback != nil && plan.FallbackOnCode[callErr.StatusCode] {
		fbOpts := plan.PrimaryOpts
		if plan.FallbackOpts != nil {
			fbOpts = *plan.FallbackOpts
		}
		result, callErr = ExecuteRun(ctx, client, info.ChannelBaseUrl, info.ApiKey, *plan.Fallback, fbOpts)
	}
	if callErr != nil {
		return syntheticErrorResponse(callErr), nil
	}

	if info.RelayMode == relayconstant.RelayModeReader {
		contentType, body, fmtErr := formatReaderOutput(plan, result.OutputRaw)
		if fmtErr != nil {
			return syntheticErrorResponse(fmtErr), nil
		}
		return syntheticOKResponse(contentType, body), nil
	}

	wrapped, err := json.Marshal(map[string]any{
		"code": 200,
		"data": json.RawMessage(result.OutputRaw),
	})
	if err != nil {
		return syntheticErrorResponse(newCallError(http.StatusInternalServerError, "marshal_error", "failed to encode data response")), nil
	}
	return syntheticOKResponse("application/json; charset=utf-8", wrapped), nil
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if resp == nil {
		return nil, types.NewOpenAIError(errors.New("empty upstream response"), types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return nil, types.NewOpenAIError(readErr, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		c.Writer.Header().Set("Content-Type", ct)
	}
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write(body)

	// Return synthetic unit usage so per-call fixed(...) billing settles cleanly.
	return &dto.Usage{
		PromptTokens: 1,
		TotalTokens:  1,
	}, nil
}

func (a *Adaptor) GetModelList() []string {
	return ModelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

func syntheticOKResponse(contentType string, body []byte) *http.Response {
	h := make(http.Header)
	h.Set("Content-Type", contentType)
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

func standardErrorType(statusCode int) string {
	switch statusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "invalid_request_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusPaymentRequired:
		return "insufficient_quota"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	default:
		return "server_error"
	}
}

func syntheticErrorResponse(callErr *CallError) *http.Response {
	if callErr == nil {
		callErr = newCallError(http.StatusInternalServerError, "server_error", "internal data channel error")
	}
	statusCode := callErr.StatusCode
	if statusCode == 0 {
		statusCode = http.StatusInternalServerError
	}
	payload, _ := json.Marshal(map[string]any{
		"error": map[string]any{
			"message": callErr.Message,
			"type":    standardErrorType(statusCode),
			"code":    callErr.Code,
		},
	})
	h := make(http.Header)
	h.Set("Content-Type", "application/json; charset=utf-8")
	return &http.Response{
		StatusCode:    statusCode,
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(payload)),
		ContentLength: int64(len(payload)),
	}
}
