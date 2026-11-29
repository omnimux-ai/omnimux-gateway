package relay

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	tasksora "github.com/QuantumNous/new-api/relay/channel/task/sora"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTaskPathBillingExpressionContract verifies that all models reachable by
// the task submit path (async image list ∪ -task suffix) which use tiered_expr
// satisfy the task path pricing invariant: any fixed pricing must be strictly
// request-scoped (no usage meters).
func TestTaskPathBillingExpressionContract(t *testing.T) {
	baselinePath := filepath.Join("..", "scripts", "ops", "config-baseline", "options.json")
	data, err := os.ReadFile(baselinePath)
	if errors.Is(err, os.ErrNotExist) {
		// The production config baseline is operations material and is not
		// published with this repository; the same gate runs where it lives.
		t.Skip("operations fixture scripts/ops/config-baseline/options.json is not present in this repository")
	}
	require.NoError(t, err, "reading baseline options.json")

	var options struct {
		BillingMode map[string]string `json:"billing_setting.billing_mode"`
		BillingExpr map[string]string `json:"billing_setting.billing_expr"`
	}
	require.NoError(t, common.Unmarshal(data, &options))

	taskModelsChecked := 0
	for model, mode := range options.BillingMode {
		if mode != "tiered_expr" {
			continue
		}
		expr := options.BillingExpr[model]
		require.NotEmpty(t, expr, "model %s marked tiered_expr must have expression", model)

		isTaskReachable := tasksora.IsAsyncImageModel(model) || strings.HasSuffix(model, "-task")
		if !isTaskReachable {
			continue
		}
		taskModelsChecked++

		t.Run(model, func(t *testing.T) {
			_, err := billingexpr.CompileFromCache(expr)
			require.NoError(t, err, "compiling expression for %s", model)

			if billingexpr.UsesFixedPricing(expr) {
				assert.True(t, billingexpr.IsRequestScopedFixedPricing(expr),
					"task-reachable model %s with fixed pricing must be request-scoped (no usage meters), got: %s",
					model, expr)
			}
		})
	}

	assert.GreaterOrEqual(t, taskModelsChecked, 4, "must cover at least gpt-image-2.5 and three -task models")
}

func TestTaskPathRejectsTokenVariableExpressions(t *testing.T) {
	const sunburstExpr = `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`
	assert.True(t, billingexpr.UsesTokenVars(sunburstExpr))
	assert.False(t, billingexpr.UsesTokenVars(`u("seconds") * 0.11`))
	assert.False(t, billingexpr.UsesTokenVars(`tier("image", fixed(0.013072)) * image_count`))

	c, info := newTaskSubmitContext(t, "gpt-image-2.5-sunburst", "")
	info.OriginModelName = "gpt-image-2.5-sunburst"
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeSora)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations",
		strings.NewReader(`{"model":"gpt-image-2.5-sunburst","prompt":"a person in a red coat","size":"1024x576","n":1}`))
	c.Request.Header.Set("Content-Type", "application/json")

	_, _, taskErr := prepareTaskSubmissionPrice(c, info, false, false)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	assert.Nil(t, info.TieredBillingSnapshot)
}
