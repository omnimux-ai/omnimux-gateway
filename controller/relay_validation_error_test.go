package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayValidationErrorReturnsInvalidRequestError(t *testing.T) {
	cases := []struct {
		name           string
		path           string
		format         types.RelayFormat
		body           string
		wantTopType    string
		wantErrType    string
		wantErrCode    string
		wantMsgContain string
	}{
		{
			name:           "reader ftp url",
			path:           "/v1/reader",
			format:         types.RelayFormatReader,
			body:           `{"model":"web-reader-v1","url":"ftp://example.com"}`,
			wantErrType:    "invalid_request_error",
			wantErrCode:    "invalid_request",
			wantMsgContain: "url must start with http:// or https://",
		},
		{
			name:           "reader missing url",
			path:           "/v1/reader",
			format:         types.RelayFormatReader,
			body:           `{"model":"web-reader-v1"}`,
			wantErrType:    "invalid_request_error",
			wantErrCode:    "invalid_request",
			wantMsgContain: "url is required",
		},
		{
			name:           "openai chat missing messages",
			path:           "/v1/chat/completions",
			format:         types.RelayFormatOpenAI,
			body:           `{"model":"gpt-4o"}`,
			wantErrType:    "invalid_request_error",
			wantErrCode:    "invalid_request",
			wantMsgContain: "messages is required",
		},
		{
			name:           "claude messages missing messages",
			path:           "/v1/messages",
			format:         types.RelayFormatClaude,
			body:           `{"model":"claude-3-7-sonnet"}`,
			wantTopType:    "error",
			wantErrType:    "invalid_request_error",
			wantMsgContain: "messages is required",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			const reqID = "validation-err-test-id"
			c.Set(common.RequestIdKey, reqID)

			Relay(c, tc.format)

			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			if tc.format == types.RelayFormatClaude {
				var body struct {
					Type  string            `json:"type"`
					Error types.ClaudeError `json:"error"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
				assert.Equal(t, tc.wantTopType, body.Type)
				assert.Equal(t, tc.wantErrType, body.Error.Type)
				assert.Contains(t, body.Error.Message, tc.wantMsgContain)
				assert.Contains(t, body.Error.Message, reqID)
				return
			}

			var body struct {
				Error types.OpenAIError `json:"error"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.wantErrType, body.Error.Type)
			assert.Equal(t, tc.wantErrCode, body.Error.Code)
			assert.Contains(t, body.Error.Message, tc.wantMsgContain)
			assert.Contains(t, body.Error.Message, reqID)
		})
	}
}

func TestWriteOpenAIRelayErrorValidationBoundary(t *testing.T) {
	t.Run("local 400 invalid_request normalizes HTTP type without mutating internal semantics", func(t *testing.T) {
		prevAutoDisable := common.AutomaticDisableChannelEnabled
		common.AutomaticDisableChannelEnabled = true
		t.Cleanup(func() {
			common.AutomaticDisableChannelEnabled = prevAutoDisable
		})

		for _, format := range []types.RelayFormat{types.RelayFormatReader, types.RelayFormatOpenAI} {
			t.Run(string(format), func(t *testing.T) {
				apiErr := types.NewError(errors.New("url must start with http:// or https://"), types.ErrorCodeInvalidRequest, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)

				writeOpenAIRelayError(c, format, apiErr)

				require.Equal(t, http.StatusBadRequest, w.Code)
				var actual struct {
					Error types.OpenAIError `json:"error"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &actual))
				assert.Equal(t, "invalid_request_error", actual.Error.Type)
				assert.Equal(t, "invalid_request", actual.Error.Code)
				assert.Equal(t, types.ErrorTypeNewAPIError, apiErr.GetErrorType())
				assert.Equal(t, "new_api_error", apiErr.ToOpenAIError().Type)
				assert.Equal(t, "local", service.RelayErrorSource(apiErr))
				assert.Equal(t, "stop", service.DecideRelayRetry(c, apiErr, 2).Action)
				assert.False(t, service.ShouldDisableChannel(apiErr))
			})
		}
	})

	t.Run("non-matching statuses, codes, and upstream errors keep original type", func(t *testing.T) {
		cases := []struct {
			name       string
			apiErr     *types.NewAPIError
			wantStatus int
			wantType   string
		}{
			{
				name:       "local 429 invalid_request",
				apiErr:     types.NewErrorWithStatusCode(errors.New("limited"), types.ErrorCodeInvalidRequest, http.StatusTooManyRequests, types.ErrOptionWithSkipRetry()),
				wantStatus: http.StatusTooManyRequests,
				wantType:   "new_api_error",
			},
			{
				name:       "local 400 model_not_found",
				apiErr:     types.NewErrorWithStatusCode(errors.New("missing model"), types.ErrorCodeModelNotFound, http.StatusBadRequest, types.ErrOptionWithSkipRetry()),
				wantStatus: http.StatusBadRequest,
				wantType:   "new_api_error",
			},
			{
				name:       "local 403 access_denied",
				apiErr:     types.NewErrorWithStatusCode(errors.New("denied"), types.ErrorCodeAccessDenied, http.StatusForbidden, types.ErrOptionWithSkipRetry()),
				wantStatus: http.StatusForbidden,
				wantType:   "new_api_error",
			},
			{
				name:       "upstream 400 custom error",
				apiErr:     types.WithOpenAIError(types.OpenAIError{Type: "custom_upstream_error", Code: "invalid_request", Message: "bad"}, http.StatusBadRequest),
				wantStatus: http.StatusBadRequest,
				wantType:   "custom_upstream_error",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)

				writeOpenAIRelayError(c, types.RelayFormatOpenAI, tc.apiErr)

				require.Equal(t, tc.wantStatus, w.Code)
				var actual struct {
					Error types.OpenAIError `json:"error"`
				}
				require.NoError(t, common.Unmarshal(w.Body.Bytes(), &actual))
				assert.Equal(t, tc.wantType, actual.Error.Type)
			})
		}
	})
}
