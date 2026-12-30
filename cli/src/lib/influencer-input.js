/** Local-only input normalization. Never reads credentials, uploads, or probes media. */
const fs = require("fs");
const path = require("path");
const { UsageError } = require("./errors");
const { guessContentType } = require("./upload");

const API_ROOT = "/api/influencer/v1";
const REQUEST_ID = /^[A-Za-z0-9._:-]{8,128}$/;
const TEMPLATE_TOKEN = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const TEMPLATE_REF_PATH = /^\/api\/reference-templates\/[a-z0-9][a-z0-9_-]{0,63}\/asset(?:\/[a-z0-9][a-z0-9_-]{0,63})?$/;
const LIMITS = {
  image: 5 * 1024 * 1024,
  video: 100 * 1024 * 1024,
  recreate_video: 64 * 1024 * 1024,
  upscale_image_nb3: 10 * 1024 * 1024,
  upscale_image_volc: 5 * 1024 * 1024,
  upscale_video: 200 * 1024 * 1024,
};
const VALID_IMAGE_MIMES = ["image/png", "image/jpeg", "image/webp"];
const VALID_UPSCALE_VOLC_IMAGE_MIMES = ["image/jpeg", "image/png", "image/bmp"];
const VALID_VIDEO_MIMES = ["video/mp4", "video/quicktime"];
const VALID_UPSCALE_VIDEO_MIMES = [
  "video/mp4",
  "video/quicktime",
  "video/x-matroska",
  "video/x-msvideo",
  "video/mp2t",
  "video/x-flv",
  "video/x-ms-wmv",
  "video/x-m4v",
];
const CHARACTER_REF_SLOTS = ["front", "half", "full", "side_full"];
const STYLING_REF_SLOTS = ["costume", "pose", "scene", "style", "accessory", "furniture", "animal", "hair"];
const VIEW_MODE_RATIOS = {
  portrait: ["3:4", "9:16", "1:1", "16:9", "3:2", "4:3"],
  multiview_6: ["3:2"],
  outfit_sheet: ["3:2"],
  grey_studio_4: ["3:2"],
  white_grid_6: ["16:9"],
  classic_sheet: ["4:3"],
  dual_sheet: ["16:9"],
  turnaround_3: ["16:9"],
  multiview_8: ["16:9"],
  expression_4: ["1:1"],
};
const CREATE_FIELDS = {
  character: [
    "request_id", "tier", "selection", "brief", "image_url",
    "model", "model_version", "view_mode", "prompt", "aspect_ratio",
    "framing", "resolution", "reference_images", "identity_lock",
  ],
  video: [
    "request_id", "mode", "character_task_id", "image_urls", "video_url",
    "video_task_id", "resolution", "aspect_ratio", "prompt", "duration_sec",
  ],
  multiview: ["request_id"],
  styling: [
    "request_id", "model", "model_version", "resolution", "aspect_ratio",
    "framing", "subject_images", "references", "selection", "preset_id", "prompt",
  ],
  upscale: [
    "request_id", "media_type", "model", "source_task_id", "image_url", "image_urls",
    "video_url", "resolution", "resolution_limit", "output_format", "fps",
    "bitrate_level", "bitrate", "scene", "enhance_style",
  ],
  recreate_analysis: ["video_url", "image_urls", "image_tags", "prompt", "resolution"],
};
const FLAG_FIELDS = {
  "request-id": "request_id",
  type: "tier",
  tier: "tier",
  brief: "brief",
  selection: "selection",
  "reference-image": "image_url",
  character: "character_task_id",
  image: "image_urls",
  "image-tag": "image_tags",
  video: "video_url",
  "video-task": "video_task_id",
  mode: "mode",
  resolution: "resolution",
  "aspect-ratio": "aspect_ratio",
  prompt: "prompt",
  "duration-sec": "duration_sec",
  input: "input",
  page: "page",
  "page-size": "page_size",
  kind: "kind",
  status: "status",
  output: "output",
  timeout: "timeout",
  source: "source",
  surface: "surface",
  shelf: "shelf",
  slot: "slot",
  variant: "variant",
  modality: "modality",
  facet: "facets",
  query: "query",
  category: "category",
  limit: "limit",
  model: "model",
  "model-version": "model_version",
  "view-mode": "view_mode",
  framing: "framing",
  ref: "ref_specs",
  subject: "subject_images",
  template: "template_specs",
  "preset-id": "preset_id",
  "media-type": "media_type",
  "source-task": "source_task_id",
  "resolution-limit": "resolution_limit",
  "output-format": "output_format",
  fps: "fps",
  "bitrate-level": "bitrate_level",
  bitrate: "bitrate",
  scene: "scene",
  "enhance-style": "enhance_style",
};
const REPEATABLE_FIELDS = new Set([
  "image_urls",
  "image_tags",
  "subject_images",
  "ref_specs",
  "template_specs",
  "facets",
]);

function invalid(message, param) {
  return new UsageError(message, { subtype: "invalid_argument", param });
}

function parseFlags(args, globals = {}, allowedGlobals = []) {
  const flags = {}, positional = [];
  for (let i = 0; i < args.length; i++) {
    const arg = args[i];
    if (!arg.startsWith("--")) { positional.push(arg); continue; }
    const eq = arg.indexOf("=");
    const name = arg.slice(2, eq < 0 ? undefined : eq);
    if (name === "overwrite") {
      if (eq >= 0) throw invalid("--overwrite takes no value", arg);
      flags.overwrite = true;
      continue;
    }
    if (name === "identity-lock" || name === "no-identity-lock") {
      if (Object.hasOwn(flags, "identity_lock")) throw invalid("--identity-lock must be supplied once", "--identity-lock");
      if (name === "no-identity-lock") {
        if (eq >= 0) throw invalid("--no-identity-lock takes no value", arg);
        flags.identity_lock = false;
      } else if (eq < 0) {
        flags.identity_lock = true;
      } else {
        const rawVal = arg.slice(eq + 1).trim().toLowerCase();
        if (rawVal === "true") flags.identity_lock = true;
        else if (rawVal === "false") flags.identity_lock = false;
        else throw invalid("--identity-lock must be true or false", "--identity-lock");
      }
      continue;
    }
    const field = FLAG_FIELDS[name];
    if (!field) throw invalid(`unknown influencer flag: --${name}`, `--${name}`);
    const value = eq >= 0 ? arg.slice(eq + 1) : args[++i];
    if (value === undefined || value === "" || value.startsWith("--")) throw invalid(`--${name} requires a value`, `--${name}`);
    if (REPEATABLE_FIELDS.has(field)) (flags[field] ||= []).push(value);
    else {
      if (Object.hasOwn(flags, field)) throw invalid(`--${name} must be supplied once`, `--${name}`);
      flags[field] = value;
    }
  }
  // The root parser intercepts shared flags onto `globals`; map only those permitted for this leaf.
  const rootMappings = [
    ["mode", "mode"],
    ["pageSize", "page_size"],
    ["timeout", "timeout"],
    ["model", "model"],
    ["scene", "scene"],
    ["query", "query"],
    ["category", "category"],
    ["limit", "limit"],
  ];
  for (const [root, local] of rootMappings) {
    if (globals[root] !== undefined) {
      const flagName = `--${local.replaceAll("_", "-")}`;
      if (!allowedGlobals.includes(local)) throw invalid(`${flagName} is not supported for influencer`, flagName);
      if (Object.hasOwn(flags, local)) throw invalid(`duplicate ${flagName}`, flagName);
      flags[local] = globals[root];
    }
  }
  for (const key of ["group", "quota", "language", "resume"]) {
    if (globals[key] !== undefined) throw invalid(`--${key} is not supported for influencer`, `--${key}`);
  }
  return { flags, positional };
}

function onlyFlags(flags, allowed) {
  for (const field of Object.keys(flags)) if (!allowed.includes(field)) throw invalid(`unsupported field: ${field}`, field);
}

function requireId(value, label = "task_id") {
  if (typeof value !== "string" || !/^[A-Za-z0-9._:-]{1,128}$/.test(value)) throw invalid(`invalid ${label}`, label);
  return value;
}

function requestId(value) {
  if (typeof value !== "string" || !REQUEST_ID.test(value)) throw invalid("request_id must be 8-128 ASCII letters, digits, . _ : or -", "--request-id");
  return value;
}

function text(value, field, max) {
  if (typeof value !== "string" || [...value].length > max) throw invalid(`${field} must be a string of at most ${max} characters`, field);
  return value;
}

function isTemplateRef(value) {
  return typeof value === "string" && TEMPLATE_REF_PATH.test(value.trim());
}

function isTrustedTemplateUrl(value) {
  if (typeof value !== "string") return false;
  const trimmed = value.trim();
  return trimmed.startsWith("/api/reference-templates/") || /^https:\/\/files\.omnimux\.ai\/reference-templates\//i.test(trimmed);
}

function material(value, kind, opts = {}) {
  if (typeof value !== "string" || !value.trim()) throw invalid(`invalid ${kind} reference`);
  const trimmed = value.trim();
  if (opts.allowTemplateRef && isTemplateRef(trimmed)) return trimmed;
  if (/^https?:\/\//i.test(trimmed)) {
    let url;
    try { url = new URL(trimmed); } catch { throw invalid(`invalid ${kind} URL`); }
    if (url.protocol !== "https:" || url.username || url.password || !url.hostname || url.hash) throw invalid(`${kind} URL must use HTTPS without credentials or fragment`);
    return url.href;
  }
  if (/^[a-z][a-z0-9+.-]*:/i.test(trimmed) && !/^[A-Za-z]:[\\/]/.test(trimmed)) throw invalid(`${kind} reference must be a local file or HTTPS URL`);
  return path.resolve(trimmed);
}

function validateLocalFile(file, kind, maxBytes = LIMITS[kind], validMimes) {
  let stat;
  try { stat = fs.statSync(file); } catch { throw invalid(`${kind} file is unavailable`, kind); }
  if (!stat.isFile() || stat.size === 0) throw invalid(`${kind} must be a nonempty regular file`, kind);
  if (stat.size > maxBytes) throw invalid(`${kind} exceeds ${maxBytes / 1024 / 1024} MiB`, kind);
  const mime = guessContentType(file);
  const valid = validMimes || (kind === "image" ? VALID_IMAGE_MIMES : VALID_VIDEO_MIMES);
  if (!valid.includes(mime)) throw invalid(`unsupported ${kind} file type`, kind);
  return { bytes: stat.size, mime_type: mime };
}

function materials(kind, body) {
  if (kind === "character") {
    const refs = [];
    if (body.image_url) refs.push({ field: "image_url", value: body.image_url, kind: "image" });
    if (Array.isArray(body.reference_images)) {
      body.reference_images.forEach((item, index) => {
        if (item && item.url) refs.push({ field: "reference_images", index, prop: "url", value: item.url, kind: "image" });
      });
    }
    return refs;
  }
  if (kind === "styling") {
    const refs = (body.subject_images || []).map((value, index) => ({ field: "subject_images", index, value, kind: "image" }));
    if (Array.isArray(body.references)) {
      body.references.forEach((item, index) => {
        if (item && item.url) refs.push({ field: "references", index, prop: "url", value: item.url, kind: "image" });
      });
    }
    return refs;
  }
  if (kind === "upscale") {
    if (body.media_type === "image") {
      const validMimes = body.model === "volc-image-upscale" ? VALID_UPSCALE_VOLC_IMAGE_MIMES : VALID_IMAGE_MIMES;
      const maxBytes = body.model === "volc-image-upscale" ? LIMITS.upscale_image_volc : LIMITS.upscale_image_nb3;
      if (body.image_url) return [{ field: "image_url", value: body.image_url, kind: "image", maxBytes, validMimes }];
      if (Array.isArray(body.image_urls)) {
        return body.image_urls.map((value, index) => ({ field: "image_urls", index, value, kind: "image", maxBytes, validMimes }));
      }
      return [];
    }
    if (body.media_type === "video" && body.video_url) {
      return [{ field: "video_url", value: body.video_url, kind: "video", maxBytes: LIMITS.upscale_video, validMimes: VALID_UPSCALE_VIDEO_MIMES }];
    }
    return [];
  }
  if (kind !== "video" && kind !== "recreate_analysis") return [];
  const refs = (body.image_urls || []).map((value, index) => ({ field: "image_urls", index, value, kind: "image" }));
  if (body.video_url) refs.push({ field: "video_url", value: body.video_url, kind: "video", ...(kind === "recreate_analysis" ? { maxBytes: LIMITS.recreate_video } : {}) });
  return refs;
}

function isRemote(value) {
  return typeof value === "string" && (value.startsWith("https://") || isTemplateRef(value));
}

function splitSlotSpec(spec) {
  const str = String(spec || "").trim();
  const eq = str.indexOf("=");
  if (eq > 0 && /^[A-Za-z0-9_-]+$/.test(str.slice(0, eq))) {
    return { slot: str.slice(0, eq).trim(), value: str.slice(eq + 1).trim(), hasSlot: true };
  }
  return { slot: "", value: str, hasSlot: false };
}

function convertCharacterFlags(flags) {
  const out = { ...flags };
  if (out.ref_specs !== undefined) {
    out.reference_images = out.ref_specs.map((spec) => {
      const { slot, value, hasSlot } = splitSlotSpec(spec);
      if (hasSlot && !CHARACTER_REF_SLOTS.includes(slot)) {
        throw invalid(`unsupported character reference slot: ${slot}`, "--ref");
      }
      if (!value) throw invalid("reference image value is required", "--ref");
      return hasSlot ? { url: value, slot } : { url: value };
    });
    delete out.ref_specs;
  }
  return out;
}

function convertStylingFlags(flags) {
  const out = { ...flags };
  const refs = [];
  if (Array.isArray(out.ref_specs)) {
    for (const spec of out.ref_specs) {
      const { slot, value, hasSlot } = splitSlotSpec(spec);
      if (!hasSlot || !STYLING_REF_SLOTS.includes(slot)) {
        throw invalid("--ref must use <slot>=<file-or-url> with a supported styling slot", "--ref");
      }
      if (!value) throw invalid("--ref requires a file or URL after =", "--ref");
      refs.push({ slot, url: value });
    }
    delete out.ref_specs;
  }
  if (Array.isArray(out.template_specs)) {
    for (const spec of out.template_specs) {
      const { slot, value, hasSlot } = splitSlotSpec(spec);
      if (!hasSlot || !STYLING_REF_SLOTS.includes(slot)) {
        throw invalid("--template must use <slot>=<template_id>[:<variant>]", "--template");
      }
      const colon = value.indexOf(":");
      const templateId = (colon >= 0 ? value.slice(0, colon) : value).trim();
      const variant = colon >= 0 ? value.slice(colon + 1).trim() : "";
      if (!TEMPLATE_TOKEN.test(templateId) || (colon >= 0 && !TEMPLATE_TOKEN.test(variant))) {
        throw invalid("--template must specify a valid template ID and optional variant", "--template");
      }
      const url = `/api/reference-templates/${templateId}/asset${variant ? `/${variant}` : ""}`;
      refs.push({ slot, url, template_id: templateId, ...(variant ? { variant } : {}) });
    }
    delete out.template_specs;
  }
  if (refs.length > 0) out.references = refs;
  return out;
}

function mergeInput(kind, flags) {
  let normalizedFlags = flags;
  if (kind === "character") normalizedFlags = convertCharacterFlags(flags);
  else if (kind === "styling") normalizedFlags = convertStylingFlags(flags);

  let input = {};
  if (normalizedFlags.input) {
    try { input = JSON.parse(fs.readFileSync(path.resolve(normalizedFlags.input), "utf8")); }
    catch { throw invalid("--input must name a readable JSON object", "--input"); }
    if (!input || Array.isArray(input) || typeof input !== "object") throw invalid("--input must contain an object", "--input");
    for (const [field, value] of Object.entries(normalizedFlags)) {
      if (field === "input") continue;
      if (Object.hasOwn(input, field)) throw invalid(`explicit ${field} overlaps the input file`, field);
      input[field] = value;
    }
  } else input = { ...normalizedFlags };
  onlyFlags(input, CREATE_FIELDS[kind]);
  return input;
}

function parseSelectionField(input) {
  if (typeof input.selection === "string") {
    try { input.selection = JSON.parse(input.selection); }
    catch { throw invalid("--selection must be a JSON category-to-option-array object", "--selection"); }
  }
  if (input.selection !== undefined) {
    const sel = input.selection;
    if (!sel || Array.isArray(sel) || typeof sel !== "object" || Object.values(sel).some((v) => !Array.isArray(v) || v.some((id) => typeof id !== "string" || !id))) {
      throw invalid("selection must map categories to option ID arrays", "--selection");
    }
  }
}

function normalizeCharResolution(raw) {
  const upper = String(raw || "").trim().toUpperCase();
  if (upper === "1K" || upper === "1.5K" || upper === "2K") return upper;
  throw invalid("unsupported resolution tier", "--resolution");
}

function parseIntRange(value, field, min, max) {
  const n = typeof value === "number" ? value : (typeof value === "string" && /^-?\d+$/.test(value.trim()) ? Number(value.trim()) : NaN);
  if (!Number.isInteger(n) || n < min || n > max) throw invalid(`${field} must be an integer between ${min} and ${max}`, field);
  return n;
}

function parseFloatRange(value, field, min, max) {
  const n = typeof value === "number" ? value : (typeof value === "string" && value.trim() !== "" ? Number(value.trim()) : NaN);
  if (!Number.isFinite(n) || n < min || n > max) throw invalid(`${field} must be a number between ${min} and ${max}`, field);
  return n;
}

function createInput(kind, flags) {
  const input = mergeInput(kind, flags);
  if (input.request_id !== undefined) requestId(input.request_id);

  if (kind === "character") {
    if (input.tier !== undefined && !["normal", "freak", "total", "cats", "dogs"].includes(input.tier)) {
      throw invalid("unsupported character type", "--type");
    }
    parseSelectionField(input);
    if (input.brief !== undefined) text(input.brief, "brief", 4000);
    if (input.prompt !== undefined) text(input.prompt, "prompt", 4000);
    if (input.brief !== undefined && input.prompt !== undefined && input.brief.trim() && input.prompt.trim() && input.brief.trim() !== input.prompt.trim()) {
      throw invalid("prompt and brief must match when both are provided", "--prompt");
    }
    if (input.image_url !== undefined && input.reference_images !== undefined) {
      throw invalid("provide either --reference-image or --ref, not both");
    }
    if (input.image_url !== undefined) input.image_url = material(input.image_url, "image");
    if (input.reference_images !== undefined) {
      if (!Array.isArray(input.reference_images)) throw invalid("reference_images must be an array");
      if (input.reference_images.length > 4) throw invalid("at most 4 reference images are supported", "--ref");
      const seenSlots = new Set();
      input.reference_images = input.reference_images.map((item) => {
        if (!item || typeof item !== "object" || typeof item.url !== "string" || !item.url.trim()) {
          throw invalid("reference_images entries require a url", "--ref");
        }
        const entry = { url: material(item.url, "image") };
        if (item.slot !== undefined && item.slot !== "") {
          if (!CHARACTER_REF_SLOTS.includes(item.slot)) throw invalid(`unsupported reference slot: ${item.slot}`, "--ref");
          if (seenSlots.has(item.slot)) throw invalid(`duplicate reference slot: ${item.slot}`, "--ref");
          seenSlots.add(item.slot);
          entry.slot = item.slot;
        }
        return entry;
      });
    }
    if (input.model !== undefined && (typeof input.model !== "string" || !input.model.trim() || input.model.length > 128)) {
      throw invalid("invalid character model", "--model");
    }
    if (input.model_version !== undefined) {
      const ver = String(input.model_version).trim().toLowerCase();
      if (!["flare", "sunburst"].includes(ver)) throw invalid("model_version must be flare or sunburst", "--model-version");
      if (input.model && input.model !== "gpt-image-2.6") throw invalid("model_version is only supported for gpt-image-2.6", "--model-version");
      input.model_version = ver;
    }
    if (input.view_mode !== undefined && !Object.hasOwn(VIEW_MODE_RATIOS, input.view_mode)) {
      throw invalid(`unsupported view_mode: ${input.view_mode}`, "--view-mode");
    }
    if (input.resolution !== undefined) {
      input.resolution = normalizeCharResolution(input.resolution);
    }
    if (input.identity_lock !== undefined && typeof input.identity_lock !== "boolean") {
      throw invalid("identity_lock must be boolean", "--identity-lock");
    }

    const isDesignFlow = Boolean(
      input.model !== undefined || input.model_version !== undefined || input.view_mode !== undefined ||
      input.prompt !== undefined || input.aspect_ratio !== undefined || input.framing !== undefined ||
      input.resolution !== undefined || input.reference_images !== undefined || input.identity_lock !== undefined
    );
    if (!isDesignFlow) {
      input.tier ??= "normal";
    }
    const effectiveTier = input.tier || "normal";
    const effectiveViewMode = input.view_mode || (isDesignFlow ? "dual_sheet" : "");
    if (input.aspect_ratio !== undefined) {
      const allowed = VIEW_MODE_RATIOS[effectiveViewMode] || ["3:4", "9:16", "1:1", "16:9", "3:2", "4:3"];
      if (!allowed.includes(input.aspect_ratio)) {
        throw invalid("aspect_ratio is not supported for selected view_mode", "--aspect-ratio");
      }
    }
    if (input.framing !== undefined) {
      if (!["closeup", "half_body", "full_body"].includes(input.framing)) {
        throw invalid(`unsupported framing: ${input.framing}`, "--framing");
      }
      if (effectiveViewMode !== "portrait") {
        throw invalid("framing is only supported for portrait view_mode", "--framing");
      }
    }
    const hasRefs = Boolean(input.image_url || (input.reference_images && input.reference_images.length));
    const hasPrompt = Boolean((input.brief || "").trim() || (input.prompt || "").trim());
    const hasSelection = Object.values(input.selection || {}).some((v) => v.length);
    if (!["cats", "dogs"].includes(effectiveTier) && !hasPrompt && !hasRefs && !hasSelection) {
      throw invalid("provide a brief, prompt, selection, or reference image");
    }
  }

  if (kind === "video") {
    input.mode ??= "motion"; input.resolution ??= "720p";
    if (!["motion", "replace", "recreate"].includes(input.mode)) throw invalid("mode must be motion, replace, or recreate", "--mode");
    if (!["480p", "720p", "1080p"].includes(input.resolution)) throw invalid("resolution must be 480p, 720p, or 1080p", "--resolution");
    if (input.aspect_ratio !== undefined && !["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"].includes(input.aspect_ratio)) throw invalid("unsupported resolution/aspect ratio pair", "--aspect-ratio");
    if (input.character_task_id !== undefined) requireId(input.character_task_id);
    if (input.video_task_id !== undefined) requireId(input.video_task_id);
    if (input.mode === "recreate") {
      if (input.video_url !== undefined || input.video_task_id !== undefined) throw invalid("recreate mode takes a compiled --prompt and images, not --video or --video-task", "--video");
      if (input.aspect_ratio !== undefined && input.aspect_ratio !== "9:16") throw invalid("recreate mode only supports 9:16 aspect ratio", "--aspect-ratio");
      if (typeof input.prompt !== "string" || !input.prompt.trim()) throw invalid("recreate mode requires a compiled --prompt", "--prompt");
      text(input.prompt, "prompt", 4000);
      if (input.duration_sec === undefined) throw invalid("recreate mode requires --duration-sec (5-30)", "--duration-sec");
      input.duration_sec = positiveInt(input.duration_sec, "--duration-sec", undefined, 30);
      if (input.duration_sec < 5) throw invalid("--duration-sec must be an integer between 5 and 30", "--duration-sec");
    } else {
      if (input.duration_sec !== undefined) throw invalid("--duration-sec is only supported for --mode recreate", "--duration-sec");
      if (input.video_url !== undefined && input.video_task_id !== undefined) throw invalid("--video and --video-task are exclusive");
      if (!input.video_url && !input.video_task_id) throw invalid("provide --video or --video-task");
      if (input.video_url !== undefined) input.video_url = material(input.video_url, "video");
      if (input.prompt !== undefined) text(input.prompt, "prompt", 4000);
    }
    if (input.image_urls !== undefined && !Array.isArray(input.image_urls)) throw invalid("image_urls must be an ordered array");
    input.image_urls = (input.image_urls || []).map((v) => material(v, "image"));
    const count = input.image_urls.length + (input.character_task_id ? 1 : 0);
    if (count < 1 || count > 30) throw invalid("video requires 1-30 total character and reference images", "--image");
  }

  if (kind === "styling") {
    if (!Array.isArray(input.subject_images) || input.subject_images.length < 1 || input.subject_images.length > 10) {
      throw invalid("subject_images requires 1 to 10 reference images", "--subject");
    }
    input.subject_images = input.subject_images.map((raw) => {
      if (isTrustedTemplateUrl(raw)) {
        throw invalid("subject_images cannot use reference templates", "--subject");
      }
      return material(raw, "image", { allowTemplateRef: false });
    });
    if (input.references !== undefined) {
      if (!Array.isArray(input.references)) throw invalid("references must be an array", "--ref");
      if (input.references.length > STYLING_REF_SLOTS.length) throw invalid("too many styling reference images", "--ref");
      const seenSlots = new Set();
      input.references = input.references.map((ref) => {
        if (!ref || typeof ref !== "object" || !STYLING_REF_SLOTS.includes(ref.slot)) {
          throw invalid(`unsupported styling reference slot: ${ref && ref.slot}`, "--ref");
        }
        if (seenSlots.has(ref.slot)) throw invalid(`duplicate reference slot: ${ref.slot}`, "--ref");
        seenSlots.add(ref.slot);
        const { template_id: templateId, revision, variant, url } = ref;
        if (revision !== undefined && revision !== "") {
          if (typeof templateId !== "string" || !TEMPLATE_TOKEN.test(templateId) ||
              typeof revision !== "string" || !TEMPLATE_TOKEN.test(revision) ||
              (variant !== undefined && variant !== "" && (typeof variant !== "string" || !TEMPLATE_TOKEN.test(variant)))) {
            throw invalid("pinned styling reference requires a valid template_id, revision, and optional variant", "--ref");
          }
          if (url === undefined || url === "") return ref;
        }
        return {
          ...ref,
          url: material(url, "image", { allowTemplateRef: true }),
        };
      });
    }
    parseSelectionField(input);
    if (input.framing !== undefined && !["closeup", "half_body", "full_body"].includes(input.framing)) {
      throw invalid(`unsupported framing: ${input.framing}`, "--framing");
    }
    if (input.aspect_ratio !== undefined && !["3:4", "9:16", "1:1", "16:9", "3:2", "4:3"].includes(input.aspect_ratio)) {
      throw invalid(`unsupported aspect_ratio: ${input.aspect_ratio}`, "--aspect-ratio");
    }
    if (input.resolution !== undefined) {
      const upper = String(input.resolution).trim().toUpperCase();
      if (!["1K", "2K"].includes(upper)) throw invalid("styling resolution must be 1K or 2K", "--resolution");
      input.resolution = upper;
    }
    if (input.model !== undefined && (typeof input.model !== "string" || !input.model.trim() || input.model.length > 128)) {
      throw invalid("invalid styling model", "--model");
    }
    if (input.model_version !== undefined) {
      const ver = String(input.model_version).trim().toLowerCase();
      if (!["flare", "sunburst"].includes(ver)) throw invalid("model_version must be flare or sunburst", "--model-version");
      if (input.model && input.model !== "gpt-image-2.6") throw invalid("model_version is only supported for gpt-image-2.6", "--model-version");
      input.model_version = ver;
    }
    if (input.preset_id !== undefined) text(input.preset_id, "preset_id", 64);
    if (input.prompt !== undefined) text(input.prompt, "prompt", 2000);
    const hasSelection = Object.values(input.selection || {}).some((v) => v.length);
    const hasRefs = Boolean(input.references && input.references.length);
    const hasPrompt = Boolean((input.prompt || "").trim());
    if (!hasSelection && !hasRefs && !hasPrompt) {
      throw invalid("provide a prompt, attach a reference image, or change at least one styling option");
    }
  }

  if (kind === "upscale") {
    if (input.media_type === undefined) {
      if (input.video_url && !input.image_url && !(input.image_urls && input.image_urls.length)) input.media_type = "video";
      else if ((input.image_url || (input.image_urls && input.image_urls.length)) && !input.video_url) input.media_type = "image";
      else throw invalid("provide --media-type image or video", "--media-type");
    }
    input.media_type = String(input.media_type).trim().toLowerCase();
    if (!["image", "video"].includes(input.media_type)) throw invalid("media_type must be image or video", "--media-type");
    if (input.source_task_id !== undefined) requireId(input.source_task_id, "source_task_id");

    if (input.media_type === "image") {
      for (const bad of ["video_url", "resolution_limit", "fps", "bitrate_level", "bitrate", "scene", "enhance_style"]) {
        if (input[bad] !== undefined) throw invalid(`${bad} is not allowed when media_type is image`, `--${bad.replaceAll("_", "-")}`);
      }
      if (input.model === undefined) {
        const needsNanoBanana3 =
          input.resolution !== undefined ||
          input.output_format !== undefined ||
          (Array.isArray(input.image_urls) && input.image_urls.length > 1);
        input.model = needsNanoBanana3 ? "nano-banana-3" : "volc-image-upscale";
      }
      if (!["nano-banana-3", "volc-image-upscale"].includes(input.model)) {
        throw invalid(`unsupported image upscale model: ${input.model}`, "--model");
      }
      const sourceCount = (input.source_task_id ? 1 : 0) + (input.image_url ? 1 : 0) + (Array.isArray(input.image_urls) && input.image_urls.length ? 1 : 0);
      if (sourceCount !== 1) throw invalid("provide exactly one of --source-task or --image");
      if (input.image_url !== undefined) input.image_url = material(input.image_url, "image");
      if (input.image_urls !== undefined) {
        if (!Array.isArray(input.image_urls)) throw invalid("image_urls must be an array", "--image");
        input.image_urls = input.image_urls.map((v) => material(v, "image"));
      }
      if (input.model === "volc-image-upscale") {
        if (input.image_urls && input.image_urls.length > 1) throw invalid("volc-image-upscale accepts only a single input image", "--image");
        if (input.resolution !== undefined || input.output_format !== undefined) {
          throw invalid("volc-image-upscale does not accept resolution or output_format");
        }
      } else {
        if (input.image_urls && input.image_urls.length > 14) throw invalid("nano-banana-3 accepts at most 14 input images", "--image");
        if (input.resolution !== undefined) {
          const upper = String(input.resolution).trim().toUpperCase();
          if (!["2K", "4K", "8K"].includes(upper)) throw invalid("nano-banana-3 upscale resolution must be 2K, 4K, or 8K", "--resolution");
          input.resolution = upper;
        }
        if (input.output_format !== undefined) {
          const fmt = String(input.output_format).trim().toLowerCase();
          if (!["png", "jpg", "jpeg"].includes(fmt)) throw invalid("output_format must be png or jpeg", "--output-format");
          input.output_format = fmt === "jpg" ? "jpeg" : fmt;
        }
      }
    } else {
      for (const bad of ["image_url", "image_urls", "output_format"]) {
        if (input[bad] !== undefined) throw invalid(`${bad} is not allowed when media_type is video`, `--${bad.replaceAll("_", "-")}`);
      }
      input.model ??= "volc-video-upscale-gen";
      if (!["volc-video-upscale-gen", "volc-video-upscale-standard", "volc-video-upscale-fast"].includes(input.model)) {
        throw invalid(`unsupported video upscale model: ${input.model}`, "--model");
      }
      if (Boolean(input.source_task_id) === Boolean(input.video_url)) {
        throw invalid("provide exactly one of --source-task or --video");
      }
      if (input.video_url !== undefined) input.video_url = material(input.video_url, "video");
      const isGen = input.model === "volc-video-upscale-gen";
      const isStandard = input.model === "volc-video-upscale-standard";
      if (input.resolution !== undefined && input.resolution_limit !== undefined) {
        throw invalid("resolution and resolution_limit are mutually exclusive", "--resolution-limit");
      }
      if (input.resolution !== undefined) {
        const res = String(input.resolution).trim().toLowerCase();
        const allowed = isGen ? ["720p", "1080p", "2k", "4k"] : ["240p", "360p", "480p", "540p", "720p", "1080p", "2k", "4k"];
        if (!allowed.includes(res)) throw invalid(`unsupported resolution ${input.resolution} for ${input.model}`, "--resolution");
        input.resolution = res;
      }
      if (input.resolution_limit !== undefined) {
        if (isGen) throw invalid(`resolution_limit is not supported for ${input.model}`, "--resolution-limit");
        input.resolution_limit = parseIntRange(input.resolution_limit, "--resolution-limit", 128, 2160);
      }
      if (input.fps !== undefined) input.fps = parseFloatRange(input.fps, "--fps", 15, 120);
      if (input.bitrate_level !== undefined) {
        const level = String(input.bitrate_level).trim().toLowerCase();
        if (!["low", "medium", "high"].includes(level)) throw invalid("bitrate_level must be low, medium, or high", "--bitrate-level");
        input.bitrate_level = level;
      }
      if (input.bitrate !== undefined) input.bitrate = parseIntRange(input.bitrate, "--bitrate", 10, 150000);
      if (input.scene !== undefined) {
        if (!isStandard) throw invalid(`scene is not supported for ${input.model}`, "--scene");
        const sc = String(input.scene).trim().toLowerCase();
        if (!["common", "ugc", "short_series", "aigc", "old_film"].includes(sc)) throw invalid("unsupported scene for volc-video-upscale-standard", "--scene");
        input.scene = sc;
      }
      if (input.enhance_style !== undefined) {
        if (!isStandard) throw invalid(`enhance_style is not supported for ${input.model}`, "--enhance-style");
        const st = String(input.enhance_style).trim().toLowerCase();
        if (!["hd", "natural"].includes(st)) throw invalid("enhance_style must be hd or natural", "--enhance-style");
        input.enhance_style = st;
      }
    }
  }
  return input;
}

function analyzeInput(flags) {
  const input = mergeInput("recreate_analysis", flags);
  if (!input.video_url) throw invalid("provide --video", "--video");
  input.video_url = material(input.video_url, "video");
  if (input.image_urls !== undefined && !Array.isArray(input.image_urls)) throw invalid("image_urls must be an ordered array", "--image");
  input.image_urls = (input.image_urls || []).map((v) => material(v, "image"));
  if (input.image_urls.length < 1 || input.image_urls.length > 30) throw invalid("recreate analyze requires 1-30 reference images", "--image");
  if (input.image_tags !== undefined) {
    if (!Array.isArray(input.image_tags)) throw invalid("image_tags must be an array", "--image-tag");
    if (input.image_tags.length > input.image_urls.length) throw invalid("image_tags cannot exceed image_urls", "--image-tag");
    input.image_tags = input.image_tags.map((tag) => text(tag, "image_tags", 20).trim());
  }
  if (input.prompt !== undefined) text(input.prompt, "prompt", 1200);
  input.resolution ??= "720p";
  if (!["480p", "720p", "1080p"].includes(input.resolution)) throw invalid("resolution must be 480p, 720p, or 1080p", "--resolution");
  return input;
}

function inspectVideoInput(flags) {
  onlyFlags(flags, ["mode", "video_url", "video_task_id"]);
  const mode = flags.mode === undefined ? "motion" : String(flags.mode).trim();
  if (!["motion", "replace", "recreate"].includes(mode)) {
    throw invalid("mode must be motion, replace, or recreate", "--mode");
  }
  if (Boolean(flags.video_url) === Boolean(flags.video_task_id)) {
    throw invalid("provide exactly one of --video or --video-task");
  }
  if (flags.video_task_id !== undefined) {
    return { mode, video_task_id: requireId(flags.video_task_id, "video_task_id") };
  }
  const value = material(flags.video_url, "video");
  if (!isRemote(value)) {
    validateLocalFile(value, "video", mode === "recreate" ? LIMITS.recreate_video : LIMITS.video);
  }
  return { mode, video_url: value };
}

function positiveInt(value, field, fallback, max) {
  if (value === undefined) return fallback;
  const n = typeof value === "number" ? value : (typeof value === "string" && /^\d+$/.test(value.trim()) ? Number(value.trim()) : NaN);
  if (!Number.isInteger(n) || n < 1 || n > max) throw invalid(`${field} must be an integer between 1 and ${max}`, field);
  return n;
}

function canonical(value) {
  if (Array.isArray(value)) return value.map(canonical);
  if (value && typeof value === "object") return Object.fromEntries(Object.keys(value).sort().map((k) => [k, canonical(value[k])]));
  return value;
}

module.exports = {
  API_ROOT, LIMITS, parseFlags, onlyFlags, requireId, requestId,
  createInput, analyzeInput, inspectVideoInput, materials, isRemote, isTemplateRef,
  validateLocalFile, positiveInt, canonical, invalid,
};
