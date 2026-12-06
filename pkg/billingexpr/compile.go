package billingexpr

import (
	"fmt"
	"maps"
	"math"
	"strings"
	"sync"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
	"github.com/expr-lang/expr/vm"
)

const maxCacheSize = 256

// DefaultExprVersion is used when an expression string has no version prefix.
const DefaultExprVersion = 1

const (
	requestRuleTraceFunction    = "_trace"
	requestRuleTraceIntFunction = "_trace_int"
)

// ParseExprVersion extracts the version tag and body from an expression string.
// Format: "v1:tier(...)" → version=1, body="tier(...)".
// No prefix defaults to DefaultExprVersion.
func ParseExprVersion(exprStr string) (version int, body string) {
	if strings.HasPrefix(exprStr, "v1:") {
		return 1, exprStr[3:]
	}
	return DefaultExprVersion, exprStr
}

// requestRulePatcher adds trace side effects to existing request multipliers
// without changing the stored expression or its numeric result.
type requestRulePatcher struct {
	requestRules         []RequestRuleTrace
	restrictedIdentifier string
}

func (p *requestRulePatcher) Visit(node *ast.Node) {
	if identifier, ok := (*node).(*ast.IdentifierNode); ok {
		switch identifier.Value {
		case requestRuleTraceFunction, requestRuleTraceIntFunction:
			p.restrictedIdentifier = identifier.Value
		}
		return
	}

	conditional, ok := (*node).(*ast.ConditionalNode)
	if !ok || !conditional.Ternary || !usesRequestProbe(conditional.Cond) {
		return
	}
	multiplier, ok := requestRuleNumber(conditional.Exp1)
	fallback, fallbackOK := requestRuleNumber(conditional.Exp2)
	if !ok || !fallbackOK || fallback != 1 {
		return
	}

	ruleIndex := len(p.requestRules)
	p.requestRules = append(p.requestRules, RequestRuleTrace{
		Cond:       conditional.Cond.String(),
		Multiplier: multiplier,
	})

	traceFunction := requestRuleTraceFunction
	var multiplierNode ast.Node = &ast.FloatNode{Value: multiplier}
	if _, multiplierIsInt := conditional.Exp1.(*ast.IntegerNode); multiplierIsInt {
		if _, fallbackIsInt := conditional.Exp2.(*ast.IntegerNode); fallbackIsInt {
			traceFunction = requestRuleTraceIntFunction
			multiplierNode = conditional.Exp1
		}
	}

	ast.Patch(node, &ast.CallNode{
		Callee: &ast.IdentifierNode{Value: traceFunction},
		Arguments: []ast.Node{
			&ast.IntegerNode{Value: ruleIndex},
			conditional.Cond,
			multiplierNode,
		},
	})
}

func requestRuleNumber(node ast.Node) (float64, bool) {
	switch value := node.(type) {
	case *ast.IntegerNode:
		return float64(value.Value), true
	case *ast.FloatNode:
		return value.Value, true
	default:
		return 0, false
	}
}

func usesRequestProbe(node ast.Node) bool {
	return ast.Find(node, func(node ast.Node) bool {
		identifier, ok := node.(*ast.IdentifierNode)
		if !ok {
			return false
		}
		switch identifier.Value {
		case "param", "header", "hour", "minute", "weekday", "month", "day":
			return true
		default:
			return false
		}
	}) != nil
}

type cachedEntry struct {
	prog                 *vm.Program
	usedVars             map[string]bool
	usedUsageKeys        map[string]bool
	conditionalUsageKeys map[string]bool
	requestRules         []RequestRuleTrace
	version              int
	fixedPricing         bool
	usesRequestProbes    bool
	hasConditionals      bool
	hasDynamicUsageKey   bool
}

// ExprFeatures describes read-only AST properties of a compiled billing expression.
type ExprFeatures struct {
	FixedPricing         bool
	UsesTokenVars        bool
	UsesRequestProbes    bool
	HasConditionals      bool
	HasDynamicUsageKey   bool
	UsedVars             map[string]bool
	UsedUsageKeys        map[string]bool
	ConditionalUsageKeys map[string]bool
}

var (
	cacheMu sync.RWMutex
	cache   = make(map[string]*cachedEntry, 64)
)

// compileEnvPrototypeV1 is the v1 type-checking prototype used at compile time.
var compileEnvPrototypeV1 = map[string]any{
	"image_count": float64(1),
	"p":           float64(0),
	"c":           float64(0),
	"len":         float64(0),
	"cr":          float64(0),
	"cc":          float64(0),
	"cc1h":        float64(0),
	"img":         float64(0),
	"img_cr":      float64(0),
	"img_o":       float64(0),
	"ai":          float64(0),
	"ao":          float64(0),
	"tier":        func(string, float64) float64 { return 0 },
	"fixed":       func(float64) float64 { return 0 },
	"_trace":      func(int, bool, float64) float64 { return 1 },
	"_trace_int":  func(int, bool, int) int { return 1 },
	"header":      func(string) string { return "" },
	"param":       func(string) any { return nil },
	"u":           func(string) any { return nil },
	"has":         func(any, string) bool { return false },
	"hour":        func(string) int { return 0 },
	"minute":      func(string) int { return 0 },
	"weekday":     func(string) int { return 0 },
	"month":       func(string) int { return 0 },
	"day":         func(string) int { return 0 },
	"max":         math.Max,
	"min":         math.Min,
	"abs":         math.Abs,
	"ceil":        math.Ceil,
	"floor":       math.Floor,
}

func getCompileEnv(version int) map[string]any {
	switch version {
	default:
		return compileEnvPrototypeV1
	}
}

// CompileFromCache compiles an expression string, using a cached program when
// available. The cache is keyed by the SHA-256 hex digest of the expression.
func CompileFromCache(exprStr string) (*vm.Program, error) {
	return compileFromCacheByHash(exprStr, ExprHashString(exprStr))
}

// CompileFromCacheByHash is like CompileFromCache but accepts a pre-computed
// hash, useful when the caller already has the BillingSnapshot.ExprHash.
func CompileFromCacheByHash(exprStr, hash string) (*vm.Program, error) {
	return compileFromCacheByHash(exprStr, hash)
}

func compileFromCacheByHash(exprStr, hash string) (*vm.Program, error) {
	entry, err := compileEntryFromCacheByHash(exprStr, hash)
	if err != nil {
		return nil, err
	}
	return entry.prog, nil
}

func compileEntryFromCacheByHash(exprStr, hash string) (*cachedEntry, error) {
	cacheMu.RLock()
	if entry, ok := cache[hash]; ok {
		cacheMu.RUnlock()
		return entry, nil
	}
	cacheMu.RUnlock()

	version, body := ParseExprVersion(exprStr)
	// Validate before optimization so unreachable fixed-price branches cannot
	// bypass validation or a host's unsupported-protocol checks.
	tree, err := parser.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("expr compile error: %w", err)
	}
	fixedPricing := ast.Find(tree.Node, func(node ast.Node) bool {
		identifier, ok := node.(*ast.IdentifierNode)
		return ok && identifier.Value == "fixed"
	}) != nil
	if fixedPricing {
		if err := validateFixedPricingTree(tree.Node); err != nil {
			return nil, fmt.Errorf("expr compile error: %w", err)
		}
	}
	patcher := &requestRulePatcher{}
	prog, err := expr.Compile(body, expr.Env(getCompileEnv(version)), expr.Patch(patcher), expr.AsFloat64())
	if patcher.restrictedIdentifier != "" {
		return nil, fmt.Errorf("expr compile error: identifier %q is reserved for internal use", patcher.restrictedIdentifier)
	}
	if err != nil {
		return nil, fmt.Errorf("expr compile error: %w", err)
	}

	syntaxFeatures := inspectSyntaxFeatures(tree.Node)
	entry := &cachedEntry{
		prog:                 prog,
		usedVars:             extractUsedVars(prog),
		usedUsageKeys:        extractUsedUsageKeys(prog),
		conditionalUsageKeys: syntaxFeatures.conditionalUsageKeys,
		requestRules:         patcher.requestRules,
		version:              version,
		fixedPricing:         fixedPricing,
		usesRequestProbes:    syntaxFeatures.usesRequestProbes,
		hasConditionals:      syntaxFeatures.hasConditionals,
		hasDynamicUsageKey:   syntaxFeatures.hasDynamicUsageKey,
	}
	cacheMu.Lock()
	if len(cache) >= maxCacheSize {
		cache = make(map[string]*cachedEntry, 64)
	}
	cache[hash] = entry
	cacheMu.Unlock()

	return entry, nil
}

// ExprVersion returns the version of a cached expression. Returns DefaultExprVersion
// if the expression hasn't been compiled yet or is empty.
func ExprVersion(exprStr string) int {
	if exprStr == "" {
		return DefaultExprVersion
	}
	hash := ExprHashString(exprStr)
	cacheMu.RLock()
	if entry, ok := cache[hash]; ok {
		cacheMu.RUnlock()
		return entry.version
	}
	cacheMu.RUnlock()
	v, _ := ParseExprVersion(exprStr)
	return v
}

func extractUsedVars(prog *vm.Program) map[string]bool {
	vars := make(map[string]bool)
	node := prog.Node()
	ast.Find(node, func(n ast.Node) bool {
		if id, ok := n.(*ast.IdentifierNode); ok {
			switch id.Value {
			case requestRuleTraceFunction, requestRuleTraceIntFunction:
				return false
			}
			vars[id.Value] = true
		}
		return false
	})
	return vars
}

func extractLiteralUsageKey(call *ast.CallNode) (key string, isUsageCall bool, ok bool) {
	callee, okCallee := call.Callee.(*ast.IdentifierNode)
	if !okCallee || callee.Value != "u" {
		return "", false, false
	}
	if len(call.Arguments) != 1 {
		return "", true, false
	}
	literal, okLit := call.Arguments[0].(*ast.StringNode)
	if !okLit {
		return "", true, false
	}
	trimmed := strings.TrimSpace(literal.Value)
	if trimmed == "" {
		return "", true, false
	}
	return trimmed, true, true
}

func inspectSyntaxFeatures(root ast.Node) struct {
	usesRequestProbes    bool
	hasConditionals      bool
	hasDynamicUsageKey   bool
	conditionalUsageKeys map[string]bool
} {
	info := struct {
		usesRequestProbes    bool
		hasConditionals      bool
		hasDynamicUsageKey   bool
		conditionalUsageKeys map[string]bool
	}{
		usesRequestProbes:    usesRequestProbe(root),
		conditionalUsageKeys: make(map[string]bool),
	}
	ast.Find(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.ConditionalNode:
			info.hasConditionals = true
			ast.Find(n.Cond, func(sub ast.Node) bool {
				if call, ok := sub.(*ast.CallNode); ok {
					if key, isU, literalOK := extractLiteralUsageKey(call); isU && literalOK {
						info.conditionalUsageKeys[key] = true
					}
				}
				return false
			})
		case *ast.CallNode:
			if _, isU, literalOK := extractLiteralUsageKey(n); isU && !literalOK {
				info.hasDynamicUsageKey = true
			}
		}
		return false
	})
	return info
}

func extractUsedUsageKeys(prog *vm.Program) map[string]bool {
	keys := make(map[string]bool)
	ast.Find(prog.Node(), func(node ast.Node) bool {
		call, ok := node.(*ast.CallNode)
		if !ok {
			return false
		}
		if key, isU, literalOK := extractLiteralUsageKey(call); isU && literalOK {
			keys[key] = true
		}
		return false
	})
	return keys
}

// UsedVars returns the set of identifier names referenced by an expression.
// The result is cached alongside the compiled program. Returns nil for empty input.
func UsedVars(exprStr string) map[string]bool {
	return UsedVarsByHash(exprStr, ExprHashString(exprStr))
}

// UsedVarsByHash reuses the digest captured by the host's billing snapshot.
func UsedVarsByHash(exprStr, hash string) map[string]bool {
	if exprStr == "" {
		return nil
	}
	cacheMu.RLock()
	if entry, ok := cache[hash]; ok {
		cacheMu.RUnlock()
		return entry.usedVars
	}
	cacheMu.RUnlock()

	// Compile (and cache) to populate usedVars
	if _, err := compileFromCacheByHash(exprStr, hash); err != nil {
		return nil
	}
	cacheMu.RLock()
	entry, ok := cache[hash]
	cacheMu.RUnlock()
	if ok {
		return entry.usedVars
	}
	return nil
}

var tokenVarNames = [...]string{"p", "c", "len", "cr", "cc", "cc1h", "img", "img_cr", "img_o", "ai", "ao"}

func hasTokenVars(used map[string]bool) bool {
	for _, name := range tokenVarNames {
		if used[name] {
			return true
		}
	}
	return false
}

// UsesTokenVars reports whether an expression references any token-count
// variable (p, c, len, cr, cc, cc1h, img, img_cr, img_o, ai, ao).
// Task billing paths pass an empty TokenParams{} and must reject such
// expressions rather than evaluating them to zero.
func UsesTokenVars(exprStr string) bool {
	return hasTokenVars(UsedVars(exprStr))
}

// InspectExpr compiles (via cache) and returns cloned read-only AST metadata
// describing which pricing primitives the expression references.
func InspectExpr(exprStr string) (ExprFeatures, error) {
	if strings.TrimSpace(exprStr) == "" {
		return ExprFeatures{}, fmt.Errorf("expr compile error: empty expression")
	}
	entry, err := compileEntryFromCacheByHash(exprStr, ExprHashString(exprStr))
	if err != nil {
		return ExprFeatures{}, err
	}
	return ExprFeatures{
		FixedPricing:         entry.fixedPricing,
		UsesTokenVars:        hasTokenVars(entry.usedVars),
		UsesRequestProbes:    entry.usesRequestProbes,
		HasConditionals:      entry.hasConditionals,
		HasDynamicUsageKey:   entry.hasDynamicUsageKey,
		UsedVars:             maps.Clone(entry.usedVars),
		UsedUsageKeys:        maps.Clone(entry.usedUsageKeys),
		ConditionalUsageKeys: maps.Clone(entry.conditionalUsageKeys),
	}, nil
}

// UsedUsageKeys returns literal keys referenced by u("...") calls. Calls with
// dynamic arguments are intentionally omitted because they cannot be
// validated statically.
func UsedUsageKeys(exprStr string) map[string]bool {
	if exprStr == "" {
		return nil
	}
	hash := ExprHashString(exprStr)
	cacheMu.RLock()
	if entry, ok := cache[hash]; ok {
		cacheMu.RUnlock()
		return entry.usedUsageKeys
	}
	cacheMu.RUnlock()

	if _, err := compileFromCacheByHash(exprStr, hash); err != nil {
		return nil
	}
	cacheMu.RLock()
	entry, ok := cache[hash]
	cacheMu.RUnlock()
	if ok {
		return entry.usedUsageKeys
	}
	return nil
}

// InvalidateCache clears the compiled-expression cache.
// Called when billing rules are updated.
func InvalidateCache() {
	cacheMu.Lock()
	cache = make(map[string]*cachedEntry, 64)
	cacheMu.Unlock()
}
