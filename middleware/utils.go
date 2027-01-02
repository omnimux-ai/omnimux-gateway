package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

func abortWithOpenAiMessage(c *gin.Context, statusCode int, message string, code ...types.ErrorCode) {
	codeStr := ""
	if len(code) > 0 {
		codeStr = string(code[0])
	}
	userId := c.GetInt("id")
	_, preparedPluginRoute := c.Get(pluginruntime.ContextKeyRouteRequest)
	if !preparedPluginRoute || !RespondTaskPluginError(c, &dto.TaskError{
		Code:       codeStr,
		Message:    message,
		StatusCode: statusCode,
	}) {
		writeOpenAIErrorMessage(c, statusCode, message, codeStr)
	}
	c.Abort()
	logger.LogError(c.Request.Context(), common.LogText("user %d | %s", userId, message))
}

// abortTokenAuthMessage fixes the authentication result before a native route
// can render its own JSON envelope.
func abortTokenAuthMessage(c *gin.Context, statusCode int, message string, code ...types.ErrorCode) {
	c.Abort()
	if !respondEarlyNativeAuthError(c, statusCode) && !c.Writer.Written() {
		codeStr := ""
		if len(code) > 0 {
			codeStr = string(code[0])
		}
		writeOpenAIErrorMessage(c, statusCode, message, codeStr)
	}
	logger.LogError(c.Request.Context(), common.LogText("user %d | %s", c.GetInt("id"), message))
}

func writeOpenAIErrorMessage(c *gin.Context, statusCode int, message, code string) {
	errorType := "new_api_error"
	if statusCode == http.StatusBadRequest && (code == "" || code == string(types.ErrorCodeInvalidRequest)) {
		errorType = "invalid_request_error"
	}
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"message": common.MessageWithRequestId(message, c.GetString(common.RequestIdKey)),
			"type":    errorType,
			"code":    code,
		},
	})
}

func abortWithMidjourneyMessage(c *gin.Context, statusCode int, code int, description string) {
	c.JSON(statusCode, gin.H{
		"description": description,
		"type":        "new_api_error",
		"code":        code,
	})
	c.Abort()
	logger.LogError(c.Request.Context(), description)
}
