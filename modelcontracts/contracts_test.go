package modelcontracts

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// specDir is read from the repository, which CI has and the runtime image does
// not. That asymmetry is the whole reason this package ships a generated copy.
const specDir = "../docs/model-governance/specs"

// sameContract compares two projections by the canonical JSON they encode,
// which is exactly what the shipped file carries. Comparing Go structs instead
// would report a difference for a declared-but-empty list, which the payload
// cannot represent distinctly anyway.
func sameContract(a, b Contract) bool {
	left, err := common.Marshal(a)
	if err != nil {
		return false
	}
	right, err := common.Marshal(b)
	if err != nil {
		return false
	}
	return bytes.Equal(left, right)
}

func registered(t *testing.T, family string) Contract {
	t.Helper()
	models := All().Models
	keys := make([]string, 0, len(models))
	for k := range models {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		contract := models[k]
		if contract.Family == family && contract.DurationsSeconds != nil {
			return contract
		}
	}
	for _, k := range keys {
		contract := models[k]
		if contract.Family == family {
			return contract
		}
	}
	t.Fatalf("no %s contract in the shipped payload", family)
	return Contract{}
}

func TestShippedPayloadIsReadableAndNonEmpty(t *testing.T) {
	if err := LoadError(); err != nil {
		t.Fatalf("shipped payload is unreadable: %v", err)
	}
	if Count() == 0 {
		t.Fatal("shipped payload carries no contracts")
	}
}

func TestShippedPayloadMatchesGovernanceSpecs(t *testing.T) {
	fresh, err := Build(specDir)
	if err != nil {
		t.Fatalf("project %s: %v", specDir, err)
	}
	shipped := All()

	var missing, stale []string
	for id, want := range fresh.Models {
		got, ok := shipped.Models[id]
		switch {
		case !ok:
			missing = append(missing, id)
		case !sameContract(want, got):
			stale = append(stale, id)
		}
	}
	for id := range shipped.Models {
		if _, ok := fresh.Models[id]; !ok {
			stale = append(stale, id)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)

	if len(missing) > 0 {
		t.Errorf("governance specs with no shipped contract (regenerate with `go run ./modelcontracts/gen`): %s",
			strings.Join(missing, ", "))
	}
	if len(stale) > 0 {
		t.Errorf("shipped contracts that disagree with their spec (regenerate with `go run ./modelcontracts/gen`): %s",
			strings.Join(stale, ", "))
	}
}

func TestShippedPayloadCoversEverySpecFile(t *testing.T) {
	entries, err := os.ReadDir(specDir)
	if err != nil {
		t.Fatalf("read %s: %v", specDir, err)
	}
	files := 0
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			files++
		}
	}
	if files != Count() {
		t.Errorf("%s holds %d specs but the payload carries %d contracts", specDir, files, Count())
	}
}

func TestStandardImagePromptPublishesOperationalLimitsWithoutChangingVendorIDs(t *testing.T) {
	standard, ok := For("gpt-image-2.5")
	require.True(t, ok)
	require.NotNil(t, standard.PromptMaxChars)
	assert.Equal(t, 8192, *standard.PromptMaxChars)
	assert.Equal(t, lineRestrictedBasis, standard.Basis)
	encoded, err := common.Marshal(standard)
	require.NoError(t, err)
	var published map[string]any
	require.NoError(t, common.Unmarshal(encoded, &published))
	assert.Equal(t, float64(16384), published["prompt_max_utf8_bytes"])
	assert.Equal(t, float64(5000), published["prompt_max_tokens"])
	for _, id := range []string{"gpt-image-2.5-flare"} {
		vendor, ok := For(id)
		require.True(t, ok)
		require.NotNil(t, vendor.PromptMaxChars)
		assert.Equal(t, 32000, *vendor.PromptMaxChars)
		encoded, err := common.Marshal(vendor)
		require.NoError(t, err)
		var independent map[string]any
		require.NoError(t, common.Unmarshal(encoded, &independent))
		assert.NotContains(t, independent, "prompt_max_utf8_bytes", "an unestablished vendor byte limit must remain absent")
		assert.NotContains(t, independent, "prompt_max_tokens", "our operational prompt-token limit must not change independent vendor contracts")
	}
}

func TestStandardImageContractPublishesOnlyReviewedSpecifications(t *testing.T) {
	standard, ok := For("gpt-image-2.5")
	require.True(t, ok)
	require.NotNil(t, standard.ReferenceImages)
	require.NotNil(t, standard.ReferenceImages.Max)
	assert.Equal(t, 1, *standard.ReferenceImages.Max)
	assert.Equal(t, []string{"jpeg", "png", "webp"}, standard.ReferenceImages.Formats)
	require.NotNil(t, standard.ReferenceImages.MaxBytesEach)
	assert.EqualValues(t, 5*1024*1024, *standard.ReferenceImages.MaxBytesEach)
	assert.Equal(t, []string{"1024x1024", "1024x1536", "1536x1024", "1024x1360", "1360x1024", "1088x1920", "1920x1088"}, standard.OutputSizes)
	assert.Equal(t, []string{"png"}, standard.OutputFormats)
	encoded, err := common.Marshal(standard)
	require.NoError(t, err)
	var published map[string]any
	require.NoError(t, common.Unmarshal(encoded, &published))
	serviceNotes, ok := published["service_notes"].(string)
	require.True(t, ok)
	for _, constraint := range []string{"JSON", "一张", "medium", "5MiB", "4000 万像素", "23170", "8192", "16384", "5000", "o200k_base", "不截断"} {
		assert.Contains(t, serviceNotes, constraint)
	}
	assert.NotContains(t, published, "notes", "governance provenance notes must stay private to the spec source")
	require.NotNil(t, standard.Billing)
	assert.Equal(t, "per_image", standard.Billing.Unit)
	assert.Equal(t, "image_count", standard.Billing.PricingBasis)
	assert.Nil(t, standard.Billing.UnitPriceUSD, "a static unit price must stay absent so it cannot drift from /api/pricing")
	assert.Contains(t, standard.Billing.Notes["zh"], "/api/pricing 实时报价")
	assert.Contains(t, standard.Billing.Notes["zh"], "以平台提交前报价为准")
	assert.Contains(t, standard.Billing.Notes["en"], "/api/pricing")
	billing, ok := published["billing"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, billing, "unit_price_usd", "a static unit price must not be published")
	for _, id := range []string{"gpt-image-2.5-flare"} {
		vendor, ok := For(id)
		require.True(t, ok)
		require.NotNil(t, vendor.ReferenceImages)
		require.NotNil(t, vendor.ReferenceImages.Max)
		assert.Equal(t, 16, *vendor.ReferenceImages.Max)
		assert.Equal(t, []string{"png", "jpeg", "webp"}, vendor.OutputFormats)
		assert.Len(t, vendor.OutputSizes, 3)
		encoded, err := common.Marshal(vendor)
		require.NoError(t, err)
		var independent map[string]any
		require.NoError(t, common.Unmarshal(encoded, &independent))
		assert.NotContains(t, independent, "service_notes")
	}
}

func TestSunburstContractPublishesWorkbenchLimitsWithoutInventedPrice(t *testing.T) {
	contract, ok := For("gpt-image-2.5-sunburst")
	require.True(t, ok)
	assert.Equal(t, lineRestrictedBasis, contract.Basis)
	assert.Nil(t, contract.OutputSizes, "requested pixels must not be published as guaranteed original-image dimensions")
	assert.Equal(t, []string{"png"}, contract.OutputFormats)
	require.NotNil(t, contract.ReferenceImages)
	require.NotNil(t, contract.ReferenceImages.Max)
	assert.Equal(t, 1, *contract.ReferenceImages.Max)
	assert.Equal(t, []string{"jpeg", "png", "webp"}, contract.ReferenceImages.Formats)
	require.NotNil(t, contract.ReferenceImages.MaxBytesEach)
	assert.EqualValues(t, 5*1024*1024, *contract.ReferenceImages.MaxBytesEach)
	require.NotNil(t, contract.PromptMaxChars)
	assert.Equal(t, 8192, *contract.PromptMaxChars)
	require.NotNil(t, contract.PromptMaxUTF8Bytes)
	assert.Equal(t, 16384, *contract.PromptMaxUTF8Bytes)
	require.NotNil(t, contract.PromptMaxTokens)
	assert.Equal(t, 5000, *contract.PromptMaxTokens)
	for _, detail := range []string{"high", "新单仅请求", "1024x576", "客户成品 URL", "原图实际尺寸", "不保证", "精确 16:9", "历史已保存的 2048x1152 任务", "原始请求恢复和核对", "4000", "8192", "16384", "5000", "o200k_base", "PNG eXIf 数据块", "严格小于 4,000,000 字节", "最大 3,999,999 字节", "首发", "备用", "原单", "/v1/images/edits"} {
		assert.Contains(t, contract.ServiceNotes, detail)
	}
	require.NotNil(t, contract.Billing)
	assert.Equal(t, "per_image", contract.Billing.Unit)
	assert.Nil(t, contract.Billing.UnitPriceUSD, "a price not approved for this service must stay absent")
	assert.Contains(t, contract.Billing.Notes["zh"], "以提交前报价为准")
	encoded, err := common.Marshal(contract)
	require.NoError(t, err)
	var published map[string]any
	require.NoError(t, common.Unmarshal(encoded, &published))
	assert.NotContains(t, published, "output_sizes", "an unestablished output-pixel guarantee must remain absent")
	assert.NotContains(t, published, "sources", "private supplier provenance must not become a runtime promise")
	assert.NotContains(t, published, "notes")
	billing, ok := published["billing"].(map[string]any)
	require.True(t, ok)
	assert.NotContains(t, billing, "unit_price_usd", "an absent sale quote is not zero or a stale historical amount")
}

func TestServiceNotesAreExplicitAndDoNotPublishGovernanceNotes(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ordinary.json"), []byte(`{"model_id":"ordinary","notes":"private provenance"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "restricted.json"), []byte(`{"model_id":"restricted","service_notes":"public service limits","notes":"private audit detail"}`), 0o600))
	doc, err := Build(dir)
	require.NoError(t, err)
	for _, id := range []string{"ordinary", "restricted"} {
		encoded, err := common.Marshal(doc.Models[id])
		require.NoError(t, err)
		var published map[string]any
		require.NoError(t, common.Unmarshal(encoded, &published))
		assert.NotContains(t, published, "notes")
		if id == "restricted" {
			assert.Equal(t, "public service limits", published["service_notes"])
		} else {
			assert.NotContains(t, published, "service_notes")
		}
	}
}

func TestVideoContractCarriesTheDeclaredEnvelope(t *testing.T) {
	video := registered(t, "video")
	if len(video.Operations) == 0 {
		t.Error("video contract declares no operations")
	}
	if video.DurationsSeconds == nil {
		t.Error("video contract declares no duration envelope")
	}
	if video.ReferenceImages == nil && video.ReferenceVideos == nil && video.ReferenceAudios == nil {
		t.Error("video contract declares no reference-media limits at all")
	}
}

func TestAbsentAxesStayAbsentInsteadOfDefaulting(t *testing.T) {
	// A family whose specs declare no duration or resolution vocabulary must
	// arrive without one; defaulting here would invent the very contract this
	// package exists to publish.
	data := registered(t, "data")
	if data.DurationsSeconds != nil {
		t.Errorf("data contract carries an invented duration envelope: %+v", data.DurationsSeconds)
	}
	if data.Resolutions != nil {
		t.Errorf("data contract carries an invented resolution list: %v", data.Resolutions)
	}
	if data.AudioSupported != nil {
		t.Errorf("data contract carries an invented audio flag: %v", *data.AudioSupported)
	}
}

func TestForResolvesTheDottedSpellingOfAHyphenatedId(t *testing.T) {
	// The catalog spells some ids with a dot and others with a hyphen, so the
	// retry exists for a caller holding the dotted spelling of a hyphenated key.
	// `seedance-2-5` and `seedance-2.5` are the pair the frontend already has to
	// reconcile.
	models := All().Models
	if _, ok := models["seedance-2-5"]; !ok {
		t.Skip("seedance-2-5 is not in the shipped payload")
	}
	if _, twin := models["seedance-2.5"]; twin {
		t.Skip("both spellings exist as models; an exact match correctly wins")
	}

	got, ok := For("seedance-2.5")
	if !ok {
		t.Fatal(`For("seedance-2.5") found nothing; the hyphenated key is in the payload`)
	}
	if got.ModelID != "seedance-2-5" {
		t.Errorf(`For("seedance-2.5") resolved to %q, want "seedance-2-5"`, got.ModelID)
	}
}

func TestForReportsAbsenceForUnknownModels(t *testing.T) {
	if _, ok := For("no-such-model-id"); ok {
		t.Error("unknown model resolved to a contract")
	}
}

func TestLineRestrictedSpecsPublishTheirBasis(t *testing.T) {
	// A reverse-engineered line is narrower than the vendor model it serves, and
	// a consumer must be able to tell the two apart without reading the spec's
	// prose. Whatever a spec marks must survive into the published payload.
	fresh, err := Build(specDir)
	if err != nil {
		t.Fatalf("build from %s: %v", specDir, err)
	}

	marked := 0
	for id, contract := range fresh.Models {
		if contract.Basis == "" {
			continue
		}
		marked++
		if contract.Basis != lineRestrictedBasis {
			t.Errorf("%s: basis = %q, want one of the declared values", id, contract.Basis)
		}
		if shipped, ok := All().Models[id]; !ok || shipped.Basis != contract.Basis {
			t.Errorf("%s: basis %q did not survive into the published payload", id, contract.Basis)
		}
	}
	if marked == 0 {
		t.Fatal("no spec declares a basis, so the field is untested")
	}
}

func TestApplySpecDirServesTheProjectionFromDisk(t *testing.T) {
	// Swapping the document is process-wide state, so a test that left it swapped
	// would poison every later test in this package.
	restore := All()
	t.Cleanup(func() {
		loaded, loadErr = restore, nil
	})

	dir := t.TempDir()
	spec := `{"model_id":"temp-probe","family":"video","status":"documented",` +
		`"durations_seconds":{"min":7,"max":7,"allowed":[7]}}`
	if err := os.WriteFile(filepath.Join(dir, "temp-probe.json"), []byte(spec), 0o600); err != nil {
		t.Fatalf("write spec: %v", err)
	}

	if err := ApplySpecDir(dir); err != nil {
		t.Fatalf("ApplySpecDir(%s): %v", dir, err)
	}
	contract, ok := For("temp-probe")
	if !ok {
		t.Fatal("the projection built from disk did not become the served document")
	}
	if contract.DurationsSeconds == nil || contract.DurationsSeconds.Min == nil || *contract.DurationsSeconds.Min != 7 {
		t.Errorf("served contract lost the declared envelope: %+v", contract.DurationsSeconds)
	}
	if _, ok := For("seedance-2-5"); ok {
		t.Error("the embedded payload is still served, so the override did not take effect")
	}
}

func TestApplySpecDirRefusesADirectoryWithNoSpecs(t *testing.T) {
	restore := All()
	t.Cleanup(func() { loaded, loadErr = restore, nil })

	if err := ApplySpecDir(t.TempDir()); err == nil {
		t.Fatal("an empty directory must not replace the served contracts")
	}
	if _, ok := For("seedance-2-5"); !ok {
		t.Error("a refused directory must leave the embedded contracts in place")
	}
}

// buildSpecDir writes specs into a temporary directory and projects them.
func buildSpecDir(t *testing.T, files map[string]string) *Document {
	t.Helper()
	doc, err := buildSpecDirResult(t, files)
	require.NoError(t, err)
	return doc
}

func buildSpecDirResult(t *testing.T, files map[string]string) (*Document, error) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	return Build(dir)
}

func operationByID(t *testing.T, contract Contract, operationID string) Operation {
	t.Helper()
	for _, operation := range contract.Operations {
		if operation.ID == operationID {
			return operation
		}
	}
	t.Fatalf("%s has no operation %q", contract.ModelID, operationID)
	return Operation{}
}

func TestEveryBuiltContractCarriesSchemaAndContentVersion(t *testing.T) {
	doc, err := Build(specDir)
	require.NoError(t, err)
	require.Equal(t, SchemaVersion, doc.SchemaVersion)
	require.NotEmpty(t, doc.Models)

	for id, contract := range doc.Models {
		assert.Equal(t, SchemaVersion, contract.SchemaVersion, id)
		assert.Regexp(t, `^[0-9a-f]{16}$`, contract.ContractVersion, id)

		// The version must be reproducible from the contract itself with the
		// field excluded, and no other field may change it accidentally.
		recomputed, err := contractVersion(contract)
		require.NoError(t, err)
		assert.Equal(t, recomputed, contract.ContractVersion, id)
	}
}

func TestContractVersionChangesWhenTheContractChanges(t *testing.T) {
	contract := Contract{
		ModelID:       "probe",
		SchemaVersion: SchemaVersion,
		Family:        "llm",
		Operations:    []Operation{},
	}
	first, err := contractVersion(contract)
	require.NoError(t, err)
	require.NotEmpty(t, first)

	firstAgain, err := contractVersion(contract)
	require.NoError(t, err)
	assert.Equal(t, first, firstAgain, "version must be deterministic")

	contract.ServiceNotes = "changed"
	second, err := contractVersion(contract)
	require.NoError(t, err)
	assert.NotEqual(t, first, second, "a content change must move the contract version")
}

func TestEveryOperationHasIDOutputAndUniqueIDs(t *testing.T) {
	doc, err := Build(specDir)
	require.NoError(t, err)
	for id, contract := range doc.Models {
		require.NotEmpty(t, contract.Operations, "%s carries no operation", id)
		seen := make(map[string]bool, len(contract.Operations))
		for _, operation := range contract.Operations {
			assert.NotEmpty(t, operation.ID, "%s has an operation without an id", id)
			assert.False(t, seen[operation.ID], "%s repeats operation %q", id, operation.ID)
			seen[operation.ID] = true
			assert.NotEmpty(t, operation.Output.Type, "%s/%s has no output type", id, operation.ID)
			assert.NotNil(t, operation.Inputs, "%s/%s inputs must be an array", id, operation.ID)
			assert.NotNil(t, operation.Parameters, "%s/%s parameters must be an array", id, operation.ID)
		}
		require.Len(t, contract.OperationIDs, len(contract.Operations))
		for index, operation := range contract.Operations {
			assert.Equal(t, operation.ID, contract.OperationIDs[index])
		}
	}
}

func TestUnknownsRecordNullFamilyAxesAndOperationGaps(t *testing.T) {
	video := buildSpecDir(t, map[string]string{
		"seedance-2-5.json": `{
			"model_id": "seedance-2-5",
			"family": "video",
			"status": "documented",
			"operations": ["text_to_video", "first_frame"],
			"gateway": {"profile": "apimart_video", "operations": ["text_to_video", "first_frame"]},
			"durations_seconds": {"min": null, "max": null},
			"resolutions": null,
			"aspect_ratios": null,
			"prompt_max_chars": null
		}`,
	})
	contract := video.Models["seedance-2-5"]
	for _, path := range []string{
		"durations_seconds.min",
		"durations_seconds.max",
		"resolutions",
		"aspect_ratios",
		"prompt_max_chars",
		"operations.first_frame.parameters.duration",
	} {
		assert.Contains(t, contract.Unknowns, path)
	}

	image := buildSpecDir(t, map[string]string{
		"probe-image.json": `{
			"model_id": "probe-image",
			"family": "image",
			"status": "documented",
			"operations": ["image_to_image"],
			"reference_images": {"max": null, "min": 0, "formats": ["png"], "max_bytes_each": null},
			"output_sizes": null
		}`,
	})
	assert.Contains(t, image.Models["probe-image"].Unknowns, "reference_images.max")
	assert.Contains(t, image.Models["probe-image"].Unknowns, "reference_images.max_bytes_each")
	assert.Contains(t, image.Models["probe-image"].Unknowns, "output_sizes")
}

func TestApimartVideoProfileExpandsExecutableOperations(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"seedance-2-5.json": `{
			"model_id": "seedance-2-5",
			"family": "video",
			"status": "documented",
			"operations": ["text_to_video", "first_frame", "first_last_frame", "video_multi_ref", "video_edit", "video_extend"],
			"gateway": {
				"profile": "apimart_video",
				"operations": ["text_to_video", "first_frame", "first_last_frame", "video_multi_ref", "video_edit", "video_extend"]
			},
			"durations_seconds": {"min": 4, "max": 30},
			"resolutions": ["480p", "720p", "1080p"],
			"aspect_ratios": ["16:9", "9:16", "adaptive"],
			"reference_images": {"min": 1, "max": 30, "formats": ["image/jpeg", "image/png"], "max_bytes_each": 31457280},
			"reference_videos": {"min": 0, "max": 10, "formats": ["video/mp4"], "max_bytes_each": 209715200},
			"reference_audios": {"min": 0, "max": 10, "formats": ["audio/wav"], "max_bytes_each": 15728640},
			"output_formats": ["mp4", "mov"]
		}`,
	})
	contract := doc.Models["seedance-2-5"]
	require.Equal(t, []string{"text_to_video", "first_frame", "first_last_frame", "video_multi_ref", "video_edit", "video_extend"}, contract.OperationIDs)
	for _, operation := range contract.Operations {
		assert.True(t, operation.Executable, operation.ID)
		assert.Equal(t, "video", operation.Output.Type)
	}

	firstFrame := operationByID(t, contract, "first_frame")
	require.Len(t, firstFrame.Inputs, 2)
	assert.Equal(t, "prompt", firstFrame.Inputs[0].Slot)
	assert.Equal(t, "first_frame", firstFrame.Inputs[1].Slot)
	assert.True(t, firstFrame.Inputs[1].Required)
	require.NotNil(t, firstFrame.Inputs[1].Min)
	require.NotNil(t, firstFrame.Inputs[1].Max)
	assert.Equal(t, 1, *firstFrame.Inputs[1].Min)
	assert.Equal(t, 1, *firstFrame.Inputs[1].Max)
	assert.Equal(t, []string{"image/jpeg", "image/png"}, firstFrame.Inputs[1].AllowedMimes)
	require.NotNil(t, firstFrame.Inputs[1].MaxSizeMb)
	assert.Equal(t, 30.0, *firstFrame.Inputs[1].MaxSizeMb)

	multiRef := operationByID(t, contract, "video_multi_ref")
	require.Len(t, multiRef.Inputs, 4)
	assert.Equal(t, "reference_images", multiRef.Inputs[1].Slot)
	require.NotNil(t, multiRef.Inputs[1].Max)
	assert.Equal(t, 30, *multiRef.Inputs[1].Max)

	edit := operationByID(t, contract, "video_edit")
	var editDuration *Parameter
	var editAspect *Parameter
	for index := range edit.Parameters {
		switch edit.Parameters[index].Name {
		case "duration":
			editDuration = &edit.Parameters[index]
		case "aspect_ratio":
			editAspect = &edit.Parameters[index]
		}
	}
	require.NotNil(t, editDuration)
	require.NotNil(t, editDuration.Minimum)
	require.NotNil(t, editDuration.Maximum)
	assert.Equal(t, -1.0, *editDuration.Minimum)
	assert.Equal(t, -1.0, *editDuration.Maximum)
	assert.Equal(t, -1, editDuration.Default)
	require.NotNil(t, editAspect)
	assert.Equal(t, "adaptive", editAspect.Fixed)
}

func TestFalH3VideoProfileExpandsExecutableOperations(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-fal.json": `{
			"model_id": "probe-fal",
			"family": "video",
			"status": "documented",
			"operations": ["text_to_video", "first_frame", "video_multi_ref"],
			"gateway": {"profile": "fal_h3_video", "operations": ["text_to_video", "first_frame", "video_multi_ref"]},
			"durations_seconds": {"min": 5, "max": 10, "allowed": [5, 10]},
			"resolutions": ["480P", "768P"],
			"aspect_ratios": ["16:9", "9:16"],
			"reference_images": {"min": 0, "max": 9},
			"reference_videos": {"min": 0, "max": 3},
			"reference_audios": {"min": 0, "max": 3}
		}`,
	})
	contract := doc.Models["probe-fal"]
	assert.Equal(t, []string{"text_to_video", "first_frame", "video_multi_ref"}, contract.OperationIDs)
	firstFrame := operationByID(t, contract, "first_frame")
	require.Len(t, firstFrame.Inputs, 2)
	require.NotNil(t, firstFrame.Inputs[1].Min)
	require.NotNil(t, firstFrame.Inputs[1].Max)
	assert.Equal(t, 1, *firstFrame.Inputs[1].Min)
	assert.Equal(t, 1, *firstFrame.Inputs[1].Max)
	multiRef := operationByID(t, contract, "video_multi_ref")
	assert.Len(t, multiRef.Inputs, 4, "prompt plus image, video and audio reference slots")
}

func TestOpenAIVideoProfileExpandsExecutableOperations(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"muse-video.json": `{
			"model_id": "muse-video",
			"family": "video",
			"status": "partial",
			"operations": ["text_to_video", "first_frame", "video_multi_ref"],
			"gateway": {
				"profile": "openai_video",
				"operations": ["text_to_video", "first_frame", "video_multi_ref"],
				"mode_kinds": {"video_multi_ref": "image_reference"}
			},
			"durations_seconds": {"min": 1, "max": 60, "default": 5},
			"aspect_ratios": ["16:9", "9:16", "1:1"],
			"reference_images": {"min": 2, "max": 2},
			"output_formats": ["mp4"]
		}`,
	})
	contract := doc.Models["muse-video"]
	assert.Equal(t, []string{"text_to_video", "first_frame", "video_multi_ref"}, contract.OperationIDs)
	assert.Equal(t, ExecutionStatusLive, contract.ExecutionStatus)
	for _, operation := range contract.Operations {
		assert.True(t, operation.Executable, operation.ID)
		assert.Equal(t, "video", operation.Output.Type)
	}

	firstFrame := operationByID(t, contract, "first_frame")
	require.Len(t, firstFrame.Inputs, 2)
	assert.Equal(t, "first_frame", firstFrame.Inputs[1].Slot)
	assert.True(t, firstFrame.Inputs[1].Required)
	assert.Empty(t, firstFrame.ModeKind)
	twoReferences := operationByID(t, contract, "video_multi_ref")
	require.Len(t, twoReferences.Inputs, 2)
	require.NotNil(t, twoReferences.Inputs[1].Max)
	assert.Equal(t, 2, *twoReferences.Inputs[1].Max)

	shipped, err := Build(specDir)
	require.NoError(t, err)
	for _, modelID := range []string{"muse-image", "muse-video"} {
		shippedContract, ok := shipped.Models[modelID]
		require.True(t, ok, "%s has no shipped contract", modelID)
		assert.Equal(t, ExecutionStatusLive, shippedContract.ExecutionStatus)
	}
	muse := shipped.Models["muse-video"]
	assert.Equal(t, []string{"text_to_video", "first_frame", "video_multi_ref"}, muse.OperationIDs)
	assert.Equal(t, "openai_video", muse.GatewayProtocol)
	assert.Equal(t, "text_to_video", operationByID(t, muse, "text_to_video").ModeKind)
	frame := operationByID(t, muse, "first_frame")
	assert.Equal(t, "first_frame", frame.ModeKind)
	require.Len(t, frame.Inputs, 2)
	assert.Equal(t, 1, *frame.Inputs[1].Min)
	assert.Equal(t, 1, *frame.Inputs[1].Max)
	multi := operationByID(t, muse, "video_multi_ref")
	assert.Equal(t, "multimodal_reference", multi.ModeKind)
	assert.Equal(t, "image_reference", twoReferences.ModeKind)
	assert.Empty(t, twoReferences.InputGroups, "required single-slot image_reference needs no cross-slot inputGroups")
	assert.Equal(t, []InputGroup{{
		Slots:    []string{"reference_images", "reference_videos", "reference_audios"},
		MinTotal: 1,
	}}, multi.InputGroups)
	require.Len(t, multi.Inputs, 4)
	assert.Equal(t, "prompt", multi.Inputs[0].Slot)
	input := multi.Inputs[1]
	assert.Equal(t, "reference_images", input.Slot)
	assert.False(t, input.Required)
	require.NotNil(t, input.Min)
	require.NotNil(t, input.Max)
	assert.Equal(t, 0, *input.Min)
	assert.Equal(t, 10, *input.Max)
	assert.Empty(t, input.FirstItemRole)
	videoInput := multi.Inputs[2]
	assert.Equal(t, "reference_videos", videoInput.Slot)
	assert.False(t, videoInput.Required)
	require.NotNil(t, videoInput.Min)
	require.NotNil(t, videoInput.Max)
	assert.Equal(t, 0, *videoInput.Min)
	assert.Equal(t, 10, *videoInput.Max)
	require.NotNil(t, videoInput.MaxDurationSec)
	assert.EqualValues(t, 120, *videoInput.MaxDurationSec)
	audioInput := multi.Inputs[3]
	assert.Equal(t, "reference_audios", audioInput.Slot)
	assert.False(t, audioInput.Required)
	require.NotNil(t, audioInput.Min)
	require.NotNil(t, audioInput.Max)
	assert.Equal(t, 0, *audioInput.Min)
	assert.Equal(t, 10, *audioInput.Max)

	seedance := shipped.Models["seedance-2-5"]
	assert.Equal(t, "Seedance 2.5", seedance.DisplayName)
	assert.Equal(t, []string{"text_to_video", "first_frame", "first_last_frame", "video_multi_ref"}, seedance.OperationIDs)
	seedanceReferences := operationByID(t, seedance, "video_multi_ref")
	assert.Equal(t, "multimodal_reference", seedanceReferences.ModeKind)
	assert.Equal(t, []InputGroup{{
		Slots:    []string{"reference_images", "reference_videos", "reference_audios"},
		MinTotal: 1,
	}}, seedanceReferences.InputGroups)
	assert.Equal(t, []string{"mp4", "mov"}, seedanceReferences.Output.Formats)
	assert.Contains(t, seedanceReferences.Parameters, Parameter{Name: "output_format", Type: "enum", Enum: []any{"mp4", "mov"}})
	for _, operationID := range []string{"text_to_video", "first_frame", "first_last_frame"} {
		assert.Equal(t, operationID, operationByID(t, seedance, operationID).ModeKind)
	}
	for _, excludedID := range []string{"video_edit", "video_extend"} {
		assert.False(t, slices.ContainsFunc(seedance.Operations, func(op Operation) bool { return op.ID == excludedID }))
	}

	seedanceFlash := shipped.Models["seedance-2-5-flash"]
	assert.Equal(t, "Seedance 2.5 Flash", seedanceFlash.DisplayName)
	for _, operationID := range []string{"text_to_video", "first_frame", "first_last_frame", "video_multi_ref", "video_edit", "video_extend"} {
		assert.True(t, operationByID(t, seedanceFlash, operationID).Executable)
	}
	assert.Equal(t, []InputGroup{{
		Slots:    []string{"reference_images", "reference_videos", "reference_audios"},
		MinTotal: 1,
	}}, operationByID(t, seedanceFlash, "video_multi_ref").InputGroups)

	wan := shipped.Models["wan-3.0"]
	for _, operationID := range []string{"text_to_video", "first_frame", "first_last_frame", "document_to_video", "webpage_to_video"} {
		op := operationByID(t, wan, operationID)
		assert.True(t, op.Executable)
		assert.Equal(t, operationID, op.ModeKind)
	}
	wanRefs := operationByID(t, wan, "video_multi_ref")
	assert.Equal(t, "multimodal_reference", wanRefs.ModeKind)
	assert.Equal(t, []InputGroup{{
		Slots:    []string{"reference_images", "reference_videos", "reference_audios"},
		MinTotal: 1,
	}}, wanRefs.InputGroups)
}

func TestMuseImagePublishesReferenceEditing(t *testing.T) {
	shipped := All()
	contract, ok := shipped.Models["muse-image"]
	require.True(t, ok, "muse-image has no shipped contract")
	assert.Equal(t, []string{"text_to_image", "image_to_image"}, contract.OperationIDs)
	assert.Equal(t, ExecutionStatusLive, contract.ExecutionStatus)

	require.NotNil(t, contract.ReferenceImages)
	require.NotNil(t, contract.ReferenceImages.Min)
	require.NotNil(t, contract.ReferenceImages.Max)
	assert.Equal(t, 0, *contract.ReferenceImages.Min)
	assert.Equal(t, 10, *contract.ReferenceImages.Max)

	generation := operationByID(t, contract, "text_to_image")
	require.Len(t, generation.Inputs, 1)
	assert.Equal(t, "prompt", generation.Inputs[0].Slot)

	editing := operationByID(t, contract, "image_to_image")
	require.Len(t, editing.Inputs, 2)
	reference := editing.Inputs[1]
	assert.Equal(t, "reference_image", reference.Slot)
	assert.Equal(t, "image", reference.Type)
	assert.Equal(t, "reference", reference.Role)
	assert.True(t, reference.Required)
	require.NotNil(t, reference.Min)
	require.NotNil(t, reference.Max)
	require.NotNil(t, reference.MaxSizeMb)
	assert.Equal(t, 1, *reference.Min)
	assert.Equal(t, 10, *reference.Max)
	assert.Equal(t, float64(40), *reference.MaxSizeMb)
}

func TestAutoDLH3VideoProfileExpandsItsOwnWorkflows(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"minimax-h3-video.json": `{
			"model_id": "minimax-h3-video",
			"family": "video",
			"status": "documented",
			"operations": ["text_to_video", "first_last_frame", "video_multi_ref", "digital_human"],
			"gateway": {"profile": "autodl_h3_video", "operations": ["text_to_video", "first_last_frame", "video_multi_ref", "digital_human"]},
			"durations_seconds": {"min": 1, "max": 15},
			"resolutions": ["480p", "736p", "768p", "1088p", "1440p"],
			"aspect_ratios": ["16:9", "9:16", "1:1"],
			"reference_images": {"min": 0, "max": 9},
			"reference_audios": {"min": 0, "max": 3}
		}`,
	})
	contract := doc.Models["minimax-h3-video"]
	assert.Equal(t, []string{"text_to_video", "first_last_frame", "video_multi_ref", "digital_human"}, contract.OperationIDs)

	multiRef := operationByID(t, contract, "video_multi_ref")
	assert.Len(t, multiRef.Inputs, 3, "prompt, reference images and reference audios; this line has no reference videos")
	for _, input := range multiRef.Inputs {
		assert.NotEqual(t, "reference_videos", input.Slot)
	}

	digitalHuman := operationByID(t, contract, "digital_human")
	require.Len(t, digitalHuman.Inputs, 2)
	assert.Equal(t, "reference_image", digitalHuman.Inputs[0].Slot)
	assert.Equal(t, "reference_audio", digitalHuman.Inputs[1].Slot)
	assert.True(t, digitalHuman.Inputs[0].Required)
	assert.True(t, digitalHuman.Inputs[1].Required)
	for _, input := range digitalHuman.Inputs {
		assert.NotEqual(t, "prompt", input.Slot, "the AutoDL lip-sync shape has no prompt slot")
		require.NotNil(t, input.Min)
		require.NotNil(t, input.Max)
		assert.Equal(t, 1, *input.Min)
		assert.Equal(t, 1, *input.Max)
	}

	// The shipped spec must resolve minimax-h3-video to its actual AutoDL
	// supply, not the fal profile that was once recorded by mistake.
	shipped, err := Build(specDir)
	require.NoError(t, err)
	h3 := shipped.Models["minimax-h3-video"]
	assert.Equal(t, []string{"text_to_video", "first_last_frame", "video_multi_ref", "digital_human"}, h3.OperationIDs)
	assert.Equal(t, "text_to_video", operationByID(t, h3, "text_to_video").ModeKind)
	assert.Equal(t, "first_last_frame", operationByID(t, h3, "first_last_frame").ModeKind)
	h3Refs := operationByID(t, h3, "video_multi_ref")
	assert.Equal(t, "multimodal_reference", h3Refs.ModeKind)
	assert.Equal(t, []InputGroup{{
		Slots:    []string{"reference_images", "reference_audios"},
		MinTotal: 1,
	}}, h3Refs.InputGroups)
	assert.Equal(t, "digital_human", operationByID(t, h3, "digital_human").ModeKind)
}

func TestFalH3LipSyncProfileExpandsImageAndAudioOnly(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-lip-sync.json": `{
			"model_id": "probe-lip-sync",
			"family": "video",
			"status": "documented",
			"operations": ["lip_sync"],
			"gateway": {"profile": "fal_h3_lip_sync", "operations": ["lip_sync"]},
			"resolutions": ["480P", "768P", "1080P", "2K"],
			"reference_images": {"min": 1, "max": 1},
			"reference_audios": {"min": 1, "max": 1}
		}`,
	})
	contract := doc.Models["probe-lip-sync"]
	assert.Equal(t, "live", contract.ExecutionStatus)
	operation := operationByID(t, contract, "lip_sync")
	require.Len(t, operation.Inputs, 2, "one portrait image and one audio track")
	assert.Equal(t, "reference_image", operation.Inputs[0].Slot)
	assert.Equal(t, "reference_audio", operation.Inputs[1].Slot)
	assert.True(t, operation.Inputs[0].Required)
	assert.True(t, operation.Inputs[1].Required)
	for _, input := range operation.Inputs {
		assert.NotEqual(t, "prompt", input.Slot, "fal lip-sync does not consume a text prompt")
	}
	for _, parameter := range operation.Parameters {
		assert.NotEqual(t, "duration", parameter.Name, "lip-sync length follows the audio")
	}
}

func TestImplicitFamilyProfilesUseRealOperationIDs(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-image.json": `{
			"model_id": "probe-image",
			"family": "image",
			"status": "documented",
			"operations": ["text_to_image", "image_to_image"],
			"reference_images": {"max": 2, "min": 1, "formats": ["image/png"], "max_bytes_each": 5242880},
			"output_sizes": ["1024x1024"],
			"output_formats": ["png"]
		}`,
		"probe-llm.json": `{
			"model_id": "probe-llm",
			"family": "llm",
			"status": "documented",
			"operations": ["chat_completion", "streaming"],
			"input_modalities": ["text", "image", "pdf"],
			"reference_images": {"formats": ["image/jpeg"]},
			"context_window_tokens": 128000
		}`,
		"probe-data.json": `{
			"model_id": "probe-data",
			"family": "data",
			"status": "documented",
			"operations": ["fetch_post", "search_products"],
			"endpoints": [{"name": "客户入口", "method": "POST", "path": "/v1/chat/completions"}],
			"auth": "bearer"
		}`,
		"probe-asr.json": `{
			"model_id": "probe-asr",
			"family": "audio",
			"status": "documented",
			"operations": ["transcription", "translation"],
			"audio_kind": "asr",
			"input_formats": ["wav", "mp3"],
			"max_input_bytes": 10485760,
			"max_input_seconds": 300,
			"output_formats": ["text"]
		}`,
		"probe-tts.json": `{
			"model_id": "probe-tts",
			"family": "audio",
			"status": "documented",
			"operations": ["text_to_speech", "voice_clone", "emotion_control"],
			"audio_kind": "tts",
			"reference_audios": {"min": 0, "max": 2, "formats": ["wav"]},
			"output_formats": ["wav"]
		}`,
	})

	image := doc.Models["probe-image"]
	assert.Equal(t, []string{"text_to_image", "image_to_image"}, image.OperationIDs)
	textToImage := operationByID(t, image, "text_to_image")
	assert.Len(t, textToImage.Inputs, 1, "text_to_image consumes only the prompt")
	imageToImage := operationByID(t, image, "image_to_image")
	require.Len(t, imageToImage.Inputs, 2)
	assert.Equal(t, "reference_image", imageToImage.Inputs[1].Slot)
	require.NotNil(t, imageToImage.Inputs[1].Min)
	require.NotNil(t, imageToImage.Inputs[1].Max)
	assert.Equal(t, 1, *imageToImage.Inputs[1].Min)
	assert.Equal(t, 2, *imageToImage.Inputs[1].Max)

	llm := doc.Models["probe-llm"]
	assert.Equal(t, []string{"chat"}, llm.OperationIDs)
	chat := llm.Operations[0]
	assert.Equal(t, "text", chat.Output.Type)
	var slots []string
	for _, input := range chat.Inputs {
		slots = append(slots, input.Slot)
	}
	assert.Equal(t, []string{"prompt", "image", "pdf"}, slots)

	data := doc.Models["probe-data"]
	assert.Equal(t, []string{"fetch_post", "search_products"}, data.OperationIDs)
	for _, operation := range data.Operations {
		assert.Equal(t, "text", operation.Output.Type)
	}

	asr := doc.Models["probe-asr"]
	assert.Equal(t, []string{"speech_to_text", "translation"}, asr.OperationIDs)
	for _, operation := range asr.Operations {
		assert.Equal(t, "text", operation.Output.Type)
	}
	require.Len(t, asr.Operations[0].Inputs, 1)
	assert.Equal(t, "audio", asr.Operations[0].Inputs[0].Slot)

	tts := doc.Models["probe-tts"]
	assert.Equal(t, []string{"text_to_speech", "voice_clone", "emotion_control"}, tts.OperationIDs)
	for _, operation := range tts.Operations {
		assert.Equal(t, "audio", operation.Output.Type)
	}
}

func TestVideoWithoutGatewayFallsBackToNonExecutableCanonicalOperations(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-video.json": `{
			"model_id": "probe-video",
			"family": "video",
			"status": "documented",
			"operations": ["text_to_video", "image_to_video", "reference_to_video", "first_last_frame_to_video"],
			"durations_seconds": {"min": 3, "max": 15},
			"resolutions": ["720p"]
		}`,
	})
	contract := doc.Models["probe-video"]
	assert.Equal(t, []string{"text_to_video", "first_frame", "video_multi_ref", "first_last_frame"}, contract.OperationIDs)
	for _, operation := range contract.Operations {
		assert.False(t, operation.Executable, operation.ID)
		assert.Empty(t, operation.Inputs)
		assert.Empty(t, operation.Parameters)
		assert.Equal(t, "video", operation.Output.Type)
	}
	assert.Contains(t, contract.Unknowns, "operations.first_frame.inputs")
}

func TestBuildRejectsUnknownGatewayProfile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{
		"model_id": "seedance-2-5",
		"family": "video",
		"status": "documented",
		"operations": ["text_to_video"],
		"gateway": {"profile": "not_a_profile", "operations": ["text_to_video"]}
	}`), 0o600))
	_, err := Build(dir)
	require.Error(t, err)
	var specErr *SpecError
	require.ErrorAs(t, err, &specErr)
	assert.Equal(t, "bad.json", specErr.File)
	assert.Contains(t, err.Error(), "unknown gateway profile")
}

func TestBuildRejectsInvalidGatewayOperationDeclarations(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown operation",
			body: `{
				"model_id": "seedance-2-5",
				"family": "video",
				"status": "documented",
				"operations": ["text_to_video"],
				"gateway": {"profile": "apimart_video", "operations": ["text_to_video", "no_such_operation"]}
			}`,
			want: "unknown operation",
		},
		{
			name: "operation not allowed for model",
			body: `{
				"model_id": "seedance-2-0",
				"family": "video",
				"status": "documented",
				"operations": ["text_to_video"],
				"gateway": {"profile": "apimart_video", "operations": ["text_to_video", "video_edit"]}
			}`,
			want: "not allowed",
		},
		{
			name: "semantics refer to an undeclared operation",
			body: `{
				"model_id": "muse-video",
				"family": "video",
				"status": "partial",
				"gateway": {
					"profile": "openai_video", "operations": ["text_to_video"],
					"mode_kinds": {"first_frame": "first_frame"}
				}
			}`,
			want: "mode_kinds refers to an undeclared gateway operation",
		},
		{
			name: "reference semantics must match the accepted media types",
			body: `{
				"model_id": "muse-video",
				"family": "video",
				"status": "partial",
				"reference_images": {"min": 2, "max": 10},
				"gateway": {
					"profile": "openai_video", "operations": ["video_multi_ref"],
					"mode_kinds": {"video_multi_ref": "multimodal_reference"}
				}
			}`,
			want: `mode kind "multimodal_reference" is not supported for operation "video_multi_ref"`,
		},
		{
			name: "unknown mode kind",
			body: `{
				"model_id": "muse-video",
				"family": "video",
				"status": "partial",
				"gateway": {
					"profile": "openai_video", "operations": ["text_to_video"],
					"mode_kinds": {"text_to_video": "unknown_mode"}
				}
			}`,
			want: `mode kind "unknown_mode" is not supported for operation "text_to_video"`,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.json"), []byte(testCase.body), 0o600))
			_, err := Build(dir)
			require.Error(t, err)
			var specErr *SpecError
			require.ErrorAs(t, err, &specErr)
			assert.Equal(t, "bad.json", specErr.File)
			assert.Contains(t, err.Error(), testCase.want)
		})
	}
}

func TestBuildRejectsDuplicateGatewayOperations(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.json"), []byte(`{
		"model_id": "seedance-2-5",
		"family": "video",
		"status": "documented",
		"operations": ["text_to_video"],
		"gateway": {"profile": "apimart_video", "operations": ["text_to_video", "text_to_video"]}
	}`), 0o600))
	_, err := Build(dir)
	require.Error(t, err)
	var specErr *SpecError
	require.ErrorAs(t, err, &specErr)
	assert.Equal(t, "bad.json", specErr.File)
	assert.Contains(t, err.Error(), "duplicate")
}

func TestOperationJSONPublishesEmptyArraysNotNull(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-video.json": `{
			"model_id": "probe-video",
			"family": "video",
			"status": "documented",
			"operations": ["text_to_video"],
			"durations_seconds": {"min": 1, "max": 2},
			"resolutions": ["720p"]
		}`,
	})
	body, err := common.Marshal(doc.Models["probe-video"].Operations[0])
	require.NoError(t, err)
	var published map[string]any
	require.NoError(t, common.Unmarshal(body, &published))
	assert.Equal(t, []any{}, published["inputs"])
	assert.Equal(t, []any{}, published["parameters"])
	assert.NotContains(t, published, "modeKind")
}

func TestNewModelsInAnEstablishedFamilyNeedOnlyASpec(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"newcomer-llm.json": `{
			"model_id": "newcomer-llm",
			"family": "llm",
			"status": "documented",
			"operations": ["chat_completion"],
			"input_modalities": ["text"],
			"context_window_tokens": 64000
		}`,
		"newcomer-image.json": `{
			"model_id": "newcomer-image",
			"family": "image",
			"status": "documented",
			"operations": ["text_to_image"],
			"reference_images": {"max": 1, "min": 0, "formats": ["png"], "max_bytes_each": 5242880},
			"output_sizes": ["1024x1024"]
		}`,
	})
	llm, ok := doc.Models["newcomer-llm"]
	require.True(t, ok)
	assert.Equal(t, []string{"chat"}, llm.OperationIDs)
	assert.NotEmpty(t, llm.ContractVersion)

	image, ok := doc.Models["newcomer-image"]
	require.True(t, ok)
	assert.Equal(t, []string{"text_to_image"}, image.OperationIDs)
	assert.NotEmpty(t, image.ContractVersion)
}

func TestToolFieldsSurviveProjectionUnderTheirPublishedTypes(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-llm.json": `{
			"model_id": "probe-llm",
			"family": "llm",
			"status": "documented",
			"operations": ["chat_completion"],
			"input_modalities": ["text"],
			"context_window_tokens": 128000,
			"tool_calling": true,
			"streaming": false,
			"prompt_caching": true
		}`,
		"probe-audio.json": `{
			"model_id": "probe-audio",
			"family": "audio",
			"status": "documented",
			"operations": ["text_to_speech"],
			"audio_kind": "tts",
			"input_formats": ["wav", "mp3"],
			"max_input_bytes": 10485760,
			"max_input_seconds": 30,
			"max_output_seconds": 120,
			"voices": 3,
			"languages": ["English", "Chinese"],
			"output_formats": ["wav"]
		}`,
		"probe-data.json": `{
			"model_id": "probe-data",
			"family": "data",
			"status": "documented",
			"operations": ["fetch_post"],
			"endpoints": [{"name": "客户入口", "method": "POST", "path": "/v1/chat/completions"}],
			"auth": "bearer",
			"rate_limit": null,
			"pagination": "cursor",
			"response_fields": ["id", "url"]
		}`,
	})

	llm := doc.Models["probe-llm"]
	require.NotNil(t, llm.ToolCalling)
	require.NotNil(t, llm.Streaming)
	assert.True(t, *llm.ToolCalling)
	assert.False(t, *llm.Streaming, "a declared false must survive as a pointer, not be omitted")
	require.NotNil(t, llm.PromptCaching)
	assert.True(t, *llm.PromptCaching)

	audio := doc.Models["probe-audio"]
	assert.Equal(t, "tts", audio.AudioKind)
	assert.Equal(t, []string{"wav", "mp3"}, audio.InputFormats)
	require.NotNil(t, audio.MaxInputBytes)
	assert.EqualValues(t, 10485760, *audio.MaxInputBytes)
	require.NotNil(t, audio.MaxInputSeconds)
	assert.Equal(t, 30, *audio.MaxInputSeconds)
	require.NotNil(t, audio.MaxOutputSeconds)
	assert.Equal(t, 120, *audio.MaxOutputSeconds)
	require.NotNil(t, audio.Voices)
	assert.Equal(t, 3, *audio.Voices)
	assert.Equal(t, []string{"English", "Chinese"}, audio.Languages)

	data := doc.Models["probe-data"]
	require.Len(t, data.Endpoints, 1)
	assert.Equal(t, "POST", data.Endpoints[0].Method)
	assert.Equal(t, "bearer", data.Auth)
	assert.Equal(t, "cursor", data.Pagination)
	assert.Equal(t, []string{"id", "url"}, data.ResponseFields)
}

func TestNonNumericVoicesAndNonStringLanguagesStayUnpublished(t *testing.T) {
	doc := buildSpecDir(t, map[string]string{
		"probe-audio.json": `{
			"model_id": "probe-audio",
			"family": "audio",
			"status": "documented",
			"operations": ["text_to_speech"],
			"audio_kind": "tts",
			"voices": "支持男女声智能匹配",
			"languages": "提示词支持中、英等多语言描述",
			"output_formats": ["wav"]
		}`,
	})
	contract := doc.Models["probe-audio"]
	assert.Nil(t, contract.Voices, "a prose voice description is not a numeric voice count")
	assert.Nil(t, contract.Languages, "a prose language description is not a string array")
}

func TestShippedPayloadStaysUnderSizeBudget(t *testing.T) {
	info, err := os.Stat("contracts.json")
	require.NoError(t, err)
	const budget = 1536 * 1024 // 1.5 MiB
	assert.LessOrEqual(t, info.Size(), int64(budget), "contracts.json must stay at or below 1.5 MB")
}

func TestVersionReturnsAnAlreadyComputedDocumentVersion(t *testing.T) {
	doc := &Document{
		SchemaVersion: SchemaVersion,
		Version:       "0123456789abcdef",
		Models: map[string]Contract{
			"unrelated": {ModelID: "unrelated", SchemaVersion: SchemaVersion},
		},
	}
	assert.Equal(t, "0123456789abcdef", Version(doc), "the fast path must not re-hash a loaded document")

	fresh := &Document{SchemaVersion: SchemaVersion, Models: doc.Models}
	assert.NotEmpty(t, Version(fresh))
}

func TestEveryContractPublishesExecutionStatus(t *testing.T) {
	doc, err := Build(specDir)
	require.NoError(t, err)
	valid := map[string]bool{"live": true, "stub": true, "unavailable": true}
	for id, contract := range doc.Models {
		require.True(t, valid[contract.ExecutionStatus], "%s has invalid execution_status %q", id, contract.ExecutionStatus)
		hasExecutable := false
		for _, operation := range contract.Operations {
			if operation.Executable {
				hasExecutable = true
				break
			}
		}
		if contract.ExecutionStatus == "live" {
			assert.True(t, hasExecutable, "%s is live without an executable operation", id)
		} else {
			assert.NotEmpty(t, contract.ExecutionReason, "%s is non-live without an execution reason", id)
		}
	}
}

func TestContractIsLiveExecutable(t *testing.T) {
	tests := []struct {
		name     string
		contract Contract
		want     bool
	}{
		{"live with executable operation", Contract{ExecutionStatus: ExecutionStatusLive, Operations: []Operation{{Executable: true}}}, true},
		{"live without executable operation", Contract{ExecutionStatus: ExecutionStatusLive, Operations: []Operation{{Executable: false}}}, false},
		{"stub with executable operation", Contract{ExecutionStatus: "stub", Operations: []Operation{{Executable: true}}}, false},
		{"no execution status", Contract{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.contract.IsLiveExecutable())
		})
	}
}

func TestAudioSpecsRespectExplicitNonLiveExecutionStatus(t *testing.T) {
	for _, status := range []string{"stub", "unavailable"} {
		t.Run(status, func(t *testing.T) {
			contract, err := projectContract(specFile{
				ModelID: "native-asr", Family: "audio", AudioKind: "asr", Operations: []string{"speech_to_text"},
				Execution: &ExecutionSpec{Status: status, Reason: "No verified route"},
			})
			require.NoError(t, err)
			assert.Equal(t, status, contract.ExecutionStatus)
			assert.False(t, contract.IsLiveExecutable())
			assert.Equal(t, []string{"speech_to_text"}, contract.OperationIDs)
			require.Len(t, contract.Operations, 1)
			assert.False(t, contract.Operations[0].Executable)
			assert.Empty(t, contract.Endpoints)
		})
	}
}

func TestExecutionStatusContradictionsAreRefused(t *testing.T) {
	t.Run("live without executable operation", func(t *testing.T) {
		_, err := buildSpecDirResult(t, map[string]string{
			"probe-video.json": `{
				"model_id": "probe-video",
				"family": "video",
				"status": "documented",
				"operations": ["text_to_video"],
				"execution": {"status": "live"}
			}`,
		})
		require.ErrorContains(t, err, "execution.status=live requires at least one executable operation")
	})

	t.Run("stub with executable operation", func(t *testing.T) {
		_, err := buildSpecDirResult(t, map[string]string{
			"probe-video.json": `{
				"model_id": "probe-video",
				"family": "video",
				"status": "documented",
				"operations": ["text_to_video"],
				"gateway": {"profile": "fal_h3_video", "operations": ["text_to_video"]},
				"execution": {"status": "stub", "reason": "not deployed"}
			}`,
		})
		require.ErrorContains(t, err, "execution.status=stub contradicts executable operations")
	})
}

func TestProjectDefaultsAggregatesRecommendationsAndRejectsConflicts(t *testing.T) {
	defaults, err := projectDefaults([]specFile{
		{ModelID: "gemini-3.8-flash", Family: "llm", DefaultFor: []string{"chat", "vision_chat"}},
		{ModelID: "gpt-image-2.5", Family: "image", DefaultFor: []string{"text_to_image"}},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"chat":          "gemini-3.8-flash",
		"vision_chat":   "gemini-3.8-flash",
		"text_to_image": "gpt-image-2.5",
	}, defaults)

	_, err = projectDefaults([]specFile{
		{ModelID: "a", Family: "llm", DefaultFor: []string{"chat"}},
		{ModelID: "b", Family: "llm", DefaultFor: []string{"chat"}},
	})
	require.ErrorContains(t, err, "claimed by both")

	_, err = projectDefaults([]specFile{
		{ModelID: "a", Family: "llm", DefaultFor: []string{"unknown"}},
	})
	require.ErrorContains(t, err, "unknown default_for")

	_, err = projectDefaults([]specFile{
		{ModelID: "a", Family: "image", DefaultFor: []string{"chat"}},
	})
	require.ErrorContains(t, err, "requires family")
}

func TestReasoningEffortsProjectAndValidate(t *testing.T) {
	contract, err := projectContract(specFile{
		ModelID:                "probe-llm",
		Family:                 "llm",
		Status:                 "documented",
		Operations:             []string{"chat"},
		ReasoningEfforts:       map[string]string{"low": "low", "high": "high"},
		DefaultReasoningEffort: "high",
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"low": "low", "high": "high"}, contract.ReasoningEfforts)
	assert.Equal(t, "high", contract.DefaultReasoningEffort)

	_, err = projectContract(specFile{
		ModelID:                "probe-llm",
		Family:                 "llm",
		Status:                 "documented",
		Operations:             []string{"chat"},
		ReasoningEfforts:       map[string]string{"low": "low"},
		DefaultReasoningEffort: "high",
	})
	require.ErrorContains(t, err, "not a key in reasoning_efforts")

	_, err = projectContract(specFile{
		ModelID:                "probe-llm",
		Family:                 "llm",
		Status:                 "documented",
		Operations:             []string{"chat"},
		DefaultReasoningEffort: "high",
	})
	require.ErrorContains(t, err, "not a key in reasoning_efforts")
}

func TestShippedDefaultsReferenceShippedContracts(t *testing.T) {
	doc, err := Build(specDir)
	require.NoError(t, err)
	require.NotEmpty(t, doc.Defaults)
	for operation, modelID := range doc.Defaults {
		_, ok := doc.Models[modelID]
		assert.True(t, ok, "default_for %s references unknown model %s", operation, modelID)
	}
	shipped := All()
	assert.Equal(t, doc.Defaults, shipped.Defaults, "shipped defaults must match the governance specs")
}

func TestVersionIncludesDefaults(t *testing.T) {
	first := &Document{
		SchemaVersion: "2.0",
		Models:        map[string]Contract{},
		Defaults:      map[string]string{"chat": "a"},
	}
	second := &Document{
		SchemaVersion: "2.0",
		Models:        map[string]Contract{},
		Defaults:      map[string]string{"chat": "b"},
	}
	require.NotEqual(t, Version(first), Version(second))
}

func TestGPTImage26ContractAnd25Delisting(t *testing.T) {
	shipped := All()

	contract26, ok := For("gpt-image-2.6")
	require.True(t, ok, "gpt-image-2.6 contract must be published")
	assert.Equal(t, ExecutionStatusLive, contract26.ExecutionStatus)
	assert.True(t, contract26.IsLiveExecutable())
	assert.Equal(t, lineRestrictedBasis, contract26.Basis)
	assert.Equal(t, "openai", contract26.BrandID)
	assert.Equal(t, "OpenAI", contract26.BrandName)
	assert.Equal(t, []string{"text_to_image", "image_to_image"}, contract26.OperationIDs)
	assert.Equal(t, []string{"png", "jpeg", "webp"}, contract26.OutputFormats)
	assert.Equal(t, []string{"1K", "2K", "4K"}, contract26.OutputSizes)
	require.NotNil(t, contract26.PromptMaxChars)
	assert.Equal(t, 32000, *contract26.PromptMaxChars)
	require.NotNil(t, contract26.ReferenceImages)
	require.NotNil(t, contract26.ReferenceImages.Min)
	require.NotNil(t, contract26.ReferenceImages.Max)
	require.NotNil(t, contract26.ReferenceImages.MaxBytesEach)
	assert.Equal(t, 0, *contract26.ReferenceImages.Min)
	assert.Equal(t, 16, *contract26.ReferenceImages.Max)
	assert.Equal(t, []string{"jpeg", "png", "webp"}, contract26.ReferenceImages.Formats)
	assert.EqualValues(t, 20*1024*1024, *contract26.ReferenceImages.MaxBytesEach)

	expectedParamNames := []string{"version", "resolution", "aspect_ratio", "quality", "complexity", "output_format", "n"}
	for _, op := range contract26.Operations {
		assert.True(t, op.Executable, op.ID)
		var names []string
		for _, p := range op.Parameters {
			names = append(names, p.Name)
		}
		assert.Equal(t, expectedParamNames, names, op.ID)
		assert.NotContains(t, names, "background", op.ID)
		assert.NotContains(t, names, "seed", op.ID)
		if op.ID == "image_to_image" {
			require.Len(t, op.Inputs, 2)
			ref := op.Inputs[1]
			assert.Equal(t, "reference_image", ref.Slot)
			require.NotNil(t, ref.Max)
			assert.Equal(t, 16, *ref.Max)
			require.NotNil(t, ref.MaxSizeMb)
			assert.Equal(t, float64(20), *ref.MaxSizeMb)
		}
	}

	assert.Equal(t, "gpt-image-2.6", shipped.Defaults["text_to_image"])

	for _, delistedID := range []string{"gpt-image-2.5", "gpt-image-2.5-flare"} {
		delisted, ok := For(delistedID)
		require.True(t, ok, delistedID)
		assert.Equal(t, "unavailable", delisted.ExecutionStatus)
		assert.False(t, delisted.IsLiveExecutable())
		assert.NotEmpty(t, delisted.ExecutionReason)
		for _, op := range delisted.Operations {
			assert.False(t, op.Executable, "%s.%s must not be executable", delistedID, op.ID)
		}
	}

	sunburst, ok := For("gpt-image-2.5-sunburst")
	require.True(t, ok)
	assert.Equal(t, ExecutionStatusLive, sunburst.ExecutionStatus)
	assert.True(t, sunburst.IsLiveExecutable())
}

func TestGemini4ArgonLimitsAndJevJudgmentContracts(t *testing.T) {
	argon, ok := For("gemini-4-argon")
	require.True(t, ok, "gemini-4-argon contract must be published")
	require.NotNil(t, argon.ContextWindowTokens)
	require.NotNil(t, argon.MaxOutputTokens)
	assert.Equal(t, 1048576, *argon.ContextWindowTokens)
	assert.Equal(t, 65536, *argon.MaxOutputTokens)
	assert.NotContains(t, argon.Unknowns, "context_window_tokens")
	assert.NotContains(t, argon.Unknowns, "max_output_tokens")

	carbon, ok := For("gemini-4-carbon")
	require.True(t, ok)
	assert.Equal(t, []string{"chat"}, carbon.OperationIDs)

	for _, id := range []string{"jev", "jev-1.13.0", "jev-1.14.0", "jev-1.16.0", "jev-latest", "jev-preview"} {
		contract, ok := For(id)
		require.True(t, ok, id)
		assert.Equal(t, []string{"judgment"}, contract.OperationIDs, id)
		require.Len(t, contract.Operations, 1, id)
		assert.Equal(t, "judgment", contract.Operations[0].ID, id)
	}
}

func TestHappyWanContractPublishesSevenOperationsWithoutStaticPrice(t *testing.T) {
	contract, ok := For("happywan")
	require.True(t, ok, "happywan contract must be published")
	assert.Equal(t, ExecutionStatusLive, contract.ExecutionStatus)
	assert.True(t, contract.IsLiveExecutable())
	assert.Equal(t, "HappyWan", contract.DisplayName)
	assert.Equal(t, "alibaba", contract.BrandID)
	assert.Equal(t, "Alibaba", contract.BrandName)
	assert.Empty(t, contract.Basis)
	assert.Empty(t, contract.GatewayProtocol)
	assert.Equal(t, []string{"480P", "720P", "1080P"}, contract.Resolutions)
	assert.Equal(t, []string{"adaptive", "21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}, contract.AspectRatios)
	require.NotNil(t, contract.AudioSupported)
	assert.True(t, *contract.AudioSupported)
	require.NotNil(t, contract.PromptMaxChars)
	assert.Equal(t, 20000, *contract.PromptMaxChars)
	require.NotNil(t, contract.DurationsSeconds)
	require.NotNil(t, contract.DurationsSeconds.Min)
	require.NotNil(t, contract.DurationsSeconds.Max)
	assert.Nil(t, contract.DurationsSeconds.Default)
	assert.Equal(t, 2.0, *contract.DurationsSeconds.Min)
	assert.Equal(t, 45.0, *contract.DurationsSeconds.Max)

	require.NotNil(t, contract.ReferenceImages)
	assert.Equal(t, 0, *contract.ReferenceImages.Min)
	assert.Equal(t, 50, *contract.ReferenceImages.Max)
	assert.EqualValues(t, 30*1024*1024, *contract.ReferenceImages.MaxBytesEach)
	assert.Len(t, contract.ReferenceImages.Formats, 8)
	require.NotNil(t, contract.ReferenceVideos)
	assert.Equal(t, 10, *contract.ReferenceVideos.Max)
	assert.EqualValues(t, 200*1024*1024, *contract.ReferenceVideos.MaxBytesEach)
	require.NotNil(t, contract.ReferenceAudios)
	assert.Equal(t, 10, *contract.ReferenceAudios.Max)
	assert.EqualValues(t, 15*1024*1024, *contract.ReferenceAudios.MaxBytesEach)

	require.NotNil(t, contract.Billing)
	assert.Equal(t, "per_second", contract.Billing.Unit)
	assert.Nil(t, contract.Billing.UnitPriceUSD, "tiered resolution prices must stay off static contract fields")

	wantOps := []string{"text_to_video", "first_frame", "end_frame", "first_last_frame", "video_multi_ref", "video_edit", "video_extend"}
	assert.Equal(t, wantOps, contract.OperationIDs)
	require.Len(t, contract.Operations, len(wantOps))
	for _, op := range contract.Operations {
		assert.True(t, op.Executable, op.ID)
		params := make(map[string]Parameter, len(op.Parameters))
		for _, p := range op.Parameters {
			params[p.Name] = p
		}
		assert.Equal(t, "1080P", params["resolution"].Default, op.ID)
		assert.Equal(t, true, params["generate_audio"].Default, op.ID)
		switch op.ID {
		case "text_to_video", "end_frame", "video_multi_ref":
			assert.Equal(t, "adaptive", params["aspect_ratio"].Default, op.ID)
			assert.Nil(t, params["aspect_ratio"].Fixed, op.ID)
		case "first_frame", "first_last_frame", "video_edit", "video_extend":
			assert.Equal(t, "adaptive", params["aspect_ratio"].Fixed, op.ID)
		}
		if op.ID == "video_edit" {
			assert.EqualValues(t, -1, params["duration"].Fixed)
		} else {
			assert.Nil(t, params["duration"].Default, op.ID)
		}
		if op.ID == "video_multi_ref" {
			assert.Equal(t, "multimodal_reference", op.ModeKind)
		}
	}
	assert.Equal(t, []Endpoint{
		{Name: "video_generations", Method: "POST", Path: "/v1/video/generations"},
		{Name: "video_generations_get", Method: "GET", Path: "/v1/video/generations/{task_id}"},
		{Name: "videos_create", Method: "POST", Path: "/v1/videos"},
		{Name: "videos_retrieve", Method: "GET", Path: "/v1/videos/{task_id}"},
		{Name: "videos_content", Method: "GET", Path: "/v1/videos/{task_id}/content"},
	}, contract.Endpoints)

	taskContract, ok := For("happywan-task")
	require.True(t, ok, "happywan-task contract must be published")
	assert.Equal(t, ExecutionStatusLive, taskContract.ExecutionStatus)
	assert.True(t, taskContract.IsLiveExecutable())
	assert.Equal(t, "HappyWan Task", taskContract.DisplayName)
	assert.Equal(t, "alibaba", taskContract.BrandID)
	assert.Equal(t, "Alibaba", taskContract.BrandName)
	assert.Equal(t, lineRestrictedBasis, taskContract.Basis)
	assert.NotEmpty(t, taskContract.ServiceNotes)
	assert.Equal(t, VideoProtocolOpenAI, taskContract.GatewayProtocol)
	assert.Equal(t, []string{"text_to_video", "first_frame", "first_last_frame", "video_multi_ref"}, taskContract.OperationIDs)
	assert.Nil(t, taskContract.AudioSupported)
	for _, op := range taskContract.Operations {
		for _, param := range op.Parameters {
			assert.NotEqual(t, "generate_audio", param.Name, "happywan-task op %s must not expose generate_audio", op.ID)
		}
	}
	assert.Nil(t, taskContract.ReferenceVideos)
	require.NotNil(t, taskContract.ReferenceImages)
	assert.Equal(t, 50, *taskContract.ReferenceImages.Max)
	require.NotNil(t, taskContract.ReferenceAudios)
	assert.Equal(t, 10, *taskContract.ReferenceAudios.Max)
	require.NotNil(t, taskContract.DurationsSeconds)
	assert.Equal(t, 4.0, *taskContract.DurationsSeconds.Min)
	assert.Equal(t, 45.0, *taskContract.DurationsSeconds.Max)
	require.NotNil(t, taskContract.Billing)
	assert.Equal(t, "per_request", taskContract.Billing.Unit)
	assert.Equal(t, []Endpoint{
		{Name: "videos_create", Method: "POST", Path: "/v1/videos"},
		{Name: "videos_retrieve", Method: "GET", Path: "/v1/videos/{task_id}"},
		{Name: "videos_content", Method: "GET", Path: "/v1/videos/{task_id}/content"},
	}, taskContract.Endpoints)
}

func TestNanoBanana3ContractPublishesThreeExecutableOperations(t *testing.T) {
	c, ok := For("nano-banana-3")
	require.True(t, ok, "nano-banana-3 contract must be published")
	assert.Equal(t, ExecutionStatusLive, c.ExecutionStatus)
	assert.Equal(t, "Nano Banana 3", c.DisplayName)
	assert.Equal(t, "google", c.BrandID)
	assert.Equal(t, lineRestrictedBasis, c.Basis)
	assert.Equal(t, []string{"text_to_image", "image_to_image", "image_upscale"}, c.OperationIDs)
	require.Len(t, c.Operations, 3)

	for _, op := range c.Operations {
		assert.True(t, op.Executable, op.ID)
		params := make(map[string]Parameter, len(op.Parameters))
		for _, p := range op.Parameters {
			params[p.Name] = p
		}
		if op.ID == "image_upscale" {
			require.Len(t, op.Inputs, 1)
			assert.Equal(t, "reference_image", op.Inputs[0].Slot)
			assert.True(t, op.Inputs[0].Required)
			assert.Equal(t, []any{"2K", "4K", "8K"}, params["resolution"].Enum)
			assert.Equal(t, "2K", params["resolution"].Default)
			assert.Equal(t, []string{"2K", "4K", "8K"}, op.Output.Sizes)
			assert.NotContains(t, params, "thinking_level")
			assert.NotContains(t, params, "background")
		} else {
			assert.Equal(t, []any{"1K", "2K", "4K", "8K"}, params["resolution"].Enum)
			assert.Equal(t, "1K", params["resolution"].Default)
			assert.Equal(t, []string{"1K", "2K", "4K", "8K"}, op.Output.Sizes)
			assert.Contains(t, params, "thinking_level")
			assert.Contains(t, params, "background")
			assert.EqualValues(t, 1, params["n"].Fixed)
		}
	}
}

func TestMJV82ContractPublishesTextToImageOnly(t *testing.T) {
	c, ok := For("mj-v8-2")
	require.True(t, ok, "mj-v8-2 contract must be published")
	assert.Equal(t, ExecutionStatusLive, c.ExecutionStatus)
	assert.Equal(t, "Midjourney 8.2", c.DisplayName)
	assert.Equal(t, "midjourney", c.BrandID)
	assert.Equal(t, lineRestrictedBasis, c.Basis)
	assert.Equal(t, []string{"text_to_image"}, c.OperationIDs)
	require.Len(t, c.Operations, 1)

	op := c.Operations[0]
	assert.True(t, op.Executable)
	params := make(map[string]Parameter, len(op.Parameters))
	for _, p := range op.Parameters {
		params[p.Name] = p
	}
	assert.EqualValues(t, 1, params["n"].Fixed)
	assert.Equal(t, []any{"1:1", "16:9", "9:16", "4:3", "3:4", "21:9"}, params["aspect_ratio"].Enum)
	assert.Equal(t, "1:1", params["aspect_ratio"].Default)
	assert.Equal(t, []any{"1080p"}, params["resolution"].Enum)
	assert.Equal(t, "1080p", params["resolution"].Fixed)
}

func TestCatalogContractGapsFixedAcrossModels(t *testing.T) {
	for _, id := range []string{"nano-banana-2-1", "seedream-5-5", "mj-v8-2"} {
		c, ok := For(id)
		require.True(t, ok, id)
		assert.NotContains(t, c.Unknowns, "reference_images.max_bytes_each", id)
	}

	nb21, ok := For("nano-banana-2-1")
	require.True(t, ok)
	for _, op := range nb21.Operations {
		for _, p := range op.Parameters {
			assert.NotEqual(t, "quality", p.Name)
			assert.NotEqual(t, "background", p.Name)
		}
	}

	for _, id := range []string{"gpt-image-2.6", "nano-banana-2-lite", "muse-image"} {
		c, ok := For(id)
		require.True(t, ok, id)
		edit := operationByID(t, c, "image_to_image")
		var found bool
		for _, in := range edit.Inputs {
			if in.Slot == "reference_image" {
				found = true
				assert.True(t, in.Required, id)
				require.NotNil(t, in.Min, id)
				assert.GreaterOrEqual(t, *in.Min, 1, id)
			}
		}
		assert.True(t, found, id)
	}

	tts, ok := For("indextts-2")
	require.True(t, ok)
	require.NotEmpty(t, tts.Operations)
	for _, op := range tts.Operations {
		var foundAudio bool
		for _, in := range op.Inputs {
			if in.Slot == "reference_audio" {
				foundAudio = true
				assert.True(t, in.Required, op.ID)
				require.NotNil(t, in.Min, op.ID)
				assert.Equal(t, 1, *in.Min, op.ID)
			}
		}
		assert.True(t, foundAudio, op.ID)
	}
	require.Len(t, tts.Endpoints, 1)
	assert.Equal(t, "/v1/audio/speech", tts.Endpoints[0].Path)

	for _, id := range []string{"magi-2", "seedance-2-0"} {
		c, ok := For(id)
		require.True(t, ok, id)
		assert.Equal(t, VideoProtocolGenerations, c.GatewayProtocol, id)
		assert.False(t, c.RequiresVideoCapabilities, id)
	}

	for id, c := range All().Models {
		if !c.IsLiveExecutable() || c.Family == "data" {
			continue
		}
		assert.NotEmpty(t, c.Endpoints, "live non-data model %s must publish endpoints", id)
	}

	upscale, ok := For("volc-image-upscale")
	require.True(t, ok)
	require.Len(t, upscale.Endpoints, 1)
	assert.Equal(t, "/v1/images/edits", upscale.Endpoints[0].Path)

	for _, id := range []string{"suno", "suno-sounds"} {
		c, ok := For(id)
		require.True(t, ok, id)
		assert.Equal(t, []Endpoint{
			{Name: "video_generations", Method: "POST", Path: "/v1/video/generations"},
			{Name: "video_generations_get", Method: "GET", Path: "/v1/video/generations/{task_id}"},
		}, c.Endpoints, id)
	}

	pollEndpoint := Endpoint{Name: "images_generations_get", Method: "GET", Path: "/v1/images/generations/{task_id}"}
	for _, id := range []string{"mj-v8-2", "seedream-5-5", "nano-banana-2-1", "gpt-image-2.6", "nano-banana-2-lite", "nano-banana-3"} {
		c, ok := For(id)
		require.True(t, ok, id)
		require.NotEmpty(t, c.Endpoints, id)
		assert.Equal(t, "/v1/images/generations", c.Endpoints[0].Path, id)
		assert.Equal(t, "POST", c.Endpoints[0].Method, id)
		assert.Contains(t, c.Endpoints, pollEndpoint, id)
	}

	for _, id := range []string{"muse-image", "volc-image-upscale", "mj-v7", "mj-v8-1"} {
		c, ok := For(id)
		require.True(t, ok, id)
		assert.NotContains(t, c.Endpoints, pollEndpoint, id)
	}
}

func TestVolcMediaKitProfileProjectsOpenAIVideoUpscale(t *testing.T) {
	dir := t.TempDir()
	specJSON := `{
  "model_id": "volc-video-upscale-test",
  "display_name": "Volc Video Upscale Test",
  "family": "video",
  "vendor": "Volcengine",
  "operations": ["video_upscale"],
  "gateway": {
    "profile": "volc_mediakit_video",
    "operations": ["video_upscale"]
  },
  "reference_videos": {
    "min": 1,
    "max": 1,
    "formats": ["mp4", "mov"],
    "max_bytes_each": 209715200,
    "max_seconds_each": 600
  },
  "output_formats": ["mp4"],
  "parameters": [
    {
      "name": "resolution",
      "type": "enum",
      "enum": ["720p", "1080p", "2k", "4k"],
      "default": "720p",
      "applies_to": ["video_upscale"]
    },
    {
      "name": "fps",
      "type": "number",
      "minimum": 15,
      "maximum": 120,
      "applies_to": ["video_upscale"]
    }
  ]
}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "volc-video-upscale-test.json"), []byte(specJSON), 0o600))
	doc, err := Build(dir)
	require.NoError(t, err)
	contract, ok := doc.Models["volc-video-upscale-test"]
	require.True(t, ok)
	assert.Equal(t, VideoProtocolOpenAI, contract.GatewayProtocol)
	assert.Equal(t, []Endpoint{
		{Name: "videos_create", Method: "POST", Path: "/v1/videos"},
		{Name: "videos_retrieve", Method: "GET", Path: "/v1/videos/{task_id}"},
		{Name: "videos_content", Method: "GET", Path: "/v1/videos/{task_id}/content"},
	}, contract.Endpoints)

	op := operationByID(t, contract, "video_upscale")
	assert.True(t, op.Executable)
	require.Len(t, op.Inputs, 1)
	assert.Equal(t, "source_videos", op.Inputs[0].Slot)
	assert.Equal(t, "video", op.Inputs[0].Type)
	assert.True(t, op.Inputs[0].Required)
	require.NotNil(t, op.Inputs[0].Max)
	assert.Equal(t, 1, *op.Inputs[0].Max)
	assert.Equal(t, []string{"mp4"}, op.Output.Formats)
	paramNames := make([]string, 0, len(op.Parameters))
	for _, p := range op.Parameters {
		paramNames = append(paramNames, p.Name)
	}
	assert.Equal(t, []string{"resolution", "fps"}, paramNames)
}

func TestImagePlatformParametersDoNotInjectBackground(t *testing.T) {
	dir := t.TempDir()
	specJSON := `{
  "model_id": "synthetic-image-test",
  "display_name": "Synthetic Image Test",
  "family": "image",
  "vendor": "Google",
  "operations": ["text_to_image", "image_to_image"],
  "reference_images": {
    "min": 0,
    "max": 2,
    "formats": ["image/png"]
  }
}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "synthetic-image-test.json"), []byte(specJSON), 0o600))
	doc, err := Build(dir)
	require.NoError(t, err)
	synthetic, ok := doc.Models["synthetic-image-test"]
	require.True(t, ok)
	require.Len(t, synthetic.Operations, 2)
	for _, op := range synthetic.Operations {
		names := make([]string, 0, len(op.Parameters))
		for _, p := range op.Parameters {
			names = append(names, p.Name)
		}
		assert.Equal(t, []string{"seed", "n", "quality"}, names, op.ID)
		assert.NotContains(t, names, "background", op.ID)
	}

	legacyModels := []string{
		"nano-banana-2-lite",
		"volc-image-upscale",
		"gpt-image-2.5-sunburst",
		"gemini-3.1-flash-image",
		"mj-v7",
		"mj-v8-1",
		"nano-banana-2",
		"nano-banana-pro",
		"qwen-image-3-0",
		"seedream-5-0-pro",
	}
	shipped := All().Models
	for _, id := range legacyModels {
		contract, ok := shipped[id]
		require.True(t, ok, id)
		for _, op := range contract.Operations {
			for _, p := range op.Parameters {
				assert.NotEqual(t, "background", p.Name, "%s.%s must not inherit background", id, op.ID)
			}
		}
	}

	var withBackground []string
	for id, contract := range shipped {
		if contract.Family != "image" {
			continue
		}
		for _, op := range contract.Operations {
			if slices.ContainsFunc(op.Parameters, func(p Parameter) bool { return p.Name == "background" }) {
				withBackground = append(withBackground, id+"."+op.ID)
			}
		}
	}
	slices.Sort(withBackground)
	assert.Equal(t, []string{"nano-banana-3.image_to_image", "nano-banana-3.text_to_image"}, withBackground)
}

func TestVolcImageUpscalePublishesImageUpscaleOperation(t *testing.T) {
	c, ok := For("volc-image-upscale")
	require.True(t, ok, "volc-image-upscale contract must be published")
	assert.Equal(t, ExecutionStatusLive, c.ExecutionStatus)
	assert.Equal(t, lineRestrictedBasis, c.Basis)
	assert.Equal(t, []string{"image_upscale"}, c.OperationIDs)
	assert.Equal(t, []Endpoint{
		{Name: "images_edits", Method: "POST", Path: "/v1/images/edits"},
	}, c.Endpoints)

	require.Len(t, c.Operations, 1)
	op := c.Operations[0]
	assert.Equal(t, "image_upscale", op.ID)
	assert.True(t, op.Executable)
	assert.Equal(t, []string{"jpeg", "png", "bmp"}, op.Output.Formats)

	require.Len(t, op.Inputs, 1)
	assert.Equal(t, "reference_image", op.Inputs[0].Slot)
	assert.True(t, op.Inputs[0].Required)
	require.NotNil(t, op.Inputs[0].Min)
	require.NotNil(t, op.Inputs[0].Max)
	require.NotNil(t, op.Inputs[0].MaxSizeMb)
	assert.Equal(t, 1, *op.Inputs[0].Min)
	assert.Equal(t, 1, *op.Inputs[0].Max)
	assert.Equal(t, float64(5), *op.Inputs[0].MaxSizeMb)

	require.Len(t, op.Parameters, 1)
	assert.Equal(t, "n", op.Parameters[0].Name)
	assert.EqualValues(t, 1, op.Parameters[0].Fixed)
}

func TestSeedance26FlashSupports480pAndFiveSourceVideos(t *testing.T) {
	c, ok := For("seedance-2-6-flash")
	require.True(t, ok)
	for _, opID := range []string{"text_to_video", "first_frame", "first_last_frame", "video_multi_ref", "video_edit", "video_extend"} {
		op := operationByID(t, c, opID)
		var resParam *Parameter
		for i := range op.Parameters {
			if op.Parameters[i].Name == "resolution" {
				resParam = &op.Parameters[i]
				break
			}
		}
		require.NotNil(t, resParam, opID)
		assert.Equal(t, []any{"480p", "720p", "1080p"}, resParam.Enum, opID)
	}
	for _, opID := range []string{"video_edit", "video_extend"} {
		op := operationByID(t, c, opID)
		var sourceInput *Input
		for i := range op.Inputs {
			if op.Inputs[i].Slot == "source_videos" {
				sourceInput = &op.Inputs[i]
				break
			}
		}
		require.NotNil(t, sourceInput, opID)
		require.NotNil(t, sourceInput.Max, opID)
		assert.Equal(t, 5, *sourceInput.Max, opID)
	}
}
