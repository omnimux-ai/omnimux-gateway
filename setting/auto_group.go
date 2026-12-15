package setting

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
)

const DefaultMaxTokenAutoGroups = 5

var autoGroups = []string{
	"default",
}

var DefaultUseAutoGroup = false

var maxTokenAutoGroups atomic.Int64

func init() {
	maxTokenAutoGroups.Store(DefaultMaxTokenAutoGroups)
}

func ContainsAutoGroup(group string) bool {
	return slices.Contains(autoGroups, group)
}

// ValidateAutoGroups ensures AutoGroups is a JSON array of non-empty unique group names excluding "auto".
func ValidateAutoGroups(jsonString string) error {
	var groups []string
	if err := common.Unmarshal([]byte(jsonString), &groups); err != nil || groups == nil {
		return common.NewMessage("AutoGroups must be a JSON array of non-empty unique group names excluding auto")
	}
	seen := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		trimmed := strings.TrimSpace(group)
		if trimmed == "" || trimmed != group || strings.Contains(group, ",") || group == "auto" {
			return common.NewMessage("AutoGroups must be a JSON array of non-empty unique group names excluding auto")
		}
		if _, exists := seen[group]; exists {
			return common.NewMessage("AutoGroups must be a JSON array of non-empty unique group names excluding auto")
		}
		seen[group] = struct{}{}
	}
	return nil
}

func UpdateAutoGroupsByJsonString(jsonString string) error {
	autoGroups = make([]string, 0)
	return common.Unmarshal([]byte(jsonString), &autoGroups)
}

func AutoGroups2JsonString() string {
	jsonBytes, err := common.Marshal(autoGroups)
	if err != nil {
		return "[]"
	}
	return string(jsonBytes)
}

func GetAutoGroups() []string {
	return autoGroups
}

func GetMaxTokenAutoGroups() int {
	return int(maxTokenAutoGroups.Load())
}

func ValidateMaxTokenAutoGroups(value string) error {
	maxCount, err := strconv.Atoi(value)
	if err != nil || maxCount <= 0 {
		return fmt.Errorf("MaxTokenAutoGroups must be a positive integer")
	}
	return nil
}

func UpdateMaxTokenAutoGroups(value string) error {
	if err := ValidateMaxTokenAutoGroups(value); err != nil {
		return err
	}
	maxCount, _ := strconv.Atoi(value)
	maxTokenAutoGroups.Store(int64(maxCount))
	return nil
}
