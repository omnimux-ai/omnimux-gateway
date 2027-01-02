package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"gorm.io/gorm"
)

type PricingPluginVariant struct {
	PluginKey            string                               `json:"plugin_key"`
	PluginName           string                               `json:"plugin_name"`
	Icon                 string                               `json:"icon,omitempty"`
	BillingExpr          string                               `json:"billing_expr"`
	BillingMode          string                               `json:"billing_mode"`
	BillingUsageSchema   map[string]jsplugin.UsageFieldSchema `json:"billing_usage_schema"`
	BillingUsageExamples []jsplugin.UsageExample              `json:"billing_usage_examples,omitempty"`
}

type Pricing struct {
	Id                    int                    `json:"id,omitempty"`
	BillingPluginVariants []PricingPluginVariant `json:"billing_plugin_variants,omitempty"`
	ModelName             string                 `json:"model_name"`
	WireModelName         string                 `json:"wire_model_name,omitempty"`
	DisplayName           string                 `json:"display_name,omitempty"`
	Description           string                 `json:"description,omitempty"`
	Icon                  string                 `json:"icon,omitempty"`
	Tags                  string                 `json:"tags,omitempty"`
	VendorID              int                    `json:"vendor_id,omitempty"`
	// fork: OmniMux — canonical cross-client brand identity projected from
	// modelcontracts. Strictly presentational; never feeds billing or routing.
	BrandID                string                               `json:"brand_id,omitempty"`
	BrandName              string                               `json:"brand_name,omitempty"`
	QuotaType              int                                  `json:"quota_type"`
	ModelRatio             float64                              `json:"model_ratio"`
	ModelPrice             float64                              `json:"model_price"`
	OwnerBy                string                               `json:"owner_by"`
	CompletionRatio        float64                              `json:"completion_ratio"`
	CacheRatio             *float64                             `json:"cache_ratio,omitempty"`
	CreateCacheRatio       *float64                             `json:"create_cache_ratio,omitempty"`
	ImageRatio             *float64                             `json:"image_ratio,omitempty"`
	AudioRatio             *float64                             `json:"audio_ratio,omitempty"`
	AudioCompletionRatio   *float64                             `json:"audio_completion_ratio,omitempty"`
	EnableGroup            []string                             `json:"enable_groups"`
	SupportedEndpointTypes []constant.EndpointType              `json:"supported_endpoint_types"`
	BillingMode            string                               `json:"billing_mode,omitempty"`
	BillingExpr            string                               `json:"billing_expr,omitempty"`
	BillingUsageSchema     map[string]jsplugin.UsageFieldSchema `json:"billing_usage_schema,omitempty"`
	BillingUsageExamples   []jsplugin.UsageExample              `json:"billing_usage_examples,omitempty"`
	PricingVersion         string                               `json:"pricing_version,omitempty"`
	CreatedTime            int64                                `json:"created_time,omitempty"`
	UpdatedTime            int64                                `json:"updated_time,omitempty"`

	// Contract publishes the model's declared capability envelope, projected
	// from the governance specs by package modelcontracts.
	//
	// fork: OmniMux — the catalog used to publish a price and a free-text `tags`
	// string and nothing else, so the public model page had to infer every
	// capability (duration, resolution, aspect ratio, audio support, reference
	// limits) and inferred wrong for 86 of 89 live models. The presence of a
	// live executable contract is the catalog publication gate; its values are
	// descriptive only and must never feed pricing, quota, precharge or
	// settlement. See FORK_CUSTOMIZATIONS.md.
	Contract       *modelcontracts.Contract `json:"contract,omitempty"`
	EffectiveVideo *EffectiveVideo          `json:"effective_video,omitempty"`
	EffectiveImage *EffectiveImage          `json:"effective_image,omitempty"`
	// BillingQuote publishes a read-only structured price projection derived
	// solely from BillingExpr, BillingUsageSchema, and the caller's group ratios.
	// Strictly presentational; never feeds quota, precharge, or settlement.
	BillingQuote *BillingQuote `json:"billing_quote,omitempty"`

	// The shared pricing cache keeps channel variants for all served groups.
	// Only the caller-scoped projection is serialized.
	videoOperationsByGroup map[string][]modelcontracts.Operation
	imageOperationsByGroup map[string][]modelcontracts.Operation
	groupBillingDimensions map[string]map[string]map[string]struct{}
}

type EffectiveImage struct {
	Version string                                `json:"version"`
	Groups  map[string][]modelcontracts.Operation `json:"groups"`
}

// ImageCapabilitiesForGroups projects declared image operations scoped to the
// caller's visible groups. Returns nil when no managed image declaration exists.
func (p Pricing) ImageCapabilitiesForGroups(groupRatios map[string]float64) *EffectiveImage {
	if p.Contract == nil || p.Contract.Family != "image" || len(p.imageOperationsByGroup) == 0 {
		return nil
	}
	groups := make(map[string][]modelcontracts.Operation)
	for group, ops := range p.imageOperationsByGroup {
		if _, visible := groupRatios[group]; visible && group != "" && group != "auto" {
			groups[group] = slices.Clone(ops)
		}
	}
	if len(groups) == 0 {
		return nil
	}
	content, err := common.Marshal(groups)
	if err != nil {
		common.SysLog(common.LogText("Could not encode image capabilities: %v", err))
		return nil
	}
	version := sha256.New()
	version.Write([]byte(p.Contract.ContractVersion))
	version.Write([]byte{0})
	version.Write(content)
	return &EffectiveImage{Version: hex.EncodeToString(version.Sum(nil)[:8]), Groups: groups}
}

// ProjectImageContractForGroups returns a shallow copy of p.Contract whose
// operations reflect the union of operations served in effective.Groups only
// when every visible enabled group is represented in effective.Groups. If any
// visible group still lacks a complete declaration (e.g. during compat rollout),
// the original contract is preserved so reachable legacy operations are not masked.
func (p Pricing) ProjectImageContractForGroups(effective *EffectiveImage) *modelcontracts.Contract {
	if p.Contract == nil || p.Contract.Family != "image" || effective == nil || len(effective.Groups) == 0 {
		return p.Contract
	}
	for _, group := range p.EnableGroup {
		if group == "" || group == "auto" {
			continue
		}
		if _, ok := effective.Groups[group]; !ok {
			return p.Contract
		}
	}
	allowed := make(map[string]struct{})
	for _, ops := range effective.Groups {
		for _, op := range ops {
			allowed[op.ID] = struct{}{}
		}
	}
	copyContract := *p.Contract
	filteredOps := make([]modelcontracts.Operation, 0, len(p.Contract.Operations))
	filteredIDs := make([]string, 0, len(p.Contract.OperationIDs))
	for _, op := range p.Contract.Operations {
		if _, ok := allowed[op.ID]; ok {
			filteredOps = append(filteredOps, op)
			filteredIDs = append(filteredIDs, op.ID)
		}
	}
	copyContract.Operations = filteredOps
	copyContract.OperationIDs = filteredIDs
	return &copyContract
}

type EffectiveVideo struct {
	Version string                                `json:"version"`
	Groups  map[string][]modelcontracts.Operation `json:"groups"`
}

// VideoCapabilitiesForGroups projects the currently served variants scoped to
// the same groups that the caller can select and see prices for.
func (p Pricing) VideoCapabilitiesForGroups(groupRatios map[string]float64) *EffectiveVideo {
	if p.Contract == nil || !p.Contract.RequiresVideoCapabilities &&
		!modelcontracts.ActiveVideoCapabilities().Managed(p.ModelName) {
		return nil
	}
	groups := make(map[string][]modelcontracts.Operation)
	for group, operations := range p.videoOperationsByGroup {
		if _, visible := groupRatios[group]; visible && group != "" && group != "auto" {
			groups[group] = operations
		}
	}
	content, err := common.Marshal(groups)
	if err != nil {
		common.SysLog(common.LogText("Could not encode video capabilities: %v", err))
		return nil
	}
	version := sha256.New()
	version.Write([]byte(p.Contract.ContractVersion))
	version.Write([]byte{0})
	version.Write(content)
	return &EffectiveVideo{Version: hex.EncodeToString(version.Sum(nil)[:8]), Groups: groups}
}

type PricingVendor struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

var (
	pricingMap             []Pricing
	vendorsList            []PricingVendor
	supportedEndpointMap   map[string]common.EndpointInfo
	lastGetPricingTime     time.Time
	updatePricingLock      sync.Mutex
	videoPricingGeneration atomic.Pointer[jsplugin.RoutingGeneration]

	// 缓存映射：模型名 -> 启用分组 / 计费类型
	modelEnableGroups     = make(map[string][]string)
	modelQuotaTypeMap     = make(map[string]int)
	modelEnableGroupsLock = sync.RWMutex{}

	contractGateUnavailableOnce sync.Once
)

var (
	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	modelSupportEndpointsLock = sync.RWMutex{}
)

func pricingCacheExpired() bool {
	if time.Since(lastGetPricingTime) > time.Minute || len(pricingMap) == 0 {
		return true
	}
	return modelcontracts.ActiveVideoCapabilities() != nil &&
		videoPricingGeneration.Load() != jsplugin.DefaultRegistry.Generation()
}

func GetPricing() []Pricing {
	if pricingCacheExpired() {
		updatePricingLock.Lock()
		defer updatePricingLock.Unlock()
		// Double check after acquiring the lock
		if pricingCacheExpired() {
			modelSupportEndpointsLock.Lock()
			defer modelSupportEndpointsLock.Unlock()
			updatePricing()
		}
	}
	return pricingMap
}

// fork: OmniMux — public catalog publication gate.
//
// GetCatalogPricing returns the public catalog subset of the served pricing
// rows. A served model is published only when its governance contract is live
// with at least one executable operation; a contractless model stays routable
// but unlisted.
//
// Self-use deployments and OMNIMUX_MODEL_CATALOG_ALLOW_UNCONTRACTED keep the
// legacy behavior. If the shipped contract payload is unreadable, the served
// catalog is left intact rather than blanked.
func GetCatalogPricing() []Pricing {
	return filterCatalogPricing(GetPricing())
}

// readCurrentCatalogPricing validates against current catalog inputs. It leaves
// the shared pricing cache and its legacy group ordering untouched.
func readCurrentCatalogPricing(ctx context.Context) ([]Pricing, error) {
	snapshot, err := readPricingSnapshot(DB.WithContext(ctx), true)
	if err != nil {
		return nil, err
	}
	return filterCatalogPricing(snapshot.rows), nil
}

func filterCatalogPricing(pricing []Pricing) []Pricing {
	if !catalogContractGateEnabled() {
		return pricing
	}
	if modelcontracts.Count() == 0 {
		contractGateUnavailableOnce.Do(func() {
			common.SysError("model catalog: contract payload is empty; publishing the served catalog without the contract gate")
		})
		return pricing
	}
	published := make([]Pricing, 0, len(pricing))
	for _, row := range pricing {
		if isCatalogPublished(row) {
			published = append(published, row)
		}
	}
	return published
}

// GetCatalogGaps returns served model names that fail the publication gate.
// The list is sorted for deterministic logs and diagnostics.
func GetCatalogGaps() []string {
	if !catalogContractGateEnabled() || modelcontracts.Count() == 0 {
		return nil
	}
	gaps := make([]string, 0)
	for _, row := range GetPricing() {
		if !isCatalogPublished(row) {
			gaps = append(gaps, row.ModelName)
		}
	}
	sort.Strings(gaps)
	return gaps
}

func isCatalogPublished(row Pricing) bool {
	if row.Contract == nil || !row.Contract.IsLiveExecutable() {
		return false
	}
	// A newly declared native decoder profile needs runtime channel rules to
	// back its executable contract. The legacy catalog keeps its own behavior.
	return !row.Contract.RequiresVideoCapabilities ||
		modelcontracts.ActiveVideoCapabilities().Managed(row.ModelName)
}

// GetDisabledModelsFor returns the subset of modelNames whose resolved model
// metadata row (exact, prefix, suffix, or contains) is explicitly disabled (status != 1).
func GetDisabledModelsFor(modelNames []string) map[string]struct{} {
	if DB == nil || len(modelNames) == 0 {
		return nil
	}
	var allMeta []Model
	if err := DB.Find(&allMeta).Error; err != nil {
		return nil
	}
	metaMap := resolveModelMetadata(allMeta, modelNames)
	disabled := make(map[string]struct{})
	for _, name := range modelNames {
		if meta, ok := metaMap[name]; ok && meta != nil && meta.Status != 1 {
			disabled[name] = struct{}{}
		}
	}
	return disabled
}

// IsModelCatalogPublished reports whether modelName passes the public catalog
// contract publication gate under the current deployment mode.
func IsModelCatalogPublished(modelName string) bool {
	if !catalogContractGateEnabled() || modelcontracts.Count() == 0 {
		return true
	}
	contract, ok := modelcontracts.For(modelName)
	if !ok {
		return false
	}
	return isCatalogPublished(Pricing{ModelName: modelName, Contract: &contract})
}

// catalogContractGateEnabled reports whether the public catalog publication
// gate is active. Self-use mode serves bring-your-own catalogs, and the env
// var is an explicit emergency/BYO escape hatch.
func catalogContractGateEnabled() bool {
	if operation_setting.SelfUseModeEnabled {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("OMNIMUX_MODEL_CATALOG_ALLOW_UNCONTRACTED"))) {
	case "1", "true", "yes":
		return false
	default:
		return true
	}
}

func InvalidatePricingCache() {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()

	pricingMap = nil
	vendorsList = nil
	lastGetPricingTime = time.Time{}
}

// GetVendors 返回当前定价接口使用到的供应商信息
func GetVendors() []PricingVendor {
	if time.Since(lastGetPricingTime) > time.Minute*1 || len(pricingMap) == 0 {
		// 保证先刷新一次
		GetPricing()
	}
	return vendorsList
}

func GetModelSupportEndpointTypes(model string) []constant.EndpointType {
	if model == "" {
		return make([]constant.EndpointType, 0)
	}
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	if endpoints, ok := modelSupportEndpointTypes[model]; ok {
		return endpoints
	}
	return make([]constant.EndpointType, 0)
}

func getPricingEndpointTypesForAbility(ability AbilityWithChannel, advancedCustomConfigs map[int]*dto.AdvancedCustomConfig) []constant.EndpointType {
	if ability.ChannelType != constant.ChannelTypeAdvancedCustom {
		return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
	}
	if config := advancedCustomConfigs[ability.ChannelId]; config != nil {
		return config.SupportedEndpointTypesForModel(ability.Model)
	}
	return common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
}

// loadPricingAdvancedCustomConfigs runs inside updatePricing while
// updatePricingLock is held, and nests channelSyncLock.RLock. This defines the
// global lock order updatePricingLock -> channelSyncLock: any code path holding
// channelSyncLock must release it before touching the pricing cache (see
// InitChannelCache / CacheUpdateChannel), otherwise it deadlocks.
// The returned configs are pointers shared with the channel cache; they are
// replaced wholesale on update and never mutated in place, so reading them after
// RUnlock is safe.
func loadPricingAdvancedCustomConfigs(db *gorm.DB, enableAbilities []AbilityWithChannel, requireComplete bool) (map[int]*dto.AdvancedCustomConfig, error) {
	channelIDs := make([]int, 0)
	seen := make(map[int]struct{})
	for _, ability := range enableAbilities {
		if ability.ChannelType != constant.ChannelTypeAdvancedCustom {
			continue
		}
		if _, exists := seen[ability.ChannelId]; exists {
			continue
		}
		seen[ability.ChannelId] = struct{}{}
		channelIDs = append(channelIDs, ability.ChannelId)
	}
	if len(channelIDs) == 0 {
		return nil, nil
	}

	configs := make(map[int]*dto.AdvancedCustomConfig, len(channelIDs))
	if requireComplete {
		// Read the stored settings directly. The legacy getter can repair
		// malformed settings in the database as a side effect of reading.
		var channels []Channel
		if err := db.Select("id", "settings").Where("id IN ? AND type = ?", channelIDs, constant.ChannelTypeAdvancedCustom).Find(&channels).Error; err != nil {
			return nil, fmt.Errorf("load advanced custom channel settings: %w", err)
		}
		for _, channel := range channels {
			if channel.OtherSettings == "" {
				continue
			}
			var settings dto.ChannelOtherSettings
			if err := common.UnmarshalJsonStr(channel.OtherSettings, &settings); err != nil {
				return nil, fmt.Errorf("decode advanced custom channel %d settings: %w", channel.Id, err)
			}
			if settings.AdvancedCustom != nil {
				configs[channel.Id] = settings.AdvancedCustom
			}
		}
		return configs, nil
	}
	if common.MemoryCacheEnabled {
		channelSyncLock.RLock()
		defer channelSyncLock.RUnlock()
		for _, channelID := range channelIDs {
			if config := channel2advancedCustomConfig[channelID]; config != nil {
				configs[channelID] = config
			}
		}
		return configs, nil
	}

	for _, channelID := range channelIDs {
		channel, err := CacheGetChannel(channelID)
		if err != nil {
			common.SysLog(common.LogText("load advanced custom channel settings error: channel_id=%d, error=%v", channelID, err))
			continue
		}
		if channel.Type != constant.ChannelTypeAdvancedCustom {
			continue
		}
		if config := channel.GetOtherSettings().AdvancedCustom; config != nil {
			configs[channelID] = config
		}
	}
	return configs, nil
}

// loadPricingVideoOperations uses the same model/group membership and channel
// rules as selection. The lock order matches loadPricingAdvancedCustomConfigs.
func loadPricingVideoOperations(db *gorm.DB, enableAbilities []AbilityWithChannel, generation *jsplugin.RoutingGeneration, useCache bool) (map[string]map[string][]modelcontracts.Operation, error) {
	rules := modelcontracts.ActiveVideoCapabilities()
	if rules == nil {
		return nil, nil
	}
	var managedAbilities []AbilityWithChannel
	channelIDs := make(map[int]struct{})
	for _, ability := range enableAbilities {
		if rules.Managed(ability.Model) {
			managedAbilities = append(managedAbilities, ability)
			channelIDs[ability.ChannelId] = struct{}{}
		}
	}
	if len(managedAbilities) == 0 {
		return nil, nil
	}

	var channelsByID map[int]*Channel
	if useCache {
		channelSyncLock.RLock()
		channelsByID = channelsIDM
	} else {
		var channels []*Channel
		if err := db.Select("id", "type", "status", "base_url", "model_mapping", "param_override", "settings", "setting").
			Where("id IN ? AND status = ?", slices.Collect(maps.Keys(channelIDs)), common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
			return nil, err
		}
		channelsByID = make(map[int]*Channel, len(channels))
		for _, channel := range channels {
			channelsByID[channel.Id] = channel
		}
	}

	operationsByModel := make(map[string]map[string][]modelcontracts.Operation)
	videoChannelSigs := make(map[string]map[string]map[string]struct{})
	for _, ability := range managedAbilities {
		channel := channelsByID[ability.ChannelId]
		if channel == nil || channel.Status != common.ChannelStatusEnabled {
			continue
		}
		if useCache && !slices.Contains(group2model2channels[ability.Group][ability.Model], ability.ChannelId) {
			continue
		}
		groups := operationsByModel[ability.Model]
		if groups == nil {
			groups = make(map[string][]modelcontracts.Operation)
			operationsByModel[ability.Model] = groups
		}
		channelOps := videoChannelOperations(rules, generation, channel, ability.Model)
		if len(channelOps) > 0 {
			encodedOps := make([]string, len(channelOps))
			for i, op := range channelOps {
				if raw, err := common.Marshal(op); err == nil {
					encodedOps[i] = string(raw)
				}
			}
			slices.Sort(encodedOps)
			sig := strings.Join(encodedOps, "\x00")
			if videoChannelSigs[ability.Model] == nil {
				videoChannelSigs[ability.Model] = make(map[string]map[string]struct{})
			}
			if videoChannelSigs[ability.Model][ability.Group] == nil {
				videoChannelSigs[ability.Model][ability.Group] = make(map[string]struct{})
			}
			videoChannelSigs[ability.Model][ability.Group][sig] = struct{}{}
		}
		groups[ability.Group] = append(groups[ability.Group], channelOps...)
	}
	if useCache {
		channelSyncLock.RUnlock()
	}

	for _, modelName := range slices.Sorted(maps.Keys(videoChannelSigs)) {
		groups := videoChannelSigs[modelName]
		for _, group := range slices.Sorted(maps.Keys(groups)) {
			if len(groups[group]) > 1 {
				common.SysError(fmt.Sprintf("video_group_capability_divergence model=%s group=%s distinct_variants=%d", modelName, group, len(groups[group])))
			}
		}
	}

	for modelName, groups := range operationsByModel {
		contract, _ := modelcontracts.For(modelName)
		for group, operations := range groups {
			if rules.HasSeedance25OpenAI(modelName) || rules.HasSeedanceMultimodalOpenAI(modelName) ||
				rules.HasWanOpenAI(modelName) || rules.HasHappyWanOpenAI(modelName) ||
				rules.HasKling45OpenAI(modelName) || rules.HasMuse20OpenAI(modelName) {
				projectSeedanceEconomyResolution(operations, contract.GatewayProtocol)
			}
			unique := make(map[string]modelcontracts.Operation, len(operations))
			for _, operation := range operations {
				encoded, err := common.Marshal(operation)
				if err == nil {
					unique[string(encoded)] = operation
				}
			}
			ordered := make([]modelcontracts.Operation, 0, len(unique))
			for _, key := range slices.Sorted(maps.Keys(unique)) {
				ordered = append(ordered, unique[key])
			}
			groups[group] = modelcontracts.PruneSubsumedVideoOperations(ordered)
		}
	}
	return operationsByModel, nil
}

func loadPricingImageOperations(db *gorm.DB, enableAbilities []AbilityWithChannel, useCache bool) (map[string]map[string][]modelcontracts.Operation, error) {
	var imageAbilities []AbilityWithChannel
	channelIDs := make(map[int]struct{})
	for _, ability := range enableAbilities {
		contract, ok := modelcontracts.For(ability.Model)
		if !ok || contract.Family != "image" {
			continue
		}
		imageAbilities = append(imageAbilities, ability)
		channelIDs[ability.ChannelId] = struct{}{}
	}
	if len(imageAbilities) == 0 {
		return nil, nil
	}

	var channelsByID map[int]*Channel
	if useCache {
		channelSyncLock.RLock()
		channelsByID = channelsIDM
	} else {
		var channels []*Channel
		if err := db.Select("id", "status", "settings").
			Where("id IN ? AND status = ?", slices.Collect(maps.Keys(channelIDs)), common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
			return nil, err
		}
		channelsByID = make(map[int]*Channel, len(channels))
		for _, channel := range channels {
			channelsByID[channel.Id] = channel
		}
	}

	type groupAccum struct {
		caps        []dto.ImageModelCapability
		hasDeclared bool
		hasMissing  bool
	}
	accums := make(map[string]map[string]*groupAccum)
	for _, ability := range imageAbilities {
		channel := channelsByID[ability.ChannelId]
		if channel == nil || channel.Status != common.ChannelStatusEnabled {
			continue
		}
		if useCache && !slices.Contains(group2model2channels[ability.Group][ability.Model], ability.ChannelId) {
			continue
		}
		groups := accums[ability.Model]
		if groups == nil {
			groups = make(map[string]*groupAccum)
			accums[ability.Model] = groups
		}
		acc := groups[ability.Group]
		if acc == nil {
			acc = &groupAccum{}
			groups[ability.Group] = acc
		}
		var other dto.ChannelOtherSettings
		if strings.TrimSpace(channel.OtherSettings) != "" {
			if err := common.UnmarshalJsonStr(channel.OtherSettings, &other); err != nil {
				acc.hasMissing = true
				continue
			}
		}
		capability, declared := other.LookupImageCapability(ability.Model)
		if !declared || capability.Validate() != nil {
			acc.hasMissing = true
			continue
		}
		acc.hasDeclared = true
		acc.caps = append(acc.caps, capability)
	}
	if useCache {
		channelSyncLock.RUnlock()
	}

	result := make(map[string]map[string][]modelcontracts.Operation)
	for _, modelName := range slices.Sorted(maps.Keys(accums)) {
		groups := accums[modelName]
		contract, ok := modelcontracts.For(modelName)
		if !ok || contract.Family != "image" {
			continue
		}
		for _, group := range slices.Sorted(maps.Keys(groups)) {
			acc := groups[group]
			// Leave groups unmodified while any channel lacks a valid declaration
			// (e.g. during compat rollout) to avoid masking active legacy traffic.
			if !acc.hasDeclared || acc.hasMissing {
				continue
			}
			for i := 1; i < len(acc.caps); i++ {
				if !modelcontracts.ImageCapabilitiesEquivalent(acc.caps[0], acc.caps[i]) {
					common.SysError(fmt.Sprintf("image_group_capability_divergence model=%s group=%s channels=%d", modelName, group, len(acc.caps)))
					break
				}
			}
			projected := make([]modelcontracts.Operation, 0, len(contract.Operations))
			for _, op := range contract.Operations {
				if narrowed, supported := modelcontracts.ProjectImageOperationForCapabilities(op, acc.caps); supported {
					projected = append(projected, narrowed)
				}
			}
			if len(projected) == 0 {
				continue
			}
			if result[modelName] == nil {
				result[modelName] = make(map[string][]modelcontracts.Operation)
			}
			result[modelName][group] = projected
		}
	}
	return result, nil
}

// loadPricingGroupDimensions extracts channel-level route dimensions per group
// for models whose billing expression varies by group-mapped upstream route.
// Lock order matches loadPricingVideoOperations: updatePricingLock -> channelSyncLock.
func loadPricingGroupDimensions(db *gorm.DB, enableAbilities []AbilityWithChannel, useCache bool) (map[string]map[string]map[string]map[string]struct{}, error) {
	var routeAbilities []AbilityWithChannel
	channelIDs := make(map[int]struct{})
	for _, ability := range enableAbilities {
		if billing_setting.HasGroupRouteDimension(ability.Model) {
			routeAbilities = append(routeAbilities, ability)
			channelIDs[ability.ChannelId] = struct{}{}
		}
	}
	if len(routeAbilities) == 0 {
		return nil, nil
	}

	var channelsByID map[int]*Channel
	if useCache {
		channelSyncLock.RLock()
		channelsByID = channelsIDM
		defer channelSyncLock.RUnlock()
	} else {
		var channels []*Channel
		if err := db.Select("id", "status", "model_mapping").
			Where("id IN ? AND status = ?", slices.Collect(maps.Keys(channelIDs)), common.ChannelStatusEnabled).Find(&channels).Error; err != nil {
			return nil, err
		}
		channelsByID = make(map[int]*Channel, len(channels))
		for _, channel := range channels {
			channelsByID[channel.Id] = channel
		}
	}

	dimsByModel := make(map[string]map[string]map[string]map[string]struct{})
	for _, ability := range routeAbilities {
		channel := channelsByID[ability.ChannelId]
		if channel == nil || channel.Status != common.ChannelStatusEnabled {
			continue
		}
		if useCache && !slices.Contains(group2model2channels[ability.Group][ability.Model], ability.ChannelId) {
			continue
		}
		mappedModel := ability.Model
		if rawMapping := strings.TrimSpace(channel.GetModelMapping()); rawMapping != "" {
			var mapping map[string]string
			if common.UnmarshalJsonStr(rawMapping, &mapping) == nil {
				if candidate := strings.TrimSpace(mapping[ability.Model]); candidate != "" {
					mappedModel = candidate
				}
			}
		}
		route := billing_setting.NanoBanana3RouteForUpstreamModel(mappedModel)
		if dimsByModel[ability.Model] == nil {
			dimsByModel[ability.Model] = make(map[string]map[string]map[string]struct{})
		}
		if dimsByModel[ability.Model][ability.Group] == nil {
			dimsByModel[ability.Model][ability.Group] = make(map[string]map[string]struct{})
		}
		if dimsByModel[ability.Model][ability.Group]["route"] == nil {
			dimsByModel[ability.Model][ability.Group]["route"] = make(map[string]struct{})
		}
		dimsByModel[ability.Model][ability.Group]["route"][route] = struct{}{}
	}
	return dimsByModel, nil
}

func appendPricingEndpoint(endpoints []string, endpoint string) []string {
	if endpoint == "" || common.StringsContains(endpoints, endpoint) {
		return endpoints
	}
	return append(endpoints, endpoint)
}

type pricingSnapshot struct {
	rows          []Pricing
	vendors       []PricingVendor
	endpointTypes map[string][]constant.EndpointType
	endpointMap   map[string]common.EndpointInfo
	generation    *jsplugin.RoutingGeneration
}

func readPricingSnapshot(db *gorm.DB, requireComplete bool) (pricingSnapshot, error) {
	enableAbilities, err := getAllEnableAbilityWithChannels(db)
	if err != nil {
		return pricingSnapshot{}, fmt.Errorf("load enabled abilities: %w", err)
	}
	// 预加载模型元数据与供应商一次，避免循环查询
	var allMeta []Model
	if err := db.Find(&allMeta).Error; err != nil && requireComplete {
		return pricingSnapshot{}, fmt.Errorf("load model metadata: %w", err)
	}
	names := make([]string, 0, len(enableAbilities))
	for _, ability := range enableAbilities {
		names = append(names, ability.Model)
	}
	metaMap := resolveModelMetadata(allMeta, names)

	// 预加载供应商
	var vendors []Vendor
	if err := db.Find(&vendors).Error; err != nil && requireComplete {
		return pricingSnapshot{}, fmt.Errorf("load catalog vendors: %w", err)
	}
	vendorMap := make(map[int]*Vendor)
	for i := range vendors {
		vendorMap[vendors[i].Id] = &vendors[i]
	}

	// 初始化默认供应商映射
	initDefaultVendorMapping(metaMap, vendorMap, enableAbilities)

	// 构建对前端友好的供应商列表
	vendorList := make([]PricingVendor, 0, len(vendorMap))
	for _, v := range vendorMap {
		vendorList = append(vendorList, PricingVendor{
			ID:          v.Id,
			Name:        v.Name,
			Description: v.Description,
			Icon:        v.Icon,
		})
	}

	modelGroupsMap := make(map[string]*types.Set[string])

	for _, ability := range enableAbilities {
		groups, ok := modelGroupsMap[ability.Model]
		if !ok {
			groups = types.NewSet[string]()
			modelGroupsMap[ability.Model] = groups
		}
		groups.Add(ability.Group)
	}

	//这里使用切片而不是Set，因为一个模型可能支持多个端点类型，并且第一个端点是优先使用端点
	modelSupportEndpointsStr := make(map[string][]string)
	advancedCustomConfigs, err := loadPricingAdvancedCustomConfigs(db, enableAbilities, requireComplete)
	if err != nil {
		return pricingSnapshot{}, err
	}
	pluginGeneration := jsplugin.DefaultRegistry.Generation()
	videoOperationsByModel, err := loadPricingVideoOperations(db, enableAbilities, pluginGeneration, common.MemoryCacheEnabled && !requireComplete)
	if err != nil {
		if requireComplete {
			return pricingSnapshot{}, fmt.Errorf("load channels for video capabilities: %w", err)
		}
		common.SysLog(common.LogText("Could not load channels for video capabilities: %v", err))
	}
	imageOperationsByModel, err := loadPricingImageOperations(db, enableAbilities, common.MemoryCacheEnabled && !requireComplete)
	if err != nil {
		if requireComplete {
			return pricingSnapshot{}, fmt.Errorf("load channels for image capabilities: %w", err)
		}
		common.SysLog(common.LogText("Could not load channels for image capabilities: %v", err))
	}
	groupDimensionsByModel, err := loadPricingGroupDimensions(db, enableAbilities, common.MemoryCacheEnabled && !requireComplete)
	if err != nil {
		if requireComplete {
			return pricingSnapshot{}, fmt.Errorf("load channels for group billing dimensions: %w", err)
		}
		common.SysLog(common.LogText("Could not load channels for group billing dimensions: %v", err))
	}

	// 先根据已有能力填充原生端点
	for _, ability := range enableAbilities {
		endpoints := modelSupportEndpointsStr[ability.Model]
		channelTypes := getPricingEndpointTypesForAbility(ability, advancedCustomConfigs)
		for _, channelType := range channelTypes {
			if !common.StringsContains(endpoints, string(channelType)) {
				endpoints = append(endpoints, string(channelType))
			}
		}
		modelSupportEndpointsStr[ability.Model] = endpoints
	}

	// 再补充模型自定义端点：若配置有效则追加到已有推断，不再裁剪渠道真实能力
	for modelName, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]any
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			endpoints := modelSupportEndpointsStr[modelName]
			for k, v := range raw {
				switch v.(type) {
				case string, map[string]any:
					endpoints = appendPricingEndpoint(endpoints, k)
				}
			}
			if len(endpoints) > 0 {
				modelSupportEndpointsStr[modelName] = endpoints
			}
		}
	}

	for modelName := range modelGroupsMap {
		if contract, ok := modelcontracts.For(modelName); ok && contract.Family == "image" {
			modelSupportEndpointsStr[modelName] = appendPricingEndpoint(
				modelSupportEndpointsStr[modelName],
				string(constant.EndpointTypeImageGeneration),
			)
		}
	}

	endpointTypes := make(map[string][]constant.EndpointType)
	for model, endpoints := range modelSupportEndpointsStr {
		supportedEndpoints := make([]constant.EndpointType, 0)
		for _, endpointStr := range endpoints {
			endpointType := constant.EndpointType(endpointStr)
			supportedEndpoints = append(supportedEndpoints, endpointType)
		}
		endpointTypes[model] = supportedEndpoints
	}

	// 构建全局 endpointMap（默认 + 自定义覆盖）
	endpointMap := make(map[string]common.EndpointInfo)
	// 1. 默认端点
	for _, endpoints := range endpointTypes {
		for _, et := range endpoints {
			if info, ok := common.GetDefaultEndpointInfo(et); ok {
				if _, exists := endpointMap[string(et)]; !exists {
					endpointMap[string(et)] = info
				}
			}
		}
	}
	// 2. 自定义端点（models 表）覆盖默认
	for _, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]any
		if err := common.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			for k, v := range raw {
				switch val := v.(type) {
				case string:
					endpointMap[k] = common.EndpointInfo{Path: val, Method: "POST"}
				case map[string]any:
					ep := common.EndpointInfo{Method: "POST"}
					if p, ok := val["path"].(string); ok {
						ep.Path = p
					}
					if m, ok := val["method"].(string); ok {
						ep.Method = strings.ToUpper(m)
					}
					endpointMap[k] = ep
				default:
					// ignore unsupported types
				}
			}
		}
	}

	rows := make([]Pricing, 0)
	for model, groups := range modelGroupsMap {
		enabledGroups := groups.Items()
		slices.Sort(enabledGroups)
		pricing := Pricing{
			ModelName:              model,
			EnableGroup:            enabledGroups,
			SupportedEndpointTypes: endpointTypes[model],
			videoOperationsByGroup: videoOperationsByModel[model],
			imageOperationsByGroup: imageOperationsByModel[model],
			groupBillingDimensions: groupDimensionsByModel[model],
		}

		// fork: OmniMux — publish the declared capability contract next to the
		// price. A model without a governance spec simply keeps the field absent,
		// which leaves the row byte-identical to before this field existed.
		if contract, ok := modelcontracts.For(model); ok {
			pricing.Contract = &contract
			pricing.DisplayName = contract.DisplayName
			pricing.BrandID = contract.BrandID
			pricing.BrandName = contract.BrandName
		}

		// 补充模型元数据（描述、标签、供应商、状态、入库更新时间）
		if meta, ok := metaMap[model]; ok {
			// 若模型被禁用(status!=1)，则直接跳过，不返回给前端
			if meta.Status != 1 {
				continue
			}
			pricing.Id = meta.Id
			pricing.Description = meta.Description
			pricing.Icon = meta.Icon
			pricing.Tags = meta.Tags
			pricing.VendorID = meta.VendorID
			pricing.CreatedTime = meta.CreatedTime
			pricing.UpdatedTime = meta.UpdatedTime
		}
		if !populatePricingBillingMetadata(&pricing, model, pluginGeneration, !requireComplete) {
			continue
		}
		rows = append(rows, pricing)
	}

	// 按更新时间、创建时间、ID 倒序，完全相同则按模型名升序。
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].UpdatedTime != rows[j].UpdatedTime {
			return rows[i].UpdatedTime > rows[j].UpdatedTime
		}
		if rows[i].CreatedTime != rows[j].CreatedTime {
			return rows[i].CreatedTime > rows[j].CreatedTime
		}
		if rows[i].Id != rows[j].Id {
			return rows[i].Id > rows[j].Id
		}
		return rows[i].ModelName < rows[j].ModelName
	})

	// 防止大更新后数据不通用
	if len(rows) > 0 {
		rows[0].PricingVersion = "5a90f2b86c08bd983a9a2e6d66c255f4eaef9c4bc934386d2b6ae84ef0ff1f1f"
	}

	return pricingSnapshot{
		rows: rows, vendors: vendorList, endpointTypes: endpointTypes,
		endpointMap: endpointMap, generation: pluginGeneration,
	}, nil
}

func populatePricingBillingMetadata(pricing *Pricing, model string, pluginGeneration *jsplugin.RoutingGeneration, includePlugins bool) bool {
	billingMode := billing_setting.GetBillingMode(model)
	if billingMode == billing_setting.BillingModeTieredExpr {
		if expr, ok := billing_setting.GetBillingExpr(model); ok && strings.TrimSpace(expr) != "" {
			pricing.BillingMode = billingMode
			pricing.BillingExpr = expr
		}
		// fork: OmniMux — expose the native image service expression as a read-only
		// legacy-field projection. A broken service expression has no public quote.
		if model == "gpt-image-2.5-sunburst" && !projectSunburstImagePrice(pricing) {
			return false
		}
	} else if includePlugins && pluginGeneration != nil {
		if target, resolved := ResolveTaskModelAlias(pluginGeneration, model); resolved && target.Declared != "" {
			if tailMode := billing_setting.GetBillingMode(target.Declared); tailMode == billing_setting.BillingModeTieredExpr {
				if expr, ok := billing_setting.GetBillingExpr(target.Declared); ok && strings.TrimSpace(expr) != "" {
					pricing.BillingMode = tailMode
					pricing.BillingExpr = expr
				}
			}
		}
	}
	if !includePlugins {
		return true
	}

	var plugin *jsplugin.LoadedPlugin
	var pluginFound bool
	usageModel := model
	if pluginGeneration != nil {
		plugin, pluginFound = pluginGeneration.GetByModel(model)
		if !pluginFound {
			if target, resolved := ResolveTaskModelAlias(pluginGeneration, model); resolved {
				plugin, pluginFound = pluginGeneration.Get(target.PluginKey)
				usageModel = target.Declared
			}
		}
	}
	if pluginFound && plugin != nil {
		usageSchema, usageExamples := plugin.Meta.UsageForModel(usageModel)
		pricing.BillingUsageSchema = jsplugin.CloneUsageSchema(usageSchema)
		pricing.BillingUsageExamples = jsplugin.CloneUsageExamples(usageExamples)
	} else if usageSchema, usageExamples, found := billing_setting.LookupNativeTaskUsage(model); found {
		pricing.BillingUsageSchema = usageSchema
		pricing.BillingUsageExamples = usageExamples
	}

	if pluginGeneration == nil {
		return true
	}
	providers := pluginGeneration.PluginsByModel(model)
	hasProviderOverride := false
	for _, provider := range providers {
		if _, configured := billing_setting.GetPluginBillingExpr(provider.Meta.Key, model); configured {
			hasProviderOverride = true
			break
		}
	}
	if hasProviderOverride || (len(providers) >= 2 && pricing.BillingMode == billing_setting.BillingModeTieredExpr) {
		for _, provider := range providers {
			schema, examples := provider.Meta.UsageForModel(model)
			if schema == nil {
				schema = map[string]jsplugin.UsageFieldSchema{}
			}
			expression, hasExpression := billing_setting.ResolveTaskBillingExpr(provider.Meta.Key, model, "")
			mode := billing_setting.BillingModeRatio
			if hasExpression || billing_setting.GetBillingMode(model) == billing_setting.BillingModeTieredExpr {
				mode = billing_setting.BillingModeTieredExpr
			}
			if mode == billing_setting.BillingModeTieredExpr && !billing_setting.TaskExprCompatible(expression, schema) {
				expression = ""
			}
			pricing.BillingPluginVariants = append(pricing.BillingPluginVariants, PricingPluginVariant{
				PluginKey: provider.Meta.Key, PluginName: provider.Meta.Name, Icon: provider.Meta.Icon,
				BillingExpr: expression, BillingMode: mode,
				BillingUsageSchema: jsplugin.CloneUsageSchema(schema), BillingUsageExamples: jsplugin.CloneUsageExamples(examples),
			})
		}
	}
	if pricing.BillingExpr == "" && len(pricing.BillingPluginVariants) == 1 {
		sole := pricing.BillingPluginVariants[0]
		if sole.BillingMode == billing_setting.BillingModeTieredExpr && strings.TrimSpace(sole.BillingExpr) != "" {
			pricing.BillingMode = sole.BillingMode
			pricing.BillingExpr = sole.BillingExpr
			if len(pricing.BillingUsageSchema) == 0 && len(sole.BillingUsageSchema) > 0 {
				pricing.BillingUsageSchema = jsplugin.CloneUsageSchema(sole.BillingUsageSchema)
				pricing.BillingUsageExamples = jsplugin.CloneUsageExamples(sole.BillingUsageExamples)
			}
		}
	}
	return true
}

func updatePricing() {
	snapshot, err := readPricingSnapshot(DB, false)
	if err != nil {
		common.SysLog(common.LogText("Could not load pricing: %v", err))
		return
	}
	pricingMap = snapshot.rows
	vendorsList = snapshot.vendors
	modelSupportEndpointTypes = snapshot.endpointTypes
	supportedEndpointMap = snapshot.endpointMap

	// 刷新缓存映射，供高并发快速查询
	modelEnableGroupsLock.Lock()
	modelEnableGroups = make(map[string][]string)
	modelQuotaTypeMap = make(map[string]int)
	for _, p := range pricingMap {
		modelEnableGroups[p.ModelName] = p.EnableGroup
		modelQuotaTypeMap[p.ModelName] = p.QuotaType
	}
	modelEnableGroupsLock.Unlock()

	lastGetPricingTime = time.Now()
	videoPricingGeneration.Store(snapshot.generation)
}

// GetSupportedEndpointMap 返回全局端点到路径的映射
func GetSupportedEndpointMap() map[string]common.EndpointInfo {
	return supportedEndpointMap
}

// projectSunburstImagePrice accepts only the published single-image service
// shape. It does not write ModelPrice/ModelRatio or change billing selection.
func projectSunburstImagePrice(pricing *Pricing) bool {
	_, body := billingexpr.ParseExprVersion(pricing.BillingExpr)
	tree, err := parser.Parse(body)
	if err != nil {
		return false
	}
	product, ok := tree.Node.(*ast.BinaryNode)
	if !ok || product.Operator != "*" {
		return false
	}
	quantity, ok := product.Right.(*ast.IdentifierNode)
	if !ok || quantity.Value != "image_count" {
		return false
	}
	tier, ok := product.Left.(*ast.CallNode)
	if !ok || len(tier.Arguments) != 2 {
		return false
	}
	tierName, ok := tier.Callee.(*ast.IdentifierNode)
	if !ok || tierName.Value != "tier" {
		return false
	}
	label, ok := tier.Arguments[0].(*ast.StringNode)
	if !ok || label.Value != "image" {
		return false
	}
	fixed, ok := tier.Arguments[1].(*ast.CallNode)
	if !ok || len(fixed.Arguments) != 1 {
		return false
	}
	fixedName, ok := fixed.Callee.(*ast.IdentifierNode)
	if !ok || fixedName.Value != "fixed" {
		return false
	}
	switch fixed.Arguments[0].(type) {
	case *ast.IntegerNode, *ast.FloatNode:
	default:
		return false
	}
	cost, trace, err := billingexpr.RunExpr(pricing.BillingExpr, billingexpr.TokenParams{})
	if err != nil || trace.BillingUnit != billingexpr.BillingUnitRequest || trace.FixedPrice == nil ||
		math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return false
	}
	price := cost / 1_000_000
	if _, clamp := common.QuotaRoundChecked(price * common.QuotaPerUnit); clamp != nil {
		return false
	}
	pricing.QuotaType = 1
	pricing.ModelPrice = price
	pricing.ModelRatio = 0
	return true
}
