// Volcengine AI MediaKit Video Enhancement Task Plugin (Task Plugin API v1).
// Supports three public models:
//   volc-video-upscale-gen       POST /api/v1/tools/enhance-video-generative
//   volc-video-upscale-standard  POST /api/v1/tools/enhance-video (tool_version=standard)
//   volc-video-upscale-fast      POST /api/v1/tools/enhance-video-fast
// Query endpoint:                GET  /api/v1/tasks/{task_id}

const MODEL_GEN = "volc-video-upscale-gen";
const MODEL_STANDARD = "volc-video-upscale-standard";
const MODEL_FAST = "volc-video-upscale-fast";
const MODELS = [MODEL_GEN, MODEL_STANDARD, MODEL_FAST];

const MAX_DURATION_SECONDS = 3600;
const MIN_FPS = 15;
const MAX_FPS = 120;
const MIN_BITRATE_KBPS = 10;
const MAX_BITRATE_KBPS = 150000;
const MIN_RES_LIMIT = 128;
const MAX_RES_LIMIT = 2160;
const MAX_CLIENT_TOKEN_LEN = 64;
const PRINTABLE_ASCII_RE = /^[\x21-\x7e]+$/;
const CONTROL_OR_SPACE_RE = /[\x00-\x20\x7f]/;
const PROBE_FIELD = ["", "probe"].join("_");

const GEN_RESOLUTIONS = ["720p", "1080p", "2k", "4k"];
const ALL_RESOLUTIONS = ["240p", "360p", "480p", "540p", "720p", "1080p", "2k", "4k"];
const BITRATE_LEVELS = ["low", "medium", "high"];
const STANDARD_SCENES = ["common", "ugc", "short_series", "aigc", "old_film"];
const STANDARD_STYLES = ["hd", "natural"];

const FORBIDDEN_FIELDS = [
  "callback_url",
  "callback_args",
  "media_output_destination",
  "queue_id",
  "codec",
  "bit_depth",
];

const MODEL_CONFIG = {
  "volc-video-upscale-gen": {
    vendorPath: "/api/v1/tools/enhance-video-generative",
    nativePath: "/volc-mediakit/api/v1/tools/enhance-video-generative",
    resolutions: GEN_RESOLUTIONS,
    defaultResolution: "720p",
    supportsResolutionLimit: false,
    supportsStandardOptions: false,
  },
  "volc-video-upscale-standard": {
    vendorPath: "/api/v1/tools/enhance-video",
    nativePath: "/volc-mediakit/api/v1/tools/enhance-video",
    resolutions: ALL_RESOLUTIONS,
    defaultResolution: "",
    supportsResolutionLimit: true,
    supportsStandardOptions: true,
  },
  "volc-video-upscale-fast": {
    vendorPath: "/api/v1/tools/enhance-video-fast",
    nativePath: "/volc-mediakit/api/v1/tools/enhance-video-fast",
    resolutions: ALL_RESOLUTIONS,
    defaultResolution: "",
    supportsResolutionLimit: true,
    supportsStandardOptions: false,
  },
};

export const meta = {
  apiVersion: 1,
  key: "volc-mediakit",
  name: "Volcengine AI MediaKit",
  icon: "ByteDance.Color",
  description: {
    en: "Video quality enhancement and super-resolution via Volcengine AI MediaKit",
    zh: "通过火山引擎 AI MediaKit 进行视频画质增强与超分修复",
  },
  version: "1.0.0",
  author: { name: "OmniMux" },
  website: "https://www.volcengine.com/product/mediakit",
  baseUrl: "https://mediakit.cn-beijing.volces.com",
  auth: "api_key",
  models: MODELS,
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  usageSchema: {
    seconds: {
      type: "number",
      unit: "second",
      description: { en: "Video enhancement unit price", zh: "视频画质增强单价" },
    },
    resolution: {
      enum: ["720p", "1080p", "2k", "4k"],
      enumLabels: {
        "720p": { en: "720p and below", zh: "720P 及以下" },
        "1080p": { en: "1080p", zh: "1080P" },
        "2k": { en: "2K", zh: "2K" },
        "4k": { en: "4K", zh: "4K" },
      },
      description: { en: "Output video resolution tier", zh: "输出视频分辨率档位" },
    },
    fps_tier: {
      enum: ["lte30", "30_60", "60_120"],
      enumLabels: {
        lte30: { en: "Up to 30 fps", zh: "30 fps 及以下" },
        "30_60": { en: "30 to 60 fps", zh: "30 至 60 fps" },
        "60_120": { en: "60 to 120 fps", zh: "60 至 120 fps" },
      },
      description: { en: "Output video frame rate tier", zh: "输出视频帧率档位" },
    },
  },
  usageExamples: [
    { label: "720p 30fps 10s", facts: { seconds: 10, resolution: "720p", fps_tier: "lte30" } },
    { label: "1080p 30fps 10s", facts: { seconds: 10, resolution: "1080p", fps_tier: "lte30" } },
    { label: "2K 60fps 10s", facts: { seconds: 10, resolution: "2k", fps_tier: "30_60" } },
    { label: "4K 60fps 10s", facts: { seconds: 10, resolution: "4k", fps_tier: "30_60" } },
  ],
  routes: [
    {
      method: "POST",
      path: "/volc-mediakit/api/v1/tools/enhance-video-generative",
      type: "submit",
      action: "video_upscale",
      decode: "createGenTask",
      render: "taskCreated",
      models: [MODEL_GEN],
    },
    {
      method: "POST",
      path: "/volc-mediakit/api/v1/tools/enhance-video",
      type: "submit",
      action: "video_upscale",
      decode: "createStandardTask",
      render: "taskCreated",
      models: [MODEL_STANDARD],
    },
    {
      method: "POST",
      path: "/volc-mediakit/api/v1/tools/enhance-video-fast",
      type: "submit",
      action: "video_upscale",
      decode: "createFastTask",
      render: "taskCreated",
      models: [MODEL_FAST],
    },
    {
      method: "GET",
      path: "/volc-mediakit/api/v1/tasks/:task_id",
      type: "query",
      render: "taskStatus",
    },
  ],
  protocols: [
    { name: "openai_responses", supports: ["stream", "sync", "background"] },
    { name: "openai_video", models: MODELS },
  ],
};

function isPlainObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function trimmed(value) {
  return typeof value === "string" ? value.trim() : "";
}

function isNewAPIUpstream(ctx) {
  return Boolean(ctx && ctx.upstream && ctx.upstream.kind === "new_api");
}

function authHeaders(ctx) {
  const header = trimmed(ctx && ctx.authHeader);
  if (header) {
    return { Authorization: /^bearer\s+/i.test(header) ? header : "Bearer " + header };
  }
  const key = trimmed(ctx && ctx.apiKey);
  if (key) return { Authorization: "Bearer " + key };
  return {};
}

function resolveModelName(ctx, body) {
  const upstream = trimmed(ctx && ctx.upstreamModel);
  if (upstream && MODEL_CONFIG[upstream]) return upstream;
  const origin = trimmed(ctx && ctx.model);
  if (origin && MODEL_CONFIG[origin]) return origin;
  const bodyModel = trimmed(body && body.model);
  if (bodyModel && MODEL_CONFIG[bodyModel]) return bodyModel;
  return "";
}

function validateHTTPSVideoURL(raw) {
  const val = trimmed(raw);
  if (!val) throw new Error("video_url is required");
  if (CONTROL_OR_SPACE_RE.test(val)) {
    throw new Error("video_url contains invalid whitespace or control characters");
  }
  const lower = val.toLowerCase();
  if (
    lower.indexOf("vod://") === 0 ||
    lower.indexOf("tos://") === 0 ||
    lower.indexOf("mediakit://") === 0 ||
    lower.indexOf("file://") === 0 ||
    lower.indexOf("http://") === 0
  ) {
    throw new Error("video_url only accepts public https:// URLs");
  }
  if (lower.indexOf("https://") !== 0) {
    throw new Error("video_url must start with https://");
  }
  const afterScheme = val.slice(8);
  const slashIdx = afterScheme.indexOf("/");
  const authority = slashIdx >= 0 ? afterScheme.slice(0, slashIdx) : afterScheme;
  if (!authority || authority.indexOf("@") >= 0) {
    throw new Error("video_url must include a valid host without userinfo");
  }
  return val;
}

function parseFiniteNumber(value, name) {
  const n = typeof value === "number" ? value : Number(value);
  if (typeof value === "boolean" || typeof value === "object" || value === "" || !Number.isFinite(n)) {
    throw new Error(name + " must be a finite number");
  }
  return n;
}

function normalizeAndValidateBody(model, raw) {
  if (!isPlainObject(raw)) throw new Error("Request body must be a JSON object");
  const cfg = MODEL_CONFIG[model];
  if (!cfg) throw new Error("Unsupported MediaKit video enhancement model: " + String(model));

  const allowedKeys = [
    "model",
    "video_url",
    "resolution",
    "fps",
    "bitrate_level",
    "bitrate",
    "client_token",
  ];
  if (cfg.supportsResolutionLimit) allowedKeys.push("resolution_limit");
  if (cfg.supportsStandardOptions) {
    allowedKeys.push("tool_version", "scene", "enhance_style");
  }

  for (const key of Object.keys(raw)) {
    if (key === PROBE_FIELD || FORBIDDEN_FIELDS.indexOf(key) >= 0) {
      throw new Error("Unsupported or restricted field: " + key);
    }
    if (allowedKeys.indexOf(key) < 0) {
      throw new Error("Unsupported parameter " + key + " for model " + model);
    }
  }

  const videoURL = validateHTTPSVideoURL(raw.video_url);
  const out = { video_url: videoURL };

  if (raw.resolution !== undefined && raw.resolution !== null) {
    const res = trimmed(raw.resolution).toLowerCase();
    if (!res || cfg.resolutions.indexOf(res) < 0) {
      throw new Error("Unsupported resolution for " + model + ": " + String(raw.resolution));
    }
    out.resolution = res;
  } else if (cfg.defaultResolution && raw.resolution_limit === undefined) {
    out.resolution = cfg.defaultResolution;
  }

  if (raw.resolution_limit !== undefined && raw.resolution_limit !== null) {
    if (!cfg.supportsResolutionLimit) {
      throw new Error("resolution_limit is not supported for " + model);
    }
    if (out.resolution !== undefined) {
      throw new Error("resolution and resolution_limit are mutually exclusive");
    }
    const limit = parseFiniteNumber(raw.resolution_limit, "resolution_limit");
    if (!Number.isInteger(limit) || limit < MIN_RES_LIMIT || limit > MAX_RES_LIMIT) {
      throw new Error("resolution_limit must be an integer between " + MIN_RES_LIMIT + " and " + MAX_RES_LIMIT);
    }
    out.resolution_limit = limit;
  }

  if (raw.fps !== undefined && raw.fps !== null) {
    const fps = parseFiniteNumber(raw.fps, "fps");
    if (fps < MIN_FPS || fps > MAX_FPS) {
      throw new Error("fps must be between " + MIN_FPS + " and " + MAX_FPS);
    }
    out.fps = fps;
  }

  if (raw.bitrate_level !== undefined && raw.bitrate_level !== null) {
    const level = trimmed(raw.bitrate_level).toLowerCase();
    if (BITRATE_LEVELS.indexOf(level) < 0) {
      throw new Error("bitrate_level must be low, medium, or high");
    }
    out.bitrate_level = level;
  }

  if (raw.bitrate !== undefined && raw.bitrate !== null) {
    const bitrate = parseFiniteNumber(raw.bitrate, "bitrate");
    if (!Number.isInteger(bitrate) || bitrate < MIN_BITRATE_KBPS || bitrate > MAX_BITRATE_KBPS) {
      throw new Error("bitrate must be an integer between " + MIN_BITRATE_KBPS + " and " + MAX_BITRATE_KBPS + " kbps");
    }
    out.bitrate = bitrate;
  }

  if (raw.client_token !== undefined && raw.client_token !== null) {
    if (typeof raw.client_token !== "string") {
      throw new Error("client_token must be a string");
    }
    const token = raw.client_token;
    if (!token || token.length > MAX_CLIENT_TOKEN_LEN || !PRINTABLE_ASCII_RE.test(token)) {
      throw new Error("client_token must be 1 to 64 printable ASCII characters");
    }
    out.client_token = token;
  }

  if (cfg.supportsStandardOptions) {
    if (raw.tool_version !== undefined && raw.tool_version !== null) {
      const tv = trimmed(raw.tool_version).toLowerCase();
      if (tv !== "standard") {
        throw new Error("tool_version must be standard on " + model);
      }
    }
    out.tool_version = "standard";

    if (raw.scene !== undefined && raw.scene !== null) {
      const scene = trimmed(raw.scene).toLowerCase();
      if (STANDARD_SCENES.indexOf(scene) < 0) {
        throw new Error("Unsupported scene: " + String(raw.scene));
      }
      out.scene = scene;
    }
    if (raw.enhance_style !== undefined && raw.enhance_style !== null) {
      const style = trimmed(raw.enhance_style).toLowerCase();
      if (STANDARD_STYLES.indexOf(style) < 0) {
        throw new Error("Unsupported enhance_style: " + String(raw.enhance_style));
      }
      out.enhance_style = style;
    }
  }

  return out;
}

function shortEdgeToBillingTier(shortEdge) {
  if (!Number.isFinite(shortEdge) || shortEdge <= 0) return "";
  if (shortEdge <= 720) return "720p";
  if (shortEdge <= 1080) return "1080p";
  if (shortEdge <= 1440) return "2k";
  return "4k";
}

function resolutionToBillingTier(rawResolution, fallbackShortEdge) {
  const token = trimmed(rawResolution).toLowerCase();
  if (token) {
    if (token === "240p" || token === "360p" || token === "480p" || token === "540p" || token === "720p") {
      return "720p";
    }
    if (token === "1080p") return "1080p";
    if (token === "2k") return "2k";
    if (token === "4k") return "4k";
    const match = token.match(/^(\d{2,5})\s*[x*]\s*(\d{2,5})$/);
    if (match) {
      const w = Number(match[1]);
      const h = Number(match[2]);
      if (Number.isFinite(w) && Number.isFinite(h) && w > 0 && h > 0) {
        return shortEdgeToBillingTier(Math.min(w, h));
      }
    }
  }
  return shortEdgeToBillingTier(fallbackShortEdge);
}

function fpsToBillingTier(fps) {
  if (!Number.isFinite(fps) || fps <= 0) return "";
  if (fps <= 30) return "lte30";
  if (fps <= 60) return "30_60";
  return "60_120";
}

function readTrustedProbe(body) {
  const probe = isPlainObject(body) ? body[PROBE_FIELD] : null;
  if (!isPlainObject(probe)) {
    throw new Error("Input video metadata probe is required");
  }
  const duration = Number(probe.duration);
  const width = Number(probe.width);
  const height = Number(probe.height);
  const fps = Number(probe.fps);
  if (
    !Number.isFinite(duration) ||
    duration <= 0 ||
    duration > MAX_DURATION_SECONDS ||
    !Number.isFinite(width) ||
    width <= 0 ||
    !Number.isFinite(height) ||
    height <= 0 ||
    !Number.isFinite(fps) ||
    fps <= 0
  ) {
    throw new Error("Input video metadata probe is invalid");
  }
  return {
    duration: duration,
    width: width,
    height: height,
    fps: fps,
  };
}

function deriveSubmissionUsageFacts(ctx, body) {
  const probe = readTrustedProbe(body);
  const model = resolveModelName(ctx, body);
  const cfg = MODEL_CONFIG[model] || MODEL_CONFIG[MODEL_GEN];

  let resolutionTier = "";
  if (trimmed(body.resolution)) {
    resolutionTier = resolutionToBillingTier(body.resolution, 0);
  } else if (body.resolution_limit !== undefined && body.resolution_limit !== null) {
    resolutionTier = shortEdgeToBillingTier(Number(body.resolution_limit));
  } else if (cfg.defaultResolution) {
    resolutionTier = resolutionToBillingTier(cfg.defaultResolution, 0);
  } else {
    resolutionTier = shortEdgeToBillingTier(Math.min(probe.width, probe.height));
  }

  const targetFPS = body.fps !== undefined && body.fps !== null ? Number(body.fps) : probe.fps;
  const fpsTier = fpsToBillingTier(targetFPS) || "lte30";

  return {
    seconds: probe.duration,
    resolution: resolutionTier || "720p",
    fps_tier: fpsTier,
  };
}

function decodeVideoRequest(ctx, forcedModel) {
  if (!ctx.body || ctx.body.kind !== "json") {
    throw new Error("JSON body required");
  }
  const raw = ctx.body.value;
  if (!isPlainObject(raw)) {
    throw new Error("Request body must be a JSON object");
  }
  const clientModel = trimmed(ctx.model || raw.model);
  const targetModel = forcedModel || resolveModelName(ctx, raw);
  if (!targetModel) {
    throw new Error("Unsupported or missing video enhancement model");
  }
  const normalized = normalizeAndValidateBody(targetModel, raw);
  return {
    kind: "submit",
    model: clientModel || targetModel,
    action: "video_upscale",
    requestBody: normalized,
  };
}

function decodeResponsesRequest(ctx) {
  if (!ctx.body || ctx.body.kind !== "json") {
    throw new Error("JSON body required");
  }
  const req = ctx.body.value;
  if (!isPlainObject(req)) {
    throw new Error("Request body must be a JSON object");
  }
  const clientModel = trimmed(ctx.model || req.model);
  if (!clientModel) throw new Error("model is required");
  const targetModel = resolveModelName(ctx, req);
  if (!targetModel) throw new Error("Unsupported video enhancement model: " + clientModel);

  const metaObj = isPlainObject(req.metadata) ? req.metadata : {};
  let videoURL = trimmed(metaObj.video_url || req.video_url);
  if (!videoURL && typeof req.input === "string") {
    const candidate = trimmed(req.input);
    if (/^https?:\/\//i.test(candidate)) {
      videoURL = candidate;
    }
  } else if (!videoURL && Array.isArray(req.input)) {
    for (const item of req.input) {
      if (isPlainObject(item) && Array.isArray(item.content)) {
        for (const part of item.content) {
          if (isPlainObject(part)) {
            const candidate = trimmed(part.video_url || part.file_url);
            if (candidate) {
              videoURL = candidate;
              break;
            }
          }
        }
      }
      if (videoURL) break;
    }
  }

  const candidateBody = Object.assign({}, metaObj, { video_url: videoURL });
  delete candidateBody.model;
  const normalized = normalizeAndValidateBody(targetModel, candidateBody);
  return {
    kind: "submit",
    model: clientModel,
    action: "video_upscale",
    requestBody: normalized,
  };
}

function extractResultObject(body) {
  if (!isPlainObject(body)) return {};
  if (isPlainObject(body.result)) return body.result;
  return body;
}

function extractResultVideoURL(body) {
  const result = extractResultObject(body);
  const url = trimmed(result.video_url);
  return /^https:\/\//i.test(url) ? url : "";
}

function extractErrorDetail(body) {
  if (!isPlainObject(body)) return { code: "", message: "" };
  if (isPlainObject(body.error)) {
    return {
      code: trimmed(body.error.code),
      message: trimmed(body.error.message || body.error.msg),
    };
  }
  return {
    code: trimmed(body.code),
    message: trimmed(body.message || body.msg || (typeof body.error === "string" ? body.error : "")),
  };
}

function responsesArtifact(ctx) {
  const artifacts = isPlainObject(ctx && ctx.artifacts) ? ctx.artifacts : null;
  if (!artifacts) return null;
  if (isPlainObject(artifacts.video) && trimmed(artifacts.video.url)) return artifacts.video;
  for (const key of Object.keys(artifacts)) {
    const item = artifacts[key];
    if (isPlainObject(item) && trimmed(item.url)) return item;
  }
  return null;
}

function escapeAttribute(value) {
  return String(value)
    .replace(/&/g, "&amp;")
    .replace(/"/g, "&quot;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;");
}

function responsesOutputHTML(ctx) {
  const artifact = responsesArtifact(ctx);
  if (!artifact) throw new Error("video artifact is unavailable");
  return '<video controls src="' + escapeAttribute(artifact.url) + '"></video>';
}

function openaiVideoRender(task) {
  const statuses = {
    NOT_START: "queued",
    SUBMITTED: "queued",
    QUEUED: "queued",
    IN_PROGRESS: "in_progress",
    SUCCESS: "completed",
    FAILURE: "failed",
  };
  const output = {
    id: task.task_id,
    object: "video",
    model: task.properties && task.properties.origin_model_name ? task.properties.origin_model_name : "",
    status: statuses[task.status] || "unknown",
    progress: Number(String(task.progress || "0").replace("%", "")),
    created_at: task.created_at,
  };
  if (task.updated_at) output.completed_at = task.updated_at;
  const errDetail = extractErrorDetail(task.data);
  if (errDetail.message) {
    output.error = { message: errDetail.message, code: errDetail.code };
  }
  return output;
}

function buildOutboundPayload(rawBody, includeModel, modelName) {
  const payload = {};
  for (const key of Object.keys(rawBody || {})) {
    if (key === PROBE_FIELD || key === "model") continue;
    payload[key] = rawBody[key];
  }
  if (includeModel && modelName) {
    payload.model = modelName;
  }
  return payload;
}

export function buildSubmitRequest(ctx) {
  const rawBody = isPlainObject(ctx && ctx.requestBody) ? ctx.requestBody : {};
  const modelName = resolveModelName(ctx, rawBody);
  const cfg = MODEL_CONFIG[modelName];
  if (!cfg) {
    throw new Error("Unsupported MediaKit video enhancement model: " + String(modelName));
  }
  const normalized = normalizeAndValidateBody(modelName, buildOutboundPayload(rawBody, false, ""));
  const newAPI = isNewAPIUpstream(ctx);
  const path = newAPI ? cfg.nativePath : cfg.vendorPath;
  const headers = Object.assign({ "Content-Type": "application/json", Accept: "application/json" }, authHeaders(ctx));
  const body = buildOutboundPayload(normalized, newAPI, modelName);

  return {
    url: trimmed(ctx.baseUrl).replace(/\/+$/, "") + path,
    method: "POST",
    headers: headers,
    body: body,
    action: "video_upscale",
  };
}

export function parseSubmitResponse(ctx, response) {
  const body = isPlainObject(response && response.body) ? response.body : {};
  if (body.success === false) {
    const detail = extractErrorDetail(body);
    const err = new Error(detail.message || "MediaKit video enhancement submission failed");
    if (detail.code === "MissingParameter" || detail.code === "InvalidParameter") {
      err.statusCode = 400;
    }
    throw err;
  }
  const taskId = trimmed(body.task_id);
  if (!taskId) {
    throw new Error("MediaKit submit failed: missing task_id");
  }
  const facts = deriveSubmissionUsageFacts(ctx, isPlainObject(ctx && ctx.requestBody) ? ctx.requestBody : {});
  return {
    taskId: taskId,
    taskData: body,
    state: Object.assign({ model: resolveModelName(ctx, ctx && ctx.requestBody) }, facts),
  };
}

export function buildQueryRequest(ctx) {
  const path = isNewAPIUpstream(ctx)
    ? "/volc-mediakit/api/v1/tasks/" + encodeURIComponent(ctx.taskId)
    : "/api/v1/tasks/" + encodeURIComponent(ctx.taskId);
  return {
    url: trimmed(ctx.baseUrl).replace(/\/+$/, "") + path,
    method: "GET",
    headers: Object.assign({ Accept: "application/json" }, authHeaders(ctx)),
  };
}

export function parseTaskResult(_ctx, body) {
  if (!isPlainObject(body)) {
    return { status: "UNKNOWN", reason: "response body is not a JSON object" };
  }
  if (body.success === false) {
    const detail = extractErrorDetail(body);
    return { status: "FAILURE", progress: "100%", reason: detail.message || "MediaKit task failed" };
  }
  const status = trimmed(body.status).toLowerCase();
  if (status === "queued") {
    return { status: "QUEUED", progress: "10%" };
  }
  if (status === "running") {
    return { status: "IN_PROGRESS", progress: "50%" };
  }
  if (status === "completed") {
    const url = extractResultVideoURL(body);
    if (!url) {
      return { status: "FAILURE", progress: "100%", reason: "MediaKit completed without a valid https video_url" };
    }
    return { status: "SUCCESS", progress: "100%", url: url };
  }
  if (status === "failed" || status === "canceled" || status === "cancelled") {
    const detail = extractErrorDetail(body);
    return {
      status: "FAILURE",
      progress: "100%",
      reason: detail.message || ("MediaKit task " + status),
    };
  }
  return { status: "UNKNOWN", reason: "unrecognized MediaKit status: " + String(body.status || "") };
}

export function extractUsage(ctx) {
  const body = isPlainObject(ctx && ctx.requestBody) ? ctx.requestBody : {};
  return deriveSubmissionUsageFacts(ctx, body);
}

export function extractUsageOnComplete(ctx, _result, body) {
  const state = isPlainObject(ctx && ctx.state) ? ctx.state : {};
  const result = extractResultObject(body);

  let seconds = Number(state.seconds);
  if (result.duration !== undefined && result.duration !== null) {
    const reportedSeconds = Number(result.duration);
    if (Number.isFinite(reportedSeconds) && reportedSeconds > 0 && reportedSeconds <= MAX_DURATION_SECONDS) {
      seconds = reportedSeconds;
    }
  }
  if (!Number.isFinite(seconds) || seconds <= 0 || seconds > MAX_DURATION_SECONDS) {
    return null;
  }

  let resolution = trimmed(state.resolution);
  const reportedResolution = resolutionToBillingTier(result.resolution, 0);
  if (reportedResolution) {
    resolution = reportedResolution;
  }
  if (!resolution) resolution = "720p";

  let fpsTier = trimmed(state.fps_tier);
  if (result.fps !== undefined && result.fps !== null) {
    const reportedFPS = Number(result.fps);
    if (Number.isFinite(reportedFPS) && reportedFPS > 0 && reportedFPS <= MAX_FPS) {
      const mappedFPS = fpsToBillingTier(reportedFPS);
      if (mappedFPS) fpsTier = mappedFPS;
    }
  }
  if (!fpsTier) fpsTier = "lte30";

  return {
    seconds: seconds,
    resolution: resolution,
    fps_tier: fpsTier,
  };
}

export function listArtifacts(task) {
  if (!task || String(task.status).toUpperCase() !== "SUCCESS") return [];
  const url = extractResultVideoURL(task.data);
  if (!url) return [];
  return [{ key: "video", type: "video", mimeType: "video/mp4" }];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  const url = extractResultVideoURL(ctx.data);
  if (!url) throw new Error("artifact_not_found");
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
}

export const native = {
  createGenTask: function (ctx) {
    return decodeVideoRequest(ctx, MODEL_GEN);
  },
  createStandardTask: function (ctx) {
    return decodeVideoRequest(ctx, MODEL_STANDARD);
  },
  createFastTask: function (ctx) {
    return decodeVideoRequest(ctx, MODEL_FAST);
  },
  taskCreated: function (_ctx, task) {
    if (isPlainObject(task.data)) {
      return Object.assign({}, task.data, { task_id: task.task_id });
    }
    return { success: true, task_id: task.task_id };
  },
  taskStatus: function (_ctx, task) {
    if (isPlainObject(task.data)) {
      return Object.assign({}, task.data, { task_id: task.task_id });
    }
    const statusMap = {
      NOT_START: "queued",
      SUBMITTED: "queued",
      QUEUED: "queued",
      IN_PROGRESS: "running",
      SUCCESS: "completed",
      FAILURE: "failed",
    };
    const out = {
      task_id: task.task_id,
      status: statusMap[task.status] || "queued",
    };
    if (task.status === "FAILURE" && task.fail_reason) {
      out.success = false;
      out.error = { message: task.fail_reason };
    }
    return out;
  },
  error: function (_ctx, error) {
    return { success: false, error: { code: error.code, message: error.message } };
  },
};

export const protocols = {
  openai_responses: {
    decodeRequest: function (ctx) {
      return decodeResponsesRequest(ctx);
    },
    renderEvents: function (ctx, task, previousState) {
      const status = String(task.status || "UNKNOWN").toUpperCase();
      const progressValue = Number(String(task.progress || "").replace("%", ""));
      const progress = Number.isFinite(progressValue) && progressValue >= 0 && progressValue <= 100 ? progressValue : null;
      const state = { status: status, progress: progress };
      if (status === "SUCCESS") {
        const text = responsesOutputHTML(ctx);
        const events = previousState && previousState.status === status ? [] : [{ type: "output", data: text }];
        return { events: events, state: state, done: true };
      }
      if (status === "FAILURE") {
        return {
          events: [{ type: "error", code: "task_failed", message: task.fail_reason || "task failed" }],
          state: state,
          done: true,
        };
      }
      if (previousState && previousState.status === status && previousState.progress === progress) {
        return { events: [], state: state, done: false };
      }
      const event = { type: "progress", message: status.toLowerCase() };
      if (progress !== null) event.progress = progress;
      return { events: [event], state: state, done: false };
    },
    renderFinal: function (ctx, _task) {
      return {
        output: [
          {
            type: "message",
            status: "completed",
            role: "assistant",
            content: [{ type: "output_text", text: responsesOutputHTML(ctx), annotations: [], logprobs: [] }],
          },
        ],
        metadata: { vendor: "volc-mediakit" },
      };
    },
  },
  openai_video: {
    decodeRequest: function (ctx) {
      return decodeVideoRequest(ctx, "");
    },
    render: function (_ctx, task) {
      return openaiVideoRender(task);
    },
  },
};
