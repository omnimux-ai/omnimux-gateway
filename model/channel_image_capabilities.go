package model

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/modelcontracts"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
)

// ErrImageCapabilityMismatch indicates at least one enabled channel declared
// image_capabilities for the model, but none accepts the requested operation or parameters.
var ErrImageCapabilityMismatch = errors.New("no verified channel accepts this image request")

// ImageCapabilityEnforcementEnv controls the temporary migration bridge.
// Unset or any value other than "compat" enforces fail-closed strict mode.
const ImageCapabilityEnforcementEnv = "OMNIMUX_IMAGE_CAPABILITY_ENFORCEMENT"

var undeclaredImageCapWarned sync.Map

func imageCapabilityCompatMode() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(ImageCapabilityEnforcementEnv)), "compat")
}

// imageChannelRejection evaluates whether ch may serve modelName for intent.
// Unlike GetOtherSettings, it never mutates cached Channel structs.
func imageChannelRejection(ch *Channel, modelName string, intent *modelcontracts.ImageRouteIntent) dto.ChannelFilterKind {
	if ch == nil || ch.Status != common.ChannelStatusEnabled {
		return dto.FilterImageCapabilityUnavailable
	}
	if intent == nil {
		return ""
	}
	var other kitdto.ChannelOtherSettings
	if strings.TrimSpace(ch.OtherSettings) != "" {
		if err := common.UnmarshalJsonStr(ch.OtherSettings, &other); err != nil {
			return dto.FilterImageCapabilityUnavailable
		}
	}
	if capability, declared := other.LookupImageCapability(modelName); declared {
		if err := capability.Validate(); err != nil {
			return dto.FilterImageCapabilityUnavailable
		}
		if !modelcontracts.ImageCapabilityAllows(capability, intent) {
			return dto.FilterImageCapability
		}
		return ""
	}

	if !imageCapabilityCompatMode() {
		return dto.FilterImageCapabilityUnavailable
	}

	warnKey := fmt.Sprintf("%d:%s", ch.Id, modelName)
	if _, already := undeclaredImageCapWarned.LoadOrStore(warnKey, struct{}{}); !already {
		common.SysLog(common.LogText("image_capability_undeclared_compat channel_id=%d model=%s", ch.Id, modelName))
	}

	if modelcontracts.IsGPTImage26FamilyModel(modelName) {
		rawMapping := ch.GetModelMapping()
		if rawMapping == "" {
			return ""
		}
		var mapping map[string]string
		if err := common.UnmarshalJsonStr(rawMapping, &mapping); err != nil || mapping == nil {
			return dto.FilterImageCapability
		}
		if !modelcontracts.GPTImage26ChannelMatchesIntent(mapping[modelName], intent.ToGPTImage26Intent()) {
			return dto.FilterImageCapability
		}
	}
	return ""
}
