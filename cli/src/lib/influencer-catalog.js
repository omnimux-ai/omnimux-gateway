/** Public read-only catalog helpers for `/influencer` datasets (no authentication required). */

const { ApiError } = require("./errors");
const { joinUrl } = require("./http");
const { onlyFlags, requireId, positiveInt, invalid } = require("./influencer-input");

const TIERS = ["normal", "freak", "total", "cats", "dogs"];
const TEMPLATE_SLOTS = ["pose", "costume", "portrait", "scene", "style", "accessory", "furniture", "animal"];

function resolveAssetUrl(baseUrl, raw) {
  if (typeof raw !== "string" || !raw) return "";
  if (/^https?:\/\//i.test(raw)) return raw;
  if (raw.startsWith("/")) return joinUrl(baseUrl, raw);
  return raw;
}

function assertSuccess(res, label) {
  if (!res || res.success !== true || res.data === undefined) {
    throw new ApiError(`${label} service returned an invalid response`, { subtype: "invalid_response" });
  }
  return res;
}

function matchText(haystacks, query) {
  if (!query) return true;
  const q = query.toLowerCase();
  return haystacks.some((value) => {
    if (Array.isArray(value)) return value.some((v) => String(v || "").toLowerCase().includes(q));
    return String(value || "").toLowerCase().includes(q);
  });
}

function enrichOptionMedia(opt, baseUrl) {
  if (!opt || typeof opt !== "object") return opt;
  const out = { ...opt };
  if (typeof opt.imageUrl === "string" && opt.imageUrl) {
    out.image_url = resolveAssetUrl(baseUrl, opt.imageUrl);
  }
  return out;
}

function filterCharacterTaxonomy(raw, tier, category, baseUrl) {
  if (!raw || typeof raw !== "object") return null;
  const out = { ...raw };
  if (raw.tier_group && Array.isArray(raw.tier_group.options)) {
    out.tier_group = {
      ...raw.tier_group,
      options: raw.tier_group.options.map((o) => enrichOptionMedia(o, baseUrl)),
    };
  }
  const cats = Array.isArray(raw.categories) ? raw.categories : [];
  const filteredCats = [];
  for (const cat of cats) {
    if (category && String(cat.id || "").toLowerCase() !== category.toLowerCase()) continue;
    let options = Array.isArray(cat.options) ? cat.options : [];
    if (tier) {
      options = options.filter((o) => Array.isArray(o.visibleIn) && o.visibleIn.includes(tier));
      if (!options.length) continue;
    }
    filteredCats.push({ ...cat, options: options.map((o) => enrichOptionMedia(o, baseUrl)) });
  }
  out.categories = filteredCats;
  if (Array.isArray(raw.category_priority)) {
    const keptIds = new Set(filteredCats.map((c) => c.id));
    out.category_priority = raw.category_priority.filter((id) => keptIds.has(id));
  }
  return out;
}

function filterStylingTaxonomy(raw, category, baseUrl) {
  if (!raw || typeof raw !== "object") return null;
  const cats = Array.isArray(raw.categories) ? raw.categories : [];
  const filteredCats = [];
  for (const cat of cats) {
    if (category && String(cat.id || "").toLowerCase() !== category.toLowerCase()) continue;
    const options = Array.isArray(cat.options) ? cat.options.map((o) => enrichOptionMedia(o, baseUrl)) : [];
    filteredCats.push({ ...cat, options });
  }
  const out = { ...raw, categories: filteredCats };
  if (Array.isArray(raw.category_priority)) {
    const keptIds = new Set(filteredCats.map((c) => c.id));
    out.category_priority = raw.category_priority.filter((id) => keptIds.has(id));
  }
  return out;
}

async function getTaxonomy(ctx, flags) {
  onlyFlags(flags, ["kind", "tier", "category"]);
  const kind = flags.kind ? String(flags.kind).toLowerCase() : "all";
  if (!["all", "character", "styling"].includes(kind)) {
    throw invalid("kind must be all, character, or styling", "--kind");
  }
  const tier = flags.tier ? String(flags.tier).trim() : "";
  if (tier && !TIERS.includes(tier)) {
    throw invalid("tier must be normal, freak, total, cats, or dogs", "--tier");
  }
  if (tier && kind === "styling") {
    throw invalid("--tier only applies to character taxonomy", "--tier");
  }
  const category = flags.category ? String(flags.category).trim() : "";
  const res = assertSuccess(await ctx.api("GET", "/api/influencer/taxonomy"), "taxonomy");
  const baseUrl = ctx.auth.baseUrl;
  const out = {};
  if (kind === "all" || kind === "character") {
    out.etag = res.etag || "";
    out.character = filterCharacterTaxonomy(res.data, tier, category, baseUrl);
  }
  if (kind === "all" || kind === "styling") {
    out.styling_etag = res.styling_etag || "";
    out.styling = filterStylingTaxonomy(res.styling, category, baseUrl);
  }
  return out;
}

function enrichPreset(item, baseUrl) {
  const out = { ...item };
  if (item.preview && typeof item.preview === "object") {
    out.preview = { ...item.preview, url: resolveAssetUrl(baseUrl, item.preview.path) };
  }
  if (item.sheet && typeof item.sheet === "object") {
    out.sheet = { ...item.sheet, url: resolveAssetUrl(baseUrl, item.sheet.path) };
  }
  if (item.thumbnail && typeof item.thumbnail === "object") {
    out.thumbnail = { ...item.thumbnail, url: resolveAssetUrl(baseUrl, item.thumbnail.path) };
  }
  return out;
}

async function listPresets(ctx, flags) {
  onlyFlags(flags, ["source", "tier", "query", "page", "page_size", "limit"]);
  if (flags.limit !== undefined && flags.page_size !== undefined) {
    throw invalid("use either --page-size or --limit", "--limit");
  }
  const source = flags.source ? String(flags.source).toLowerCase() : "all";
  if (!["all", "published", "builtin"].includes(source)) {
    throw invalid("source must be all, published, or builtin", "--source");
  }
  const tier = flags.tier ? String(flags.tier).trim() : "";
  if (tier && !TIERS.includes(tier)) {
    throw invalid("tier must be normal, freak, total, cats, or dogs", "--tier");
  }
  const page = positiveInt(flags.page, "--page", 1, 1000000);
  const pageSize = flags.limit !== undefined
    ? positiveInt(flags.limit, "--limit", 20, 100)
    : positiveInt(flags.page_size, "--page-size", 20, 100);
  const queryText = flags.query ? String(flags.query).trim() : "";

  const params = new URLSearchParams({ source });
  if (tier) params.set("tier", tier);
  const res = assertSuccess(await ctx.api("GET", `/api/influencer/presets?${params}`), "presets");
  const rawItems = Array.isArray(res.data.items) ? res.data.items : [];
  const filtered = rawItems
    .filter((item) => matchText([item.id, item.name, item.brief, item.tier], queryText))
    .map((item) => enrichPreset(item, ctx.auth.baseUrl));
  const start = (page - 1) * pageSize;
  const items = start >= filtered.length ? [] : filtered.slice(start, start + pageSize);
  return { source, items, total: filtered.length, page, page_size: pageSize };
}

async function getPreset(ctx, id, flags) {
  onlyFlags(flags, ["source"]);
  const presetId = requireId(id, "preset_id");
  const source = flags.source ? String(flags.source).toLowerCase() : "all";
  if (!["all", "published", "builtin"].includes(source)) {
    throw invalid("source must be all, published, or builtin", "--source");
  }
  const res = assertSuccess(await ctx.api("GET", `/api/influencer/presets?source=${encodeURIComponent(source)}`), "presets");
  const rawItems = Array.isArray(res.data.items) ? res.data.items : [];
  const match = rawItems.find((item) => item && item.id === presetId);
  if (!match) {
    throw new ApiError("preset not found", { subtype: "not_found", status: 404 });
  }
  return enrichPreset(match, ctx.auth.baseUrl);
}

function enrichExploreItem(item, shelfName, heroSet, baseUrl) {
  return {
    ...item,
    shelf: shelfName,
    is_hero: heroSet.has(item.id),
    video_url: resolveAssetUrl(baseUrl, item.videoUrl),
    thumb_url: resolveAssetUrl(baseUrl, item.thumbPath),
    usable_as_video_input: true,
  };
}

async function listExplore(ctx, flags) {
  onlyFlags(flags, ["surface", "shelf", "mode", "category", "query", "limit"]);
  const surface = flags.surface ? String(flags.surface).toLowerCase() : "web";
  if (!["web", "app"].includes(surface)) {
    throw invalid("surface must be web or app", "--surface");
  }
  const shelf = flags.shelf ? String(flags.shelf).toLowerCase() : "all";
  if (!["all", "hero", "presets", "community"].includes(shelf)) {
    throw invalid("shelf must be all, hero, presets, or community", "--shelf");
  }
  const mode = flags.mode ? String(flags.mode).toLowerCase() : "";
  if (mode && !["motion", "replace", "recreate"].includes(mode)) {
    throw invalid("mode must be motion, replace, or recreate", "--mode");
  }
  const category = flags.category ? String(flags.category).trim().toLowerCase() : "";
  const queryText = flags.query ? String(flags.query).trim() : "";
  const limit = flags.limit !== undefined ? positiveInt(flags.limit, "--limit", undefined, 500) : undefined;

  const res = assertSuccess(await ctx.api("GET", `/api/influencer/explore?surface=${encodeURIComponent(surface)}`), "explore");
  const snapshot = res.data || {};
  const heroIds = Array.isArray(snapshot.hero) ? snapshot.hero : [];
  const heroSet = new Set(heroIds);
  const presets = (Array.isArray(snapshot.presets) ? snapshot.presets : []).map((it) => enrichExploreItem(it, "presets", heroSet, ctx.auth.baseUrl));
  const community = (Array.isArray(snapshot.community) ? snapshot.community : []).map((it) => enrichExploreItem(it, "community", heroSet, ctx.auth.baseUrl));

  let combined;
  if (shelf === "presets") combined = presets;
  else if (shelf === "community") combined = community;
  else if (shelf === "hero") {
    const byId = new Map([...presets, ...community].map((it) => [it.id, it]));
    combined = heroIds.map((hid) => byId.get(hid)).filter(Boolean);
  } else combined = [...presets, ...community];

  const filtered = combined.filter((item) => {
    if (mode && String(item.mode || "").toLowerCase() !== mode) return false;
    if (category) {
      const catMatch = String(item.category || "").toLowerCase() === category;
      const tagMatch = Array.isArray(item.tags) && item.tags.some((t) => String(t || "").toLowerCase() === category);
      if (!catMatch && !tagMatch) return false;
    }
    return matchText([item.id, item.title, item.description, item.prompt, item.category, item.tags], queryText);
  });

  const items = limit !== undefined ? filtered.slice(0, limit) : filtered;
  return {
    surface: snapshot.surface || surface,
    etag: res.etag || "",
    updated_at: snapshot.updated_at || "",
    hero: heroIds,
    total: filtered.length,
    items,
  };
}

async function getExplore(ctx, id, flags) {
  onlyFlags(flags, ["surface"]);
  const itemId = requireId(id, "explore_id");
  const surface = flags.surface ? String(flags.surface).toLowerCase() : "web";
  if (!["web", "app"].includes(surface)) {
    throw invalid("surface must be web or app", "--surface");
  }
  const res = assertSuccess(await ctx.api("GET", `/api/influencer/explore?surface=${encodeURIComponent(surface)}`), "explore");
  const snapshot = res.data || {};
  const heroSet = new Set(Array.isArray(snapshot.hero) ? snapshot.hero : []);
  for (const [shelfName, arr] of [["presets", snapshot.presets], ["community", snapshot.community]]) {
    if (!Array.isArray(arr)) continue;
    const match = arr.find((it) => it && it.id === itemId);
    if (match) return enrichExploreItem(match, shelfName, heroSet, ctx.auth.baseUrl);
  }
  throw new ApiError("explore item not found", { subtype: "not_found", status: 404 });
}

function enrichTemplateItem(item, baseUrl) {
  const defaultVariant = item.default_variant || "";
  const templateRef = `/api/reference-templates/${encodeURIComponent(item.id)}/asset${defaultVariant ? `/${encodeURIComponent(defaultVariant)}` : ""}`;
  return {
    ...item,
    thumb_url: resolveAssetUrl(baseUrl, item.thumb_url),
    template_ref: templateRef,
    variants: Array.isArray(item.variants)
      ? item.variants.map((v) => ({
          ...v,
          template_ref: `/api/reference-templates/${encodeURIComponent(item.id)}/asset/${encodeURIComponent(v.key)}`,
          resolved_url: resolveAssetUrl(baseUrl, v.url),
        }))
      : [],
  };
}

async function listTemplates(ctx, flags) {
  onlyFlags(flags, ["slot", "query", "variant", "modality", "facets", "page", "page_size"]);
  const query = new URLSearchParams();
  if (flags.slot) {
    if (!TEMPLATE_SLOTS.includes(flags.slot)) {
      throw invalid(`slot must be one of ${TEMPLATE_SLOTS.join(", ")}`, "--slot");
    }
    query.set("slot", flags.slot);
  }
  if (flags.query) query.set("q", String(flags.query).trim());
  if (flags.variant) query.set("variant", String(flags.variant).trim());
  if (flags.modality) query.set("modality", String(flags.modality).trim());
  if (Array.isArray(flags.facets)) {
    for (const pair of flags.facets) {
      const eq = String(pair).indexOf("=");
      if (eq <= 0 || eq === pair.length - 1) {
        throw invalid("--facet must use key=value", "--facet");
      }
      const key = pair.slice(0, eq).trim();
      const val = pair.slice(eq + 1).trim();
      if (!/^[a-z0-9_.-]+$/i.test(key) || !val) {
        throw invalid("--facet must use non-empty key=value", "--facet");
      }
      query.set(`facet.${key}`, val);
    }
  }
  query.set("page", String(positiveInt(flags.page, "--page", 1, 1000000)));
  query.set("page_size", String(positiveInt(flags.page_size, "--page-size", 24, 60)));

  const res = assertSuccess(await ctx.api("GET", `/api/reference-templates?${query}`), "reference-templates");
  const data = res.data || {};
  return {
    ...data,
    items: (Array.isArray(data.items) ? data.items : []).map((it) => enrichTemplateItem(it, ctx.auth.baseUrl)),
  };
}

async function getTemplate(ctx, id) {
  const templateId = requireId(id, "template_id");
  const res = assertSuccess(await ctx.api("GET", `/api/reference-templates/${encodeURIComponent(templateId)}`), "reference-templates");
  return enrichTemplateItem(res.data, ctx.auth.baseUrl);
}

function enrichStylingPreset(item, baseUrl) {
  const refs = {};
  if (item.references && typeof item.references === "object") {
    for (const [slot, ref] of Object.entries(item.references)) {
      refs[slot] = { ...ref, resolved_url: resolveAssetUrl(baseUrl, ref.url) };
    }
  }
  return {
    ...item,
    cover_url: resolveAssetUrl(baseUrl, item.cover_url),
    references: refs,
  };
}

function enrichMotionStyle(item, baseUrl) {
  return {
    ...item,
    preview_image_url: resolveAssetUrl(baseUrl, item.preview_image_url),
    preview_video_url: resolveAssetUrl(baseUrl, item.preview_video_url),
    use_prompt_only: true,
  };
}

async function listStyles(ctx, flags) {
  onlyFlags(flags, ["kind", "query", "limit"]);
  const kind = flags.kind ? String(flags.kind).toLowerCase() : "all";
  if (!["all", "styling", "motion"].includes(kind)) {
    throw invalid("kind must be all, styling, or motion", "--kind");
  }
  const queryText = flags.query ? String(flags.query).trim() : "";
  const limit = flags.limit !== undefined ? positiveInt(flags.limit, "--limit", undefined, 200) : undefined;

  const res = assertSuccess(await ctx.api("GET", `/api/influencer/styles?kind=${encodeURIComponent(kind)}`), "styles");
  const data = res.data || {};
  const out = { version: data.version || 1, etag: res.etag || "" };
  if (kind === "all" || kind === "styling") {
    let styling = (Array.isArray(data.styling_presets) ? data.styling_presets : [])
      .filter((s) => matchText([s.id, s.title, s.user_prompt], queryText))
      .map((s) => enrichStylingPreset(s, ctx.auth.baseUrl));
    if (limit !== undefined) styling = styling.slice(0, limit);
    out.styling_presets = styling;
  }
  if (kind === "all" || kind === "motion") {
    let motion = (Array.isArray(data.motion_styles) ? data.motion_styles : [])
      .filter((s) => matchText([s.id, s.name, s.summary, s.prompt], queryText))
      .map((s) => enrichMotionStyle(s, ctx.auth.baseUrl));
    if (limit !== undefined) motion = motion.slice(0, limit);
    out.motion_styles = motion;
  }
  return out;
}

async function getStyle(ctx, id, flags) {
  onlyFlags(flags, []);
  const styleId = requireId(id, "style_id");
  const res = assertSuccess(await ctx.api("GET", "/api/influencer/styles?kind=all"), "styles");
  const data = res.data || {};
  if (Array.isArray(data.styling_presets)) {
    const match = data.styling_presets.find((s) => s && s.id === styleId);
    if (match) return { kind: "styling", ...enrichStylingPreset(match, ctx.auth.baseUrl) };
  }
  if (Array.isArray(data.motion_styles)) {
    const match = data.motion_styles.find((s) => s && s.id === styleId);
    if (match) return { kind: "motion", ...enrichMotionStyle(match, ctx.auth.baseUrl) };
  }
  throw new ApiError("style not found", { subtype: "not_found", status: 404 });
}

module.exports = {
  getTaxonomy,
  listPresets,
  getPreset,
  listExplore,
  getExplore,
  listTemplates,
  getTemplate,
  listStyles,
  getStyle,
};
