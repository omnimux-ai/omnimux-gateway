package model

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/reasoning"
)

var ErrVideoCapabilityMismatch = errors.New("no verified channel accepts this video request")

const (
	MuseVideoDecoderModel = "muse-video"
	SoraVideoBindingModel = "sora-2"
	// Seedance25OpenAIDecoder selects the factory hook's economy request shape.
	// The public task and the upstream request still use their own model IDs.
	Seedance25OpenAIDecoder = "seedance-2-5-openai-decoder"
	// SeedanceMultimodalOpenAIDecoder selects the multimodal fixed-resolution
	// Seedance OpenAI decoder in the factory Sora plugin.
	SeedanceMultimodalOpenAIDecoder = "seedance-multimodal-openai-decoder"
	// WanOpenAIDecoder selects the fixed-resolution Wan 3.0 OpenAI decoder in
	// the factory Sora plugin.
	WanOpenAIDecoder = "wan-openai-decoder"
	// HappyWanOpenAIDecoder selects the fixed-resolution HappyWan OpenAI
	// decoder in the factory Sora plugin.
	HappyWanOpenAIDecoder = "happywan-openai-decoder"
	// Kling45OpenAIDecoder selects the fixed-resolution Kling 4.5 OpenAI
	// decoder in the factory Sora plugin.
	Kling45OpenAIDecoder = "kling45-openai-decoder"
	// Muse20OpenAIDecoder selects the Muse Video 2.0 OpenAI decoder in the
	// factory Sora plugin.
	Muse20OpenAIDecoder = "muse20-openai-decoder"
)

func IsFactorySoraVideoPlugin(plugin *jsplugin.LoadedPlugin) bool {
	return plugin != nil && plugin.IsFactory() && plugin.Meta.Key == "sora"
}

func IsFactoryAutoDLVideoPlugin(plugin *jsplugin.LoadedPlugin) bool {
	return plugin != nil && plugin.IsFactory() && plugin.Meta.Key == "autodl"
}

// Seedance25VideoGroupProfile identifies the request protocol, fixed resolution,
// and OpenAI decoder for callers that name a concrete group.
// All decisions use the same verified channels as the catalog and distributor.
func Seedance25VideoGroupProfile(rules *modelcontracts.VideoCapabilities, generation *jsplugin.RoutingGeneration, modelName, group string) (economyOnly bool, resolution string, decoder string) {
	if group == "" || group == "auto" {
		return false, "", ""
	}
	var native, ambiguous, ambiguousDecoder bool
	for _, id := range rules.ChannelIDs() {
		identity, exists := rules.ChannelIdentity(modelName, id)
		if !exists || !IsChannelEnabledForGroupModel(group, modelName, id) {
			continue
		}
		channel, err := CacheGetChannel(id)
		if err != nil || !videoChannelQualified(rules, generation, channel, modelName) {
			continue
		}
		switch identity.Protocol {
		case modelcontracts.VideoProtocolGenerations:
			native = true
		case modelcontracts.VideoProtocolOpenAI:
			var profileDecoder string
			switch identity.Profile {
			case modelcontracts.VideoProfileSeedance25OpenAI:
				profileDecoder = Seedance25OpenAIDecoder
			case modelcontracts.VideoProfileSeedanceOpenAI:
				profileDecoder = SeedanceMultimodalOpenAIDecoder
			case modelcontracts.VideoProfileSeedanceMetadataOpenAI:
				switch strings.ReplaceAll(strings.ToLower(modelName), ".", "-") {
				case "happywan":
					profileDecoder = HappyWanOpenAIDecoder
				case "muse-video-2-0":
					profileDecoder = Muse20OpenAIDecoder
				default:
					profileDecoder = SeedanceMultimodalOpenAIDecoder
				}
			case modelcontracts.VideoProfileWanOpenAI:
				profileDecoder = WanOpenAIDecoder
			case modelcontracts.VideoProfileHappyWanOpenAI:
				profileDecoder = HappyWanOpenAIDecoder
			case modelcontracts.VideoProfileKling45OpenAI:
				profileDecoder = Kling45OpenAIDecoder
			case modelcontracts.VideoProfileMuse20OpenAI:
				profileDecoder = Muse20OpenAIDecoder
			}
			if profileDecoder != "" {
				ambiguousDecoder = ambiguousDecoder || (decoder != "" && decoder != profileDecoder)
				decoder = profileDecoder
				ambiguous = ambiguous || resolution != "" && resolution != identity.FixedResolution
				resolution = identity.FixedResolution
			}
		}
	}
	economyOnly = decoder != "" && !native
	if ambiguous {
		resolution = ""
	}
	if ambiguousDecoder {
		decoder = ""
	}
	return economyOnly, resolution, decoder
}

// projectSeedanceEconomyResolution supplies a catalog default when all of the
// group's eligible OpenAI fixed-resolution variants use the same resolution.
// The variants are copies of the channel rules, local to this group.
func projectSeedanceEconomyResolution(operations []modelcontracts.Operation, defaultProtocol string) {
	var resolution string
	var parameters []*modelcontracts.Parameter
	for _, operation := range operations {
		protocol := operation.GatewayProtocol
		if protocol == "" {
			protocol = defaultProtocol
		}
		if protocol != modelcontracts.VideoProtocolOpenAI {
			continue
		}
		for i := range operation.Parameters {
			parameter := &operation.Parameters[i]
			if parameter.Name != "resolution" {
				continue
			}
			fixed, _ := parameter.Fixed.(string)
			if fixed == "" || resolution != "" && resolution != fixed {
				return
			}
			resolution = fixed
			parameters = append(parameters, parameter)
		}
	}
	for _, parameter := range parameters {
		parameter.Default = resolution
		parameter.Required = false
	}
}

// videoChannelOperations returns the confirmed operations of an enabled
// channel. The same binding checks run on every routing attempt.
func videoChannelOperations(rules *modelcontracts.VideoCapabilities, generation *jsplugin.RoutingGeneration, ch *Channel, modelName string) []modelcontracts.Operation {
	if !videoChannelQualified(rules, generation, ch, modelName) {
		return nil
	}
	rule, _ := rules.ChannelRule(modelName, ch.Id)
	return rule.Operations
}

func videoChannelRejection(ch *Channel, modelName string, request *modelcontracts.VideoRequest) dto.ChannelFilterKind {
	rules := modelcontracts.ActiveVideoCapabilities()
	if request == nil || !videoChannelQualified(rules, jsplugin.DefaultRegistry.Generation(), ch, modelName) {
		return dto.FilterVideoCapabilityUnavailable
	}
	identity, _ := rules.ChannelIdentity(modelName, ch.Id)
	if request.Protocol != "" && identity.Protocol != request.Protocol {
		return dto.FilterVideoCapabilityUnavailable
	}
	if !rules.Accepts(modelName, ch.Id, *request) {
		return dto.FilterVideoCapability
	}
	return ""
}

// The candidate may be owned by the channel cache. Decode settings without
// using the getters that repair malformed persisted settings on read.
func videoChannelQualified(rules *modelcontracts.VideoCapabilities, generation *jsplugin.RoutingGeneration, ch *Channel, modelName string) bool {
	if ch == nil || ch.Status != common.ChannelStatusEnabled {
		return false
	}
	identity, ok := rules.ChannelIdentity(modelName, ch.Id)
	if !ok || identity.ChannelType != ch.Type || identity.BaseURL != strings.TrimRight(ch.GetBaseURL(), "/") {
		return false
	}
	if ch.ParamOverride != nil && strings.TrimSpace(*ch.ParamOverride) != "" {
		var override map[string]any
		if common.UnmarshalJsonStr(*ch.ParamOverride, &override) != nil || len(override) != 0 {
			return false
		}
	}
	var other kitdto.ChannelOtherSettings
	if ch.OtherSettings != "" && common.UnmarshalJsonStr(ch.OtherSettings, &other) != nil {
		return false
	}
	if other.AdvancedCustom != nil && len(other.AdvancedCustom.ModelByParam) != 0 {
		return false
	}
	upstream := modelName
	if mapping := ch.GetModelMapping(); mapping != "" {
		var modelMap map[string]string
		if common.UnmarshalJsonStr(mapping, &modelMap) != nil {
			return false
		}
		var cyclic bool
		upstream, cyclic = followChannelModelMapping(modelMap, modelName)
		if cyclic || reasoning.BaseModelName(upstream) != upstream {
			return false
		}
	}
	if upstream != identity.UpstreamModel {
		// The native video adaptor emits the same wire model for the supported
		// dotted and hyphenated public spellings. Explicit vendor mappings
		// still have to agree with the configured target.
		if identity.Profile != "apimart_video" {
			return false
		}
		mappedContract, mapped := modelcontracts.For(upstream)
		configuredContract, configured := modelcontracts.For(identity.UpstreamModel)
		if !mapped || !configured || mappedContract.ModelID != configuredContract.ModelID {
			return false
		}
	}

	switch identity.Protocol {
	case modelcontracts.VideoProtocolGenerations:
		return ch.Type == constant.ChannelTypeApiMart
	case modelcontracts.VideoProtocolOpenAI:
		if identity.Profile == modelcontracts.VideoProfileAutoDLH3Video {
			if ch.Type != constant.ChannelTypeTaskPlugin {
				return false
			}
			var settings kitdto.ChannelSettings
			if ch.Setting != nil && *ch.Setting != "" && common.UnmarshalJsonStr(*ch.Setting, &settings) != nil {
				return false
			}
			plugin, ok := generation.Get("autodl")
			return ok && IsFactoryAutoDLVideoPlugin(plugin) && settings.TaskPluginKey == "autodl" &&
				slices.ContainsFunc(generation.LookupEndpointCandidates(http.MethodPost, "/v1/videos", modelName), func(candidate jsplugin.ProtocolBinding) bool {
					return candidate.Plugin == plugin && candidate.Protocol == identity.Protocol
				})
		}
		if identity.Profile == modelcontracts.VideoProfileSeedance25OpenAI ||
			identity.Profile == modelcontracts.VideoProfileSeedanceOpenAI ||
			identity.Profile == modelcontracts.VideoProfileSeedanceMetadataOpenAI ||
			identity.Profile == modelcontracts.VideoProfileWanOpenAI ||
			identity.Profile == modelcontracts.VideoProfileHappyWanOpenAI ||
			identity.Profile == modelcontracts.VideoProfileKling45OpenAI ||
			identity.Profile == modelcontracts.VideoProfileMuse20OpenAI {
			owner, _ := generation.GetByChannelType(ch.Type)
			return ch.Type == constant.ChannelTypeOpenAI && IsFactorySoraVideoPlugin(owner) &&
				slices.ContainsFunc(generation.LookupEndpointCandidates(http.MethodPost, "/v1/videos", SoraVideoBindingModel), func(candidate jsplugin.ProtocolBinding) bool {
					return candidate.Plugin == owner && candidate.Protocol == identity.Protocol
				})
		}
		if modelName != MuseVideoDecoderModel && upstream != MuseVideoDecoderModel {
			return false
		}
		candidates := generation.LookupEndpointCandidates(http.MethodPost, "/v1/videos", MuseVideoDecoderModel)
		var settings kitdto.ChannelSettings
		if ch.Setting != nil && *ch.Setting != "" && common.UnmarshalJsonStr(*ch.Setting, &settings) != nil {
			return false
		}
		for _, candidate := range candidates {
			if candidate.Plugin == nil {
				continue
			}
			bound := false
			switch ch.Type {
			case constant.ChannelTypeTaskPlugin:
				bound = settings.TaskPluginKey == candidate.Plugin.Meta.Key
			case constant.ChannelTypeNewAPI:
				bound = settings.BindsTaskPlugin(candidate.Plugin.Meta.Key)
			case constant.ChannelTypeOpenAI, constant.ChannelTypeSora:
				owner, _ := generation.GetByChannelType(ch.Type)
				bound = owner == candidate.Plugin
			}
			if bound {
				return candidate.Protocol == identity.Protocol && IsFactorySoraVideoPlugin(candidate.Plugin)
			}
		}
	}
	return false
}
