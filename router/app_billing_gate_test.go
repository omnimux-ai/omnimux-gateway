package router

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type appRouteBillingKind string

const (
	appBillingUnified appRouteBillingKind = "unified"
	appBillingExempt  appRouteBillingKind = "exempt"
)

type appRouteBillingRule struct {
	kind   appRouteBillingKind
	reason string
}

// appRouteBillingCatalog classifies every route registered under
// /api/influencer/v1/* and /api/research/v1/*. Adding a new App-reachable
// endpoint requires declaring whether it charges through unified App Billing
// or is exempt with an explicit reason.
var appRouteBillingCatalog = map[string]appRouteBillingRule{
	// Billable influencer endpoints (must set constant.ContextKeyAppBillingSurface).
	"POST /api/influencer/v1/characters":                    {kind: appBillingUnified, reason: "charges image generation via unified app billing"},
	"POST /api/influencer/v1/characters/:task_id/multiview": {kind: appBillingUnified, reason: "charges multi-view generation via unified app billing"},
	"POST /api/influencer/v1/styling":                       {kind: appBillingUnified, reason: "charges styling generation via unified app billing"},
	"POST /api/influencer/v1/style-extracts":                {kind: appBillingUnified, reason: "charges style extraction via unified app billing"},
	"POST /api/influencer/v1/videos":                        {kind: appBillingUnified, reason: "charges video generation via unified app billing"},
	"POST /api/influencer/v1/upscales":                      {kind: appBillingUnified, reason: "charges image/video upscale via unified app billing"},

	// Billable research endpoints (must invoke makeResearchChargeCallback).
	"POST /api/research/v1/video":      {kind: appBillingUnified, reason: "charges video link extraction via unified app billing"},
	"POST /api/research/v1/transcript": {kind: appBillingUnified, reason: "charges transcript/ASR extraction via unified app billing"},
	"POST /api/research/v1/search":     {kind: appBillingUnified, reason: "charges research search via unified app billing"},
	"POST /api/research/v1/channel":    {kind: appBillingUnified, reason: "charges channel lookup via unified app billing"},
	"POST /api/research/v1/comments":   {kind: appBillingUnified, reason: "charges comment lookup via unified app billing"},

	// Read-only catalog, discovery, task/request polling, and signed media proxy.
	"GET /api/influencer/v1/options":                  {kind: appBillingExempt, reason: "read-only capability options"},
	"GET /api/influencer/v1/characters":               {kind: appBillingExempt, reason: "read-only owner character list"},
	"GET /api/influencer/v1/characters/:task_id":      {kind: appBillingExempt, reason: "read-only owner character detail"},
	"GET /api/influencer/v1/recreations/:task_id":     {kind: appBillingExempt, reason: "read-only recreation analysis polling"},
	"GET /api/influencer/v1/tasks":                    {kind: appBillingExempt, reason: "read-only owner task list"},
	"GET /api/influencer/v1/tasks/:task_id":           {kind: appBillingExempt, reason: "read-only owner task detail"},
	"GET /api/influencer/v1/tasks/:task_id/artifacts": {kind: appBillingExempt, reason: "read-only owner artifact list"},
	"GET /api/influencer/v1/requests/:request_id":     {kind: appBillingExempt, reason: "read-only idempotent request receipt"},
	"POST /api/influencer/v1/files/status":            {kind: appBillingExempt, reason: "read-only uploaded file status check"},
	"GET /api/influencer/v1/explore/feed":             {kind: appBillingExempt, reason: "read-only explore feed"},
	"GET /api/influencer/v1/explore/search":           {kind: appBillingExempt, reason: "read-only template search"},
	"GET /api/influencer/v1/explore/search/hot":       {kind: appBillingExempt, reason: "read-only hot search terms"},
	"GET /api/influencer/v1/explore/favorites":        {kind: appBillingExempt, reason: "read-only favorites list"},
	"GET /api/influencer/v1/profile/preferences":      {kind: appBillingExempt, reason: "read-only user preferences"},
	"GET /api/research/v1/media":                      {kind: appBillingExempt, reason: "capability-signed media proxy stream"},
	"HEAD /api/research/v1/media":                     {kind: appBillingExempt, reason: "capability-signed media proxy header probe"},

	// Billing and referral ledger management and verified store webhooks.
	"GET /api/influencer/v1/billing/catalog":          {kind: appBillingExempt, reason: "read-only app billing SKU catalog"},
	"GET /api/influencer/v1/billing/me":               {kind: appBillingExempt, reason: "read-only app billing wallet balance"},
	"GET /api/influencer/v1/billing/orders":           {kind: appBillingExempt, reason: "read-only app billing order history"},
	"POST /api/influencer/v1/billing/apple/verify":    {kind: appBillingExempt, reason: "Apple StoreKit 2 receipt verification endpoint"},
	"POST /api/influencer/v1/billing/apple/restore":   {kind: appBillingExempt, reason: "Apple StoreKit 2 purchase restore endpoint"},
	"POST /api/influencer/v1/billing/webhooks/apple":  {kind: appBillingExempt, reason: "cryptographically verified Apple ASN webhook"},
	"POST /api/influencer/v1/billing/webhooks/wechat": {kind: appBillingExempt, reason: "cryptographically verified WeChat billing webhook"},
	"GET /api/influencer/v1/referral/me":              {kind: appBillingExempt, reason: "read-only referral summary"},
	"POST /api/influencer/v1/referral/bind":           {kind: appBillingExempt, reason: "non-billed referral code binding"},

	// Free / rate-limited analysis, preferences, favorites, and telemetry writes.
	"GET /api/influencer/v1/tasks/:task_id/caption":           {kind: appBillingExempt, reason: "owned work caption availability lookup"},
	"POST /api/influencer/v1/tasks/:task_id/caption":          {kind: appBillingExempt, reason: "rate-limited work caption rewrite without quota charge"},
	"POST /api/influencer/v1/videos/inspect":                  {kind: appBillingExempt, reason: "free local media metadata inspection"},
	"POST /api/influencer/v1/link-imports":                    {kind: appBillingExempt, reason: "rate-limited link import telemetry without direct charge"},
	"POST /api/influencer/v1/recreations/analyze":             {kind: appBillingExempt, reason: "rate-limited planner analysis without quota charge"},
	"POST /api/influencer/v1/profile/analyze-screenshot":      {kind: appBillingExempt, reason: "rate-limited screenshot analysis without quota charge"},
	"PUT /api/influencer/v1/profile":                          {kind: appBillingExempt, reason: "non-billed user display name update"},
	"PUT /api/influencer/v1/profile/preferences":              {kind: appBillingExempt, reason: "non-billed user preference update"},
	"PUT /api/influencer/v1/explore/favorites/:templateId":    {kind: appBillingExempt, reason: "non-billed favorite write"},
	"DELETE /api/influencer/v1/explore/favorites/:templateId": {kind: appBillingExempt, reason: "non-billed favorite delete"},
	"POST /api/influencer/v1/explore/search/queries":          {kind: appBillingExempt, reason: "non-billed search demand telemetry"},
	"POST /api/influencer/v1/events/batch":                    {kind: appBillingExempt, reason: "non-billed feed event telemetry batch"},
}

var legacyQuotaMutatorAllowlist = map[string][]string{
	"service/funding_source.go":  {"SettleWalletQuota", "TryReserveUserQuota"},
	"service/billing_session.go": {"DecreaseUserQuota"},
	"service/billing.go":         {"PostConsumeQuota"},
	"service/quota.go":           {"PostConsumeQuota", "SettleWalletQuota", "TryReserveUserQuota"},
	"service/task_billing.go":    {"DecreaseUserQuota"},
	"service/midjourney.go":      {"DecreaseUserQuota"},
	"service/violation_fee.go":   {"PostConsumeQuota"},
}

func parseControllerFuncDecls(t *testing.T) map[string]*ast.FuncDecl {
	t.Helper()
	files, err := filepath.Glob("../controller/*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	funcs := make(map[string]*ast.FuncDecl)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		require.NoError(t, err, file)
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil {
				continue
			}
			funcs[fn.Name.Name] = fn
		}
	}
	return funcs
}

func astContainsIdent(node ast.Node, target string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		ident, ok := n.(*ast.Ident)
		if ok && ident.Name == target {
			found = true
			return false
		}
		return true
	})
	return found
}

func astCallsLocalFunc(node ast.Node, target string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if ok && ident.Name == target {
			found = true
			return false
		}
		return true
	})
	return found
}

func astCallsQualifiedFunc(node ast.Node, pkgName, funcName string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != funcName {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if ok && ident.Name == pkgName {
			found = true
			return false
		}
		return true
	})
	return found
}

func controllerHandlerBaseName(fullHandler string) string {
	idx := strings.LastIndex(fullHandler, ".controller.")
	if idx >= 0 {
		return fullHandler[idx+len(".controller."):]
	}
	idx = strings.LastIndex(fullHandler, "/controller.")
	if idx >= 0 {
		return fullHandler[idx+len("/controller."):]
	}
	if after, ok := strings.CutPrefix(fullHandler, "controller."); ok {
		return after
	}
	return fullHandler
}

func TestAppReachableRoutesDeclareBillingClassification(t *testing.T) {
	engine := newAccessTokenScopeTestEngine(t)
	controllerFuncs := parseControllerFuncDecls(t)

	registered := make(map[string]string)
	for _, route := range engine.Routes() {
		if !strings.HasPrefix(route.Path, "/api/influencer/v1/") && !strings.HasPrefix(route.Path, "/api/research/v1/") {
			continue
		}
		key := route.Method + " " + route.Path
		registered[key] = route.Handler
		rule, ok := appRouteBillingCatalog[key]
		assert.True(t, ok, "App-reachable route %s must be classified in appRouteBillingCatalog (wire unified App Billing if billable, or mark exempt with reason)", key)
		if !ok {
			continue
		}
		assert.NotEmpty(t, strings.TrimSpace(rule.reason), "route %s must declare a non-empty billing classification reason", key)
		if rule.kind != appBillingUnified {
			continue
		}
		handlerName := controllerHandlerBaseName(route.Handler)
		fn, found := controllerFuncs[handlerName]
		require.True(t, found, "handler %s for billable route %s not found in controller/*.go", handlerName, key)
		if strings.HasPrefix(route.Path, "/api/influencer/v1/") {
			assert.True(t, astContainsIdent(fn.Body, "ContextKeyAppBillingSurface"),
				"billable influencer route %s handler %s must set constant.ContextKeyAppBillingSurface", key, handlerName)
		} else {
			assert.True(t, astCallsLocalFunc(fn.Body, "makeResearchChargeCallback"),
				"billable research route %s handler %s must invoke makeResearchChargeCallback", key, handlerName)
		}
	}

	for key, rule := range appRouteBillingCatalog {
		_, exists := registered[key]
		assert.True(t, exists, "appRouteBillingCatalog entry %s is no longer registered", key)
		assert.True(t, rule.kind == appBillingUnified || rule.kind == appBillingExempt, "invalid billing kind %q for %s", rule.kind, key)
	}

	chargeFn, ok := controllerFuncs["makeResearchChargeCallback"]
	require.True(t, ok, "controller.makeResearchChargeCallback not found")
	assert.True(t, astCallsLocalFunc(chargeFn.Body, "resolveResearchBillingSurface"),
		"makeResearchChargeCallback must resolve app billing surface via resolveResearchBillingSurface")
	assert.True(t, astContainsIdent(chargeFn.Body, "AppBillingSurface"),
		"makeResearchChargeCallback must assign AppBillingSurface on RelayInfo")
	assert.True(t, astCallsQualifiedFunc(chargeFn.Body, "service", "PreConsumeBilling"),
		"makeResearchChargeCallback must charge through service.PreConsumeBilling")
}

func TestNoDirectLegacyQuotaBypassInBusinessCode(t *testing.T) {
	fset := token.NewFileSet()
	seenAllowed := make(map[string]map[string]bool)
	for rel, names := range legacyQuotaMutatorAllowlist {
		seenAllowed[rel] = make(map[string]bool, len(names))
	}

	roots := []string{"../controller", "../service", "../relay"}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			rel := filepath.ToSlash(strings.TrimPrefix(path, "../"))
			parsed, err := parser.ParseFile(fset, path, nil, 0)
			require.NoError(t, err, rel)

			allowed := legacyQuotaMutatorAllowlist[rel]
			inServicePkg := parsed.Name != nil && parsed.Name.Name == "service"

			ast.Inspect(parsed, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				var forbiddenName string
				switch fun := call.Fun.(type) {
				case *ast.SelectorExpr:
					pkg, ok := fun.X.(*ast.Ident)
					if !ok {
						return true
					}
					switch pkg.Name {
					case "model":
						switch fun.Sel.Name {
						case "DecreaseUserQuota", "TryReserveUserQuota", "SettleWalletQuota":
							forbiddenName = fun.Sel.Name
						}
					case "service":
						if fun.Sel.Name == "PostConsumeQuota" {
							forbiddenName = fun.Sel.Name
						}
					}
				case *ast.Ident:
					if inServicePkg && fun.Name == "PostConsumeQuota" {
						forbiddenName = fun.Name
					}
				}
				if forbiddenName == "" {
					return true
				}
				if slices.Contains(allowed, forbiddenName) {
					seenAllowed[rel][forbiddenName] = true
					return true
				}
				pos := fset.Position(call.Pos())
				assert.Failf(t, "legacy direct wallet quota mutation",
					"%s:%d calls %s directly; route charges through service.PreConsumeBilling or service.NewBillingSession with AppBillingSurface",
					rel, pos.Line, forbiddenName)
				return true
			})

			if strings.HasPrefix(rel, "controller/") {
				for _, decl := range parsed.Decls {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Body == nil {
						continue
					}
					callsUnified := astCallsQualifiedFunc(fn.Body, "service", "PreConsumeBilling") ||
						astCallsQualifiedFunc(fn.Body, "service", "NewBillingSession") ||
						astCallsQualifiedFunc(fn.Body, "service", "CheckTaskFundingAvailability")
					if callsUnified && !astContainsIdent(fn.Body, "AppBillingSurface") {
						assert.Failf(t, "controller billing surface not wired",
							"%s function %s calls unified billing without referencing AppBillingSurface",
							rel, fn.Name.Name)
					}
				}
			}
			return nil
		})
		require.NoError(t, err, root)
	}

	for rel, expectedNames := range legacyQuotaMutatorAllowlist {
		for _, name := range expectedNames {
			assert.True(t, seenAllowed[rel][name],
				"stale legacyQuotaMutatorAllowlist entry %s: %s no longer appears", rel, name)
		}
	}
}
