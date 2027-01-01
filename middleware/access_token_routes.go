package middleware

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
)

type accessTokenRuleKind int

const (
	// accessTokenRuleScope requires the token to carry scope.
	accessTokenRuleScope accessTokenRuleKind = iota + 1
	// accessTokenRuleAny accepts every valid scoped token; the handler applies
	// its own checks.
	accessTokenRuleAny
	// accessTokenRuleSession rejects every access token, legacy ones included.
	accessTokenRuleSession
)

type accessTokenRouteRule struct {
	kind      accessTokenRuleKind
	scope     string
	anyScopes []string
}

var (
	accessTokenAnyRule     = accessTokenRouteRule{kind: accessTokenRuleAny}
	accessTokenSessionRule = accessTokenRouteRule{kind: accessTokenRuleSession}
)

func accessTokenScopeRule(scope string) accessTokenRouteRule {
	return accessTokenRouteRule{kind: accessTokenRuleScope, scope: scope}
}

func accessTokenAnyScopeRule(primary string, alternates ...string) accessTokenRouteRule {
	scopes := make([]string, 0, 1+len(alternates))
	scopes = append(scopes, primary)
	scopes = append(scopes, alternates...)
	return accessTokenRouteRule{kind: accessTokenRuleScope, scope: primary, anyScopes: scopes}
}

// accessTokenRouteRules declares the token rule of every dashboard route that
// is not guarded by RequirePermission, keyed by method and gin full path.
// Casbin-guarded routes declare themselves through
// DeclareAccessTokenPermissionRoute when they are registered.
var accessTokenRouteRules = map[string]accessTokenRouteRule{
	// router/api-router.go: top level
	"GET /api/models":                     accessTokenScopeRule("profile:read"),
	"GET /api/status/test":                accessTokenScopeRule("log:read"),
	"GET /api/pricing":                    accessTokenAnyRule,
	"GET /api/perf-metrics/summary":       accessTokenAnyRule,
	"GET /api/perf-metrics":               accessTokenAnyRule,
	"GET /api/rankings":                   accessTokenAnyRule,
	"POST /api/oauth/state":               accessTokenSessionRule,
	"POST /api/oauth/email/bind/start":    accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/email/bind/resend":   accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/email/bind":          accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/wechat/bind":         accessTokenScopeRule("account_security:write"),
	"POST /api/oauth/telegram/bind/start": accessTokenSessionRule,
	"GET /api/oauth/:provider":            accessTokenSessionRule,
	"GET /api/verify/methods":             accessTokenAnyRule,
	"POST /api/verify":                    accessTokenAnyRule,

	// router/api-router.go: /api/user (self)
	"GET /api/user/sessions":                       accessTokenSessionRule,
	"DELETE /api/user/sessions/:sid":               accessTokenSessionRule,
	"POST /api/user/sessions/revoke-others":        accessTokenSessionRule,
	"POST /api/user/auth/desktop-embed/ticket":     accessTokenScopeRule("influencer_creation:write"),
	"POST /api/user/auth/sms/bind":                 accessTokenScopeRule("account_security:write"),
	"POST /api/user/auth/wechat-open/bind":         accessTokenScopeRule("account_security:write"),
	"POST /api/user/auth/apple/bind":               accessTokenScopeRule("account_security:write"),
	"POST /api/user/auth/mobile/logout":            accessTokenAnyRule,
	"GET /api/user/self/groups":                    accessTokenScopeRule("profile:read"),
	"GET /api/user/self":                           accessTokenScopeRule("profile:read"),
	"GET /api/user/models":                         accessTokenScopeRule("profile:read"),
	"PUT /api/user/self":                           accessTokenScopeRule("profile:write"),
	"DELETE /api/user/self":                        accessTokenScopeRule("account_security:write"),
	"GET /api/user/access_tokens":                  accessTokenSessionRule,
	"GET /api/user/access_tokens/catalog":          accessTokenSessionRule,
	"GET /api/user/access_tokens/scopes":           accessTokenSessionRule,
	"POST /api/user/access_tokens":                 accessTokenSessionRule,
	"PATCH /api/user/access_tokens/:id":            accessTokenSessionRule,
	"DELETE /api/user/access_tokens/:id":           accessTokenSessionRule,
	"DELETE /api/user/access_tokens/legacy":        accessTokenSessionRule,
	"GET /api/user/passkey":                        accessTokenScopeRule("account_security:read"),
	"POST /api/user/passkey/register/begin":        accessTokenScopeRule("account_security:write"),
	"POST /api/user/passkey/register/finish":       accessTokenScopeRule("account_security:write"),
	"POST /api/user/passkey/verify/begin":          accessTokenAnyRule,
	"POST /api/user/passkey/verify/finish":         accessTokenAnyRule,
	"DELETE /api/user/passkey":                     accessTokenScopeRule("account_security:write"),
	"GET /api/user/aff":                            accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/info":                     accessTokenScopeRule("wallet:read"),
	"GET /api/user/topup/self":                     accessTokenScopeRule("wallet:read"),
	"POST /api/user/topup":                         accessTokenScopeRule("wallet:write"),
	"POST /api/user/pay":                           accessTokenScopeRule("wallet:write"),
	"POST /api/user/amount":                        accessTokenScopeRule("wallet:read"),
	"POST /api/user/stripe/pay":                    accessTokenScopeRule("wallet:write"),
	"POST /api/user/stripe/amount":                 accessTokenScopeRule("wallet:read"),
	"POST /api/user/creem/pay":                     accessTokenScopeRule("wallet:write"),
	"POST /api/user/waffo/amount":                  accessTokenScopeRule("wallet:read"),
	"POST /api/user/waffo/pay":                     accessTokenScopeRule("wallet:write"),
	"POST /api/user/waffo-pancake/amount":          accessTokenScopeRule("wallet:read"),
	"POST /api/user/waffo-pancake/pay":             accessTokenScopeRule("wallet:write"),
	"POST /api/user/aff_transfer":                  accessTokenScopeRule("wallet:write"),
	"PUT /api/user/setting":                        accessTokenScopeRule("profile:write"),
	"GET /api/user/2fa/status":                     accessTokenScopeRule("account_security:read"),
	"POST /api/user/2fa/setup":                     accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/enable":                    accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/disable":                   accessTokenScopeRule("account_security:write"),
	"POST /api/user/2fa/backup_codes":              accessTokenScopeRule("account_security:write"),
	"GET /api/user/checkin":                        accessTokenScopeRule("wallet:read"),
	"POST /api/user/checkin":                       accessTokenScopeRule("wallet:write"),
	"GET /api/user/oauth/bindings":                 accessTokenScopeRule("account_security:read"),
	"DELETE /api/user/oauth/bindings/:provider_id": accessTokenScopeRule("account_security:write"),

	// router/api-router.go: /api/user (admin)
	"GET /api/user/":                                   accessTokenScopeRule("user:read"),
	"GET /api/user/topup":                              accessTokenScopeRule("billing:read"),
	"POST /api/user/topup/complete":                    accessTokenScopeRule("billing:write"),
	"GET /api/user/search":                             accessTokenScopeRule("user:read"),
	"GET /api/user/:id/oauth/bindings":                 accessTokenScopeRule("user:read"),
	"DELETE /api/user/:id/oauth/bindings/:provider_id": accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id/bindings/:binding_type":      accessTokenScopeRule("user:write"),
	"GET /api/user/:id":                                accessTokenScopeRule("user:read"),
	"POST /api/user/":                                  accessTokenScopeRule("user:write"),
	"POST /api/user/manage":                            accessTokenScopeRule("user:write"),
	"PUT /api/user/":                                   accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id":                             accessTokenScopeRule("user:write"),
	"DELETE /api/user/:id/reset_passkey":               accessTokenScopeRule("user:write"),
	"GET /api/user/2fa/stats":                          accessTokenScopeRule("user:read"),
	"DELETE /api/user/:id/2fa":                         accessTokenScopeRule("user:write"),

	// router/api-router.go: /api/subscription
	"GET /api/subscription/plans":                                    accessTokenScopeRule("wallet:read"),
	"GET /api/subscription/self":                                     accessTokenScopeRule("wallet:read"),
	"PUT /api/subscription/self/preference":                          accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/balance/pay":                             accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/epay/pay":                                accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/stripe/pay":                              accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/creem/pay":                               accessTokenScopeRule("wallet:write"),
	"POST /api/subscription/waffo-pancake/pay":                       accessTokenScopeRule("wallet:write"),
	"GET /api/subscription/admin/plans":                              accessTokenScopeRule("billing:read"),
	"POST /api/subscription/admin/plans":                             accessTokenScopeRule("billing:write"),
	"PUT /api/subscription/admin/plans/:id":                          accessTokenScopeRule("billing:write"),
	"PATCH /api/subscription/admin/plans/:id":                        accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/bind":                              accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/plans/:id/subscriptions/reset":     accessTokenScopeRule("billing:write"),
	"GET /api/subscription/admin/users/:id/subscriptions":            accessTokenScopeRule("billing:read"),
	"POST /api/subscription/admin/users/:id/subscriptions":           accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/users/:id/subscriptions/reset":     accessTokenScopeRule("billing:write"),
	"POST /api/subscription/admin/user_subscriptions/:id/invalidate": accessTokenScopeRule("billing:write"),
	"DELETE /api/subscription/admin/user_subscriptions/:id":          accessTokenScopeRule("billing:write"),

	// router/api-router.go: /api/option
	"GET /api/option/":                                           accessTokenScopeRule("option:read"),
	"GET /api/option/request_policy":                             accessTokenScopeRule("option:read"),
	"PATCH /api/option/request_policy":                           accessTokenScopeRule("option:write"),
	"PUT /api/option/":                                           accessTokenScopeRule("option:write"),
	"PUT /api/option/passkey/domains":                            accessTokenScopeRule("option:write"),
	"GET /api/option/model_pricing":                              accessTokenScopeRule("option:read"),
	"PATCH /api/option/model_pricing":                            accessTokenScopeRule("option:write"),
	"POST /api/option/model_pricing/convert":                     accessTokenScopeRule("option:read"),
	"POST /api/option/model_pricing/preview":                     accessTokenScopeRule("option:read"),
	"POST /api/option/payment_compliance":                        accessTokenSessionRule,
	"GET /api/option/channel_affinity_cache":                     accessTokenScopeRule("option:read"),
	"DELETE /api/option/channel_affinity_cache":                  accessTokenScopeRule("option:write"),
	"GET /api/option/catalog_health":                             accessTokenScopeRule("option:read"),
	"POST /api/option/rest_model_ratio":                          accessTokenScopeRule("option:write"),
	"GET /api/option/waffo-pancake/catalog":                      accessTokenScopeRule("option:read"),
	"POST /api/option/waffo-pancake/catalog":                     accessTokenScopeRule("option:read"),
	"POST /api/option/waffo-pancake/pair":                        accessTokenScopeRule("option:write"),
	"POST /api/option/waffo-pancake/save":                        accessTokenScopeRule("option:write"),
	"POST /api/option/waffo-pancake/subscription-product":        accessTokenScopeRule("option:write"),
	"GET /api/option/waffo-pancake/subscription-product-options": accessTokenScopeRule("option:read"),

	// router/api-router.go: /api/custom-oauth-provider, /api/ratio_sync
	"POST /api/custom-oauth-provider/discovery": accessTokenScopeRule("option:write"),
	"GET /api/custom-oauth-provider/":           accessTokenScopeRule("option:read"),
	"GET /api/custom-oauth-provider/:id":        accessTokenScopeRule("option:read"),
	"POST /api/custom-oauth-provider/":          accessTokenScopeRule("option:write"),
	"PUT /api/custom-oauth-provider/:id":        accessTokenScopeRule("option:write"),
	"DELETE /api/custom-oauth-provider/:id":     accessTokenScopeRule("option:write"),
	"GET /api/ratio_sync/channels":              accessTokenScopeRule("option:read"),
	"POST /api/ratio_sync/fetch":                accessTokenScopeRule("option:write"),

	// router/api-router.go: /api/performance, /api/system-task, /api/system-info
	"GET /api/performance/stats":                     accessTokenScopeRule("ops:read"),
	"DELETE /api/performance/disk_cache":             accessTokenScopeRule("ops:write"),
	"POST /api/performance/reset_stats":              accessTokenScopeRule("ops:write"),
	"POST /api/performance/gc":                       accessTokenScopeRule("ops:write"),
	"GET /api/performance/logs":                      accessTokenScopeRule("ops:read"),
	"DELETE /api/performance/logs":                   accessTokenScopeRule("ops:write"),
	"POST /api/system-task/image-thumbnail-backfill": accessTokenScopeRule("ops:write"),
	"POST /api/system-task/log-cleanup":              accessTokenScopeRule("ops:write"),
	"GET /api/system-task/list":                      accessTokenScopeRule("ops:read"),
	"DELETE /api/system-task/history":                accessTokenScopeRule("ops:write"),
	"GET /api/system-task/current":                   accessTokenScopeRule("ops:read"),
	"GET /api/system-task/:task_id":                  accessTokenScopeRule("ops:read"),
	"GET /api/system-info/instances":                 accessTokenScopeRule("ops:read"),
	"DELETE /api/system-info/stale-instances":        accessTokenScopeRule("ops:write"),
	"DELETE /api/system-info/instances/:node_name":   accessTokenScopeRule("ops:write"),

	// router/api-router.go: /api/plugin/task
	"GET /api/plugin/task":                           accessTokenScopeRule("plugin:read"),
	"POST /api/plugin/task":                          accessTokenScopeRule("plugin:write"),
	"PUT /api/plugin/task":                           accessTokenScopeRule("plugin:write"),
	"GET /api/plugin/task/runtime/status":            accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/marketplace/sources":       accessTokenScopeRule("plugin:read"),
	"PUT /api/plugin/task/marketplace/sources":       accessTokenScopeRule("plugin:write"),
	"GET /api/plugin/task/:key":                      accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/:key/icon":                 accessTokenScopeRule("plugin:read"),
	"GET /api/plugin/task/:key/versions":             accessTokenScopeRule("plugin:read"),
	"POST /api/plugin/task/:key/activate":            accessTokenScopeRule("plugin:write"),
	"POST /api/plugin/task/:key/status":              accessTokenScopeRule("plugin:write"),
	"POST /api/plugin/task/:key/dryrun":              accessTokenScopeRule("plugin:write"),
	"DELETE /api/plugin/task/:key/versions/:version": accessTokenScopeRule("plugin:write"),

	// router/channel-router.go: the key route is RootAuth, not Casbin-guarded.
	"POST /api/channel/:id/key": accessTokenScopeRule(service.AccessTokenScopeOf(authz.ChannelSecretView)),

	// router/authz-router.go
	"GET /api/authz/catalog": accessTokenScopeRule("user:read"),

	// router/api-router.go: /api/token
	"GET /api/token/":            accessTokenScopeRule("api_key:read"),
	"GET /api/token/search":      accessTokenScopeRule("api_key:read"),
	"GET /api/token/auto-groups": accessTokenScopeRule("api_key:read"),
	"GET /api/token/:id":         accessTokenScopeRule("api_key:read"),
	"POST /api/token/:id/key":    accessTokenScopeRule("api_key:reveal"),
	"POST /api/token/":           accessTokenScopeRule("api_key:write"),
	"PUT /api/token/":            accessTokenScopeRule("api_key:write"),
	"DELETE /api/token/:id":      accessTokenScopeRule("api_key:write"),
	"POST /api/token/batch":      accessTokenScopeRule("api_key:write"),
	"POST /api/token/batch/keys": accessTokenScopeRule("api_key:reveal"),

	// router/api-router.go: /api/redemption
	"GET /api/redemption/":           accessTokenScopeRule("redemption:read"),
	"GET /api/redemption/search":     accessTokenScopeRule("redemption:read"),
	"GET /api/redemption/:id":        accessTokenScopeRule("redemption:read"),
	"POST /api/redemption/":          accessTokenScopeRule("redemption:write"),
	"POST /api/redemption/batch":     accessTokenScopeRule("redemption:write"),
	"PUT /api/redemption/":           accessTokenScopeRule("redemption:write"),
	"DELETE /api/redemption/invalid": accessTokenScopeRule("redemption:write"),
	"DELETE /api/redemption/:id":     accessTokenScopeRule("redemption:write"),

	// router/api-router.go: /api/audit, /api/log, /api/data
	"GET /api/audit/self":                       accessTokenScopeRule("usage:read"),
	"GET /api/log/":                             accessTokenScopeRule("log:read"),
	"GET /api/log/stat":                         accessTokenScopeRule("log:read"),
	"GET /api/log/self/stat":                    accessTokenScopeRule("usage:read"),
	"GET /api/log/channel_affinity_usage_cache": accessTokenScopeRule("log:read"),
	"GET /api/log/search":                       accessTokenScopeRule("log:read"),
	"GET /api/log/self":                         accessTokenScopeRule("usage:read"),
	"GET /api/log/self/search":                  accessTokenScopeRule("usage:read"),
	"GET /api/log/export":                       accessTokenScopeRule("log:read"),
	"GET /api/log/self/export":                  accessTokenScopeRule("usage:read"),
	"GET /api/data/":                            accessTokenScopeRule("log:read"),
	"GET /api/data/users":                       accessTokenScopeRule("log:read"),
	"GET /api/data/self":                        accessTokenScopeRule("usage:read"),
	"GET /api/data/flow":                        accessTokenScopeRule("log:read"),
	"GET /api/data/flow/self":                   accessTokenScopeRule("usage:read"),

	// router/api-router.go: /api/group, /api/prefill_group
	"GET /api/group/":               accessTokenScopeRule("group:read"),
	"GET /api/prefill_group/":       accessTokenScopeRule("group:read"),
	"POST /api/prefill_group/":      accessTokenScopeRule("group:write"),
	"PUT /api/prefill_group/":       accessTokenScopeRule("group:write"),
	"DELETE /api/prefill_group/:id": accessTokenScopeRule("group:write"),

	// router/api-router.go: /api/mj, /api/task
	"GET /api/mj/self":                 accessTokenScopeRule("usage:read"),
	"GET /api/mj/":                     accessTokenScopeRule("log:read"),
	"GET /api/task/self":               accessTokenScopeRule("usage:read"),
	"GET /api/task":                    accessTokenScopeRule("log:read"),
	"GET /api/task/:task_id/artifacts": accessTokenScopeRule("usage:read"),

	// router/api-router.go: /api/vendors, /api/models (admin)
	"POST /api/vendors/operations/preview":  accessTokenScopeRule("model:read"),
	"POST /api/vendors/operations":          accessTokenScopeRule("model:write"),
	"GET /api/vendors/":                     accessTokenScopeRule("model:read"),
	"GET /api/vendors/search":               accessTokenScopeRule("model:read"),
	"GET /api/vendors/:id":                  accessTokenScopeRule("model:read"),
	"POST /api/vendors/":                    accessTokenScopeRule("model:write"),
	"PUT /api/vendors/":                     accessTokenScopeRule("model:write"),
	"DELETE /api/vendors/:id":               accessTokenScopeRule("model:write"),
	"GET /api/models/sync_upstream/preview": accessTokenScopeRule("model:read"),
	"POST /api/models/sync_upstream":        accessTokenScopeRule("model:write"),
	"POST /api/models/delete":               accessTokenScopeRule("model:write"),
	"GET /api/models/missing":               accessTokenScopeRule("model:read"),
	"GET /api/models/":                      accessTokenScopeRule("model:read"),
	"GET /api/models/search":                accessTokenScopeRule("model:read"),
	"GET /api/models/:id":                   accessTokenScopeRule("model:read"),
	"POST /api/models/":                     accessTokenScopeRule("model:write"),
	"PUT /api/models/":                      accessTokenScopeRule("model:write"),
	"DELETE /api/models/:id":                accessTokenScopeRule("model:write"),

	// router/api-router.go: /api/deployments
	"GET /api/deployments/settings":                     accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/settings/test-connection":    accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/":                             accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/search":                       accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/test-connection":             accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/hardware-types":               accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/locations":                    accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/available-replicas":           accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/price-estimation":            accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/check-name":                   accessTokenScopeRule("deployment:read"),
	"POST /api/deployments/":                            accessTokenScopeRule("deployment:write"),
	"GET /api/deployments/:id":                          accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/logs":                     accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/containers":               accessTokenScopeRule("deployment:read"),
	"GET /api/deployments/:id/containers/:container_id": accessTokenScopeRule("deployment:read"),
	"PUT /api/deployments/:id":                          accessTokenScopeRule("deployment:write"),
	"PUT /api/deployments/:id/name":                     accessTokenScopeRule("deployment:write"),
	"POST /api/deployments/:id/extend":                  accessTokenScopeRule("deployment:write"),
	"DELETE /api/deployments/:id":                       accessTokenScopeRule("deployment:write"),

	// fork: exact private business routes; aliases share the same grant.
	"GET /api/model_contract/:model": accessTokenAnyRule,
	// fork: guest browsing — taxonomy and the preset list are anonymous reads
	// (exempt table in the router test); only writes keep a rule. Publishing a
	// preset and the app template publish flow accept the explicit
	// influencer_preset:publish scope and the legacy management one.
	"POST /api/influencer/presets":                                                                 accessTokenAnyScopeRule("influencer_preset:publish", "influencer_admin:write"),
	"DELETE /api/influencer/presets/:id":                                                           accessTokenScopeRule("influencer_admin:write"),
	"PUT /api/influencer/admin/explore/:surface":                                                   accessTokenScopeRule("influencer_admin:write"),
	"PUT /api/influencer/admin/explore/:surface/captions":                                          accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/publish-link":                                     accessTokenAnyScopeRule("influencer_preset:publish", "influencer_admin:write"),
	"GET /api/influencer/admin/explore/:surface/publish-link/jobs":                                 accessTokenAnyScopeRule("influencer_preset:publish", "influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/assets":                                           accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/assets/presign":                                   accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/explore/:surface/editorial":                                         accessTokenScopeRule("influencer_admin:write"),
	"PUT /api/influencer/admin/explore/:surface/editorial":                                         accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/explore/:surface/supply/pending-l2":                                 accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/supply/analysis":                                  accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/supply/recompute":                                 accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/explore/:surface/supply/plan":                                       accessTokenAnyScopeRule("influencer_admin:read", "influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/supply/seed-creators/:seedCreatorId/round-result": accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/explore/:surface/supply/ingest":                                    accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/v1/billing/products":                                                accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/v1/billing/products":                                               accessTokenScopeRule("influencer_admin:write"),
	"PUT /api/influencer/admin/v1/billing/products/:id":                                            accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/v1/billing/orders":                                                  accessTokenScopeRule("influencer_admin:write"),
	"POST /api/influencer/admin/v1/billing/users/:id/grant":                                        accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/v1/billing/users/:id/entitlements":                                  accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/v1/referral/campaigns":                                              accessTokenScopeRule("influencer_admin:write"),
	"PUT /api/influencer/admin/v1/referral/campaigns/:code":                                        accessTokenScopeRule("influencer_admin:write"),
	"GET /api/influencer/admin/v1/referral/bindings":                                               accessTokenScopeRule("influencer_admin:write"),
	"POST /api/user/device/approve":                                                                accessTokenSessionRule,
	"POST /api/user/device/deny":                                                                   accessTokenSessionRule,
	"GET /api/social/v1/seats":                                                                     accessTokenScopeRule("social:read"),
	"GET /api/social/v1/accounts":                                                                  accessTokenScopeRule("social:read"),
	"GET /api/social/v1/accounts/:id/creator-info":                                                 accessTokenScopeRule("social:read"),
	"POST /api/social/v1/connect":                                                                  accessTokenScopeRule("social:write"),
	"POST /api/social/v1/accounts/:id/renew":                                                       accessTokenScopeRule("social:write"),
	"DELETE /api/social/v1/accounts/:id":                                                           accessTokenScopeRule("social:write"),
	"POST /api/social/v1/posts":                                                                    accessTokenScopeRule("social:write"),
	"GET /api/social/v1/posts/:id":                                                                 accessTokenScopeRule("social:read"),
	"POST /api/social/v1/media/presign":                                                            accessTokenScopeRule("social:write"),
	"GET /api/social/v1/analytics/daily-metrics":                                                   accessTokenScopeRule("social:read"),
	"GET /api/social/v1/analytics/best-time-to-post":                                               accessTokenScopeRule("social:read"),
	"GET /api/social/v1/analytics/posting-frequency":                                               accessTokenScopeRule("social:read"),
	"GET /api/social/v1/analytics/content-decay":                                                   accessTokenScopeRule("social:read"),
	"GET /api/social/v1/accounts/follower-stats":                                                   accessTokenScopeRule("social:read"),
	"GET /api/social/v1/analytics/posts":                                                           accessTokenScopeRule("social:read"),
	"POST /api/social/v1/analytics/sync-external-posts":                                            accessTokenScopeRule("social:write"),
	"GET /api/social/v1/inbox-analytics/volume":                                                    accessTokenScopeRule("social:read"),
	"GET /api/social/v1/inbox-analytics/response-time":                                             accessTokenScopeRule("social:read"),
	"GET /api/social/v1/inbox-analytics/heatmap":                                                   accessTokenScopeRule("social:read"),
	"GET /api/social/v1/inbox-analytics/source-breakdown":                                          accessTokenScopeRule("social:read"),
	"POST /api/inspiration/v1/query":                                                               accessTokenScopeRule("inspiration:read"),
	"GET /api/inspiration/v1/inspirations":                                                         accessTokenScopeRule("inspiration:read"),
	"GET /api/inspiration/v1/inspirations/:id":                                                     accessTokenScopeRule("inspiration:read"),
	"GET /api/inspiration/v1/tags":                                                                 accessTokenScopeRule("inspiration:read"),
	"GET /api/inspiration/v1/media/*key":                                                           accessTokenScopeRule("inspiration:read"),
	"POST /api/inspiration/v1/inspirations":                                                        accessTokenScopeRule("inspiration_admin:write"),
	"POST /api/inspiration/v1/inspirations/bulk":                                                   accessTokenScopeRule("inspiration_admin:write"),
	"PATCH /api/inspiration/v1/inspirations/:id":                                                   accessTokenScopeRule("inspiration_admin:write"),
	"DELETE /api/inspiration/v1/inspirations/:id":                                                  accessTokenScopeRule("inspiration_admin:write"),
	"POST /api/inspiration/v1/tags":                                                                accessTokenScopeRule("inspiration_admin:write"),
	"DELETE /api/inspiration/v1/tags/:id":                                                          accessTokenScopeRule("inspiration_admin:write"),
	"POST /api/inspiration/v1/media":                                                               accessTokenScopeRule("inspiration_admin:write"),
	"POST /api/inspiration/v1/share":                                                               accessTokenScopeRule("inspiration:write"),
	"POST /api/inspiration/v1/publish":                                                             accessTokenScopeRule("inspiration:write"),
	"POST /api/inspiration/v1/inspirations/:id/share":                                              accessTokenScopeRule("inspiration:write"),
	"GET /api/hosted/v1/skus":                                                                      accessTokenScopeRule("hosted:read"),
	"POST /api/hosted/v1/orders":                                                                   accessTokenScopeRule("hosted:write"),
	"GET /api/hosted/v1/orders/:id":                                                                accessTokenScopeRule("hosted:read"),
	"POST /api/hosted/v1/subscriptions/:id/addons":                                                 accessTokenScopeRule("hosted:write"),
	"POST /api/hosted/v1/subscriptions/:id/renew":                                                  accessTokenScopeRule("hosted:write"),
	"GET /api/hosted/v1/channels":                                                                  accessTokenScopeRule("hosted:read"),
	"GET /api/hosted/v1/channels/:id":                                                              accessTokenScopeRule("hosted:read"),
	"PATCH /api/hosted/v1/channels/:id/brand":                                                      accessTokenScopeRule("hosted:write"),
	"POST /api/hosted/v1/channels/:id/tasks":                                                       accessTokenScopeRule("hosted:write"),
	"GET /api/hosted/v1/channels/:id/tasks":                                                        accessTokenScopeRule("hosted:read"),
	"POST /api/hosted/v1/tasks/batch":                                                              accessTokenScopeRule("hosted:write"),
	"GET /api/hosted/v1/tasks/:id":                                                                 accessTokenScopeRule("hosted:read"),
	"POST /api/hosted/v1/tasks/:id/cancel":                                                         accessTokenScopeRule("hosted:write"),
	"POST /api/hosted/v1/media/presign":                                                            accessTokenScopeRule("hosted:write"),
	"GET /api/hosted/admin/v1/pool":                                                                accessTokenScopeRule("hosted_admin:read"),
	"GET /api/hosted/admin/v1/orders":                                                              accessTokenScopeRule("hosted_admin:read"),
	"GET /api/hosted/admin/v1/tasks":                                                               accessTokenScopeRule("hosted_admin:read"),
	"POST /api/hosted/admin/v1/tasks/:id/cancel":                                                   accessTokenScopeRule("hosted_admin:write"),
	"POST /api/hosted/admin/v1/tasks/:id/retry":                                                    accessTokenScopeRule("hosted_admin:write"),
	"GET /api/hosted/admin/v1/skus":                                                                accessTokenScopeRule("hosted_admin:read"),
	"PATCH /api/hosted/admin/v1/skus/:id":                                                          accessTokenScopeRule("hosted_admin:write"),
	"POST /api/hosted/admin/v1/sync":                                                               accessTokenScopeRule("hosted_admin:write"),
	"GET /api/hosted/admin/v1/accounts/:id":                                                        accessTokenScopeRule("hosted_admin:read"),
	"PATCH /api/hosted/admin/v1/accounts/:id/allocatable":                                          accessTokenScopeRule("hosted_admin:write"),
	"POST /api/hosted/admin/v1/accounts/:id/credentials":                                           accessTokenScopeRule("hosted_admin:write"),
	"GET /api/v1/files/quota":                                                                      accessTokenScopeRule("files:read"),
	"POST /api/v1/files/upload/base64":                                                             accessTokenScopeRule("files:write"),
	"POST /api/v1/files/upload/stream":                                                             accessTokenScopeRule("files:write"),
	"POST /api/v1/files/upload/url":                                                                accessTokenScopeRule("files:write"),
	"POST /api/v1/files/upload/presign":                                                            accessTokenScopeRule("files:write"),
	"POST /api/v1/files/upload/confirm":                                                            accessTokenScopeRule("files:write"),
	"GET /v1/files/quota":                                                                          accessTokenScopeRule("files:read"),
	"POST /v1/files/upload/base64":                                                                 accessTokenScopeRule("files:write"),
	"POST /v1/files/upload/stream":                                                                 accessTokenScopeRule("files:write"),
	"POST /v1/files/upload/url":                                                                    accessTokenScopeRule("files:write"),
	"POST /v1/files/upload/presign":                                                                accessTokenScopeRule("files:write"),
	"POST /v1/files/upload/confirm":                                                                accessTokenScopeRule("files:write"),

	// fork: creator CLI has its own explicit grants; public library read is unrelated.
	"GET /api/influencer/v1/options":                          accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/characters":                       accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/characters/:task_id":              accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/characters":                      accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/characters/:task_id/multiview":   accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/styling":                         accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/style-extracts":                  accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/videos":                          accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/videos/inspect":                  accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/upscales":                        accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/link-imports":                    accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/recreations/analyze":             accessTokenScopeRule("influencer_creation:write"),
	"GET /api/influencer/v1/recreations/:task_id":             accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/tasks":                            accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/tasks/:task_id":                   accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/tasks/:task_id/artifacts":         accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/tasks/:task_id/caption":           accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/tasks/:task_id/caption":          accessTokenScopeRule("influencer_creation:write"),
	"GET /api/influencer/v1/requests/:request_id":             accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/files/status":                    accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/billing/catalog":                  accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/billing/me":                       accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/billing/apple/verify":            accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/billing/apple/restore":           accessTokenScopeRule("influencer_creation:write"),
	"GET /api/influencer/v1/billing/orders":                   accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/referral/me":                      accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/referral/bind":                   accessTokenScopeRule("influencer_creation:write"),
	"GET /api/influencer/styling/quick-picks":                 accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/explore/feed":                     accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/explore/search":                   accessTokenScopeRule("influencer_creation:read"),
	"GET /api/influencer/v1/explore/search/hot":               accessTokenScopeRule("influencer_creation:read"),
	"POST /api/influencer/v1/explore/search/queries":          accessTokenScopeRule("influencer_creation:write"),
	"GET /api/influencer/v1/profile/preferences":              accessTokenScopeRule("influencer_creation:read"),
	"PUT /api/influencer/v1/profile":                          accessTokenScopeRule("influencer_creation:write"),
	"PUT /api/influencer/v1/profile/preferences":              accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/profile/analyze-screenshot":      accessTokenScopeRule("influencer_creation:write"),
	"GET /api/influencer/v1/explore/favorites":                accessTokenScopeRule("influencer_creation:read"),
	"PUT /api/influencer/v1/explore/favorites/:templateId":    accessTokenScopeRule("influencer_creation:write"),
	"DELETE /api/influencer/v1/explore/favorites/:templateId": accessTokenScopeRule("influencer_creation:write"),
	"POST /api/influencer/v1/events/batch":                    accessTokenScopeRule("influencer_creation:write"),
	"POST /api/research/v1/transcript":                        accessTokenScopeRule("research:read"),
	"POST /api/research/v1/search":                            accessTokenScopeRule("research:read"),
	"POST /api/research/v1/channel":                           accessTokenScopeRule("research:read"),
	"POST /api/research/v1/comments":                          accessTokenScopeRule("research:read"),
	"POST /api/research/v1/video":                             accessTokenScopeRule("research:read"),
	"GET /api/research/admin/v1/overview":                     accessTokenScopeRule("research_admin:read"),
	"GET /api/research/admin/v1/links":                        accessTokenScopeRule("research_admin:read"),
	"PATCH /api/research/admin/v1/links/:id":                  accessTokenScopeRule("research_admin:write"),
	"GET /api/research/admin/v1/events":                       accessTokenScopeRule("research_admin:read"),
	"GET /api/research/admin/v1/explore-templates":            accessTokenScopeRule("research_admin:read"),
	"POST /api/research/admin/v1/regression":                  accessTokenScopeRule("research_admin:write"),
	"GET /api/research/admin/v1/alert-config":                 accessTokenScopeRule("research_admin:read"),
	"PUT /api/research/admin/v1/alert-config":                 accessTokenScopeRule("research_admin:write"),

	// router/relay-router.go: PATs never bridge playground billing.
	"POST /pg/chat/completions":            accessTokenSessionRule,
	"POST /pg/video/generations":           accessTokenSessionRule,
	"POST /pg/images/generations":          accessTokenSessionRule,
	"POST /pg/images/edits":                accessTokenSessionRule,
	"POST /pg/influencer/sheet":            accessTokenSessionRule,
	"POST /pg/influencer/styling":          accessTokenSessionRule,
	"POST /pg/influencer/multiview":        accessTokenSessionRule,
	"POST /pg/influencer/motion":           accessTokenSessionRule,
	"POST /pg/influencer/motion/inspect":   accessTokenSessionRule,
	"GET /pg/influencer/motion/options":    accessTokenSessionRule,
	"POST /pg/influencer/recreate/analyze": accessTokenSessionRule,
	"GET /pg/influencer/recreate/:task_id": accessTokenSessionRule,
	"GET /pg/influencer/upscale/options":   accessTokenSessionRule,
	"POST /pg/influencer/upscale":          accessTokenSessionRule,

	// Browser-session-only TikTok transcript AI endpoints (no PAT access).
	"POST /api/tools/tiktok/translate": accessTokenSessionRule,
	"POST /api/tools/tiktok/breakdown": accessTokenSessionRule,

	// fork: omnimux-oauth-as — browser-session-only OAuth 2.1 consent & grant management
	"GET /api/oauth2/consent/:flow":           accessTokenSessionRule,
	"POST /api/oauth2/consent/:flow":          accessTokenSessionRule,
	"GET /api/user/oauth_grants":              accessTokenSessionRule,
	"PATCH /api/user/oauth_grants/:grant_id":  accessTokenSessionRule,
	"DELETE /api/user/oauth_grants/:grant_id": accessTokenSessionRule,
}

var (
	permissionRouteRulesMu sync.RWMutex
	permissionRouteRules   = map[string]accessTokenRouteRule{}
	// permissionRoutePermissions keeps the Casbin permission guarding each
	// declared route, for the restricted-admin gate in AdminAuth.
	permissionRoutePermissions = map[string]authz.Permission{}
)

// DeclareAccessTokenPermissionRoute records that the Casbin permission guarding
// a route is also the token scope it requires. It runs while routes are
// registered and panics on conflicting declarations.
func DeclareAccessTokenPermissionRoute(method, fullPath string, permission authz.Permission) {
	key := method + " " + fullPath
	rule := accessTokenScopeRule(service.AccessTokenScopeOf(permission))
	if _, ok := accessTokenRouteRules[key]; ok {
		panic(fmt.Sprintf("access token route %s is declared twice", key))
	}
	permissionRouteRulesMu.Lock()
	defer permissionRouteRulesMu.Unlock()
	if existing, ok := permissionRouteRules[key]; ok && !existing.equal(rule) {
		panic(fmt.Sprintf("access token route %s is declared with %s and %s", key, existing.scope, rule.scope))
	}
	permissionRouteRules[key] = rule
	permissionRoutePermissions[key] = permission
}

// DeclareRoutePermission records the Casbin permission guarding a route without
// changing its access token rule.
func DeclareRoutePermission(method, fullPath string, permission authz.Permission) {
	permissionRouteRulesMu.Lock()
	defer permissionRouteRulesMu.Unlock()
	permissionRoutePermissions[method+" "+fullPath] = permission
}

// RoutePermission returns the Casbin permission declared for "METHOD /full/path".
func RoutePermission(method, fullPath string) (authz.Permission, bool) {
	permissionRouteRulesMu.RLock()
	defer permissionRouteRulesMu.RUnlock()
	permission, ok := permissionRoutePermissions[method+" "+fullPath]
	return permission, ok
}

// AccessTokenRouteRule returns the rule for "METHOD /full/path".
func AccessTokenRouteRule(key string) (accessTokenRouteRule, bool) {
	if rule, ok := accessTokenRouteRules[key]; ok {
		return rule, true
	}
	permissionRouteRulesMu.RLock()
	defer permissionRouteRulesMu.RUnlock()
	rule, ok := permissionRouteRules[key]
	return rule, ok
}

// AccessTokenRouteRuleKeys lists every declared route key, sorted.
func AccessTokenRouteRuleKeys() []string {
	permissionRouteRulesMu.RLock()
	keys := slices.Collect(maps.Keys(permissionRouteRules))
	permissionRouteRulesMu.RUnlock()
	keys = slices.AppendSeq(keys, maps.Keys(accessTokenRouteRules))
	slices.Sort(keys)
	return keys
}

// Scope returns the primary token scope the rule requires, or "" for any/session rules.
func (rule accessTokenRouteRule) Scope() string {
	return rule.scope
}

// Scopes returns every accepted token scope for a scope rule, or nil for any/session rules.
func (rule accessTokenRouteRule) Scopes() []string {
	if len(rule.anyScopes) > 0 {
		return slices.Clone(rule.anyScopes)
	}
	if rule.scope != "" {
		return []string{rule.scope}
	}
	return nil
}

// MatchesScopes reports whether granted satisfies the rule.
func (rule accessTokenRouteRule) MatchesScopes(granted []string) bool {
	if rule.kind == accessTokenRuleAny {
		return true
	}
	if rule.kind != accessTokenRuleScope {
		return false
	}
	for _, scope := range rule.Scopes() {
		if service.AccessTokenScopeGranted(granted, scope) {
			return true
		}
	}
	return false
}

func (rule accessTokenRouteRule) equal(other accessTokenRouteRule) bool {
	return rule.kind == other.kind && rule.scope == other.scope && slices.Equal(rule.anyScopes, other.anyScopes)
}

// Kind names the rule category: "scope", "any" or "session".
func (rule accessTokenRouteRule) Kind() string {
	switch rule.kind {
	case accessTokenRuleScope:
		return "scope"
	case accessTokenRuleAny:
		return "any"
	case accessTokenRuleSession:
		return "session"
	}
	return ""
}
