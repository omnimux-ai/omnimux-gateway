package common

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

type modelDisplayAliasTable struct {
	aliases map[string]string
	pattern *regexp.Regexp
}

var (
	modelDisplayAliasOnce  sync.Once
	modelDisplayAliasMu    sync.RWMutex
	modelDisplayAliasState modelDisplayAliasTable
)

// ParseModelDisplayAliases parses a JSON object mapping model IDs to user-facing
// display aliases. Empty or invalid input returns nil so deployments without
// overrides keep upstream names unchanged.
func ParseModelDisplayAliases(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var parsed map[string]string
	if err := Unmarshal([]byte(trimmed), &parsed); err != nil {
		SysLog(LogText("MODEL_DISPLAY_ALIASES_JSON is invalid and ignored: %v", err))
		return nil
	}
	return normalizeModelDisplayAliases(parsed)
}

func normalizeModelDisplayAliases(raw map[string]string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	// Sort original keys before lowercasing so case-colliding keys resolve deterministically.
	origKeys := make([]string, 0, len(raw))
	for k := range raw {
		origKeys = append(origKeys, k)
	}
	sort.Strings(origKeys)

	out := make(map[string]string, len(origKeys))
	for _, orig := range origKeys {
		k := strings.ToLower(strings.TrimSpace(orig))
		v := strings.TrimSpace(raw[orig])
		if k == "" || v == "" {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func compileModelDisplayAliases(aliases map[string]string) modelDisplayAliasTable {
	norm := normalizeModelDisplayAliases(aliases)
	if len(norm) == 0 {
		return modelDisplayAliasTable{}
	}
	keys := make([]string, 0, len(norm))
	for k := range norm {
		keys = append(keys, k)
	}
	// Longer keys come first so prefixes (e.g. model-2) do not match before longer IDs (model-2-lite).
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})

	var expr strings.Builder
	expr.WriteString("(?i)(?:")
	for i, k := range keys {
		if i > 0 {
			expr.WriteByte('|')
		}
		expr.WriteString(regexp.QuoteMeta(k))
	}
	expr.WriteByte(')')
	return modelDisplayAliasTable{
		aliases: norm,
		pattern: regexp.MustCompile(expr.String()),
	}
}

func loadModelDisplayAliases() modelDisplayAliasTable {
	modelDisplayAliasOnce.Do(func() {
		table := compileModelDisplayAliases(ParseModelDisplayAliases(os.Getenv("MODEL_DISPLAY_ALIASES_JSON")))
		modelDisplayAliasMu.Lock()
		modelDisplayAliasState = table
		modelDisplayAliasMu.Unlock()
	})
	modelDisplayAliasMu.RLock()
	defer modelDisplayAliasMu.RUnlock()
	return modelDisplayAliasState
}

// SetModelDisplayAliasesForTest overrides the process-wide alias table for tests
// and returns a cleanup function that restores the previous state.
func SetModelDisplayAliasesForTest(aliases map[string]string) func() {
	modelDisplayAliasOnce.Do(func() {})
	modelDisplayAliasMu.Lock()
	prev := modelDisplayAliasState
	modelDisplayAliasState = compileModelDisplayAliases(aliases)
	modelDisplayAliasMu.Unlock()
	return func() {
		modelDisplayAliasMu.Lock()
		modelDisplayAliasState = prev
		modelDisplayAliasMu.Unlock()
	}
}

// HasModelDisplayAliases reports whether any model display alias override is active.
func HasModelDisplayAliases() bool {
	return len(loadModelDisplayAliases().aliases) > 0
}

// ModelDisplayAlias returns the configured display alias for modelName, or "".
func ModelDisplayAlias(modelName string) string {
	table := loadModelDisplayAliases()
	if len(table.aliases) == 0 {
		return ""
	}
	return table.aliases[strings.ToLower(strings.TrimSpace(modelName))]
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func isModelTokenChar(b byte) bool {
	return isASCIIAlphaNum(b) || b == '_' || b == '-'
}

func hasValidModelTokenBoundaries(text string, start, end int) bool {
	if start > 0 {
		prev := text[start-1]
		if isModelTokenChar(prev) || (prev == '.' && start >= 2 && isASCIIAlphaNum(text[start-2])) {
			return false
		}
	}
	if end < len(text) {
		next := text[end]
		if isModelTokenChar(next) || (next == '.' && end+1 < len(text) && isASCIIAlphaNum(text[end+1])) {
			return false
		}
	}
	return true
}

// ApplyModelDisplayAliases replaces configured model IDs inside user-facing text
// in a single pass using exact UTF-8 byte offsets from the input string and
// model-ID token boundaries. Replacement values are never rescanned.
func ApplyModelDisplayAliases(text string) string {
	if text == "" {
		return text
	}
	table := loadModelDisplayAliases()
	if table.pattern == nil {
		return text
	}
	matches := table.pattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text
	}

	var b strings.Builder
	b.Grow(len(text))
	cursor := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		b.WriteString(text[cursor:start])
		if hasValidModelTokenBoundaries(text, start, end) {
			if alias, ok := table.aliases[strings.ToLower(text[start:end])]; ok {
				b.WriteString(alias)
			} else {
				b.WriteString(text[start:end])
			}
		} else {
			b.WriteString(text[start:end])
		}
		cursor = end
	}
	b.WriteString(text[cursor:])
	return b.String()
}
