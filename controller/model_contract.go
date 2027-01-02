package controller

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/service"
)

// GetModelContract publishes one model's declared capability contract and, for
// enrolled video models, the verified variants served to the caller's groups.
func GetModelContract(c *gin.Context) {
	modelID := c.Param("model")
	if modelID == "" {
		common.ApiErrorMsg(c, "a model id is required")
		return
	}

	contract, ok := modelcontracts.For(modelID)
	if !ok {
		// Absence is a real answer, not an error: the model exists upstream but
		// no governance spec describes it yet. A caller must treat it as
		// "not established" rather than "no such capability".
		c.JSON(http.StatusNotFound, gin.H{
			"success": false,
			"message": "no capability contract is published for model " + modelID,
		})
		return
	}

	document := modelcontracts.All()
	response := gin.H{
		"contract": contract,
		"version":  modelcontracts.Version(&document),
	}
	var pricing model.Pricing
	var groupRatios map[string]float64
	if model.DB != nil {
		c.Header("Cache-Control", "private, no-store")
		var userGroup string
		var usableGroup map[string]string
		userGroup, usableGroup, groupRatios = pricingGroupView(c)
		autoGroups := service.GetUserAutoGroup(userGroup)
		pricing = model.Pricing{ModelName: modelID, Contract: &contract}
		var matched *model.Pricing
		for _, row := range model.GetCatalogPricing() {
			if row.ModelName == modelID {
				copyRow := row
				matched = &copyRow
				break
			}
			if row.ModelName == contract.ModelID {
				copyRow := row
				matched = &copyRow
			}
		}
		reachableGroups := make([]string, 0)
		if matched != nil && len(usableGroup) > 0 {
			pricing = *matched
			for _, group := range filterVisiblePricingGroups(matched.EnableGroup, usableGroup) {
				if group == "auto" {
					continue
				}
				reachableGroups = append(reachableGroups, group)
			}
			slices.Sort(reachableGroups)
		}
		response["served"] = len(reachableGroups) > 0
		response["reachable_groups"] = reachableGroups
		response["auto_reachable"] = slices.ContainsFunc(reachableGroups, func(group string) bool {
			return (group == "all" && len(autoGroups) > 0) || slices.Contains(autoGroups, group)
		})
	}
	if contract.GatewayProtocol == modelcontracts.VideoProtocolGenerations ||
		modelcontracts.ActiveVideoCapabilities().Managed(modelID) {
		c.Header("Cache-Control", "private, no-store")
		if model.DB == nil {
			_, _, groupRatios = pricingGroupView(c)
			pricing = model.Pricing{ModelName: modelID, Contract: &contract}
		}
		if effective := pricing.VideoCapabilitiesForGroups(groupRatios); effective != nil {
			response["effective_video"] = effective
		}
	}
	if contract.Family == "image" {
		if effectiveImage := pricing.ImageCapabilitiesForGroups(groupRatios); effectiveImage != nil {
			response["effective_image"] = effectiveImage
			response["contract"] = pricing.ProjectImageContractForGroups(effectiveImage)
		}
	}
	common.ApiSuccess(c, response)
}
