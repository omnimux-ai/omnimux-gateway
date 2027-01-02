package modelcontracts

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// SchemaVersion is the published contract schema. It names the shape of the
// payload, not the governance spec: a spec without any v2 block is still a
// valid v1 authoring input and projects to the same v2 document.
const SchemaVersion = "2.0"

// ExecutionStatusLive is the only execution status a model may be published
// with. A live contract carries at least one executable gateway operation.
const ExecutionStatusLive = "live"

// InputGroup constrains the combined count across optional input slots.
type InputGroup struct {
	Slots    []string `json:"slots"`
	MinTotal int      `json:"minTotal"`
}

// Operation is one mode a model can actually execute through this gateway.
//
// Executable is the honesty bit: an operation listed from vendor documentation
// but with no verified gateway path is published with Executable=false and no
// invented inputs or parameters.
// ModeKind is the optional display semantic for a verified video operation.
type Operation struct {
	ID              string          `json:"id"`
	ModeKind        string          `json:"modeKind,omitempty"`
	Executable      bool            `json:"executable"`
	Inputs          []Input         `json:"inputs"`
	InputGroups     []InputGroup    `json:"inputGroups,omitempty"`
	Parameters      []Parameter     `json:"parameters"`
	Output          OperationOutput `json:"output"`
	GatewayProtocol string          `json:"gateway_protocol,omitempty"`
}

// Input is one input slot of an operation. An absent constraint means "not
// established"; callers must not substitute a default of their own.
type Input struct {
	Slot           string   `json:"slot"`
	Type           string   `json:"type"`
	Role           string   `json:"role,omitempty"`
	FirstItemRole  string   `json:"firstItemRole,omitempty"`
	Required       bool     `json:"required"`
	Min            *int     `json:"min,omitempty"`
	Max            *int     `json:"max,omitempty"`
	AllowedMimes   []string `json:"allowedMimes,omitempty"`
	MaxSizeMb      *float64 `json:"maxSizeMb,omitempty"`
	MinDurationSec *float64 `json:"minDurationSec,omitempty"`
	MaxDurationSec *float64 `json:"maxDurationSec,omitempty"`
}

// Parameter is one request parameter the operation accepts. Enum is []any
// because the governance block allows string, number and boolean enums.
type Parameter struct {
	Name        string       `json:"name"`
	Type        string       `json:"type"`
	Required    bool         `json:"required,omitempty"`
	Enum        []any        `json:"enum,omitempty"`
	Minimum     *float64     `json:"minimum,omitempty"`
	Maximum     *float64     `json:"maximum,omitempty"`
	Step        *float64     `json:"step,omitempty"`
	Default     any          `json:"default,omitempty"`
	Fixed       any          `json:"fixed,omitempty"`
	LimitSource *LimitSource `json:"limitSource,omitempty"`
}

// LimitSource records how a parameter bound was established. The published
// contract keeps the same kind vocabulary as the governance spec.
type LimitSource struct {
	Kind string `json:"kind"`
	Note string `json:"note,omitempty"`
}

// OperationOutput is the shape one operation produces.
type OperationOutput struct {
	Type    string   `json:"type"`
	Formats []string `json:"formats,omitempty"`
	Sizes   []string `json:"sizes,omitempty"`
}

// GatewaySpec is the optional governance block that marks a model as
// gateway-verified: the operations listed here are the ones this gateway
// actually accepts, which may be narrower than the vendor's own capability
// list.
type GatewaySpec struct {
	Profile      string            `json:"profile"`
	Operations   []string          `json:"operations"`
	ModeKinds    map[string]string `json:"mode_kinds,omitempty"`
	SourceClaim  string            `json:"source_claim,omitempty"`
	RequestModel string            `json:"request_model,omitempty"`
}

// ExecutionSpec is the optional governance block for a model that is not
// backed by a verified gateway operation set. `stub` means catalogued but not
// executable; `unavailable` means not offered on any gateway line.
type ExecutionSpec struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

// ParameterSpec mirrors one entry of the optional governance parameters block.
type ParameterSpec struct {
	Name        string       `json:"name"`
	Type        string       `json:"type"`
	Enum        []any        `json:"enum,omitempty"`
	Minimum     *float64     `json:"minimum,omitempty"`
	Maximum     *float64     `json:"maximum,omitempty"`
	Step        *float64     `json:"step,omitempty"`
	Default     any          `json:"default,omitempty"`
	Fixed       any          `json:"fixed,omitempty"`
	AppliesTo   []string     `json:"applies_to,omitempty"`
	LimitSource *LimitSource `json:"limit_source,omitempty"`
}

// UnmarshalJSON accepts both the v1 string list and the v2 object list, so a
// payload written before schema v2 (including one served through
// OMNIMUX_MODEL_SPECS_DIR) still parses instead of blanking the catalog.
func (o *Operation) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var id string
		if err := common.Unmarshal(data, &id); err != nil {
			return err
		}
		*o = Operation{ID: id, Inputs: []Input{}, Parameters: []Parameter{}}
		return nil
	}
	// A local alias stops the decoder from calling this method recursively.
	type plainOperation Operation
	var decoded plainOperation
	if err := common.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*o = Operation(decoded)
	return nil
}

// Operation IDs used by the gateway. Video ids come from the apimart and fal
// request validators; family ids mirror the operations each governance spec
// already names.
const (
	operationTextToVideo     = "text_to_video"
	operationFirstFrame      = "first_frame"
	operationEndFrame        = "end_frame"
	operationFirstLastFrame  = "first_last_frame"
	operationVideoMultiRef   = "video_multi_ref"
	operationVideoEdit       = "video_edit"
	operationVideoExtend     = "video_extend"
	operationDocumentToVideo = "document_to_video"
	operationWebpageToVideo  = "webpage_to_video"
	operationDigitalHuman    = "digital_human"
	operationLipSync         = "lip_sync"
	operationVideoUpscale    = "video_upscale"

	operationChat     = "chat"
	operationJudgment = "judgment"

	operationTextToImage    = "text_to_image"
	operationImageToImage   = "image_to_image"
	operationMultiReference = "multi_reference"
	operationImageUpscale   = "image_upscale"

	operationSpeechToText      = "speech_to_text"
	operationTextToSpeech      = "text_to_speech"
	operationVoiceClone        = "voice_clone"
	operationVoiceDesign       = "voice_design"
	operationTextToMusic       = "text_to_music"
	operationSoundEffect       = "sound_effect_generation"
	operationEmotionControl    = "emotion_control"
	operationTranslation       = "translation"
	operationLanguageDetection = "language_identification"
)

const (
	profileAPIMartVideo      = "apimart_video"
	profileFalH3Video        = "fal_h3_video"
	profileFalH3LipSync      = "fal_h3_lip_sync"
	profileAutoDLH3Video     = "autodl_h3_video"
	profileHappyWanOpenAI    = VideoProfileHappyWanOpenAI
	profileKling45OpenAI     = VideoProfileKling45OpenAI
	profileMuse20OpenAI      = VideoProfileMuse20OpenAI
	profileOpenAIVideo       = VideoProtocolOpenAI
	profileVolcMediaKitVideo = "volc_mediakit_video"
)

// apimartVideoOperations mirrors operationAllowed in
// relay/channel/task/apimart/video_contract.go. It is deliberately duplicated:
// modelcontracts cannot import relay (the relay packages import the catalog),
// and this table is the bridge that keeps the published executable set honest.
// An existing request dialect can also be selected by gateway.request_model.
var apimartVideoOperations = map[string][]string{
	"seedance-2-0": {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	"seedance-2-0-fast": {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	"seedance-2-0-mini": {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	seedance25VideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
		operationVideoEdit, operationVideoExtend,
	},
	"seedance-2-5-flash": {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
		operationVideoEdit, operationVideoExtend,
	},
	seedance26VideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
		operationVideoEdit, operationVideoExtend,
	},
	seedance26FlashVideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
		operationVideoEdit, operationVideoExtend,
	},
	"magi-2": {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	magi25VideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	"wan-3.0": {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
		operationDocumentToVideo, operationWebpageToVideo,
	},
	happywanVideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationEndFrame, operationFirstLastFrame,
		operationVideoMultiRef, operationVideoEdit, operationVideoExtend,
	},
	"minimax-h3": {
		operationTextToVideo, operationFirstFrame, operationEndFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	"grok-imagine-video-1-5": {
		operationTextToVideo, operationVideoMultiRef,
	},
	kling45VideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame,
	},
	muse20VideoRequestModel: {
		operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
	},
	omnihuman20VideoRequestModel: {
		operationDigitalHuman,
	},
}

// falH3VideoOperations mirrors the three branches of validateMediaOperation in
// relay/channel/task/fal/media_inputs.go.
var falH3VideoOperations = []string{
	operationTextToVideo, operationFirstFrame, operationVideoMultiRef,
}

// falH3LipSyncOperations mirrors the dedicated lip-sync branch in
// relay/channel/task/fal/payload.go: one portrait image plus one audio track.
var falH3LipSyncOperations = []string{operationLipSync}

// autodlH3VideoOperations mirrors the AutoDL task plugin's H3 workflows. The
// line has no reference-video entry and its lip-sync workflow is the
// digital_human shape.
var autodlH3VideoOperations = []string{
	operationTextToVideo, operationFirstLastFrame, operationVideoMultiRef, operationDigitalHuman,
}

// happywanOpenAIVideoOperations mirrors decodeHappyWanOpenAIVideo in
// plugins/tasks/sora/plugin.js: OpenAI /v1/videos routes without reference
// videos, end_frame-only, video_edit, or video_extend.
var happywanOpenAIVideoOperations = []string{
	operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
}

// kling45OpenAIVideoOperations mirrors decodeKling45OpenAIVideo in
// plugins/tasks/sora/plugin.js: text, first_frame, and first_last_frame.
var kling45OpenAIVideoOperations = []string{
	operationTextToVideo, operationFirstFrame, operationFirstLastFrame,
}

// muse20OpenAIVideoOperations mirrors decodeMuse20OpenAIVideo in
// plugins/tasks/sora/plugin.js: text, first_frame, first_last_frame, and
// video_multi_ref.
var muse20OpenAIVideoOperations = []string{
	operationTextToVideo, operationFirstFrame, operationFirstLastFrame, operationVideoMultiRef,
}

// openAIVideoOperations mirrors the host protocol openai_video in
// pkg/jsplugin/routing.go: POST /v1/videos creates a task and GET
// /v1/videos/:task_id retrieves it. A task plugin declaring this protocol
// receives the decoded request body. The profile publishes ordered image
// references when the first reference can be used as the starting image.
var openAIVideoOperations = []string{operationTextToVideo, operationFirstFrame, operationVideoMultiRef}

// volcMediaKitVideoOperations mirrors the Volcengine AI MediaKit task plugin's
// video enhancement mode, which consumes one source video via /v1/videos without
// generating duration or aspect_ratio parameters.
var volcMediaKitVideoOperations = []string{operationVideoUpscale}

// gatewayProfile is one registered projection template.
type gatewayProfile struct {
	allows func(modelID, operationID string) bool
	build  func(spec specFile, operationID string) (Operation, []string, bool)
}

var gatewayProfiles = map[string]gatewayProfile{
	profileAPIMartVideo: {
		allows: func(modelID, operationID string) bool {
			return slices.Contains(apimartVideoOperations[modelID], operationID)
		},
		build: buildVideoOperation,
	},
	profileFalH3Video: {
		allows: func(_, operationID string) bool {
			return slices.Contains(falH3VideoOperations, operationID)
		},
		build: buildVideoOperation,
	},
	profileFalH3LipSync: {
		allows: func(_, operationID string) bool {
			return slices.Contains(falH3LipSyncOperations, operationID)
		},
		build: buildFalH3LipSyncOperation,
	},
	profileAutoDLH3Video: {
		allows: func(_, operationID string) bool {
			return slices.Contains(autodlH3VideoOperations, operationID)
		},
		build: buildAutoDLH3VideoOperation,
	},
	profileHappyWanOpenAI: {
		allows: func(_, operationID string) bool {
			return slices.Contains(happywanOpenAIVideoOperations, operationID)
		},
		build: buildVideoOperation,
	},
	profileKling45OpenAI: {
		allows: func(_, operationID string) bool {
			return slices.Contains(kling45OpenAIVideoOperations, operationID)
		},
		build: buildVideoOperation,
	},
	profileMuse20OpenAI: {
		allows: func(_, operationID string) bool {
			return slices.Contains(muse20OpenAIVideoOperations, operationID)
		},
		build: buildVideoOperation,
	},
	profileOpenAIVideo: {
		allows: func(_, operationID string) bool {
			return slices.Contains(openAIVideoOperations, operationID)
		},
		build: func(spec specFile, operationID string) (Operation, []string, bool) {
			multimodal := spec.ReferenceVideos != nil || spec.ReferenceAudios != nil
			if operationID == operationVideoMultiRef {
				if !multimodal {
					images := spec.ReferenceImages
					if images == nil || images.Min == nil || images.Max == nil || *images.Min < 2 || *images.Max < *images.Min {
						return Operation{}, nil, false
					}
				} else {
					hasValidLimit := false
					for _, slot := range []*MediaLimits{spec.ReferenceImages, spec.ReferenceVideos, spec.ReferenceAudios} {
						if slot == nil {
							continue
						}
						if slot.Max == nil || *slot.Max < 1 || (slot.Min != nil && (*slot.Min < 0 || *slot.Max < *slot.Min)) {
							return Operation{}, nil, false
						}
						hasValidLimit = true
					}
					if !hasValidLimit {
						return Operation{}, nil, false
					}
				}
			}
			operation, unknowns, ok := buildVideoOperation(spec, operationID)
			if ok && operationID == operationVideoMultiRef && !multimodal {
				operation.Inputs[1].Required = true
				operation.Inputs[1].FirstItemRole = "first_frame"
				operation.InputGroups = deriveOperationInputGroups(operation)
			}
			return operation, unknowns, ok
		},
	},
	profileVolcMediaKitVideo: {
		allows: func(_, operationID string) bool {
			return slices.Contains(volcMediaKitVideoOperations, operationID)
		},
		build: buildVolcMediaKitVideoOperation,
	},
}

// operationIDs returns the v1 compatibility view of an operation list.
func operationIDs(operations []Operation) []string {
	if len(operations) == 0 {
		return nil
	}
	ids := make([]string, len(operations))
	for index, operation := range operations {
		ids[index] = operation.ID
	}
	return ids
}

// projectOperations expands one spec into its published operation objects and
// the operation-level unknown paths the expansion could not establish.
func projectOperations(spec specFile) ([]Operation, []string, error) {
	if spec.Gateway != nil {
		return projectGatewayOperations(spec)
	}
	switch spec.Family {
	case "image":
		operations, unknown := buildImageOperations(spec)
		return operations, unknown, nil
	case "llm":
		opID := operationChat
		hasChat := slices.ContainsFunc(spec.Operations, func(op string) bool {
			switch strings.TrimSpace(op) {
			case "chat", "chat_completion", "llm_chat":
				return true
			default:
				return false
			}
		})
		if !hasChat && slices.ContainsFunc(spec.Operations, func(op string) bool {
			return strings.TrimSpace(op) == operationJudgment
		}) {
			opID = operationJudgment
		}
		return []Operation{buildLLMOperation(spec, opID)}, nil, nil
	case "audio":
		operations, unknown := buildAudioOperations(spec)
		return operations, unknown, nil
	case "data":
		operations, unknown := buildDataAPIOperations(spec)
		return operations, unknown, nil
	case "video":
		return fallbackVideoOperations(spec)
	default:
		// A spec without a known family (for example a narrow unit-test
		// fixture) still gets its model-level projection; there is no family
		// vocabulary to invent an operation from.
		return nil, nil, nil
	}
}

// projectGatewayOperations turns an explicit gateway block into executable
// operations. Every failure names the operation so the SpecError wrapper can
// point at the spec file that needs fixing.
func projectGatewayOperations(spec specFile) ([]Operation, []string, error) {
	profile, ok := gatewayProfiles[spec.Gateway.Profile]
	if !ok {
		return nil, nil, fmt.Errorf("unknown gateway profile %q", spec.Gateway.Profile)
	}
	requestModel := spec.ModelID
	if spec.Gateway.RequestModel != "" {
		if spec.Family != "video" || spec.Gateway.Profile != profileAPIMartVideo || spec.Gateway.RequestModel != seedance25VideoRequestModel {
			return nil, nil, fmt.Errorf("gateway request_model %q is not a verified request dialect for profile %q", spec.Gateway.RequestModel, spec.Gateway.Profile)
		}
		requestModel = spec.Gateway.RequestModel
	}
	operationIDs := spec.Gateway.Operations
	if len(operationIDs) == 0 {
		return nil, nil, fmt.Errorf("gateway profile %q declares no operations", spec.Gateway.Profile)
	}
	seen := make(map[string]bool, len(operationIDs))
	operations := make([]Operation, 0, len(operationIDs))
	var unknown []string
	for _, operationID := range operationIDs {
		if strings.TrimSpace(operationID) == "" {
			return nil, nil, fmt.Errorf("gateway declares an empty operation id")
		}
		if seen[operationID] {
			return nil, nil, fmt.Errorf("duplicate gateway operation %q", operationID)
		}
		seen[operationID] = true
		operation, operationUnknown, known := profile.build(spec, operationID)
		if !known {
			return nil, nil, fmt.Errorf("unknown operation %q for profile %q", operationID, spec.Gateway.Profile)
		}
		if !profile.allows(requestModel, operationID) {
			return nil, nil, fmt.Errorf("operation %q is not allowed for model %q by profile %q", operationID, spec.ModelID, spec.Gateway.Profile)
		}
		if modeKind, declared := spec.Gateway.ModeKinds[operationID]; declared {
			if spec.Family != "video" || !validVideoModeKind(operation, modeKind) {
				return nil, nil, fmt.Errorf("mode kind %q is not supported for operation %q", modeKind, operationID)
			}
			operation.ModeKind = modeKind
		}
		if spec.Gateway.RequestModel != "" {
			if err := validateManagedVideoOperation(&operation, VideoProtocolGenerations, spec.Gateway.RequestModel, isAPIMartManagedRequestModel(spec.ModelID), supportsAutoDurationNativeModel(spec.ModelID)); err != nil {
				return nil, nil, err
			}
		}
		operations = append(operations, operation)
		for _, path := range operationUnknown {
			unknown = append(unknown, "operations."+operationID+"."+path)
		}
	}
	for _, operationID := range slices.Sorted(maps.Keys(spec.Gateway.ModeKinds)) {
		if !seen[operationID] {
			return nil, nil, fmt.Errorf("mode_kinds refers to an undeclared gateway operation %q", operationID)
		}
	}
	return operations, unknown, nil
}

func validVideoModeKind(operation Operation, modeKind string) bool {
	if operation.ID != operationVideoMultiRef {
		return modeKind == operation.ID
	}
	mediaTypes := make(map[string]bool)
	for _, input := range operation.Inputs {
		switch input.Type {
		case "image", "video", "audio":
			mediaTypes[input.Type] = true
		}
	}
	switch modeKind {
	case "image_reference":
		return len(mediaTypes) == 1 && mediaTypes["image"]
	case "multimodal_reference":
		return len(mediaTypes) > 1
	default:
		return false
	}
}

// fallbackVideoOperations preserves the vendor/list-declared operation names
// for a video model whose gateway path has not been verified. They are marked
// non-executable and their missing input/parameter axes are recorded as
// unknown paths instead of being guessed.
//
// The vendor vocabulary has historical aliases (for example image_to_video and
// reference_to_video); the fallback normalizes them to the executable
// vocabulary so a client can match modes even while executable is false.
func fallbackVideoOperations(spec specFile) ([]Operation, []string, error) {
	operations := make([]Operation, 0, len(spec.Operations))
	var unknown []string
	seen := map[string]bool{}
	for _, declaredID := range spec.Operations {
		operationID := canonicalVideoOperationID(declaredID)
		if operationID == "" || seen[operationID] {
			continue
		}
		seen[operationID] = true
		operations = append(operations, Operation{
			ID:         operationID,
			Executable: false,
			Inputs:     []Input{},
			Parameters: []Parameter{},
			Output:     OperationOutput{Type: "video"},
		})
		unknown = append(unknown, "operations."+operationID+".inputs", "operations."+operationID+".parameters")
	}
	return operations, unknown, nil
}

// canonicalVideoOperationID normalizes the legacy vendor operation names that
// mean an executable mode. Unknown ids are kept verbatim so a new vendor term
// is visible instead of silently dropped.
func canonicalVideoOperationID(operationID string) string {
	switch strings.TrimSpace(operationID) {
	case "image_to_video":
		return operationFirstFrame
	case "reference_to_video":
		return operationVideoMultiRef
	case "first_last_frame_to_video":
		return operationFirstLastFrame
	default:
		return strings.TrimSpace(operationID)
	}
}

// videoOperationInputs is the shared input-slot vocabulary of the video
// profiles. Whether an operation is allowed for a model is the profile's job;
// this table only says what an allowed operation consumes.
var videoOperationInputs = map[string]func(spec specFile) []Input{
	operationTextToVideo: func(spec specFile) []Input {
		return []Input{textPromptInput()}
	},
	operationFirstFrame: func(spec specFile) []Input {
		return []Input{
			textPromptInput(),
			frameInput("first_frame", "first_frame", spec.ReferenceImages),
		}
	},
	operationEndFrame: func(spec specFile) []Input {
		return []Input{
			textPromptInput(),
			frameInput("last_frame", "last_frame", spec.ReferenceImages),
		}
	},
	operationFirstLastFrame: func(spec specFile) []Input {
		return []Input{
			textPromptInput(),
			frameInput("first_frame", "first_frame", spec.ReferenceImages),
			frameInput("last_frame", "last_frame", spec.ReferenceImages),
		}
	},
	operationVideoMultiRef: func(spec specFile) []Input {
		return videoMultiRefInputs(spec)
	},
	operationVideoEdit: func(spec specFile) []Input {
		return []Input{textPromptInput(), sourceVideoInputWithMax(spec)}
	},
	operationVideoExtend: func(spec specFile) []Input {
		return []Input{textPromptInput(), sourceVideoInputWithMax(spec)}
	},
	operationDocumentToVideo: func(spec specFile) []Input {
		return []Input{
			textPromptInput(),
			{Slot: "file", Type: "file", Required: true},
		}
	},
	operationWebpageToVideo: func(spec specFile) []Input {
		return []Input{
			textPromptInput(),
			{Slot: "url", Type: "url", Required: true},
		}
	},
	operationDigitalHuman: func(spec specFile) []Input {
		return []Input{
			{Slot: "prompt", Type: "text", Required: false},
			fixedReferenceInput("reference_image", "image", spec.ReferenceImages),
			fixedReferenceInput("reference_audio", "audio", spec.ReferenceAudios),
		}
	},
}

// buildVideoOperation expands one allowed apimart or fal video operation.
func buildVideoOperation(spec specFile, operationID string) (Operation, []string, bool) {
	inputBuilder, ok := videoOperationInputs[operationID]
	if !ok {
		return Operation{}, nil, false
	}
	inputs := inputBuilder(spec)
	if operationID == operationDigitalHuman {
		return Operation{
			ID:         operationID,
			ModeKind:   operationDigitalHuman,
			Executable: true,
			Inputs:     inputs,
			Parameters: []Parameter{},
			Output:     OperationOutput{Type: "video", Formats: canonical(spec.OutputFormats)},
		}, nil, true
	}
	parameters, unknown := videoParameters(spec, operationID)
	if operationID == operationVideoMultiRef && len(inputs) == 1 {
		unknown = append(unknown, "inputs.reference_media")
	}
	op := Operation{
		ID:         operationID,
		Executable: true,
		Inputs:     inputs,
		Parameters: parameters,
		Output:     OperationOutput{Type: "video", Formats: canonical(spec.OutputFormats)},
	}
	op.InputGroups = deriveOperationInputGroups(op)
	return op, unknown, true
}

// buildFalH3LipSyncOperation expands the fal H3 lip-sync route. It consumes a
// portrait image and an audio track; the output length follows the audio, so no
// duration parameter is offered.
func buildFalH3LipSyncOperation(spec specFile, operationID string) (Operation, []string, bool) {
	if operationID != operationLipSync {
		return Operation{}, nil, false
	}
	inputs := []Input{
		fixedReferenceInput("reference_image", "image", spec.ReferenceImages),
		fixedReferenceInput("reference_audio", "audio", spec.ReferenceAudios),
	}
	parameters := []Parameter{}
	if len(spec.Resolutions) > 0 {
		parameters = append(parameters, enumParameter("resolution", stringsToAny(spec.Resolutions), nil))
	}
	return Operation{
		ID:         operationID,
		Executable: true,
		Inputs:     inputs,
		Parameters: parameters,
		Output:     OperationOutput{Type: "video"},
	}, nil, true
}

// buildAutoDLH3VideoOperation expands the AutoDL H3 workflow vocabulary. Its
// video_multi_ref has no reference-video slot, and digital_human is driven by
// one reference image plus one reference audio with no prompt.
func buildAutoDLH3VideoOperation(spec specFile, operationID string) (Operation, []string, bool) {
	var inputs []Input
	switch operationID {
	case operationTextToVideo:
		inputs = []Input{textPromptInput()}
	case operationFirstLastFrame:
		inputs = []Input{
			textPromptInput(),
			frameInput("first_frame", "first_frame", spec.ReferenceImages),
			frameInput("last_frame", "last_frame", spec.ReferenceImages),
		}
	case operationVideoMultiRef:
		inputs = []Input{textPromptInput()}
		if media := spec.ReferenceImages; media != nil && mediaAllowsAny(media.Max) {
			inputs = append(inputs, referenceInput("reference_images", "image", media))
		}
		if media := spec.ReferenceAudios; media != nil && mediaAllowsAny(media.Max) {
			inputs = append(inputs, referenceInput("reference_audios", "audio", media))
		}
	case operationDigitalHuman:
		inputs = []Input{
			fixedReferenceInput("reference_image", "image", spec.ReferenceImages),
			fixedReferenceInput("reference_audio", "audio", spec.ReferenceAudios),
		}
	default:
		return Operation{}, nil, false
	}
	parameters, unknown := videoParameters(spec, operationID)
	op := Operation{
		ID:         operationID,
		Executable: true,
		Inputs:     inputs,
		Parameters: parameters,
		Output:     OperationOutput{Type: "video", Formats: canonical(spec.OutputFormats)},
	}
	op.InputGroups = deriveOperationInputGroups(op)
	return op, unknown, true
}

// buildVolcMediaKitVideoOperation expands a Volcengine AI MediaKit video
// enhancement operation. Enhancement preserves the source clip's cadence and
// aspect ratio, so it never forces duration or aspect_ratio controls.
func buildVolcMediaKitVideoOperation(spec specFile, operationID string) (Operation, []string, bool) {
	if operationID != operationVideoUpscale {
		return Operation{}, nil, false
	}
	inputs := []Input{sourceVideoInput(spec)}
	var unknown []string
	if spec.ReferenceVideos == nil {
		unknown = append(unknown, "inputs.source_videos")
	}
	parameters := mergeParameters(nil, spec, operationID)
	op := Operation{
		ID:         operationID,
		Executable: true,
		Inputs:     inputs,
		Parameters: parameters,
		Output:     OperationOutput{Type: "video", Formats: canonical(spec.OutputFormats)},
	}
	op.InputGroups = deriveOperationInputGroups(op)
	return op, unknown, true
}

func deriveOperationInputGroups(operation Operation) []InputGroup {
	if operation.ID != operationVideoMultiRef {
		return nil
	}
	var refSlots []string
	for _, input := range operation.Inputs {
		if input.Role != "reference" {
			continue
		}
		if input.Required && (input.Min == nil || *input.Min >= 1) {
			return nil
		}
		refSlots = append(refSlots, input.Slot)
	}
	if len(refSlots) == 0 {
		return nil
	}
	return []InputGroup{{Slots: refSlots, MinTotal: 1}}
}

// videoParameters expands the model-level envelopes into operation parameters.
// Only axes the caller can actually supply are emitted; a wanted axis the spec
// does not establish is returned as an unknown path for this operation.
func videoParameters(spec specFile, operationID string) ([]Parameter, []string) {
	parameters := make([]Parameter, 0, 6)
	var unknown []string

	if duration, ok := durationParameter(spec, operationID); ok {
		parameters = append(parameters, duration)
	} else {
		unknown = append(unknown, "parameters.duration")
	}

	if len(spec.Resolutions) > 0 {
		parameters = append(parameters, enumParameter("resolution", stringsToAny(spec.Resolutions), nil))
	} else {
		unknown = append(unknown, "parameters.resolution")
	}

	if videoLocksAspectRatio(operationID) {
		parameters = append(parameters, Parameter{
			Name:    "aspect_ratio",
			Type:    "enum",
			Enum:    []any{"adaptive"},
			Default: "adaptive",
			Fixed:   "adaptive",
		})
	} else if len(spec.AspectRatios) > 0 {
		parameters = append(parameters, enumParameter("aspect_ratio", stringsToAny(spec.AspectRatios), nil))
	} else {
		unknown = append(unknown, "parameters.aspect_ratio")
	}

	if len(spec.OutputFormats) > 0 {
		parameters = append(parameters, enumParameter("output_format", stringsToAny(spec.OutputFormats), nil))
	}
	if spec.AudioSupported != nil {
		parameters = append(parameters, Parameter{
			Name:    "generate_audio",
			Type:    "boolean",
			Default: false,
		})
	}
	return mergeParameters(parameters, spec, operationID), unknown
}

// videoLocksAspectRatio lists the operations whose output ratio is fixed to
// adaptive by the channel contract: seedance 2.5 edit/extend and all
// first-frame variants. The spec cannot widen these.
func videoLocksAspectRatio(operationID string) bool {
	switch operationID {
	case operationFirstFrame, operationFirstLastFrame, operationVideoEdit, operationVideoExtend:
		return true
	default:
		return false
	}
}

func durationParameter(spec specFile, operationID string) (Parameter, bool) {
	if operationID == operationVideoEdit {
		// The channel validator rejects any duration other than -1 for video
		// editing; this is a gateway lock, not a vendor range.
		minusOne := -1.0
		return Parameter{
			Name:    "duration",
			Type:    "integer",
			Minimum: &minusOne,
			Maximum: &minusOne,
			Default: -1,
			Fixed:   -1,
		}, true
	}
	envelope := spec.DurationsSeconds
	if envelope == nil {
		return Parameter{}, false
	}
	if envelope.Min == nil && envelope.Max == nil && envelope.Default == nil && len(envelope.Allowed) == 0 {
		return Parameter{}, false
	}
	parameter := Parameter{
		Name:    "duration",
		Type:    "integer",
		Minimum: envelope.Min,
		Maximum: envelope.Max,
	}
	if envelope.Default != nil {
		parameter.Default = *envelope.Default
	}
	if len(envelope.Allowed) > 0 {
		parameter.Enum = float64sToAny(envelope.Allowed)
	} else {
		step := 1.0
		parameter.Step = &step
	}
	return parameter, true
}

func videoMultiRefInputs(spec specFile) []Input {
	inputs := []Input{textPromptInput()}
	if media := spec.ReferenceImages; media != nil && mediaAllowsAny(media.Max) {
		inputs = append(inputs, referenceInput("reference_images", "image", media))
	}
	if media := spec.ReferenceVideos; media != nil && mediaAllowsAny(media.Max) {
		inputs = append(inputs, referenceInput("reference_videos", "video", media))
	}
	if media := spec.ReferenceAudios; media != nil && mediaAllowsAny(media.Max) {
		inputs = append(inputs, referenceInput("reference_audios", "audio", media))
	}
	return inputs
}

// buildImageOperations expands the image operations the spec actually names.
// text_to_image consumes only a prompt; image_to_image adds one reference-image
// slot whose limits come from the spec. No generic image_generation operation
// is invented.
func buildImageOperations(spec specFile) ([]Operation, []string) {
	operations := make([]Operation, 0, len(spec.Operations))
	var unknown []string
	seen := map[string]bool{}
	// fork: a delisted image model keeps its declared modes for reference but
	// publishes none of them as executable, so execution.status=unavailable
	// does not contradict its operation list.
	unavailable := spec.Execution != nil && strings.TrimSpace(spec.Execution.Status) == "unavailable"
	// fork: a line-restricted spec that declares its own parameters publishes
	// exactly those; the platform template must not add unreviewed controls.
	var base []Parameter
	if spec.Basis != lineRestrictedBasis || len(spec.Parameters) == 0 {
		base = imagePlatformParameters()
	}
	for _, operationID := range spec.Operations {
		if operationID == "" || seen[operationID] {
			continue
		}
		seen[operationID] = true
		if unavailable {
			operations = append(operations, Operation{
				ID:         operationID,
				Executable: false,
				Inputs:     []Input{},
				Parameters: []Parameter{},
				Output: OperationOutput{
					Type:    "image",
					Formats: canonical(spec.OutputFormats),
					Sizes:   canonical(spec.OutputSizes),
				},
			})
			unknown = append(unknown, "operations."+operationID+".inputs", "operations."+operationID+".parameters")
			continue
		}
		inputs := []Input{textPromptInput()}
		sizes := canonical(spec.OutputSizes)
		switch operationID {
		case operationTextToImage:
		case operationImageToImage, operationMultiReference:
			if spec.ReferenceImages == nil {
				unknown = append(unknown, "operations."+operationID+".inputs.reference_image")
			} else if mediaAllowsAny(spec.ReferenceImages.Max) {
				ref := referenceInput("reference_image", "image", spec.ReferenceImages)
				ref.Required = true
				if ref.Min == nil || *ref.Min < 1 {
					ref.Min = intPointer(1)
				}
				inputs = append(inputs, ref)
			}
		case operationImageUpscale:
			if spec.ReferenceImages == nil {
				unknown = append(unknown, "operations."+operationID+".inputs.reference_image")
				inputs = []Input{}
			} else if mediaAllowsAny(spec.ReferenceImages.Max) {
				ref := referenceInput("reference_image", "image", spec.ReferenceImages)
				ref.Required = true
				ref.Min = intPointer(1)
				inputs = []Input{ref}
			} else {
				inputs = []Input{}
			}
			for _, declared := range spec.Parameters {
				if declared.Name == "resolution" && parameterAppliesTo(declared, operationID) && len(declared.Enum) > 0 {
					filtered := make([]string, 0, len(declared.Enum))
					for _, item := range declared.Enum {
						if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
							filtered = append(filtered, s)
						}
					}
					if len(filtered) > 0 {
						sizes = filtered
					}
					break
				}
			}
		default:
			operations = append(operations, Operation{
				ID:         operationID,
				Executable: false,
				Inputs:     []Input{},
				Parameters: []Parameter{},
				Output:     OperationOutput{Type: "image"},
			})
			unknown = append(unknown, "operations."+operationID+".inputs", "operations."+operationID+".parameters")
			continue
		}
		operations = append(operations, Operation{
			ID:         operationID,
			Executable: true,
			Inputs:     inputs,
			Parameters: mergeParameters(slices.Clone(base), spec, operationID),
			Output: OperationOutput{
				Type:    "image",
				Formats: canonical(spec.OutputFormats),
				Sizes:   sizes,
			},
		})
	}
	return operations, unknown
}

// imagePlatformParameters are the platform's conservative image controls. They
// exist so a spec that never published an image parameter still has an honest
// baseline; a spec's own parameters block overrides them by name. Transparent
// background is opt-in per model spec and must not be injected as a platform
// fallback.
func imagePlatformParameters() []Parameter {
	return []Parameter{
		{
			Name:        "seed",
			Type:        "integer",
			Minimum:     float64Pointer(0),
			Maximum:     float64Pointer(2147483647),
			Step:        float64Pointer(1),
			Default:     0,
			LimitSource: policySource("平台既有参数表；上游未公布取值范围"),
		},
		{
			Name:        "n",
			Type:        "integer",
			Minimum:     float64Pointer(1),
			Maximum:     float64Pointer(4),
			Step:        float64Pointer(1),
			Default:     1,
			LimitSource: policySource("平台既有参数表；上游未公布数量上限"),
		},
		{
			Name:        "quality",
			Type:        "enum",
			Enum:        []any{"low", "medium", "high"},
			Default:     "medium",
			LimitSource: policySource("前端既有参数表；上游未公布枚举"),
		},
	}
}

func buildLLMOperation(spec specFile, operationID string) Operation {
	inputs := []Input{textPromptInput()}
	seen := map[string]bool{"text": true}
	addSlot := func(slot, slotType string, media *MediaLimits) {
		if seen[slotType] {
			return
		}
		seen[slotType] = true
		input := Input{Slot: slot, Type: slotType}
		if media != nil {
			input.AllowedMimes = canonical(media.Formats)
			input.MaxSizeMb = megabytes(media.MaxBytesEach)
			input.MaxDurationSec = media.MaxSecondsEach
		}
		inputs = append(inputs, input)
	}
	for _, modality := range spec.InputModalities {
		switch modality {
		case "image":
			addSlot("image", "image", spec.ReferenceImages)
		case "video":
			addSlot("video", "video", spec.ReferenceVideos)
		case "audio":
			addSlot("audio", "audio", spec.ReferenceAudios)
		case "pdf":
			addSlot("pdf", "pdf", nil)
		}
	}
	if !seen["image"] && spec.ReferenceImages != nil {
		addSlot("image", "image", spec.ReferenceImages)
	}
	if !seen["video"] && spec.ReferenceVideos != nil {
		addSlot("video", "video", spec.ReferenceVideos)
	}
	if !seen["audio"] && spec.ReferenceAudios != nil {
		addSlot("audio", "audio", spec.ReferenceAudios)
	}
	return Operation{
		ID:         operationID,
		Executable: true,
		Inputs:     inputs,
		Parameters: mergeParameters(nil, spec, operationID),
		Output:     OperationOutput{Type: "text"},
	}
}

// buildAudioOperations expands every operation the spec names, mapping the
// vendor/plugin spelling to the gateway's operation vocabulary.
func buildAudioOperations(spec specFile) ([]Operation, []string) {
	operations := make([]Operation, 0, len(spec.Operations))
	var unknown []string
	seen := map[string]bool{}
	executable := true
	if spec.Execution != nil {
		status := strings.TrimSpace(spec.Execution.Status)
		executable = status != "stub" && status != "unavailable"
	}
	for _, declaredID := range spec.Operations {
		operationID := canonicalAudioOperationID(declaredID)
		if operationID == "" || seen[operationID] {
			continue
		}
		seen[operationID] = true
		outputType := "audio"
		if spec.AudioKind == "asr" {
			outputType = "text"
		}
		operation := Operation{
			ID:         operationID,
			Executable: executable,
			Inputs:     []Input{},
			Parameters: []Parameter{},
			Output: OperationOutput{
				Type:    outputType,
				Formats: canonical(spec.OutputFormats),
			},
		}
		if executable {
			operation.Inputs = audioInputs(spec, operationID)
			operation.Parameters = mergeParameters(nil, spec, operationID)
		} else {
			unknown = append(unknown, "operations."+operationID+".inputs", "operations."+operationID+".parameters")
		}
		operations = append(operations, operation)
	}
	return operations, unknown
}

func canonicalAudioOperationID(operationID string) string {
	switch strings.TrimSpace(operationID) {
	case "transcription":
		return operationSpeechToText
	case "text_to_speech":
		return operationTextToSpeech
	case "voice_clone":
		return operationVoiceClone
	case "voice_design":
		return operationVoiceDesign
	case "music_generation":
		return operationTextToMusic
	case "sound_effect_generation":
		return operationSoundEffect
	case "emotion_control":
		return operationEmotionControl
	case "translation":
		return operationTranslation
	case "language_identification":
		return operationLanguageDetection
	case "reference_audio_generation", "reference_image_generation":
		return strings.TrimSpace(operationID)
	default:
		return strings.TrimSpace(operationID)
	}
}

func audioInputs(spec specFile, operationID string) []Input {
	switch operationID {
	case operationSpeechToText, operationTranslation, operationLanguageDetection:
		input := Input{Slot: "audio", Type: "audio", Required: true}
		input.AllowedMimes = canonical(spec.InputFormats)
		input.MaxSizeMb = megabytes(spec.MaxInputBytes)
		if spec.MaxInputSeconds != nil {
			seconds := float64(*spec.MaxInputSeconds)
			input.MaxDurationSec = &seconds
		}
		return []Input{input}
	case operationVoiceClone:
		inputs := []Input{{Slot: "prompt", Type: "text", Required: false}}
		if media := spec.ReferenceAudios; media != nil && mediaAllowsAny(media.Max) {
			input := referenceInput("reference_audio", "audio", media)
			if media.Min != nil && *media.Min >= 1 {
				input.Required = true
			}
			inputs = append(inputs, input)
		}
		return inputs
	case operationTextToSpeech, operationVoiceDesign, operationTextToMusic, operationEmotionControl:
		inputs := []Input{textPromptInput()}
		if media := spec.ReferenceAudios; media != nil && mediaAllowsAny(media.Max) {
			input := referenceInput("reference_audio", "audio", media)
			if media.Min != nil && *media.Min >= 1 {
				input.Required = true
			}
			inputs = append(inputs, input)
		}
		return inputs
	case "reference_audio_generation":
		inputs := []Input{textPromptInput()}
		if media := spec.ReferenceAudios; media != nil && mediaAllowsAny(media.Max) {
			inputs = append(inputs, referenceInput("reference_audio", "audio", media))
		}
		return inputs
	case "reference_image_generation":
		inputs := []Input{textPromptInput()}
		if media := spec.ReferenceImages; media != nil && mediaAllowsAny(media.Max) {
			inputs = append(inputs, referenceInput("reference_image", "image", media))
		}
		return inputs
	default:
		return []Input{textPromptInput()}
	}
}

// buildDataAPIOperations expands each endpoint operation the spec names. Data
// APIs have no declared parameter domain yet, so that gap is recorded per
// operation instead of inventing a parameter list.
func buildDataAPIOperations(spec specFile) ([]Operation, []string) {
	operations := make([]Operation, 0, len(spec.Operations))
	var unknown []string
	seen := map[string]bool{}
	for _, operationID := range spec.Operations {
		if operationID == "" || seen[operationID] {
			continue
		}
		seen[operationID] = true
		operations = append(operations, Operation{
			ID:         operationID,
			Executable: true,
			Inputs:     []Input{textPromptInput()},
			Parameters: mergeParameters(nil, spec, operationID),
			Output:     OperationOutput{Type: "text"},
		})
	}
	return operations, unknown
}

// mergeParameters applies the spec's parameters block over a template's own
// parameters. A same-named spec entry replaces the template entry in place so
// ordering stays deterministic and the more specific declaration wins.
func mergeParameters(base []Parameter, spec specFile, operationID string) []Parameter {
	merged := base
	if merged == nil {
		merged = []Parameter{}
	}
	for _, declared := range spec.Parameters {
		if declared.Name == "" || !parameterAppliesTo(declared, operationID) {
			continue
		}
		published := publishedParameter(declared)
		replaced := false
		for index := range merged {
			if merged[index].Name == published.Name {
				merged[index] = published
				replaced = true
				break
			}
		}
		if !replaced {
			merged = append(merged, published)
		}
	}
	return merged
}

func publishedParameter(declared ParameterSpec) Parameter {
	return Parameter{
		Name:        declared.Name,
		Type:        declared.Type,
		Enum:        declared.Enum,
		Minimum:     declared.Minimum,
		Maximum:     declared.Maximum,
		Step:        declared.Step,
		Default:     declared.Default,
		Fixed:       declared.Fixed,
		LimitSource: declared.LimitSource,
	}
}

// operationAliases lets a spec author the vendor-facing operation names while
// the projection uses its canonical operation id (for example the image
// parameters block that applies to text_to_image / image_to_image still applies
// to both projected operations).
var operationAliases = map[string][]string{
	operationImageToImage:   {"image_to_image", "multi_reference", "image_generation"},
	operationMultiReference: {"multi_reference", "image_to_image"},
	operationChat:           {"chat", "chat_completion", "llm_chat"},
	operationTextToSpeech:   {"text_to_speech", "tts"},
	operationVoiceClone:     {"voice_clone", "voice-clone"},
	operationVoiceDesign:    {"voice_design", "voice-design"},
	operationSpeechToText:   {"speech_to_text", "transcription"},
	operationTextToMusic:    {"text_to_music", "music_generation"},
}

func parameterAppliesTo(declared ParameterSpec, operationID string) bool {
	if len(declared.AppliesTo) == 0 {
		return true
	}
	if slices.Contains(declared.AppliesTo, operationID) {
		return true
	}
	for _, alias := range operationAliases[operationID] {
		if slices.Contains(declared.AppliesTo, alias) {
			return true
		}
	}
	return false
}

func textPromptInput() Input {
	return Input{Slot: "prompt", Type: "text", Required: true}
}

func frameInput(slot, role string, limits *MediaLimits) Input {
	input := Input{Slot: slot, Type: "image", Role: role, Required: true, Min: intPointer(1), Max: intPointer(1)}
	if limits != nil {
		input.AllowedMimes = canonical(limits.Formats)
		input.MaxSizeMb = megabytes(limits.MaxBytesEach)
	}
	return input
}

// fixedReferenceInput is a single required media slot whose limits come from
// the matching reference family when the spec establishes them.
func fixedReferenceInput(slot, slotType string, limits *MediaLimits) Input {
	input := Input{Slot: slot, Type: slotType, Required: true, Min: intPointer(1), Max: intPointer(1)}
	if limits != nil {
		input.AllowedMimes = canonical(limits.Formats)
		input.MaxSizeMb = megabytes(limits.MaxBytesEach)
		input.MinDurationSec = limits.MinSecondsEach
		input.MaxDurationSec = limits.MaxSecondsEach
	}
	return input
}

func referenceInput(slot, slotType string, limits *MediaLimits) Input {
	return Input{
		Slot:           slot,
		Type:           slotType,
		Role:           "reference",
		Min:            limits.Min,
		Max:            limits.Max,
		AllowedMimes:   canonical(limits.Formats),
		MaxSizeMb:      megabytes(limits.MaxBytesEach),
		MaxDurationSec: limits.MaxSecondsEach,
	}
}

func sourceVideoInput(spec specFile) Input {
	input := Input{Slot: "source_videos", Type: "video", Role: "source", Required: true, Min: intPointer(1), Max: intPointer(1)}
	if limits := spec.ReferenceVideos; limits != nil {
		input.AllowedMimes = canonical(limits.Formats)
		input.MaxSizeMb = megabytes(limits.MaxBytesEach)
		input.MaxDurationSec = limits.MaxSecondsEach
	}
	return input
}

func sourceVideoInputWithMax(spec specFile) Input {
	input := sourceVideoInput(spec)
	if limits := spec.ReferenceVideos; limits != nil && limits.Max != nil && *limits.Max > 1 {
		input.Max = intPointer(*limits.Max)
	}
	return input
}

// mediaAllowsAny distinguishes "no ceiling established" (nil, keep the slot)
// from an explicit zero ceiling (the family is not accepted at all).
func mediaAllowsAny(maximum *int) bool {
	return maximum == nil || *maximum > 0
}

func megabytes(bytes *int64) *float64 {
	if bytes == nil {
		return nil
	}
	value := float64(*bytes) / (1024 * 1024)
	return &value
}

func enumParameter(name string, values []any, defaultValue any) Parameter {
	parameter := Parameter{Name: name, Type: "enum", Enum: values}
	if defaultValue != nil {
		parameter.Default = defaultValue
	}
	return parameter
}

func policySource(note string) *LimitSource {
	return &LimitSource{Kind: "policy_conservative", Note: note}
}

func stringsToAny(values []string) []any {
	result := make([]any, len(values))
	for index, value := range values {
		result[index] = value
	}
	return result
}

func float64sToAny(values []float64) []any {
	result := make([]any, len(values))
	for index, value := range values {
		result[index] = value
	}
	return result
}

func intPointer(value int) *int             { return &value }
func float64Pointer(value float64) *float64 { return &value }
