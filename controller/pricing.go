package controller

import (
	"net/http"
	"slices"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

func filterPricingByUsableGroups(pricing []model.Pricing, usableGroup map[string]string) []model.Pricing {
	if len(pricing) == 0 {
		return pricing
	}
	if len(usableGroup) == 0 {
		return []model.Pricing{}
	}

	filtered := make([]model.Pricing, 0, len(pricing))
	for _, item := range pricing {
		if common.StringsContains(item.EnableGroup, "all") {
			filtered = append(filtered, item)
			continue
		}
		for _, group := range item.EnableGroup {
			if _, ok := usableGroup[group]; ok {
				filtered = append(filtered, item)
				break
			}
		}
	}
	return filtered
}

// filterPricingDefaults keeps only recommendation entries whose model is visible
// in this response and still carries at least one enabling group. A recommendation
// must never leak a model id the caller cannot actually select.
func filterPricingDefaults(pricing []model.Pricing, defaults map[string]string) map[string]string {
	if len(defaults) == 0 {
		return nil
	}
	present := make(map[string]struct{}, len(pricing))
	for _, item := range pricing {
		if len(item.EnableGroup) > 0 {
			present[item.ModelName] = struct{}{}
		}
	}
	filtered := make(map[string]string)
	for operation, modelID := range defaults {
		if _, ok := present[modelID]; ok {
			filtered[operation] = modelID
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

// filterPricingBrands keeps only canonical brand entries referenced by visible
// rows in this pricing response so the top-level dictionary never leaks hidden
// or delisted brands.
func filterPricingBrands(pricing []model.Pricing, brands map[string]modelcontracts.BrandMeta) map[string]modelcontracts.BrandMeta {
	if len(pricing) == 0 {
		return nil
	}
	filtered := make(map[string]modelcontracts.BrandMeta)
	for _, item := range pricing {
		brandID := item.BrandID
		brandName := item.BrandName
		if brandID == "" && item.Contract != nil {
			brandID = item.Contract.BrandID
			brandName = item.Contract.BrandName
		} else if brandName == "" && item.Contract != nil && item.Contract.BrandID == brandID {
			brandName = item.Contract.BrandName
		}
		if brandID == "" {
			continue
		}
		if _, exists := filtered[brandID]; exists {
			continue
		}
		if meta, ok := brands[brandID]; ok {
			filtered[brandID] = meta
		} else if brandName != "" {
			filtered[brandID] = modelcontracts.BrandMeta{ID: brandID, Name: brandName}
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func filterVisiblePricingGroups(groups []string, usableGroup map[string]string) []string {
	visible := make([]string, 0, len(groups))
	for _, group := range groups {
		if group == "all" {
			visible = append(visible, group)
			continue
		}
		if _, ok := usableGroup[group]; ok {
			visible = append(visible, group)
		}
	}
	return visible
}

func filterPricingAutoGroups(autoGroups []string, usableGroup map[string]string) []string {
	if len(autoGroups) == 0 || len(usableGroup) == 0 {
		return []string{}
	}
	filtered := make([]string, 0, len(autoGroups))
	for _, group := range autoGroups {
		if _, ok := usableGroup[group]; ok {
			filtered = append(filtered, group)
		}
	}
	return filtered
}

func filterPricingGroupMaps(rows []pricingResponseRow, usableGroup map[string]string, groupRatio map[string]float64) (map[string]string, map[string]float64) {
	referenced := make(map[string]struct{})
	for _, row := range rows {
		for _, groupName := range row.EnableGroup {
			if groupName == "all" {
				return usableGroup, groupRatio
			}
			referenced[groupName] = struct{}{}
		}
	}
	filteredUsable := make(map[string]string, len(referenced))
	for groupName, label := range usableGroup {
		if _, ok := referenced[groupName]; ok {
			filteredUsable[groupName] = label
		}
	}
	filteredRatio := make(map[string]float64, len(referenced))
	for groupName, ratio := range groupRatio {
		if _, ok := referenced[groupName]; ok {
			filteredRatio[groupName] = ratio
		}
	}
	return filteredUsable, filteredRatio
}

func pricingGroupView(c *gin.Context) (string, map[string]string, map[string]float64) {
	groupRatio := ratio_setting.GetGroupRatioCopy()
	var group string
	if userID := c.GetInt("id"); userID > 0 {
		user, err := model.GetUserCache(userID)
		if err == nil {
			group = user.Group
			for g := range groupRatio {
				ratio, ok := ratio_setting.GetGroupGroupRatio(group, g)
				if ok {
					groupRatio[g] = ratio
				}
			}
		}
	}

	usableGroup := service.GetUserUsableGroups(group)
	for group := range groupRatio {
		if _, ok := usableGroup[group]; !ok {
			delete(groupRatio, group)
		}
	}
	return group, usableGroup, groupRatio
}

type pricingResponseRow struct {
	model.Pricing
	DefaultGroup string   `json:"default_group"`
	GroupOrder   []string `json:"group_order"`
}

var (
	pricingGroupFallbackRows atomic.Uint64
	pricingGroupReadFailures atomic.Uint64
)

func pricingDefaultGroup(configured, userGroup string, enabled, order []string, usable map[string]string) string {
	if configured != "" {
		if _, ok := usable[configured]; ok && slices.Contains(enabled, configured) {
			return configured
		}
		return ""
	}
	for _, group := range []string{userGroup, "default"} {
		if _, ok := usable[group]; ok && group != "" && slices.Contains(enabled, group) {
			return group
		}
	}
	// The order has already been checked against enable_groups.
	for _, group := range order {
		if _, ok := usable[group]; ok && group != "" {
			return group
		}
	}
	return ""
}

func GetPricing(c *gin.Context) {
	pricing := model.GetCatalogPricing()
	group, usableGroup, groupRatio := pricingGroupView(c)
	pricing = filterPricingByUsableGroups(pricing, usableGroup)
	c.Header("Cache-Control", "private, no-store")
	config, err := model.LoadPricingGroupConfig(c.Request.Context())
	if err != nil {
		pricingGroupReadFailures.Add(1)
	}

	var rows []pricingResponseRow
	var brandPricing []model.Pricing
	var canonicalPricing []model.Pricing
	host := ""
	wireHeader := ""
	wireQuery := ""
	if c.Request != nil {
		host = c.Request.Host
		wireHeader = c.GetHeader("X-Omnimux-Wire-Alias")
		wireQuery = c.Query("wire_alias")
	}
	complianceActive := common.ModelComplianceActiveForHost(host)
	wireRewrite := common.ShouldRewriteWireModelNames(host, wireHeader, wireQuery)
	hasExplicitAlias := false
	if pricing != nil {
		rows = make([]pricingResponseRow, 0, len(pricing))
		brandPricing = make([]model.Pricing, 0, len(pricing))
		canonicalPricing = make([]model.Pricing, 0, len(pricing))
	}
	var fallbackRows uint64
	videoManaged := modelcontracts.ActiveVideoCapabilities() != nil
	for _, item := range pricing {
		if complianceActive && common.IsHiddenFromCNPublic(item.ModelName) {
			continue
		}
		entry := config.Models[item.ModelName]
		hasOrder := entry.HasValidOrder(item.EnableGroup)
		order := entry.GroupOrder
		if !hasOrder {
			order = slices.Clone(item.EnableGroup)
			slices.Sort(order)
		}
		if entry.DefaultGroup == "" || !hasOrder {
			fallbackRows++
		}
		visibleGroups := filterVisiblePricingGroups(item.EnableGroup, usableGroup)
		slices.Sort(visibleGroups)
		visibleOrder := filterVisiblePricingGroups(order, usableGroup)
		item.EnableGroup = visibleGroups
		if videoManaged {
			item.EffectiveVideo = item.VideoCapabilitiesForGroups(groupRatio)
		}
		if effectiveImage := item.ImageCapabilitiesForGroups(groupRatio); effectiveImage != nil {
			item.EffectiveImage = effectiveImage
			item.Contract = item.ProjectImageContractForGroups(effectiveImage)
		}
		item.BillingQuote = item.BillingQuoteForGroups(groupRatio)
		canonicalPricing = append(canonicalPricing, item)
		if complianceActive {
			if alias := common.ModelDisplayAliasForHost(host, item.ModelName); alias != "" {
				item.DisplayName = alias
				item.BrandID = ""
				item.BrandName = ""
				item.OwnerBy = ""
				item.Icon = ""
				item.VendorID = 0
				if item.Contract != nil {
					contractCopy := *item.Contract
					contractCopy.DisplayName = alias
					contractCopy.BrandID = ""
					contractCopy.BrandName = ""
					item.Contract = &contractCopy
				}
			}
			if wireKey := common.ModelWireAlias(item.ModelName); wireKey != "" {
				item.WireModelName = wireKey
				if wireRewrite {
					item.ModelName = wireKey
				}
			}
		} else if wireRewrite {
			alias := common.EmbeddedModelDisplayAlias(item.ModelName)
			if alias != "" {
				item.DisplayName = alias
			}
			if wireKey := common.ModelWireAlias(item.ModelName); wireKey != "" {
				item.WireModelName = wireKey
				item.ModelName = wireKey
				item.BrandID = ""
				item.BrandName = ""
				item.OwnerBy = ""
				item.Icon = ""
				item.VendorID = 0
				if item.Contract != nil {
					contractCopy := *item.Contract
					if alias != "" {
						contractCopy.DisplayName = alias
					}
					contractCopy.BrandID = ""
					contractCopy.BrandName = ""
					item.Contract = &contractCopy
				}
			}
		} else if alias := common.ModelDisplayAlias(item.ModelName); alias != "" {
			hasExplicitAlias = true
			item.DisplayName = alias
			item.BrandID = ""
			item.BrandName = ""
			item.OwnerBy = ""
			item.Icon = ""
			item.VendorID = 0
			if item.Contract != nil {
				contractCopy := *item.Contract
				contractCopy.DisplayName = alias
				contractCopy.BrandID = ""
				contractCopy.BrandName = ""
				item.Contract = &contractCopy
			}
		}
		brandPricing = append(brandPricing, item)
		rows = append(rows, pricingResponseRow{
			Pricing:      item,
			DefaultGroup: pricingDefaultGroup(entry.DefaultGroup, group, visibleGroups, visibleOrder, usableGroup),
			GroupOrder:   visibleOrder,
		})
	}
	if fallbackRows > 0 {
		pricingGroupFallbackRows.Add(fallbackRows)
	}
	usableGroup, groupRatio = filterPricingGroupMaps(rows, usableGroup, groupRatio)

	vendors := model.GetVendors()
	if complianceActive || wireRewrite || hasExplicitAlias {
		referencedVendors := make(map[int]struct{}, len(rows))
		for _, row := range rows {
			if row.VendorID > 0 {
				referencedVendors[row.VendorID] = struct{}{}
			}
		}
		filteredVendors := make([]model.PricingVendor, 0, len(vendors))
		for _, v := range vendors {
			if _, ok := referencedVendors[v.ID]; ok {
				filteredVendors = append(filteredVendors, v)
			}
		}
		vendors = filteredVendors
	}

	response := gin.H{
		"success":            true,
		"data":               rows,
		"vendors":            vendors,
		"group_ratio":        groupRatio,
		"usable_group":       usableGroup,
		"supported_endpoint": model.GetSupportedEndpointMap(),
		"auto_groups":        filterPricingAutoGroups(service.GetUserAutoGroup(group), usableGroup),
		"pricing_version":    "model-group-display-v1",
	}
	if complianceActive || wireRewrite {
		response["cn_wire_aliases_supported"] = true
	}
	if defaults := filterPricingDefaults(canonicalPricing, modelcontracts.All().Defaults); len(defaults) > 0 {
		if wireRewrite {
			rewritten := make(map[string]string, len(defaults))
			for op, modelID := range defaults {
				if wireKey := common.ModelWireAlias(modelID); wireKey != "" {
					rewritten[op] = wireKey
				} else {
					rewritten[op] = modelID
				}
			}
			defaults = rewritten
		}
		response["defaults"] = defaults
	}
	if brands := filterPricingBrands(brandPricing, modelcontracts.All().Brands); len(brands) > 0 {
		response["brands"] = brands
	}
	c.JSON(200, response)
}

func ResetModelRatio(c *gin.Context) {
	common.ApiErrorStatus(c, http.StatusGone, common.NewMessage("Legacy model ratio reset is no longer supported; use billing expressions"))
}
