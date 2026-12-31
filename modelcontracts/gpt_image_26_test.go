package modelcontracts

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGPTImage26MappingParsingAndIntentMatching(t *testing.T) {
	spec, err := ParseGPTImage26Mapping("gpt-image-2.6-ext#res=1k,2k,4k")
	require.NoError(t, err)
	assert.True(t, spec.IsNativeExt())
	assert.Equal(t, []string{"1k", "2k", "4k"}, spec.AllowedResolutions)

	pixelSpec, err := ParseGPTImage26Mapping("gpt-image-2.6-{version}-A#res=2k,4k&size4k=4096")
	require.NoError(t, err)
	assert.False(t, pixelSpec.IsNativeExt())
	assert.Equal(t, []string{"2k", "4k"}, pixelSpec.AllowedResolutions)
	assert.Equal(t, "4096", pixelSpec.Size4K)
	assert.False(t, pixelSpec.Allows(&GPTImage26RouteIntent{Version: "flare", Resolution: "1k"}))
	assert.True(t, pixelSpec.Allows(&GPTImage26RouteIntent{Version: "flare", Resolution: "2k"}))
	assert.True(t, pixelSpec.Allows(&GPTImage26RouteIntent{Version: "sunburst", Resolution: "4k", HasReferences: true}))

	noEditFlare, err := ParseGPTImage26Mapping("gpt-image-2.6-flare-new#res=1k&ver=flare&edits=none&size=ratio")
	require.NoError(t, err)
	assert.True(t, noEditFlare.Allows(&GPTImage26RouteIntent{Version: "flare", Resolution: "1k", HasReferences: false}))
	assert.False(t, noEditFlare.Allows(&GPTImage26RouteIntent{Version: "flare", Resolution: "1k", HasReferences: true}))
	assert.False(t, noEditFlare.Allows(&GPTImage26RouteIntent{Version: "sunburst", Resolution: "1k", HasReferences: false}))
	assert.False(t, noEditFlare.Allows(&GPTImage26RouteIntent{Version: "flare", Resolution: "2k", HasReferences: false}))

	assert.False(t, GPTImage26ChannelMatchesIntent("gpt-image-2.6-ext#unknown=1", &GPTImage26RouteIntent{Version: "flare", Resolution: "1k"}))
	assert.True(t, GPTImage26ChannelMatchesIntent("", &GPTImage26RouteIntent{Version: "flare", Resolution: "1k"}))
}

func TestGPTImage26VariantModelsPublishedContracts(t *testing.T) {
	assert.Equal(t, "flare", GPTImage26FixedVersion(GPTImage26FlareModel))
	assert.Equal(t, "sunburst", GPTImage26FixedVersion(GPTImage26SunburstModel))
	assert.Equal(t, "", GPTImage26FixedVersion(GPTImage26Model))
	assert.True(t, IsGPTImage26FamilyModel(GPTImage26FlareModel))
	assert.True(t, IsGPTImage26FamilyModel(GPTImage26SunburstModel))

	for _, id := range []string{GPTImage26FlareModel, GPTImage26SunburstModel} {
		contract, ok := For(id)
		require.True(t, ok, id)
		assert.Equal(t, ExecutionStatusLive, contract.ExecutionStatus)
		assert.True(t, contract.IsLiveExecutable())
		assert.Equal(t, lineRestrictedBasis, contract.Basis)
		assert.Equal(t, "openai", contract.BrandID)
		assert.Equal(t, []string{"text_to_image", "image_to_image"}, contract.OperationIDs)
		for _, op := range contract.Operations {
			assert.True(t, op.Executable, id+"."+op.ID)
			var names []string
			for _, p := range op.Parameters {
				names = append(names, p.Name)
			}
			assert.Equal(t, []string{"resolution", "aspect_ratio", "quality", "complexity", "output_format", "n"}, names, id+"."+op.ID)
		}
	}
	assert.Equal(t, GPTImage26Model, All().Defaults["text_to_image"])
}
