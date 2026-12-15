package mcpserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
	"github.com/gin-gonic/gin"
)

const (
	MaxMCPRequestBodyBytes int64 = 1 << 20 // 1 MiB

	MCPServerName            = "OmniMux"
	MCPServerVersion         = "1.0.0"
	DefaultProtocolVersion   = "2025-11-25"
	ProtectedResourceRelPath = "/.well-known/oauth-protected-resource/api/mcp"
)

var supportedProtocolVersions = []string{
	"2025-11-25",
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

// HandleHTTP serves the native Streamable HTTP MCP resource server at /api/mcp.
func HandleHTTP(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")

	if c.Request.Method != http.MethodPost {
		c.Header("Allow", "POST, OPTIONS")
		writeJSON(c, http.StatusMethodNotAllowed, map[string]any{
			"error":             "method_not_allowed",
			"error_description": "Only POST (and OPTIONS preflight) is supported on the stateless Streamable HTTP MCP endpoint.",
		})
		return
	}

	rawToken, ok := extractBearerToken(c.GetHeader("Authorization"))
	if !ok {
		writeUnauthorizedChallenge(c, "missing bearer OAuth 2.1 access token")
		return
	}

	issuer := oauth2as.CanonicalIssuer(c)
	resource := oauth2as.CanonicalMCPResource(c)
	verified, err := oauth2as.VerifyAccessToken(rawToken, issuer, resource)
	if err != nil || verified == nil || verified.Grant == nil || verified.User == nil {
		writeUnauthorizedChallenge(c, "invalid, expired, or revoked OAuth 2.1 access token")
		return
	}

	contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
	if !strings.HasPrefix(contentType, "application/json") {
		writeJSON(c, http.StatusUnsupportedMediaType, map[string]any{
			"error":             "unsupported_media_type",
			"error_description": "Content-Type must be application/json",
		})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxMCPRequestBodyBytes)
	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		writeJSONRPCError(c, http.StatusBadRequest, nil, -32700, "failed to read request body", nil)
		return
	}
	trimmed := strings.TrimSpace(string(bodyBytes))
	if trimmed == "" {
		writeJSONRPCError(c, http.StatusBadRequest, nil, -32600, "empty request body", nil)
		return
	}
	if strings.HasPrefix(trimmed, "[") {
		writeJSONRPCError(c, http.StatusBadRequest, nil, -32600, "JSON-RPC batch requests are not supported", nil)
		return
	}

	var req jsonRPCRequest
	if err := common.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONRPCError(c, http.StatusBadRequest, nil, -32700, "invalid JSON payload", nil)
		return
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		writeJSONRPCError(c, http.StatusBadRequest, req.ID, -32600, "invalid JSON-RPC 2.0 request", nil)
		return
	}

	// Negotiate/echo protocol version header if client sent a supported one.
	protoHeader := strings.TrimSpace(c.GetHeader("MCP-Protocol-Version"))
	if slices.Contains(supportedProtocolVersions, protoHeader) {
		c.Header("MCP-Protocol-Version", protoHeader)
	} else {
		c.Header("MCP-Protocol-Version", DefaultProtocolVersion)
	}

	// JSON-RPC notifications (omitted or null id) produce 202 Accepted with no body.
	if isNotificationRequest(req) {
		c.Status(http.StatusAccepted)
		return
	}

	switch req.Method {
	case "initialize":
		handleInitialize(c, req)
	case "ping":
		writeJSONRPCResult(c, http.StatusOK, req.ID, map[string]any{})
	case "tools/list":
		tools := filterToolsForGrant(verified, c.Query("toolsets"))
		writeJSONRPCResult(c, http.StatusOK, req.ID, map[string]any{
			"tools": tools,
		})
	case "tools/call":
		handleToolsCall(c, req, verified)
	default:
		writeJSONRPCError(c, http.StatusOK, req.ID, -32601, fmt.Sprintf("method not found: %s", req.Method), nil)
	}
}

func handleInitialize(c *gin.Context, req jsonRPCRequest) {
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(req.Params) > 0 {
		_ = common.Unmarshal(req.Params, &params)
	}
	negotiated := DefaultProtocolVersion
	if slices.Contains(supportedProtocolVersions, strings.TrimSpace(params.ProtocolVersion)) {
		negotiated = strings.TrimSpace(params.ProtocolVersion)
	}
	c.Header("MCP-Protocol-Version", negotiated)
	writeJSONRPCResult(c, http.StatusOK, req.ID, map[string]any{
		"protocolVersion": negotiated,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    MCPServerName,
			"version": MCPServerVersion,
		},
		"instructions": "OmniMux Content Commerce & AI Model Gateway MCP. Use omnimux_estimate_cost before paid generations to get credits (1 USD = 10 credits, 50,000 raw quota = 1 credit) and an optional single-use estimate_token. If a call returns 402 insufficient_balance with a draft_id, resume cleanly after balance top-up. Poll async tasks with omnimux_task_get no more than once every 2-5 seconds. Social posting supports TikTok official video.upload draft mode.",
	})
}

func handleToolsCall(c *gin.Context, req jsonRPCRequest, verified *oauth2as.VerifiedGrant) {
	var call struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if len(req.Params) == 0 || common.Unmarshal(req.Params, &call) != nil || strings.TrimSpace(call.Name) == "" {
		writeJSONRPCError(c, http.StatusOK, req.ID, -32602, "invalid tools/call params: name is required", nil)
		return
	}
	if call.Arguments == nil {
		call.Arguments = map[string]any{}
	}

	tool, found := findRegisteredTool(call.Name)
	if !found {
		writeJSONRPCError(c, http.StatusOK, req.ID, -32602, fmt.Sprintf("unknown tool: %s", call.Name), nil)
		return
	}

	// Enforce OAuth scopes fail-closed before rate limits or execution.
	if required := tool.ResolveScopes(call.Arguments); len(required) > 0 {
		if missing := missingGrantScopes(verified.Scopes, required); len(missing) > 0 {
			writeInsufficientScopeChallenge(c, req.ID, required, missing)
			return
		}
	}
	if len(tool.VisibleAny) > 0 && !toolVisibleToGrant(tool, verified) {
		writeInsufficientScopeChallenge(c, req.ID, tool.VisibleAny, tool.VisibleAny)
		return
	}

	isHeavy := tool.Heavy
	if call.Name == "omnimux_research" {
		if dry, ok := boolArg(call.Arguments, "dry_run"); ok && dry {
			isHeavy = false
		}
	}

	release, rateErr := acquireGrantSlot(verified.Grant.GrantID, isHeavy)
	if rateErr != nil {
		writeToolFailureResult(c, req.ID, rateErr)
		return
	}
	defer release()

	_ = model.TouchOmnimuxOAuthGrantUsed(verified.Grant.GrantID, time.Now())

	result, failure := tool.Invoke(c.Request.Context(), verified, call.Arguments)
	if failure != nil {
		// Handle dynamic insufficient_scope returned from handler checks cleanly.
		if failure.Code == "insufficient_scope" {
			var reqScopes []string
			if rawReq, ok := failure.Details["required_scopes"].([]string); ok {
				reqScopes = rawReq
			}
			writeInsufficientScopeChallenge(c, req.ID, reqScopes, reqScopes)
			return
		}
		writeToolFailureResult(c, req.ID, failure)
		return
	}

	skipQueryRedact := (call.Name == "omnimux_file_upload" && strings.EqualFold(stringArg(call.Arguments, "action"), "presign")) ||
		(call.Name == "omnimux_social_post" && strings.EqualFold(stringArg(call.Arguments, "action"), "presign_media"))
	sanitized := redactValue(result, !skipQueryRedact)
	cleanMap, _ := sanitized.(map[string]any)
	encoded, err := common.Marshal(sanitized)
	if err != nil {
		writeJSONRPCError(c, http.StatusInternalServerError, req.ID, -32603, "failed to encode tool response", nil)
		return
	}
	isErr := false
	if cleanMap != nil {
		if okVal, hasOK := cleanMap["success"].(bool); hasOK && !okVal {
			isErr = true
		}
	}

	callRes := map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(encoded)},
		},
		"isError": isErr,
	}
	if !isErr && cleanMap != nil {
		callRes["structuredContent"] = cleanMap
	}
	writeJSONRPCResult(c, http.StatusOK, req.ID, callRes)
}

func extractBearerToken(header string) (string, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", false
	}
	scheme, rest, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok := strings.TrimSpace(rest)
	return tok, tok != ""
}

func protectedResourceMetadataURL(c *gin.Context) string {
	return oauth2as.CanonicalIssuer(c) + ProtectedResourceRelPath
}

func writeUnauthorizedChallenge(c *gin.Context, desc string) {
	challenge := fmt.Sprintf(`Bearer resource_metadata="%s", error="invalid_token", error_description="%s"`,
		protectedResourceMetadataURL(c), strings.ReplaceAll(redactSecrets(desc), `"`, `'`))
	c.Header("WWW-Authenticate", challenge)
	writeJSON(c, http.StatusUnauthorized, map[string]any{
		"error":             "invalid_token",
		"error_description": redactSecrets(desc),
	})
}

func writeInsufficientScopeChallenge(c *gin.Context, reqID json.RawMessage, required, missing []string) {
	scopeStr := strings.Join(required, " ")
	challenge := fmt.Sprintf(`Bearer resource_metadata="%s", error="insufficient_scope", scope="%s"`,
		protectedResourceMetadataURL(c), scopeStr)
	c.Header("WWW-Authenticate", challenge)
	writeJSONRPCError(c, http.StatusForbidden, reqID, -32003, "insufficient_scope: missing "+strings.Join(missing, ", "), map[string]any{
		"error":           "insufficient_scope",
		"required_scopes": required,
		"missing_scopes":  missing,
	})
}

func writeToolFailureResult(c *gin.Context, reqID json.RawMessage, f *toolFailure) {
	payload := map[string]any{
		"success": false,
		"code":    f.Code,
		"message": redactSecrets(f.Message),
	}
	if f.Status > 0 {
		payload["http_status"] = f.Status
	}
	if len(f.Details) > 0 {
		payload["details"] = redactValue(f.Details, true)
	}
	raw, err := common.Marshal(payload)
	if err != nil {
		raw = []byte(`{"success":false,"code":"internal_error","message":"failed to serialize error"}`)
	}
	writeJSONRPCResult(c, http.StatusOK, reqID, map[string]any{
		"content": []map[string]any{
			{"type": "text", "text": string(raw)},
		},
		"isError": true,
	})
}

func isNotificationRequest(req jsonRPCRequest) bool {
	return len(req.ID) == 0
}

func writeJSONRPCResult(c *gin.Context, status int, id json.RawMessage, result any) {
	if len(id) == 0 || strings.TrimSpace(string(id)) == "" {
		id = json.RawMessage("null")
	}
	writeJSON(c, status, jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	})
}

func writeJSONRPCError(c *gin.Context, status int, id json.RawMessage, code int, msg string, data any) {
	if len(id) == 0 || strings.TrimSpace(string(id)) == "" {
		id = json.RawMessage("null")
	}
	writeJSON(c, status, jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &jsonRPCError{
			Code:    code,
			Message: redactSecrets(msg),
			Data:    redactValue(data, true),
		},
	})
}

func writeJSON(c *gin.Context, status int, v any) {
	raw, err := common.Marshal(v)
	if err != nil {
		c.Data(http.StatusInternalServerError, "application/json; charset=utf-8", []byte(`{"error":"marshal_error"}`))
		return
	}
	c.Data(status, "application/json; charset=utf-8", raw)
}
