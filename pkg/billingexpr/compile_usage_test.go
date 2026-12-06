package billingexpr_test

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUsedUsageKeysExtractsLiteralCallsAndSkipsDynamicArguments(t *testing.T) {
	expression := `tier("base", u(" seconds ") * 0.4 + (u("clips") > 0 ? u("clips") * 0.1 : 0)) + (u(header("usage-key")) == nil ? 0 : 0)`

	keys := billingexpr.UsedUsageKeys(expression)

	assert.Equal(t, map[string]bool{"seconds": true, "clips": true}, keys)
}

func TestUsedUsageKeysReturnsNilForEmptyOrInvalidExpressions(t *testing.T) {
	assert.Nil(t, billingexpr.UsedUsageKeys(""))
	assert.Nil(t, billingexpr.UsedUsageKeys(`tier("broken",`))
}

func TestInspectExprExtractsBillingFeatures(t *testing.T) {
	t.Run("fixed per request", func(t *testing.T) {
		got, err := billingexpr.InspectExpr(`tier("request", fixed(0.002857))`)
		require.NoError(t, err)
		assert.True(t, got.FixedPricing)
		assert.False(t, got.UsesTokenVars)
		assert.False(t, got.HasConditionals)
		assert.Empty(t, got.UsedUsageKeys)
	})

	t.Run("fixed image count", func(t *testing.T) {
		got, err := billingexpr.InspectExpr(`tier("image", fixed(0.005147)) * image_count`)
		require.NoError(t, err)
		assert.True(t, got.FixedPricing)
		assert.True(t, got.UsedVars["image_count"])
	})

	t.Run("token linear", func(t *testing.T) {
		got, err := billingexpr.InspectExpr(`tier("standard", p * 4 + c * 20 + cr * 0.2)`)
		require.NoError(t, err)
		assert.False(t, got.FixedPricing)
		assert.True(t, got.UsesTokenVars)
		assert.False(t, got.UsesRequestProbes)
		assert.False(t, got.HasConditionals)
	})

	t.Run("tiered task captures conditional vs quantity keys", func(t *testing.T) {
		got, err := billingexpr.InspectExpr(`u("resolution") == "480p" ? tier("480p", u("seconds") * 0.08) : tier("720p", u("seconds") * 0.18)`)
		require.NoError(t, err)
		assert.False(t, got.FixedPricing)
		assert.False(t, got.UsesTokenVars)
		assert.True(t, got.HasConditionals)
		assert.Equal(t, map[string]bool{"resolution": true, "seconds": true}, got.UsedUsageKeys)
		assert.Equal(t, map[string]bool{"resolution": true}, got.ConditionalUsageKeys)
	})

	t.Run("quantity conditional flagged", func(t *testing.T) {
		got, err := billingexpr.InspectExpr(`u("seconds") > 10 ? tier("long", u("seconds") * 0.2) : tier("short", u("seconds") * 0.1)`)
		require.NoError(t, err)
		assert.True(t, got.HasConditionals)
		assert.True(t, got.ConditionalUsageKeys["seconds"])
	})

	t.Run("dynamic key and request/time probes flagged", func(t *testing.T) {
		dyn, err := billingexpr.InspectExpr(`u(header("k")) == nil ? tier("a", u("seconds") * 0.1) : tier("b", u("seconds") * 0.2)`)
		require.NoError(t, err)
		assert.True(t, dyn.HasDynamicUsageKey)
		assert.True(t, dyn.UsesRequestProbes)

		timed, err := billingexpr.InspectExpr(`hour("Asia/Shanghai") >= 9 ? tier("peak", p * 1) : tier("off", p * 0.5)`)
		require.NoError(t, err)
		assert.True(t, timed.UsesRequestProbes)
		assert.True(t, timed.UsesTokenVars)
	})

	t.Run("errors propagate", func(t *testing.T) {
		_, err := billingexpr.InspectExpr("")
		require.Error(t, err)
		_, err = billingexpr.InspectExpr(`tier("broken",`)
		require.Error(t, err)
	})
}
