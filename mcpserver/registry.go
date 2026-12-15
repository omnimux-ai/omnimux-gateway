package mcpserver

import (
	"context"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/oauth2as"
)

type ToolAnnotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
}

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations ToolAnnotations `json:"annotations"`
}

type toolHandlerFunc func(ctx context.Context, verified *oauth2as.VerifiedGrant, args map[string]any) (map[string]any, *toolFailure)

type registeredTool struct {
	Definition    ToolDefinition
	Toolset       string
	VisibleAny    []string
	Heavy         bool
	ResolveScopes func(args map[string]any) []string
	Invoke        toolHandlerFunc
}

func flatSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func prop(typ, desc string) map[string]any {
	return map[string]any{"type": typ, "description": desc}
}

func propEnum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}

func propStringArray(desc string) map[string]any {
	return map[string]any{
		"type":        "array",
		"description": desc,
		"items":       map[string]any{"type": "string"},
	}
}

func allRegisteredTools() []registeredTool {
	return []registeredTool{
		{
			Toolset:    "account",
			VisibleAny: []string{"profile:read", "wallet:read"},
			Definition: ToolDefinition{
				Name:        "omnimux_account_info",
				Description: "Get current OmniMux account profile, credit balance (1 USD = 10 credits), OAuth grant spend caps, and optional active subscriptions.",
				InputSchema: flatSchema(map[string]any{
					"include_subscriptions": prop("boolean", "Include active subscription summaries when wallet:read is granted."),
				}),
				Annotations: ToolAnnotations{Title: "Account Info", ReadOnlyHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(map[string]any) []string {
				return nil // checked dynamically via VisibleAny (profile:read or wallet:read)
			},
			Invoke: handleAccountInfo,
		},
		{
			Toolset:    "account",
			VisibleAny: []string{"usage:read"},
			Definition: ToolDefinition{
				Name:        "omnimux_usage_logs",
				Description: "Query usage and billing logs for the authenticated OmniMux account.",
				InputSchema: flatSchema(map[string]any{
					"page":            prop("integer", "1-based page index (default 1)."),
					"page_size":       prop("integer", "Items per page (1-50, default 20)."),
					"type":            prop("integer", "Optional log type filter."),
					"model_name":      prop("string", "Optional exact model name filter."),
					"start_timestamp": prop("integer", "Optional Unix start timestamp filter."),
					"end_timestamp":   prop("integer", "Optional Unix end timestamp filter."),
				}),
				Annotations: ToolAnnotations{Title: "Usage Logs", ReadOnlyHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(map[string]any) []string { return []string{"usage:read"} },
			Invoke:        handleUsageLogs,
		},
		{
			Toolset:    "media",
			VisibleAny: nil, // available to any authenticated grant
			Definition: ToolDefinition{
				Name:        "omnimux_models_list",
				Description: "List available AI models, endpoint types, groups, and structured USD/credit pricing quotes filtered to caller access.",
				InputSchema: flatSchema(map[string]any{
					"type":   propEnum("Optional capability filter.", "all", "text", "image", "video", "audio", "embedding"),
					"search": prop("string", "Optional substring filter on model name or brand."),
					"group":  prop("string", "Optional selectable billing group."),
					"limit":  prop("integer", "Max results to return (1-200, default 50)."),
				}),
				Annotations: ToolAnnotations{Title: "List Models & Pricing", ReadOnlyHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(map[string]any) []string { return nil },
			Invoke:        handleModelsList,
		},
		{
			Toolset:    "media",
			VisibleAny: nil, // available to any authenticated grant
			Definition: ToolDefinition{
				Name:        "omnimux_estimate_cost",
				Description: "Dry-run cost estimator returning raw quota, credits (1 USD = 10 credits), grant cap check, and a 10-minute single-use estimate_token.",
				InputSchema: flatSchema(map[string]any{
					"action":          propEnum("Target operation to estimate.", "influencer_character", "influencer_multiview", "influencer_styling", "influencer_video", "influencer_upscale", "research", "relay_chat", "relay_image", "relay_video"),
					"model":           prop("string", "Target model name (when applicable)."),
					"group":           prop("string", "Optional billing group."),
					"resolution":      prop("string", "Optional resolution tier such as 1K, 2K, 720p, 1080p."),
					"size":            prop("string", "Optional image/video size alias (used identically to resolution)."),
					"duration_sec":    prop("integer", "Optional video duration in seconds (1-3600)."),
					"n":               prop("integer", "Optional generation count multiplier (1-128)."),
					"max_tokens":      prop("integer", "Optional token budget for relay_chat."),
					"research_action": propEnum("Sub-action when action is research.", "transcript", "search", "channel", "comments", "video"),
					"url":             prop("string", "Target URL for research estimate."),
					"platform":        prop("string", "Target platform for research estimate (yt, tt, x, ig, rd, dy, xhs)."),
					"query":           prop("string", "Search query for research search estimate."),
					"handle":          prop("string", "Creator handle for research channel estimate."),
					"asr_fallback":    prop("boolean", "Whether audio ASR fallback is enabled for research transcript."),
				}, "action"),
				Annotations: ToolAnnotations{Title: "Estimate Cost", ReadOnlyHint: true, IdempotentHint: false},
			},
			ResolveScopes: func(map[string]any) []string { return nil },
			Invoke:        handleEstimateCost,
		},
		{
			Toolset:    "media",
			VisibleAny: []string{"files:read", "files:write"},
			Definition: ToolDefinition{
				Name:        "omnimux_file_upload",
				Description: "Check hosted storage quota or upload/presign media assets into OmniMux user storage.",
				InputSchema: flatSchema(map[string]any{
					"action":    propEnum("File operation.", "quota", "from_url", "presign", "confirm"),
					"file_url":  prop("string", "Public HTTP/HTTPS source URL (required for action=from_url)."),
					"file_name": prop("string", "Target filename (optional for from_url, required for presign)."),
					"file_size": prop("integer", "Exact byte size (required for action=presign)."),
					"mime_type": prop("string", "MIME content type such as image/png or video/mp4 (required for action=presign)."),
					"purpose":   prop("string", "Optional upload purpose hint (e.g. influencer_video)."),
					"file_id":   prop("string", "Pending presign ticket file_id (required for action=confirm)."),
				}, "action"),
				Annotations: ToolAnnotations{Title: "File Storage Upload", OpenWorldHint: true},
			},
			ResolveScopes: func(args map[string]any) []string {
				if strings.EqualFold(stringArg(args, "action"), "quota") {
					return nil // checked in handler for files:read OR files:write
				}
				return []string{"files:write"}
			},
			Invoke: handleFileUpload,
		},
		{
			Toolset:    "influencer",
			VisibleAny: []string{"influencer:read", "influencer_creation:read"},
			Definition: ToolDefinition{
				Name:        "omnimux_influencer_assets",
				Description: "Browse AI Influencer workbench presets, visual styles, reference templates, creation options, characters, or task history.",
				InputSchema: flatSchema(map[string]any{
					"kind":        propEnum("Asset catalog or history type.", "options", "presets", "styles", "templates", "characters", "character", "tasks"),
					"task_id":     prop("string", "Required when kind=character."),
					"source":      propEnum("Preset source when kind=presets.", "published", "builtin", "all"),
					"tier":        prop("string", "Optional character tier filter when kind=presets."),
					"style_kind":  propEnum("Style filter when kind=styles.", "all", "styling", "motion"),
					"slot":        prop("string", "Template slot filter when kind=templates."),
					"q":           prop("string", "Search query when kind=templates."),
					"variant":     prop("string", "Template variant filter."),
					"modality":    prop("string", "Template modality filter."),
					"filter_kind": prop("string", "Task kind filter when kind=tasks (character, multiview, styling, video, image_upscale, video_upscale)."),
					"status":      prop("string", "Task status filter when kind=tasks."),
					"page":        prop("integer", "Page index (default 1)."),
					"page_size":   prop("integer", "Items per page (default 20)."),
				}, "kind"),
				Annotations: ToolAnnotations{Title: "Influencer Assets & Characters", ReadOnlyHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(args map[string]any) []string {
				switch strings.ToLower(stringArg(args, "kind")) {
				case "presets", "styles", "templates":
					return []string{"influencer:read"}
				default:
					return []string{"influencer_creation:read"}
				}
			},
			Invoke: handleInfluencerAssets,
		},
		{
			Toolset:    "influencer",
			VisibleAny: []string{"influencer_creation:write"},
			Heavy:      true,
			Definition: ToolDefinition{
				Name:        "omnimux_influencer_create",
				Description: "Create an AI Influencer character, turnaround multiview, styled image, motion/recreate video, or upscale task with spend cap protection and 402 draft resume. Parameter kind is required on new calls; omit only when resuming via draft_id.",
				InputSchema: flatSchema(map[string]any{
					"kind":              propEnum("Creation task type.", "character", "multiview", "styling", "video", "upscale"),
					"request_id":        prop("string", "Idempotency key (8-128 ASCII chars) for safe retries."),
					"tier":              prop("string", "Character tier (e.g. standard, flagship)."),
					"brief":             prop("string", "Character brief description."),
					"prompt":            prop("string", "Prompt for image/video generation."),
					"model":             prop("string", "Model override allowed by creation options."),
					"model_version":     prop("string", "Model variant/version."),
					"aspect_ratio":      prop("string", "Target aspect ratio such as 9:16, 3:4, 16:9, 1:1."),
					"resolution":        prop("string", "Target resolution such as 1K, 2K, 720p, 1080p."),
					"framing":           prop("string", "Shot framing."),
					"view_mode":         prop("string", "Character view mode."),
					"image_url":         prop("string", "Primary reference image URL."),
					"character_task_id": prop("string", "Completed character task ID for multiview or video."),
					"source_task_id":    prop("string", "Source task ID for upscale."),
					"subject_images":    propStringArray("Subject image URLs for styling."),
					"image_urls":        propStringArray("Image URLs for video or upscale."),
					"video_url":         prop("string", "Reference video URL for video or upscale."),
					"video_task_id":     prop("string", "Completed video task ID."),
					"mode":              prop("string", "Video creation mode (motion, replace, recreate)."),
					"duration_sec":      prop("integer", "Target duration in seconds for mode=recreate."),
					"media_type":        propEnum("Upscale target type.", "image", "video"),
					"preset_id":         prop("string", "Styling preset ID."),
					"output_format":     prop("string", "Upscale output format."),
					"scene":             prop("string", "Video upscale scene profile."),
					"enhance_style":     prop("string", "Video upscale enhancement style."),
					"estimate_token":    prop("string", "Optional single-use estimate_token from omnimux_estimate_cost."),
					"draft_id":          prop("string", "Optional draft_id returned from an earlier 402 insufficient_balance failure."),
				}),
				Annotations: ToolAnnotations{Title: "Create Influencer Asset", DestructiveHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(map[string]any) []string { return []string{"influencer_creation:write"} },
			Invoke:        handleInfluencerCreate,
		},
		{
			Toolset:    "influencer",
			VisibleAny: []string{"influencer_creation:read", "influencer_creation:write"},
			Definition: ToolDefinition{
				Name:        "omnimux_influencer_analyze",
				Description: "Inspect a reference video for technical constraints, analyze a viral reference clip for recreation prompts, or fetch an existing analysis task.",
				InputSchema: flatSchema(map[string]any{
					"action":        propEnum("Analysis operation.", "inspect_video", "analyze", "get_analysis"),
					"mode":          prop("string", "Inspection mode (motion, replace, recreate)."),
					"video_url":     prop("string", "Uploaded reference video URL."),
					"video_task_id": prop("string", "Owned video task ID for inspect_video."),
					"image_urls":    propStringArray("Subject/reference image URLs for action=analyze."),
					"image_tags":    propStringArray("Optional tags corresponding to image_urls."),
					"prompt":        prop("string", "Creator intent or target script notes for action=analyze."),
					"resolution":    prop("string", "Planned output resolution hint."),
					"task_id":       prop("string", "Analysis task ID required for action=get_analysis."),
				}, "action"),
				Annotations: ToolAnnotations{Title: "Analyze Reference Video", OpenWorldHint: true},
			},
			ResolveScopes: func(args map[string]any) []string {
				if strings.EqualFold(stringArg(args, "action"), "analyze") {
					return []string{"influencer_creation:write"}
				}
				return []string{"influencer_creation:read"}
			},
			Invoke: handleInfluencerAnalyze,
		},
		{
			Toolset:    "media",
			VisibleAny: []string{"influencer_creation:read", "model_relay:execute", "social:read"},
			Definition: ToolDefinition{
				Name:        "omnimux_task_get",
				Description: "Fetch status and artifact URLs for an async influencer task, influencer idempotency request, video generation task, or social post (2s cached).",
				InputSchema: flatSchema(map[string]any{
					"kind":     propEnum("Task domain.", "influencer_task", "influencer_request", "video_task", "social_post"),
					"id":       prop("string", "Task ID, request_id, or post ID."),
					"provider": prop("string", "Optional social provider hint when kind=social_post."),
					"refresh":  prop("boolean", "For social_post: whether to refresh upstream status (default true)."),
				}, "kind", "id"),
				Annotations: ToolAnnotations{Title: "Get Async Task Status", ReadOnlyHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(args map[string]any) []string {
				switch strings.ToLower(stringArg(args, "kind")) {
				case "video_task":
					return []string{"model_relay:execute"}
				case "social_post":
					return []string{"social:read"}
				default:
					return []string{"influencer_creation:read"}
				}
			},
			Invoke: handleTaskGet,
		},
		{
			Toolset:    "inspiration",
			VisibleAny: []string{"inspiration:read", "inspiration:write"},
			Definition: ToolDefinition{
				Name:        "omnimux_inspiration",
				Description: "Browse OmniMux community inspiration items, categories, and tags, or create a share link.",
				InputSchema: flatSchema(map[string]any{
					"action":      propEnum("Inspiration operation.", "list", "get", "categories", "tags", "share"),
					"id":          prop("string", "Inspiration ID (for get or cloud share)."),
					"q":           prop("string", "Search keyword when action=list."),
					"category":    prop("string", "Category filter when action=list."),
					"source":      propEnum("Share source when action=share.", "cloud", "local"),
					"expire":      prop("string", "Share expiration hint such as 3d or forever (admin/cloud rules apply)."),
					"title":       prop("string", "Share title when source=local."),
					"description": prop("string", "Share description when source=local."),
					"prompt":      prop("string", "Share prompt text when source=local."),
					"model":       prop("string", "Model key when source=local."),
					"media_type":  prop("string", "Media type (image/video) when source=local."),
					"media_url":   prop("string", "Media URL when source=local."),
					"cover_url":   prop("string", "Optional thumbnail/cover URL when source=local."),
					"page":        prop("integer", "Page index when action=list."),
					"page_size":   prop("integer", "Items per page when action=list."),
				}, "action"),
				Annotations: ToolAnnotations{Title: "Inspiration Library", IdempotentHint: true},
			},
			ResolveScopes: func(args map[string]any) []string {
				if strings.EqualFold(stringArg(args, "action"), "share") {
					return []string{"inspiration:write"}
				}
				return []string{"inspiration:read"}
			},
			Invoke: handleInspiration,
		},
		{
			Toolset:    "social",
			VisibleAny: []string{"social:read"},
			Definition: ToolDefinition{
				Name:        "omnimux_social_accounts",
				Description: "List connected social distribution accounts (TikTok official Creator integration) or inspect creator info.",
				InputSchema: flatSchema(map[string]any{
					"action":     propEnum("Account operation.", "list", "creator_info"),
					"account_id": prop("string", "Connected social account ID (required for creator_info)."),
					"provider":   prop("string", "Social provider identifier (default tiktok_direct)."),
				}, "action"),
				Annotations: ToolAnnotations{Title: "Social Accounts", ReadOnlyHint: true, IdempotentHint: true},
			},
			ResolveScopes: func(map[string]any) []string { return []string{"social:read"} },
			Invoke:        handleSocialAccounts,
		},
		{
			Toolset:    "social",
			VisibleAny: []string{"social:read", "social:write"},
			Definition: ToolDefinition{
				Name:        "omnimux_social_post",
				Description: "Presign social media uploads, create a TikTok draft upload post (requires confirm=true), or check social post status.",
				InputSchema: flatSchema(map[string]any{
					"action":          propEnum("Social operation.", "get", "presign_media", "create"),
					"post_id":         prop("string", "Post ID (required for action=get)."),
					"provider":        prop("string", "Social provider identifier (default tiktok_direct)."),
					"account_ids":     propStringArray("Target connected social account IDs for action=create."),
					"content":         prop("string", "Post caption or copy."),
					"title":           prop("string", "Optional post title."),
					"description":     prop("string", "Optional extended description."),
					"media_url":       prop("string", "Uploaded media URL for action=create."),
					"content_type":    prop("string", "MIME content type such as video/mp4 or image/jpeg (required for action=presign_media)."),
					"media_type":      prop("string", "Media MIME or kind for presign_media / create (video or image)."),
					"file_name":       prop("string", "Filename for action=presign_media."),
					"file_size":       prop("integer", "Byte size for action=presign_media."),
					"idempotency_key": prop("string", "Idempotency-Key header for safe retries on create."),
					"is_aigc":         prop("boolean", "Whether media carries AIGC disclosure flag."),
					"confirm":         prop("boolean", "Must be true to execute action=create."),
				}, "action"),
				Annotations: ToolAnnotations{Title: "Social Post (TikTok Draft)", DestructiveHint: true, OpenWorldHint: true},
			},
			ResolveScopes: func(args map[string]any) []string {
				if strings.EqualFold(stringArg(args, "action"), "get") {
					return []string{"social:read"}
				}
				return []string{"social:write"}
			},
			Invoke: handleSocialPost,
		},
		{
			Toolset:    "research",
			VisibleAny: []string{"research:read"},
			Heavy:      true,
			Definition: ToolDefinition{
				Name:        "omnimux_research",
				Description: "Run multi-platform social video research (transcript, keyword search, creator channel, top comments, video metadata) with dry_run cost preview and Spend Cap enforcement. Parameter action is required on new calls; omit only when resuming via draft_id.",
				InputSchema: flatSchema(map[string]any{
					"action":           propEnum("Research operation.", "transcript", "search", "channel", "comments", "video"),
					"url":              prop("string", "Target post or video URL (required for transcript, comments, video)."),
					"platform":         prop("string", "Platform alias or code (yt, tt, rd, x, xhs, dy, ig) for search/channel."),
					"query":            prop("string", "Search query (required for search)."),
					"handle":           prop("string", "Creator handle (required for channel)."),
					"range":            propEnum("Date range for search.", "7d", "30d", "all"),
					"sort":             prop("string", "Sort order for search."),
					"limit":            prop("integer", "Result limit."),
					"top":              prop("integer", "Top comment count when action=comments."),
					"head_sec":         prop("integer", "Opening transcript window in seconds (1-120)."),
					"head_chars":       prop("integer", "Opening transcript character cap (20-4000)."),
					"lang":             prop("string", "Caption language code or auto."),
					"asr_fallback":     prop("boolean", "Allow paid audio ASR fallback when captions are missing."),
					"include_retweets": prop("boolean", "Include retweets for X channel lookups."),
					"quality":          prop("string", "Target quality hint for action=video."),
					"dry_run":          prop("boolean", "When true, returns cost & route preview without external requests or charge."),
					"estimate_token":   prop("string", "Optional single-use estimate_token from omnimux_estimate_cost."),
					"draft_id":         prop("string", "Optional draft_id returned after an insufficient_balance error."),
				}),
				Annotations: ToolAnnotations{Title: "Social Research", OpenWorldHint: true},
			},
			ResolveScopes: func(map[string]any) []string { return []string{"research:read"} },
			Invoke:        handleResearch,
		},
		{
			Toolset:    "relay",
			VisibleAny: []string{"model_relay:execute"},
			Heavy:      true,
			Definition: ToolDefinition{
				Name:        "omnimux_relay_execute",
				Description: "Execute a model relay call (chat, responses, image, or video) through the grant's bound API token slot (AllowIps must be empty), with Spend Cap and 402 draft resume. Parameters mode and model are required on new calls; omit only when resuming via draft_id.",
				InputSchema: flatSchema(map[string]any{
					"mode":           propEnum("Relay execution mode.", "chat", "responses", "image", "video"),
					"model":          prop("string", "Target model ID from omnimux_models_list."),
					"group":          prop("string", "Optional selectable billing group."),
					"prompt":         prop("string", "Input prompt for responses, image, video, or simple chat."),
					"system":         prop("string", "Optional system instruction for chat/responses."),
					"messages_json":  prop("string", "Optional JSON array string of chat messages (overrides prompt when set)."),
					"max_tokens":     prop("integer", "Optional max output tokens for chat/responses."),
					"temperature":    prop("number", "Optional sampling temperature."),
					"n":              prop("integer", "Image generation count (1-128)."),
					"size":           prop("string", "Image or video size/resolution string."),
					"aspect_ratio":   prop("string", "Aspect ratio for image or video."),
					"duration_sec":   prop("integer", "Video duration in seconds (1-3600)."),
					"image_url":      prop("string", "Optional reference image URL for image-to-video or image edit."),
					"estimate_token": prop("string", "Optional single-use estimate_token from omnimux_estimate_cost."),
					"draft_id":       prop("string", "Optional draft_id returned after a 402 insufficient_balance failure."),
				}),
				Annotations: ToolAnnotations{Title: "Execute AI Model Relay", DestructiveHint: true, OpenWorldHint: true},
			},
			ResolveScopes: func(map[string]any) []string { return []string{"model_relay:execute"} },
			Invoke:        handleRelayExecute,
		},
	}
}

func findRegisteredTool(name string) (registeredTool, bool) {
	for _, t := range allRegisteredTools() {
		if t.Definition.Name == name {
			return t, true
		}
	}
	return registeredTool{}, false
}

func filterToolsForGrant(verified *oauth2as.VerifiedGrant, toolsetsRaw string) []ToolDefinition {
	var wanted map[string]bool
	if strings.TrimSpace(toolsetsRaw) != "" {
		wanted = make(map[string]bool)
		for part := range strings.SplitSeq(toolsetsRaw, ",") {
			p := strings.ToLower(strings.TrimSpace(part))
			if p != "" {
				wanted[p] = true
			}
		}
	}

	all := allRegisteredTools()
	out := make([]ToolDefinition, 0, len(all))
	for _, t := range all {
		if wanted != nil && !wanted[t.Toolset] {
			continue
		}
		if !toolVisibleToGrant(t, verified) {
			continue
		}
		out = append(out, t.Definition)
	}
	return out
}

func toolVisibleToGrant(t registeredTool, verified *oauth2as.VerifiedGrant) bool {
	if verified == nil || verified.Grant == nil || verified.Grant.RevokedAt != nil {
		return false
	}
	if len(t.VisibleAny) == 0 {
		return true
	}
	for _, s := range t.VisibleAny {
		if slices.Contains(verified.Scopes, s) {
			return true
		}
	}
	return false
}

func missingGrantScopes(granted []string, required []string) []string {
	var missing []string
	for _, req := range required {
		if !slices.Contains(granted, req) {
			missing = append(missing, req)
		}
	}
	return missing
}

func stringArg(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func boolArg(args map[string]any, key string) (bool, bool) {
	if args == nil {
		return false, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

func intArg(args map[string]any, key string) (int, bool) {
	if args == nil {
		return 0, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func floatArg(args map[string]any, key string) (float64, bool) {
	if args == nil {
		return 0, false
	}
	v, ok := args[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func stringSliceArg(args map[string]any, key string) []string {
	if args == nil {
		return nil
	}
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	items, ok := v.([]any)
	if !ok {
		if direct, ok := v.([]string); ok {
			return direct
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				out = append(out, trimmed)
			}
		}
	}
	return out
}
