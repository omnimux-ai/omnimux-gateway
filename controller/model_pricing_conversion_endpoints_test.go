package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeprecatedLegacyPricingEndpointsReturnGone(t *testing.T) {
	_ = modelManagementDB(t, "sqlite", "")

	convertRec := modelManagementRequest(t, PreviewModelPricingConversion, http.MethodPost, "/api/option/model_pricing/convert", map[string]any{
		"model_name": "gpt-4o",
		"pricing":    model.PricingValues{"ModelRatio": 1},
	}, nil)
	assert.Equal(t, http.StatusGone, convertRec.Code)
	assert.Contains(t, convertRec.Body.String(), `"success":false`)

	resetRec := modelManagementRequest(t, ResetModelRatio, http.MethodPost, "/api/option/rest_model_ratio", map[string]any{}, nil)
	assert.Equal(t, http.StatusGone, resetRec.Code)
	assert.Contains(t, resetRec.Body.String(), `"success":false`)

	_, err := model.PreviewModelPricingConversion("gpt-4o", model.PricingValues{"ModelRatio": 1.0})
	require.ErrorContains(t, err, "no longer supported")

	_, err = model.PreviewModelPricingConversion("magi-2", model.PricingValues{"ModelPrice": 0.11})
	require.ErrorContains(t, err, "no longer supported")
}
