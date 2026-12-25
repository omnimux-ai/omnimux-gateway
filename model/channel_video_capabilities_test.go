package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeedance25VideoGroupProfileMixedMetadataProfiles(t *testing.T) {
	resetPricingEndpointTestTables(t)

	source, err := builtinplugins.Source("sora")
	require.NoError(t, err)
	reg := jsplugin.NewRegistry()
	_, err = reg.RegisterFactory(source, jsplugin.Options{Key: "sora"})
	require.NoError(t, err)

	baseURL := "https://provider.example"
	mapping := func(modelID, upstream string) *string {
		s := fmt.Sprintf(`{%q:%q}`, modelID, upstream)
		return &s
	}

	channels := []*Channel{
		{Id: 101, Key: "k", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "muse-native", BaseURL: &baseURL, Group: "muse-eco", Models: "muse-video-2-0", ModelMapping: mapping("muse-video-2-0", "muse-video-2.0")},
		{Id: 102, Key: "k", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "muse-meta", BaseURL: &baseURL, Group: "muse-eco", Models: "muse-video-2-0", ModelMapping: mapping("muse-video-2-0", "fixture-muse-meta")},
		{Id: 103, Key: "k", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "hw-native", BaseURL: &baseURL, Group: "hw-720p", Models: "happywan", ModelMapping: mapping("happywan", "happywan-720-nv")},
		{Id: 104, Key: "k", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Name: "hw-meta", BaseURL: &baseURL, Group: "hw-720p", Models: "happywan", ModelMapping: mapping("happywan", "fixture-hw-meta")},
	}
	for _, ch := range channels {
		require.NoError(t, ch.Insert())
	}
	InitChannelCache()

	doc := fmt.Sprintf(`{"models":{
		"muse-video-2-0":[
			{"channel_id":101,"channel_type":%d,"profile":%q,"upstream_model":"muse-video-2.0","base_url":%q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]},
			{"channel_id":102,"channel_type":%d,"profile":%q,"upstream_model":"fixture-muse-meta","base_url":%q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		],
		"happywan":[
			{"channel_id":103,"channel_type":%d,"profile":%q,"upstream_model":"happywan-720-nv","base_url":%q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":45},{"name":"resolution","type":"enum","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]},
			{"channel_id":104,"channel_type":%d,"profile":%q,"upstream_model":"fixture-hw-meta","base_url":%q,"evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":45},{"name":"resolution","type":"enum","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		]
	}}`,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileMuse20OpenAI, baseURL,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceMetadataOpenAI, baseURL,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileHappyWanOpenAI, baseURL,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceMetadataOpenAI, baseURL,
	)

	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)

	museEco, museRes, museDecoder := Seedance25VideoGroupProfile(rules, reg.Generation(), "muse-video-2-0", "muse-eco")
	assert.True(t, museEco)
	assert.Equal(t, "720p", museRes)
	assert.Equal(t, Muse20OpenAIDecoder, museDecoder)

	hwEco, hwRes, hwDecoder := Seedance25VideoGroupProfile(rules, reg.Generation(), "happywan", "hw-720p")
	assert.True(t, hwEco)
	assert.Equal(t, "720P", hwRes)
	assert.Equal(t, HappyWanOpenAIDecoder, hwDecoder)
}
