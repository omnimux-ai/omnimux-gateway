package model

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// CatalogModelGroupsIssue reports a catalog model whose public groups are unreachable by AutoGroups.
type CatalogModelGroupsIssue struct {
	ModelName    string   `json:"model_name"`
	EnableGroups []string `json:"enable_groups"`
}

// CatalogChannelGroupIssue reports an enabled channel still configured with reserved group "auto".
type CatalogChannelGroupIssue struct {
	ChannelID   int      `json:"channel_id"`
	ChannelName string   `json:"channel_name"`
	Groups      []string `json:"groups"`
}

// CatalogHealthReport summarizes cross-layer drift across channels, abilities, models, options, and contracts.
type CatalogHealthReport struct {
	Healthy                  bool                       `json:"healthy"`
	CatalogContractGate      bool                       `json:"catalog_contract_gate"`
	AutoGroupCoverageGaps    []CatalogModelGroupsIssue  `json:"auto_group_coverage_gaps"`
	EmptyUsableGroups        []string                   `json:"empty_usable_groups"`
	LiteralAutoChannels      []CatalogChannelGroupIssue `json:"literal_auto_channels"`
	DisabledModelAbilities   []string                   `json:"disabled_model_abilities"`
	UncontractedServed       []string                   `json:"uncontracted_served"`
	InternalUnlistedServed   []string                   `json:"internal_unlisted_served"`
	UnservedLiveContracts    []string                   `json:"unserved_live_contracts"`
	PricingGroupConfigIssues []PricingGroupConfigIssue  `json:"pricing_group_config_issues"`
}

// CheckCatalogHealth inspects the primary database and active option settings
// to surface routing/catalog drift without mutating caches or config.
func CheckCatalogHealth(ctx context.Context) (*CatalogHealthReport, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	db := DB.WithContext(ctx)
	snapshot, err := readPricingSnapshot(db, true)
	if err != nil {
		return nil, err
	}

	var activeAbilities []Ability
	if err := db.Model(&Ability{}).Select(commonGroupCol, "model", "channel_id").Where("enabled = ?", true).Find(&activeAbilities).Error; err != nil {
		return nil, err
	}
	activeAbilityGroups := make(map[string]struct{})
	activeAbilityModels := make(map[string]struct{})
	abilitiesByModel := make(map[string][]Ability)
	for _, ability := range activeAbilities {
		if g := strings.TrimSpace(ability.Group); g != "" {
			activeAbilityGroups[g] = struct{}{}
		}
		if m := strings.TrimSpace(ability.Model); m != "" {
			activeAbilityModels[m] = struct{}{}
			abilitiesByModel[m] = append(abilitiesByModel[m], ability)
		}
	}

	var enabledChannels []Channel
	if err := db.Select("id", "name", commonGroupCol, "tag").Where("status = ?", common.ChannelStatusEnabled).Order("id ASC").Find(&enabledChannels).Error; err != nil {
		return nil, err
	}
	literalAutoChannels := make([]CatalogChannelGroupIssue, 0)
	internalChannelIDs := make(map[int]struct{})
	for _, ch := range enabledChannels {
		if ch.Tag != nil && strings.EqualFold(strings.TrimSpace(*ch.Tag), "internal") {
			internalChannelIDs[ch.Id] = struct{}{}
		}
		groups := make([]string, 0)
		for rawGroup := range strings.SplitSeq(ch.Group, ",") {
			if g := strings.TrimSpace(rawGroup); g != "" {
				groups = append(groups, g)
			}
		}
		if slices.Contains(groups, "auto") {
			literalAutoChannels = append(literalAutoChannels, CatalogChannelGroupIssue{
				ChannelID:   ch.Id,
				ChannelName: ch.Name,
				Groups:      groups,
			})
		}
	}
	slices.SortFunc(literalAutoChannels, func(a, b CatalogChannelGroupIssue) int {
		return cmp.Compare(a.ChannelID, b.ChannelID)
	})

	var allMeta []Model
	if err := db.Find(&allMeta).Error; err != nil {
		return nil, err
	}
	metaMap := resolveModelMetadata(allMeta, slices.Collect(maps.Keys(activeAbilityModels)))
	disabledModelAbilities := make([]string, 0)
	for name := range activeAbilityModels {
		if meta, ok := metaMap[name]; ok && meta != nil && meta.Status != 1 {
			disabledModelAbilities = append(disabledModelAbilities, name)
		}
	}
	slices.Sort(disabledModelAbilities)

	usableGroups := setting.GetUserUsableGroupsCopy()
	contractGateActive := catalogContractGateEnabled() && modelcontracts.Count() > 0
	uncontractedServed := make([]string, 0)
	internalUnlistedServed := make([]string, 0)
	if contractGateActive {
		for _, row := range snapshot.rows {
			if isCatalogPublished(row) {
				continue
			}
			modelAbilities := abilitiesByModel[strings.TrimSpace(row.ModelName)]
			exempt := len(modelAbilities) > 0
			for _, ab := range modelAbilities {
				_, isInternalChannel := internalChannelIDs[ab.ChannelId]
				if isInternalChannel {
					continue
				}
				groupName := strings.TrimSpace(ab.Group)
				_, inUsable := usableGroups[groupName]
				isPublicGroup := groupName == "" || groupName == "auto" || inUsable
				if isPublicGroup {
					exempt = false
					break
				}
			}
			if exempt {
				internalUnlistedServed = append(internalUnlistedServed, row.ModelName)
			} else {
				uncontractedServed = append(uncontractedServed, row.ModelName)
			}
		}
		slices.Sort(uncontractedServed)
		slices.Sort(internalUnlistedServed)
	}

	emptyUsableGroups := make([]string, 0)
	for groupName := range usableGroups {
		if groupName == "" || groupName == "auto" || !ratio_setting.ContainsGroupRatio(groupName) {
			continue
		}
		if _, active := activeAbilityGroups[groupName]; !active {
			emptyUsableGroups = append(emptyUsableGroups, groupName)
		}
	}
	slices.Sort(emptyUsableGroups)

	autoSet := make(map[string]struct{})
	for _, groupName := range setting.GetAutoGroups() {
		if groupName == "" || groupName == "auto" {
			continue
		}
		if _, ok := usableGroups[groupName]; ok && ratio_setting.ContainsGroupRatio(groupName) {
			autoSet[groupName] = struct{}{}
		}
	}

	published := filterCatalogPricing(snapshot.rows)
	publishedSet := make(map[string]struct{}, len(published))
	autoGroupCoverageGaps := make([]CatalogModelGroupsIssue, 0)
	for _, row := range published {
		publishedSet[row.ModelName] = struct{}{}
		if slices.Contains(row.EnableGroup, "all") {
			if len(autoSet) == 0 {
				autoGroupCoverageGaps = append(autoGroupCoverageGaps, CatalogModelGroupsIssue{
					ModelName:    row.ModelName,
					EnableGroups: []string{"all"},
				})
			}
			continue
		}
		publicGroups := make([]string, 0, len(row.EnableGroup))
		seenGroup := make(map[string]struct{}, len(row.EnableGroup))
		reachableByAuto := false
		for _, groupName := range row.EnableGroup {
			if groupName == "" || groupName == "auto" {
				continue
			}
			if _, ok := usableGroups[groupName]; !ok || !ratio_setting.ContainsGroupRatio(groupName) {
				continue
			}
			if _, seen := seenGroup[groupName]; !seen {
				seenGroup[groupName] = struct{}{}
				publicGroups = append(publicGroups, groupName)
			}
			if _, inAuto := autoSet[groupName]; inAuto {
				reachableByAuto = true
			}
		}
		if len(publicGroups) > 0 && !reachableByAuto {
			slices.Sort(publicGroups)
			autoGroupCoverageGaps = append(autoGroupCoverageGaps, CatalogModelGroupsIssue{
				ModelName:    row.ModelName,
				EnableGroups: publicGroups,
			})
		}
	}
	slices.SortFunc(autoGroupCoverageGaps, func(a, b CatalogModelGroupsIssue) int {
		return strings.Compare(a.ModelName, b.ModelName)
	})

	servedCanonical := make(map[string]struct{}, len(activeAbilityModels)+len(publishedSet))
	for name := range activeAbilityModels {
		servedCanonical[name] = struct{}{}
		if c, ok := modelcontracts.For(name); ok && c.ModelID != "" {
			servedCanonical[c.ModelID] = struct{}{}
		}
	}
	for name := range publishedSet {
		servedCanonical[name] = struct{}{}
		if c, ok := modelcontracts.For(name); ok && c.ModelID != "" {
			servedCanonical[c.ModelID] = struct{}{}
		}
	}

	unservedLiveContracts := make([]string, 0)
	for modelID, contract := range modelcontracts.All().Models {
		if contract.ExecutionStatus != modelcontracts.ExecutionStatusLive {
			continue
		}
		if _, ok := servedCanonical[modelID]; ok {
			continue
		}
		unservedLiveContracts = append(unservedLiveContracts, modelID)
	}
	slices.Sort(unservedLiveContracts)

	_, pricingGroupIssues, err := CheckPricingGroupConfig(ctx)
	if err != nil {
		return nil, err
	}
	if pricingGroupIssues == nil {
		pricingGroupIssues = make([]PricingGroupConfigIssue, 0)
	}

	healthy := len(autoGroupCoverageGaps) == 0 &&
		len(emptyUsableGroups) == 0 &&
		len(literalAutoChannels) == 0 &&
		len(disabledModelAbilities) == 0 &&
		len(uncontractedServed) == 0 &&
		len(pricingGroupIssues) == 0

	return &CatalogHealthReport{
		Healthy:                  healthy,
		CatalogContractGate:      contractGateActive,
		AutoGroupCoverageGaps:    autoGroupCoverageGaps,
		EmptyUsableGroups:        emptyUsableGroups,
		LiteralAutoChannels:      literalAutoChannels,
		DisabledModelAbilities:   disabledModelAbilities,
		UncontractedServed:       uncontractedServed,
		InternalUnlistedServed:   internalUnlistedServed,
		UnservedLiveContracts:    unservedLiveContracts,
		PricingGroupConfigIssues: pricingGroupIssues,
	}, nil
}
