package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/modelcontracts"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterCandidateIDs(t *testing.T) {
	alphaSetting := `{"task_plugin_key":"alpha"}`
	betaSetting := `{"task_plugin_key":"beta"}`
	alpha := &Channel{Id: 900001, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Setting: &alphaSetting}
	beta := &Channel{Id: 900002, Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Setting: &betaSetting}
	ordinary := &Channel{Id: 900003, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled}
	kling := &Channel{Id: 900004, Type: constant.ChannelTypeKling, Status: common.ChannelStatusEnabled}
	jimeng := &Channel{Id: 900005, Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled}
	matchingCustom := &Channel{Id: 900010, Type: constant.ChannelTypeAdvancedCustom, Status: common.ChannelStatusEnabled}
	matchingCustom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/chat/completions",
				Models:       []string{"gpt-4"},
			}},
		},
	})
	otherCustom := &Channel{Id: 900011, Type: constant.ChannelTypeAdvancedCustom, Status: common.ChannelStatusEnabled}
	otherCustom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/responses",
				Models:       []string{"gpt-4"},
			}},
		},
	})

	pathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: "/v1/chat/completions"}
	emptyPathFilter := dto.ChannelFilter{Kind: dto.FilterRequestPath, RequestPath: ""}

	tests := []struct {
		name      string
		ids       []int
		modelName string
		filters   []dto.ChannelFilter
		wantKept  []int
		wantEmpty dto.ChannelFilterKind
	}{
		{
			name:      "attempt exclusion keeps only unsent suppliers",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   []dto.ChannelFilter{{Kind: dto.FilterExcludeChannels, ExcludeChannelIDs: []int{900001}}},
			wantKept:  []int{900002},
		},
		{
			name:      "attempt exclusion fails closed for a missing supplier",
			ids:       []int{900001, 999999},
			modelName: "shared",
			filters:   []dto.ChannelFilter{{Kind: dto.FilterExcludeChannels, ExcludeChannelIDs: []int{900001}}},
			wantKept:  []int{},
			wantEmpty: dto.FilterExcludeChannels,
		},
		{
			name:      "identity keeps matching type-59 key",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   identityFilters("alpha", nil),
			wantKept:  []int{900001},
		},
		{
			name:      "identity empty key drops all type-59",
			ids:       []int{900001, 900002},
			modelName: "shared",
			filters:   identityFilters("", nil),
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "identity empty key keeps ordinary channel",
			ids:       []int{900003},
			modelName: "ordinary",
			filters:   identityFilters("", nil),
			wantKept:  []int{900003},
		},
		{
			name:      "identity keeps matching legacy type",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling}),
			wantKept:  []int{900004},
		},
		{
			name:      "identity keeps all listed legacy types",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling, constant.ChannelTypeJimeng}),
			wantKept:  []int{900004, 900005},
		},
		{
			name:      "identity keyed with no types drops legacy",
			ids:       []int{900004, 900005},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", nil),
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "identity drops missing cache entry",
			ids:       []int{900004, 999999},
			modelName: "legacy",
			filters:   identityFilters("legacy-alpha", []int{constant.ChannelTypeKling}),
			wantKept:  []int{900004},
		},
		{
			name:      "empty request path is a passthrough including missing ids",
			ids:       []int{900003, 900010, 999999},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{emptyPathFilter},
			wantKept:  []int{900003, 900010, 999999},
		},
		{
			name:      "request path keeps missing cache entry for consistency",
			ids:       []int{900003, 999999},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{900003, 999999},
		},
		{
			name:      "request path keeps matching type-58 and ordinary",
			ids:       []int{900003, 900010, 900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{900003, 900010},
		},
		{
			name:      "request path empties when only unmatched type-58 remains",
			ids:       []int{900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter},
			wantKept:  []int{},
			wantEmpty: dto.FilterRequestPath,
		},
		{
			name:      "intersection attributes empty set to identity after path keeps candidates",
			ids:       []int{900001, 900010},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{pathFilter, identityFilters("missing", nil)[0]},
			wantKept:  []int{},
			wantEmpty: dto.FilterTaskPluginIdentity,
		},
		{
			name:      "intersection attributes empty set to path when path runs first",
			ids:       []int{900011},
			modelName: "gpt-4",
			filters:   []dto.ChannelFilter{identityFilters("", nil)[0], pathFilter},
			wantKept:  []int{},
			wantEmpty: dto.FilterRequestPath,
		},
	}

	channelSyncLock.Lock()
	previous := channelsIDM
	channelsIDM = map[int]*Channel{
		900001: alpha,
		900002: beta,
		900003: ordinary,
		900004: kling,
		900005: jimeng,
		900010: matchingCustom,
		900011: otherCustom,
	}
	t.Cleanup(func() {
		channelsIDM = previous
		channelSyncLock.Unlock()
	})

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			kept, emptiedBy := filterCandidateIDs(testCase.ids, testCase.modelName, testCase.filters)
			if testCase.wantKept == nil {
				assert.Nil(t, kept)
			} else {
				assert.Equal(t, testCase.wantKept, kept)
			}
			assert.Equal(t, testCase.wantEmpty, emptiedBy)
		})
	}
}

func TestChannelSatisfiesFilters(t *testing.T) {
	alphaSetting := `{"task_plugin_key":"alpha"}`
	alpha := &Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Setting: &alphaSetting}
	ordinary := &Channel{Id: 2, Type: constant.ChannelTypeOpenAI}
	custom := &Channel{Id: 3, Type: constant.ChannelTypeAdvancedCustom}
	custom.SetOtherSettings(kitdto.ChannelOtherSettings{
		AdvancedCustom: &kitdto.AdvancedCustomConfig{
			Routes: []kitdto.AdvancedCustomRoute{{
				IncomingPath: "/v1/chat/completions",
				Models:       []string{"gpt-4"},
			}},
		},
	})

	ok, kind := ChannelSatisfiesFilters(nil, "gpt-4", nil)
	assert.False(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(alpha, "shared", identityFilters("alpha", nil))
	require.True(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(alpha, "shared", identityFilters("beta", nil))
	assert.False(t, ok)
	assert.Equal(t, dto.FilterTaskPluginIdentity, kind)

	ok, kind = ChannelSatisfiesFilters(ordinary, "gpt-4", []dto.ChannelFilter{{
		Kind:        dto.FilterRequestPath,
		RequestPath: "/v1/chat/completions",
	}})
	require.True(t, ok)
	assert.Equal(t, dto.ChannelFilterKind(""), kind)

	ok, kind = ChannelSatisfiesFilters(custom, "gpt-4", []dto.ChannelFilter{{
		Kind:        dto.FilterRequestPath,
		RequestPath: "/v1/responses",
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterRequestPath, kind)
}

func TestAttemptExclusionPreservesRemainingSupplierOrder(t *testing.T) {
	for _, cached := range []bool{false, true} {
		t.Run(fmt.Sprintf("cached_%t", cached), func(t *testing.T) {
			truncateTables(t)
			previous := common.MemoryCacheEnabled
			common.MemoryCacheEnabled = cached
			t.Cleanup(func() { common.MemoryCacheEnabled = previous })
			for i, priority := range []int64{30, 20, 10} {
				channel := &Channel{Id: 910001 + i, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "attempt-group", Models: "attempt-model", Priority: &priority}
				require.NoError(t, DB.Create(channel).Error)
				require.NoError(t, channel.AddAbilities(DB))
			}
			InitChannelCache()
			filters := []dto.ChannelFilter{{Kind: dto.FilterExcludeChannels, ExcludeChannelIDs: []int{910001}}}
			channel, err := GetRandomSatisfiedChannel("attempt-group", "attempt-model", 0, filters)
			require.NoError(t, err)
			require.NotNil(t, channel)
			assert.Equal(t, 910002, channel.Id)
			filters[0].ExcludeChannelIDs = []int{910001, 910002, 910003}
			channel, err = GetRandomSatisfiedChannel("attempt-group", "attempt-model", 0, filters)
			require.NoError(t, err)
			assert.Nil(t, channel, "an exhausted supplier set must not reuse a channel")
		})
	}
}

func TestImageCapabilityFilterMatchesGPTImage26MappingDirectives(t *testing.T) {
	t.Setenv(ImageCapabilityEnforcementEnv, "compat")
	hdMapping := `{"gpt-image-2.6-sunburst":"gpt-image-2.6-sunburst#res=2k,4k"}`
	t2iOnlyMapping := `{"gpt-image-2.6-flare":"gpt-image-2.6-flare-new#res=1k&ver=flare&edits=none&size=ratio"}`
	badMapping := `{"gpt-image-2.6-flare":"gpt-image-2.6-flare#bad=1"}`
	hdChan := &Channel{Id: 1, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, ModelMapping: &hdMapping}
	t2iChan := &Channel{Id: 2, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, ModelMapping: &t2iOnlyMapping}
	badChan := &Channel{Id: 3, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, ModelMapping: &badMapping}

	ok, kind := ChannelSatisfiesFilters(hdChan, "gpt-image-2.6-sunburst", []dto.ChannelFilter{{
		Kind:         dto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{Model: "gpt-image-2.6-sunburst", Operation: "text_to_image", Version: "sunburst", Resolution: "1k"},
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterImageCapability, kind)

	ok, _ = ChannelSatisfiesFilters(hdChan, "gpt-image-2.6-sunburst", []dto.ChannelFilter{{
		Kind:         dto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{Model: "gpt-image-2.6-sunburst", Operation: "image_to_image", Version: "sunburst", Resolution: "2k", ReferenceCount: 1},
	}})
	assert.True(t, ok)

	ok, _ = ChannelSatisfiesFilters(t2iChan, "gpt-image-2.6-flare", []dto.ChannelFilter{{
		Kind:         dto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{Model: "gpt-image-2.6-flare", Operation: "text_to_image", Version: "flare", Resolution: "1k"},
	}})
	assert.True(t, ok)

	ok, kind = ChannelSatisfiesFilters(t2iChan, "gpt-image-2.6-flare", []dto.ChannelFilter{{
		Kind:         dto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{Model: "gpt-image-2.6-flare", Operation: "image_to_image", Version: "flare", Resolution: "1k", ReferenceCount: 1},
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterImageCapability, kind)

	ok, kind = ChannelSatisfiesFilters(badChan, "gpt-image-2.6-flare", []dto.ChannelFilter{{
		Kind:         dto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{Model: "gpt-image-2.6-flare", Operation: "text_to_image", Version: "flare", Resolution: "1k"},
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterImageCapability, kind)

	nullMapping := "null"
	nullChan := &Channel{Id: 4, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, ModelMapping: &nullMapping}
	ok, kind = ChannelSatisfiesFilters(nullChan, "gpt-image-2.6-flare", []dto.ChannelFilter{{
		Kind:         dto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{Model: "gpt-image-2.6-flare", Operation: "text_to_image", Version: "flare", Resolution: "1k"},
	}})
	assert.False(t, ok)
	assert.Equal(t, dto.FilterImageCapability, kind)
}
