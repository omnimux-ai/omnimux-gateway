package modelcontracts

import (
	"testing"

	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
)

func TestImageCapabilityAllows(t *testing.T) {
	t2iOnly := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpTextToImage},
		EditsProtocol: kitdto.ImageEditsProtocolNone,
		Resolutions:   []string{"1k", "2k"},
	}
	assert.True(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "1k"}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, ReferenceCount: 1}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpImageUpscale}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "4k"}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: ""}))

	editor := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
		EditsProtocol: kitdto.ImageEditsProtocolOpenAIJSONEdits,
		SizeMode:      kitdto.ImageSizeModePixel,
		Resolutions:   []string{"2k", "4k"},
		Versions:      []string{"flare"},
		MaxReferences: 2,
	}
	assert.True(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Version: "flare", Resolution: "2k", ReferenceCount: 2}))
	assert.False(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Version: "flare", Resolution: "2k", ReferenceCount: 3}))
	assert.False(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Version: "sunburst", Resolution: "2k", ReferenceCount: 1}))
	assert.False(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Version: "flare", Resolution: "1k"}))

	invalid := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpImageToImage},
		EditsProtocol: kitdto.ImageEditsProtocolNone,
	}
	assert.False(t, ImageCapabilityAllows(invalid, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, ReferenceCount: 1}))
}
