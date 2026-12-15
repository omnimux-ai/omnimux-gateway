package router

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/oauth2as"
	"github.com/gin-gonic/gin"
)

// SetAgentDiscoveryRouter registers machine-readable markdown/discovery routes
// at /llms.txt, /mcp.md, /cli.md, and /skills.md. Note that /agents.md is
// already served by web-router.go from web/dist/agents.md.
func SetAgentDiscoveryRouter(router *gin.Engine) {
	discovery := router.Group("/", middleware.RouteTag("web"), middleware.GlobalWebRateLimit(nil))
	{
		serveText := func(contentType string, body string) gin.HandlerFunc {
			payload := []byte(body)
			return func(c *gin.Context) {
				c.Header("Cache-Control", "public, max-age=300")
				c.Header("X-Content-Type-Options", "nosniff")
				c.Header("Vary", "Accept")
				if c.Request.Method == http.MethodHead {
					c.Header("Content-Type", contentType)
					c.Header("Content-Length", strconv.Itoa(len(payload)))
					c.Status(http.StatusOK)
					return
				}
				c.Data(http.StatusOK, contentType, payload)
			}
		}

		llmsHandler := func(c *gin.Context) {
			siteURL := oauth2as.CanonicalIssuer(c)
			serveText("text/plain; charset=utf-8", renderLLMsTxt(siteURL))(c)
		}
		mcpMDHandler := func(c *gin.Context) {
			serveText("text/markdown; charset=utf-8", renderMCPMarkdown(oauth2as.CanonicalIssuer(c)))(c)
		}
		cliMDHandler := func(c *gin.Context) {
			serveText("text/markdown; charset=utf-8", renderCLIMarkdown(oauth2as.CanonicalIssuer(c)))(c)
		}
		skillsMDHandler := func(c *gin.Context) {
			serveText("text/markdown; charset=utf-8", renderSkillsMarkdown(oauth2as.CanonicalIssuer(c)))(c)
		}

		discovery.GET("/llms.txt", llmsHandler)
		discovery.HEAD("/llms.txt", llmsHandler)
		discovery.GET("/mcp.md", mcpMDHandler)
		discovery.HEAD("/mcp.md", mcpMDHandler)
		discovery.GET("/cli.md", cliMDHandler)
		discovery.HEAD("/cli.md", cliMDHandler)
		discovery.GET("/skills.md", skillsMDHandler)
		discovery.HEAD("/skills.md", skillsMDHandler)
	}
}

// prefersAgentMarkdown returns true ONLY when the caller explicitly lists
// text/markdown with positive quality >= text/html quality (ignoring */* wildcards).
func prefersAgentMarkdown(acceptHeader string) bool {
	if strings.TrimSpace(acceptHeader) == "" {
		return false
	}
	mdQ := -1.0
	htmlQ := -1.0

	for part := range strings.SplitSeq(acceptHeader, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		mediaType, rest, _ := strings.Cut(part, ";")
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
		q := 1.0
		if rest != "" {
			for param := range strings.SplitSeq(rest, ";") {
				k, v, ok := strings.Cut(strings.TrimSpace(param), "=")
				if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
					if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
						q = parsed
					}
				}
			}
		}
		if q <= 0 {
			continue
		}
		switch mediaType {
		case "text/markdown":
			if q > mdQ {
				mdQ = q
			}
		case "text/html", "application/xhtml+xml":
			if q > htmlQ {
				htmlQ = q
			}
		}
	}
	return mdQ > 0 && (htmlQ < 0 || mdQ >= htmlQ)
}

func stripDiscoveryLangPrefix(urlPath string) string {
	for _, prefix := range []string{"/zh-tw", "/zh", "/ja", "/es", "/id"} {
		if urlPath == prefix {
			return "/"
		}
		if rest, ok := strings.CutPrefix(urlPath, prefix+"/"); ok {
			return "/" + rest
		}
	}
	return urlPath
}

func isMarkdownNegotiablePath(urlPath string) bool {
	switch stripDiscoveryLangPrefix(urlPath) {
	case "/mcp", "/cli", "/skills":
		return true
	default:
		return false
	}
}

func tryServeAgentMarkdown(c *gin.Context, urlPath string) bool {
	if c == nil || (c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead) {
		return false
	}
	if !prefersAgentMarkdown(c.GetHeader("Accept")) {
		return false
	}
	base := stripDiscoveryLangPrefix(urlPath)
	siteURL := oauth2as.CanonicalIssuer(c)
	var body string
	switch base {
	case "/":
		body = renderLLMsTxt(siteURL)
	case "/mcp":
		body = renderMCPMarkdown(siteURL)
	case "/cli":
		body = renderCLIMarkdown(siteURL)
	case "/skills":
		body = renderSkillsMarkdown(siteURL)
	default:
		return false
	}
	payload := []byte(body)
	c.Header("Vary", "Accept")
	c.Header("Cache-Control", "public, max-age=300")
	c.Header("X-Content-Type-Options", "nosniff")
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Type", "text/markdown; charset=utf-8")
		c.Header("Content-Length", strconv.Itoa(len(payload)))
		c.Status(http.StatusOK)
		return true
	}
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", payload)
	return true
}

func renderLLMsTxt(siteURL string) string {
	return fmt.Sprintf(`# OmniMux

> AI Content Commerce & Unified Model Gateway (1 USD = 10 pay-per-generation credits; no subscription required).

OmniMux connects AI agents across three interoperable tracks backed by the same billing ledger and safety rules:

1. **Remote Hosted MCP**: %[1]s/api/mcp (Streamable HTTP + OAuth 2.1 with PKCE & Dynamic Client Registration)
2. **CLI & Local Stdio MCP**: npm install -g @omnimux/cli (omnimux mcp serve)
3. **Portable Agent Skills**: omnimux skill install --user (supports Claude Code, Codex, OpenClaw, Cursor, Antigravity)

## Machine-Readable Docs

- [Agent Integration Guide](%[1]s/agents.md): Setup instructions for MCP, CLI, and Agent Skills
- [Remote MCP Reference](%[1]s/mcp.md): Streamable HTTP endpoint, OAuth 2.1 metadata, toolsets, and 14 user tools
- [CLI Reference](%[1]s/cli.md): @omnimux/cli install, split device login, and safe dry-run usage
- [Agent Skills Index](%[1]s/skills.md): Core and library methodology skills for AI content commerce
- [OAuth Protected Resource Metadata](%[1]s/.well-known/oauth-protected-resource/api/mcp): RFC 9728 discovery
- [OAuth Authorization Server Metadata](%[1]s/.well-known/oauth-authorization-server): RFC 8414 discovery
`, siteURL)
}

func renderMCPMarkdown(siteURL string) string {
	return fmt.Sprintf(`# OmniMux Remote MCP Server

- **Endpoint**: %[1]s/api/mcp
- **Transport**: MCP Streamable HTTP (POST JSON-RPC 2.0, stateless)
- **Auth**: OAuth 2.1 Authorization Code + PKCE (RFC 9728 Protected Resource Metadata + RFC 8414 + RFC 7591 DCR)
- **Toolset Slicing**: Append ?toolsets=account,media,influencer,inspiration,social,research,relay to load only needed tools.

## 14 User-Level Tools

- omnimux_account_info (account): Profile, pay-per-generation credits (1 USD = 10 credits), OAuth spend caps
- omnimux_usage_logs (account): Account billing and request history
- omnimux_models_list (media): Filtered AI model catalog and credit pricing quotes
- omnimux_estimate_cost (media): Dry-run estimator returning credits and single-use 10-minute estimate_token
- omnimux_file_upload (media): Storage quota check and URL/presigned file upload
- omnimux_influencer_assets (influencer): Presets, visual styles, reference templates, characters, tasks
- omnimux_influencer_create (influencer): Create character, multiview, styling, motion/recreate video, or upscale tasks
- omnimux_influencer_analyze (influencer): Inspect reference video or run viral recreation analysis
- omnimux_task_get (media): Poll influencer, video, or social post tasks (2s server-cached)
- omnimux_inspiration (inspiration): Search community inspiration and create share links
- omnimux_social_accounts (social): List connected official TikTok accounts and creator capabilities
- omnimux_social_post (social): Presign social media or send TikTok inbox drafts (tiktok_direct draft mode; requires confirm=true)
- omnimux_research (research): 7-platform search, transcripts, comments, creator feeds, video resolution (supports dry_run=true)
- omnimux_relay_execute (relay): Execute chat, responses, image, or video via grant's bound API token slot (AllowIps must be empty)

## Local Stdio MCP Alternative

For hosts needing local disk uploads, 8-platform MP4 downloads, or bundled skills over stdio:

- Command: npx -y @omnimux/cli mcp serve (18 curated tools across 8 default toolsets: account, media, assets, influencer, inspiration, social, research, relay; preserving standalone omnimux_assets_catalog, omnimux_assets_list, omnimux_assets_resolve)
- Flags: --read-only (12 tools), --toolsets <csv> (replaces default groups, e.g. --toolsets hosted for the 2 opt-in hosted tools or comma-joined with defaults), or --surface full (97 CLI leaves); also exposes omnimux://skills/* Markdown resources

## Safety & Billing Guardrails

- Always call omnimux_estimate_cost or dry_run=true before expensive jobs.
- On 402 insufficient_balance, OmniMux returns a 24-hour draft_id for one-call resume after top-up.
`, siteURL)
}

func renderCLIMarkdown(siteURL string) string {
	return fmt.Sprintf(`# OmniMux CLI (@omnimux/cli)

- **Install**: npm install -g @omnimux/cli (Node >= 18)
- **Full Agent Guide**: %[1]s/agents.md

## Remote MCP Alternative (Zero Local Install)

- **Endpoint**: %[1]s/api/mcp (Streamable HTTP + OAuth 2.1 PKCE)
- **Guide**: %[1]s/mcp (%[1]s/mcp.md)

## Key Commands

- omnimux doctor — check installation, credentials, skills sync, and gateway connectivity
- omnimux login --no-wait --no-open / omnimux login --resume <flow_id> — split device-code login
- omnimux discover -q <topic> && omnimux inspect <model> — find models and exact parameter bounds
- omnimux mcp serve [--surface curated|full] [--toolsets <csv>] [--read-only] — start local stdio MCP server (18 curated tools by default)
`, siteURL)
}

func renderSkillsMarkdown(siteURL string) string {
	return fmt.Sprintf(`# OmniMux Agent Skills

Skills are 20 reusable content-commerce workflows (9 Core + 11 Library) that run on top of OmniMux MCP (omnimux://skills/* resources) or @omnimux/cli (flat local files).

- **Install Core Skills via CLI**: omnimux skill install --user
- **Install All Library Skills**: omnimux skill install --user --profile all
- **Zero-Install Remote MCP**: %[1]s/mcp (%[1]s/mcp.md)
- **Full Guide**: %[1]s/agents.md

## Supported Hosts

Claude Code, Codex, OpenClaw, Cursor, Antigravity, WorkBuddy, and any repo via <repo>/.agents/skills/<id>.
`, siteURL)
}
