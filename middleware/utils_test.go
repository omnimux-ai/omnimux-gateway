package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteOpenAIErrorMessageStandardValidationType(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name     string
		status   int
		code     string
		wantType string
		viaAbort bool
	}{
		{name: "400 empty code", status: http.StatusBadRequest, code: "", wantType: "invalid_request_error"},
		{name: "400 invalid_request code", status: http.StatusBadRequest, code: string(types.ErrorCodeInvalidRequest), wantType: "invalid_request_error", viaAbort: true},
		{name: "400 model_not_found code", status: http.StatusBadRequest, code: string(types.ErrorCodeModelNotFound), wantType: "new_api_error"},
		{name: "401 empty code", status: http.StatusUnauthorized, code: "", wantType: "new_api_error"},
		{name: "403 empty code", status: http.StatusForbidden, code: "", wantType: "new_api_error"},
		{name: "429 empty code", status: http.StatusTooManyRequests, code: "", wantType: "new_api_error"},
		{name: "503 model_not_found code", status: http.StatusServiceUnavailable, code: string(types.ErrorCodeModelNotFound), wantType: "new_api_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/reader", nil)
			c.Set(common.RequestIdKey, "mw-validation-req")

			if tc.viaAbort {
				abortWithOpenAiMessage(c, tc.status, "bad parameter", types.ErrorCode(tc.code))
				assert.True(t, c.IsAborted())
			} else {
				writeOpenAIErrorMessage(c, tc.status, "bad parameter", tc.code)
			}

			require.Equal(t, tc.status, w.Code)
			var body struct {
				Error struct {
					Message string `json:"message"`
					Type    string `json:"type"`
					Code    string `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.wantType, body.Error.Type)
			assert.Equal(t, tc.code, body.Error.Code)
			assert.Contains(t, body.Error.Message, "bad parameter")
			assert.Contains(t, body.Error.Message, "mw-validation-req")
		})
	}
}
