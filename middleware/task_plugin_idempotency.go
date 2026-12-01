package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const (
	contextKeyTaskPluginIdempotency = "task_plugin_idempotency_claim"
	maxTaskPluginIdempotencyKeyLen  = 128
	taskPluginIdemPendingTTL        = 30 * time.Second
	taskPluginIdemDoneTTL           = 24 * time.Hour
)

type taskPluginIdempotencyState string

const (
	taskPluginIdemStatePending taskPluginIdempotencyState = "pending"
	taskPluginIdemStateDone    taskPluginIdempotencyState = "done"
)

type taskPluginIdempotencyRecord struct {
	State       taskPluginIdempotencyState `json:"state"`
	Token       string                     `json:"token"`
	RequestHash string                     `json:"request_hash"`
	TaskID      string                     `json:"task_id,omitempty"`
	ExpiresAt   int64                      `json:"expires_at"`
}

type taskPluginIdempotencyClaim struct {
	ScopeKey    string
	RequestHash string
	Token       string
	Finalized   bool
}

var (
	inMemTaskPluginIdemMu sync.Mutex
	inMemTaskPluginIdem   = make(map[string]taskPluginIdempotencyRecord)

	taskPluginIdemFinalizeScript = redis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if cur ~= false then
	local hasPending = string.find(cur, ARGV[1], 1, true)
	local hasToken = string.find(cur, ARGV[2], 1, true)
	if not (hasPending and hasToken) then
		return 0
	end
end
redis.call("SET", KEYS[1], ARGV[3], "EX", tonumber(ARGV[4]))
return 1
`)

	taskPluginIdemDeleteScript = redis.NewScript(`
local cur = redis.call("GET", KEYS[1])
if cur == false then
	return 0
end
if not string.find(cur, ARGV[1], 1, true) then
	return 0
end
if ARGV[2] ~= "" and not string.find(cur, ARGV[2], 1, true) then
	return 0
end
return redis.call("DEL", KEYS[1])
`)
)

func taskPluginIdempotencyScopeKey(userID int, pluginKey, idempotencyKey string) string {
	sum := sha256.Sum256([]byte(idempotencyKey))
	return "task_plugin_idem:" + strconv.Itoa(userID) + ":" + pluginKey + ":" + hex.EncodeToString(sum[:])
}

func taskPluginIdempotencyRequestHash(modelName, action string, requestBody any) (string, error) {
	payload := map[string]any{
		"model":  modelName,
		"action": action,
		"body":   requestBody,
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func validTaskPluginIdempotencyKey(raw string) (string, bool) {
	key := strings.TrimSpace(raw)
	if key == "" || utf8.RuneCountInString(key) > maxTaskPluginIdempotencyKeyLen {
		return "", false
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return key, true
}

func readTaskPluginIdempotency(ctx context.Context, scopeKey string) (taskPluginIdempotencyRecord, bool, error) {
	if common.RedisEnabled && common.RDB != nil {
		raw, err := common.RDB.Get(ctx, scopeKey).Result()
		if errors.Is(err, redis.Nil) {
			return taskPluginIdempotencyRecord{}, false, nil
		}
		if err != nil {
			return taskPluginIdempotencyRecord{}, false, err
		}
		var rec taskPluginIdempotencyRecord
		if unmarshalErr := common.UnmarshalJsonStr(raw, &rec); unmarshalErr != nil {
			return taskPluginIdempotencyRecord{}, false, unmarshalErr
		}
		return rec, true, nil
	}

	now := time.Now().UnixNano()
	inMemTaskPluginIdemMu.Lock()
	defer inMemTaskPluginIdemMu.Unlock()
	rec, exists := inMemTaskPluginIdem[scopeKey]
	if !exists {
		return taskPluginIdempotencyRecord{}, false, nil
	}
	if rec.ExpiresAt > 0 && rec.ExpiresAt <= now {
		delete(inMemTaskPluginIdem, scopeKey)
		return taskPluginIdempotencyRecord{}, false, nil
	}
	return rec, true, nil
}

func setNXTaskPluginIdempotencyPending(ctx context.Context, scopeKey string, rec taskPluginIdempotencyRecord) (bool, error) {
	if common.RedisEnabled && common.RDB != nil {
		encoded, err := common.Marshal(rec)
		if err != nil {
			return false, err
		}
		return common.RDB.SetNX(ctx, scopeKey, string(encoded), taskPluginIdemPendingTTL).Result()
	}

	now := time.Now().UnixNano()
	inMemTaskPluginIdemMu.Lock()
	defer inMemTaskPluginIdemMu.Unlock()
	if existing, exists := inMemTaskPluginIdem[scopeKey]; exists && (existing.ExpiresAt == 0 || existing.ExpiresAt > now) {
		return false, nil
	}
	rec.ExpiresAt = time.Now().Add(taskPluginIdemPendingTTL).UnixNano()
	inMemTaskPluginIdem[scopeKey] = rec
	return true, nil
}

func writeTaskPluginIdempotencyDone(ctx context.Context, scopeKey string, rec taskPluginIdempotencyRecord) error {
	if common.RedisEnabled && common.RDB != nil {
		encoded, err := common.Marshal(rec)
		if err != nil {
			return err
		}
		stateMarker := `"state":"` + string(taskPluginIdemStatePending) + `"`
		tokenMarker := `"token":"` + rec.Token + `"`
		ttlSec := strconv.FormatInt(int64(taskPluginIdemDoneTTL.Seconds()), 10)
		return taskPluginIdemFinalizeScript.Run(ctx, common.RDB, []string{scopeKey}, stateMarker, tokenMarker, string(encoded), ttlSec).Err()
	}

	inMemTaskPluginIdemMu.Lock()
	defer inMemTaskPluginIdemMu.Unlock()
	if existing, exists := inMemTaskPluginIdem[scopeKey]; exists && (existing.State != taskPluginIdemStatePending || existing.Token != rec.Token) {
		return nil
	}
	rec.ExpiresAt = time.Now().Add(taskPluginIdemDoneTTL).UnixNano()
	inMemTaskPluginIdem[scopeKey] = rec
	return nil
}

func deleteTaskPluginIdempotencyIfMatch(ctx context.Context, scopeKey string, state taskPluginIdempotencyState, token string) {
	if common.RedisEnabled && common.RDB != nil {
		stateMarker := `"state":"` + string(state) + `"`
		tokenMarker := ""
		if token != "" {
			tokenMarker = `"token":"` + token + `"`
		}
		_ = taskPluginIdemDeleteScript.Run(ctx, common.RDB, []string{scopeKey}, stateMarker, tokenMarker).Err()
		return
	}

	inMemTaskPluginIdemMu.Lock()
	defer inMemTaskPluginIdemMu.Unlock()
	rec, exists := inMemTaskPluginIdem[scopeKey]
	if !exists || rec.State != state {
		return
	}
	if token != "" && rec.Token != token {
		return
	}
	delete(inMemTaskPluginIdem, scopeKey)
}

func renderIdempotentTaskReplay(
	c *gin.Context,
	pinned pluginruntime.PinnedRoute,
	requestContext pluginruntime.RouteRequestContext,
	task *model.Task,
	modelName string,
) {
	if pinned.Route.Render != "" {
		view, err := service.BuildTaskPluginView(task)
		if err == nil {
			if encoded, marshalErr := common.Marshal(view); marshalErr == nil {
				if body, callErr := pinned.Plugin.Engine.CallPath(c.Request.Context(), "native", []string{pinned.Route.Render}, requestContext.JSValue(), pluginruntime.RawJSON(encoded)); callErr == nil {
					c.Abort()
					c.JSON(http.StatusOK, body)
					return
				}
			}
		}
		abortTaskPluginRouteError(c, http.StatusInternalServerError)
		return
	}
	createdAt := task.CreatedAt
	if createdAt == 0 {
		createdAt = task.SubmitTime
	}
	c.Abort()
	c.JSON(http.StatusOK, map[string]any{
		"id":         task.TaskID,
		"task_id":    task.TaskID,
		"status":     "queued",
		"model":      modelName,
		"created_at": createdAt,
	})
}

func handleTaskPluginSubmitIdempotency(
	c *gin.Context,
	pinned pluginruntime.PinnedRoute,
	requestContext pluginruntime.RouteRequestContext,
	resolved map[string]any,
	servedModel string,
	action string,
) (handled bool, ok bool) {
	rawIdemKey, present := resolved["idempotencyKey"]
	if !present || rawIdemKey == nil {
		return false, true
	}
	rawStr, isStr := rawIdemKey.(string)
	if !isStr {
		abortTaskPluginRouteErrorDetail(c, http.StatusBadRequest, "idempotencyKey must be a string")
		return true, false
	}
	idemKey, valid := validTaskPluginIdempotencyKey(rawStr)
	if !valid {
		abortTaskPluginRouteErrorDetail(c, http.StatusBadRequest, "idempotencyKey must be a non-empty string up to 128 characters")
		return true, false
	}

	userID := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	scopeKey := taskPluginIdempotencyScopeKey(userID, pinned.Plugin.Meta.Key, idemKey)
	requestHash, hashErr := taskPluginIdempotencyRequestHash(servedModel, action, requestContext.RequestBody)
	if hashErr != nil {
		abortTaskPluginRouteError(c, http.StatusInternalServerError)
		return true, false
	}

	token := common.GetUUID()
	pending := taskPluginIdempotencyRecord{
		State:       taskPluginIdemStatePending,
		Token:       token,
		RequestHash: requestHash,
	}

	for range 2 {
		rec, exists, readErr := readTaskPluginIdempotency(c.Request.Context(), scopeKey)
		if readErr != nil {
			abortTaskPluginRouteError(c, http.StatusServiceUnavailable)
			return true, false
		}
		if exists {
			if rec.RequestHash != requestHash {
				abortTaskPluginRouteErrorDetail(c, http.StatusConflict, "idempotency_key has already been used for a different request")
				return true, false
			}
			if rec.State == taskPluginIdemStatePending {
				abortTaskPluginRouteErrorDetail(c, http.StatusConflict, "concurrent request with the same idempotency_key is already in progress")
				return true, false
			}
			if rec.State == taskPluginIdemStateDone && rec.TaskID != "" {
				task, found, dbErr := model.GetByTaskId(userID, rec.TaskID)
				if dbErr != nil {
					abortTaskPluginRouteError(c, http.StatusInternalServerError)
					return true, false
				}
				if found && task != nil && slices.Contains(taskPluginLegacyPlatforms(pinned.Plugin.Meta), task.Platform) {
					renderIdempotentTaskReplay(c, pinned, requestContext, task, servedModel)
					return true, true
				}
				// Persisted task no longer exists; clean stale record and re-claim once.
				deleteTaskPluginIdempotencyIfMatch(c.Request.Context(), scopeKey, taskPluginIdemStateDone, rec.Token)
			}
		}

		acquired, nxErr := setNXTaskPluginIdempotencyPending(c.Request.Context(), scopeKey, pending)
		if nxErr != nil {
			abortTaskPluginRouteError(c, http.StatusServiceUnavailable)
			return true, false
		}
		if acquired {
			c.Set(contextKeyTaskPluginIdempotency, &taskPluginIdempotencyClaim{
				ScopeKey:    scopeKey,
				RequestHash: requestHash,
				Token:       token,
			})
			return false, true
		}
	}

	abortTaskPluginRouteErrorDetail(c, http.StatusConflict, "concurrent request with the same idempotency_key is already in progress")
	return true, false
}

// FinalizeTaskPluginIdempotency marks an active submit idempotency claim as durable
// once the task row has been persisted.
func FinalizeTaskPluginIdempotency(c *gin.Context, taskID string) {
	if c == nil || strings.TrimSpace(taskID) == "" {
		return
	}
	raw, exists := c.Get(contextKeyTaskPluginIdempotency)
	claim, ok := raw.(*taskPluginIdempotencyClaim)
	if !exists || !ok || claim == nil || claim.Finalized {
		return
	}
	claim.Finalized = true
	reqCtx := context.Background()
	if c.Request != nil {
		reqCtx = context.WithoutCancel(c.Request.Context())
	}
	ctx, cancel := context.WithTimeout(reqCtx, 3*time.Second)
	defer cancel()
	_ = writeTaskPluginIdempotencyDone(ctx, claim.ScopeKey, taskPluginIdempotencyRecord{
		State:       taskPluginIdemStateDone,
		Token:       claim.Token,
		RequestHash: claim.RequestHash,
		TaskID:      taskID,
	})
}

// ReleaseTaskPluginIdempotency deletes an unfinalized pending idempotency lock
// so failed submissions before durable persistence can be retried safely.
func ReleaseTaskPluginIdempotency(c *gin.Context) {
	if c == nil {
		return
	}
	raw, exists := c.Get(contextKeyTaskPluginIdempotency)
	claim, ok := raw.(*taskPluginIdempotencyClaim)
	if !exists || !ok || claim == nil || claim.Finalized {
		return
	}
	reqCtx := context.Background()
	if c.Request != nil {
		reqCtx = context.WithoutCancel(c.Request.Context())
	}
	ctx, cancel := context.WithTimeout(reqCtx, 3*time.Second)
	defer cancel()
	deleteTaskPluginIdempotencyIfMatch(ctx, claim.ScopeKey, taskPluginIdemStatePending, claim.Token)
}
