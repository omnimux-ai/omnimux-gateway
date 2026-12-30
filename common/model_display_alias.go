package common

import (
	_ "embed"
	"maps"
	"net"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
)

//go:embed cn_model_compliance.json
var cnModelComplianceRaw []byte

type cnModelComplianceEntry struct {
	CanonicalID      string   `json:"canonical_id"`
	DisplayName      string   `json:"display_name"`
	WireKey          string   `json:"wire_id"`
	Aliases          []string `json:"aliases"`
	HiddenFromPublic bool     `json:"hidden_from_public"`
}

type cnModelComplianceCatalog struct {
	SchemaVersion         int                      `json:"schema_version"`
	DefaultCNHostSuffixes []string                 `json:"default_cn_host_suffixes"`
	ForbiddenDisplayTerms []string                 `json:"forbidden_display_terms"`
	PreservedPrefixes     []string                 `json:"preserved_prefixes"`
	Models                []cnModelComplianceEntry `json:"models"`
}

type modelDisplayAliasTable struct {
	aliases map[string]string
	pattern *regexp.Regexp
}

type modelComplianceState struct {
	explicitDisplay    modelDisplayAliasTable
	embeddedDisplay    modelDisplayAliasTable
	combinedDisplay    modelDisplayAliasTable
	canonicalToWire    map[string]string
	wireToCanonical    map[string]string
	hiddenFromCNPublic map[string]struct{}
	defaultCNHosts     []string
	extraCNHosts       []string
	forceCompliance    bool
	forceWireRewrite   bool
}

var (
	modelDisplayAliasOnce  sync.Once
	modelDisplayAliasMu    sync.RWMutex
	modelComplianceCurrent modelComplianceState
)

func compileAliasTable(aliases map[string]string) modelDisplayAliasTable {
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

func parseHostSuffixList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		h := normalizeHostname(part)
		h = strings.TrimPrefix(h, ".")
		if h == "" {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}

func normalizeHostname(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	trimmed = strings.Trim(strings.TrimSpace(trimmed), "[]")
	return strings.TrimSuffix(trimmed, ".")
}

func parseEnvBoolTrue(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func buildEmbeddedComplianceState(explicitRaw, wireRaw, hostsRaw string, forceCompliance, forceWireRewrite bool) modelComplianceState {
	var catalog cnModelComplianceCatalog
	if err := Unmarshal(cnModelComplianceRaw, &catalog); err != nil {
		SysLog(LogText("embedded cn_model_compliance.json is invalid: %v", err))
	}
	embeddedAliases := make(map[string]string, len(catalog.Models)*2)
	canonicalToWire := make(map[string]string, len(catalog.Models)*2)
	wireToCanonical := make(map[string]string, len(catalog.Models))
	hiddenFromCNPublic := make(map[string]struct{})

	for _, entry := range catalog.Models {
		cid := strings.ToLower(strings.TrimSpace(entry.CanonicalID))
		disp := strings.TrimSpace(entry.DisplayName)
		wire := strings.ToLower(strings.TrimSpace(entry.WireKey))
		if cid == "" {
			continue
		}
		if entry.HiddenFromPublic {
			hiddenFromCNPublic[cid] = struct{}{}
		}
		if disp != "" {
			embeddedAliases[cid] = disp
		}
		if wire != "" {
			canonicalToWire[cid] = wire
			wireToCanonical[wire] = cid
			// Also map wire key to display name so free-text error replacements catch either form.
			if disp != "" {
				embeddedAliases[wire] = disp
			}
		}
		for _, alt := range entry.Aliases {
			ak := strings.ToLower(strings.TrimSpace(alt))
			if ak == "" {
				continue
			}
			if entry.HiddenFromPublic {
				hiddenFromCNPublic[ak] = struct{}{}
			}
			if disp != "" {
				embeddedAliases[ak] = disp
			}
			if wire != "" {
				canonicalToWire[ak] = wire
			}
		}
	}

	if extraWire := ParseModelDisplayAliases(wireRaw); len(extraWire) > 0 {
		for k, v := range extraWire {
			lk := strings.ToLower(strings.TrimSpace(k))
			lv := strings.ToLower(strings.TrimSpace(v))
			if lk == "" || lv == "" {
				continue
			}
			if oldWire, ok := canonicalToWire[lk]; ok && oldWire != lv {
				if wireToCanonical[oldWire] == lk {
					delete(wireToCanonical, oldWire)
				}
			}
			canonicalToWire[lk] = lv
			wireToCanonical[lv] = lk
			if disp := embeddedAliases[lk]; disp != "" {
				embeddedAliases[lv] = disp
			}
		}
	}

	explicitAliases := ParseModelDisplayAliases(explicitRaw)
	combinedAliases := make(map[string]string, len(embeddedAliases)+len(explicitAliases))
	maps.Copy(combinedAliases, embeddedAliases)
	maps.Copy(combinedAliases, explicitAliases)

	defaultHosts := make([]string, 0, len(catalog.DefaultCNHostSuffixes))
	for _, h := range catalog.DefaultCNHostSuffixes {
		nh := strings.TrimPrefix(normalizeHostname(h), ".")
		if nh != "" {
			defaultHosts = append(defaultHosts, nh)
		}
	}

	return modelComplianceState{
		explicitDisplay:    compileAliasTable(explicitAliases),
		embeddedDisplay:    compileAliasTable(embeddedAliases),
		combinedDisplay:    compileAliasTable(combinedAliases),
		canonicalToWire:    canonicalToWire,
		wireToCanonical:    wireToCanonical,
		hiddenFromCNPublic: hiddenFromCNPublic,
		defaultCNHosts:     defaultHosts,
		extraCNHosts:       parseHostSuffixList(hostsRaw),
		forceCompliance:    forceCompliance,
		forceWireRewrite:   forceWireRewrite,
	}
}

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

func loadModelComplianceState() modelComplianceState {
	modelDisplayAliasOnce.Do(func() {
		state := buildEmbeddedComplianceState(
			os.Getenv("MODEL_DISPLAY_ALIASES_JSON"),
			os.Getenv("MODEL_WIRE_ALIASES_JSON"),
			os.Getenv("MODEL_COMPLIANCE_HOSTS"),
			parseEnvBoolTrue("CN_MODEL_COMPLIANCE_MODE"),
			parseEnvBoolTrue("MODEL_WIRE_REWRITE"),
		)
		modelDisplayAliasMu.Lock()
		modelComplianceCurrent = state
		modelDisplayAliasMu.Unlock()
	})
	modelDisplayAliasMu.RLock()
	defer modelDisplayAliasMu.RUnlock()
	return modelComplianceCurrent
}

// SetModelDisplayAliasesForTest overrides the process-wide explicit alias table
// for tests and returns a cleanup function that restores the previous state.
func SetModelDisplayAliasesForTest(aliases map[string]string) func() {
	modelDisplayAliasOnce.Do(func() {})
	modelDisplayAliasMu.Lock()
	prev := modelComplianceCurrent
	next := prev
	next.explicitDisplay = compileAliasTable(aliases)
	if len(next.canonicalToWire) == 0 && len(next.wireToCanonical) == 0 {
		embedded := buildEmbeddedComplianceState("", "", "", false, false)
		next.embeddedDisplay = embedded.embeddedDisplay
		next.canonicalToWire = embedded.canonicalToWire
		next.wireToCanonical = embedded.wireToCanonical
		next.hiddenFromCNPublic = embedded.hiddenFromCNPublic
		next.defaultCNHosts = embedded.defaultCNHosts
	}
	combined := make(map[string]string, len(next.embeddedDisplay.aliases)+len(next.explicitDisplay.aliases))
	maps.Copy(combined, next.embeddedDisplay.aliases)
	maps.Copy(combined, next.explicitDisplay.aliases)
	next.combinedDisplay = compileAliasTable(combined)
	modelComplianceCurrent = next
	modelDisplayAliasMu.Unlock()
	return func() {
		modelDisplayAliasMu.Lock()
		modelComplianceCurrent = prev
		modelDisplayAliasMu.Unlock()
	}
}

// SetModelComplianceForTest overrides compliance host/mode/wire settings for tests.
func SetModelComplianceForTest(aliases map[string]string, extraHosts []string, forceCompliance, forceWireRewrite bool) func() {
	modelDisplayAliasOnce.Do(func() {})
	modelDisplayAliasMu.Lock()
	prev := modelComplianceCurrent
	next := buildEmbeddedComplianceState("", "", strings.Join(extraHosts, ","), forceCompliance, forceWireRewrite)
	explicit := normalizeModelDisplayAliases(aliases)
	next.explicitDisplay = compileAliasTable(explicit)
	combined := make(map[string]string, len(next.embeddedDisplay.aliases)+len(explicit))
	maps.Copy(combined, next.embeddedDisplay.aliases)
	maps.Copy(combined, explicit)
	next.combinedDisplay = compileAliasTable(combined)
	modelComplianceCurrent = next
	modelDisplayAliasMu.Unlock()
	return func() {
		modelDisplayAliasMu.Lock()
		modelComplianceCurrent = prev
		modelDisplayAliasMu.Unlock()
	}
}

// IsModelComplianceHost reports whether host matches a configured CN compliance domain suffix.
func IsModelComplianceHost(host string) bool {
	nh := normalizeHostname(host)
	if nh == "" {
		return false
	}
	state := loadModelComplianceState()
	for _, suffix := range state.defaultCNHosts {
		if nh == suffix || strings.HasSuffix(nh, "."+suffix) {
			return true
		}
	}
	for _, suffix := range state.extraCNHosts {
		if nh == suffix || strings.HasSuffix(nh, "."+suffix) {
			return true
		}
	}
	return false
}

// HasModelDisplayAliases reports whether any explicit model display alias override is active.
func HasModelDisplayAliases() bool {
	return len(loadModelComplianceState().explicitDisplay.aliases) > 0
}

// ModelComplianceActiveForHost reports whether CN model compliance mode is active
// for the given request Host (via env mode or CN host suffix). Explicit
// MODEL_DISPLAY_ALIASES_JSON overrides alone do not enable CN wire metadata or
// brand stripping on non-CN hosts.
func ModelComplianceActiveForHost(host string) bool {
	state := loadModelComplianceState()
	return state.forceCompliance || IsModelComplianceHost(host)
}

// ShouldRewriteWireModelNames reports whether outbound model_name/id fields should
// be rewritten to om-*-cn wire keys for the current request.
func ShouldRewriteWireModelNames(host, headerValue, queryValue string) bool {
	state := loadModelComplianceState()
	if state.forceWireRewrite || IsModelComplianceHost(host) {
		return true
	}
	hv := strings.ToLower(strings.TrimSpace(headerValue))
	if hv == "1" || hv == "true" || hv == "yes" || hv == "on" {
		return true
	}
	qv := strings.ToLower(strings.TrimSpace(queryValue))
	return qv == "1" || qv == "true" || qv == "yes" || qv == "on"
}

// EmbeddedModelDisplayAlias returns the host-independent Om display alias from the
// embedded compliance catalog (or explicit override if present), or "".
func EmbeddedModelDisplayAlias(modelName string) string {
	key := strings.ToLower(strings.TrimSpace(modelName))
	if key == "" {
		return ""
	}
	state := loadModelComplianceState()
	if alias := state.explicitDisplay.aliases[key]; alias != "" {
		return alias
	}
	return state.embeddedDisplay.aliases[key]
}

// IsHiddenFromCNPublic reports whether modelName is flagged hidden_from_public in
// the CN model compliance catalog.
func IsHiddenFromCNPublic(modelName string) bool {
	key := strings.ToLower(strings.TrimSpace(modelName))
	if key == "" {
		return false
	}
	_, hidden := loadModelComplianceState().hiddenFromCNPublic[key]
	return hidden
}

// ModelDisplayAlias returns the explicit display alias override for modelName, or "".
func ModelDisplayAlias(modelName string) string {
	state := loadModelComplianceState()
	if len(state.explicitDisplay.aliases) == 0 {
		return ""
	}
	return state.explicitDisplay.aliases[strings.ToLower(strings.TrimSpace(modelName))]
}

// ModelDisplayAliasForHost returns the active display alias for modelName on host.
// Explicit MODEL_DISPLAY_ALIASES_JSON entries win over embedded Om defaults.
func ModelDisplayAliasForHost(host, modelName string) string {
	key := strings.ToLower(strings.TrimSpace(modelName))
	if key == "" {
		return ""
	}
	state := loadModelComplianceState()
	if alias := state.explicitDisplay.aliases[key]; alias != "" {
		return alias
	}
	if !state.forceCompliance && !IsModelComplianceHost(host) {
		return ""
	}
	return state.embeddedDisplay.aliases[key]
}

// ModelWireAlias returns the CN wire key (e.g. om-image-2.6-cn) for a canonical model ID, or "".
func ModelWireAlias(modelName string) string {
	key := strings.ToLower(strings.TrimSpace(modelName))
	if key == "" {
		return ""
	}
	state := loadModelComplianceState()
	return state.canonicalToWire[key]
}

// ResolveModelWireAlias translates an inbound CN wire key (e.g. om-image-2.6-cn or
// om-image-2.6-cn@group) back to its canonical internal model ID. Unknown values are
// returned unchanged so existing canonical callers remain fully compatible.
func ResolveModelWireAlias(modelName string) string {
	trimmed := strings.TrimSpace(modelName)
	if trimmed == "" {
		return modelName
	}
	var (
		base     = trimmed
		suffix   string
		hasGroup bool
	)
	if idx := strings.LastIndex(trimmed, "@"); idx > 0 && idx < len(trimmed)-1 {
		base = trimmed[:idx]
		suffix = trimmed[idx+1:]
		hasGroup = true
	}
	state := loadModelComplianceState()
	canonical, ok := state.wireToCanonical[strings.ToLower(strings.TrimSpace(base))]
	if !ok || canonical == "" {
		return modelName
	}
	if hasGroup && strings.TrimSpace(suffix) != "" {
		return canonical + "@" + strings.TrimSpace(suffix)
	}
	return canonical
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

func applyAliasTable(table modelDisplayAliasTable, text string) string {
	if text == "" || table.pattern == nil {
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

// ApplyModelDisplayAliases replaces explicitly configured model IDs inside user-facing
// text in a single pass using exact UTF-8 byte offsets and model-ID token boundaries.
func ApplyModelDisplayAliases(text string) string {
	return applyAliasTable(loadModelComplianceState().explicitDisplay, text)
}

// ApplyModelDisplayAliasesForHost performs a single-pass replacement using explicit
// aliases, or explicit merged over embedded Om defaults when CN compliance is active.
func ApplyModelDisplayAliasesForHost(host, text string) string {
	if text == "" {
		return text
	}
	state := loadModelComplianceState()
	if state.forceCompliance || IsModelComplianceHost(host) {
		return applyAliasTable(state.combinedDisplay, text)
	}
	return applyAliasTable(state.explicitDisplay, text)
}
