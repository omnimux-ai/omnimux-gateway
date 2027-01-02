const SORA_MODELS = ["sora-2", "sora-2-pro"];
const MUSE_VIDEO_MODEL = "muse-video";
const SEEDANCE_VIDEO_DECODER = "seedance-2-5-openai-decoder";
const SEEDANCE_MULTIMODAL_DECODER = "seedance-multimodal-openai-decoder";
const SEEDANCE_METADATA_VIDEO_PROFILE = "seedance_metadata_openai_video";
const SEEDANCE_METADATA_ALLOWED_RESOLUTIONS = ["480p", "720p", "1080p", "4k"];
const WAN_OPENAI_DECODER = "wan-openai-decoder";
const WAN_FIXED_RESOLUTION_MODELS = {
  "wan3.0-video-480p": "480p",
  "wan3.0-video-720p": "720p",
  "wan3.0-video-1080p": "1080p",
  "wan30-720p": "720p",
  "wan30-1080p-fast": "1080p",
};
const HAPPY_WAN_OPENAI_DECODER = "happywan-openai-decoder";
const HAPPY_WAN_PER_SECOND_MODELS = {
  "happywan-480-nv": "480p",
  "happywan-720-nv": "720p",
  "happywan-1080-nv": "1080p",
};
const HAPPY_WAN_FIXED_MODELS = {
  "happywan-480-fixed-nv": "480p",
  "happywan-720-fixed-nv": "720p",
  "happywan-1080-fixed-nv": "1080p",
};
const HAPPY_WAN_FIXED_RATIOS = ["21:9", "16:9", "4:3", "1:1", "3:4", "9:16"];
const KLING45_OPENAI_DECODER = "kling45-openai-decoder";
const KLING45_FIXED_RESOLUTION_MODELS = {
  "kling-v4.5-j-480p": "480p",
  "kling-v4.5-j-1080p": "1080p",
  "kling-4.5-480p": "480p",
  "kling-4.5-1080p": "1080p",
  "kling-v4.5-m9-480p": "480p",
  "kling-v4.5-m9-1080p": "1080p",
};
const KLING45_IMAGES_ARRAY_MODELS = ["kling-v4.5-m9-480p", "kling-v4.5-m9-1080p"];
const KLING45_UNIFIED_MODELS = ["kling-4.5"];
const KLING45_FIXED_RATIOS = ["21:9", "16:9", "4:3", "1:1", "3:4", "9:16"];
const MUSE20_OPENAI_DECODER = "muse20-openai-decoder";
const MUSE20_FIXED_RESOLUTION_MODELS = {
  "muse-2.0-m9-720p": "720p",
};
const MUSE20_UNIFIED_MODELS = ["muse-video-2.0"];
const MUSE20_EXT_RATIOS = ["1:1", "16:9", "9:16", "4:3", "3:4", "2:3", "3:2"];
const MUSE20_POOL_RATIOS = ["16:9", "9:16", "1:1"];
const SEEDANCE_FLASH_CA_RESOLUTIONS = {
  "sd2.5-ca-flash-480p": "480p",
  "sd2.5-ca-flash-720p": "720p",
};
const SEEDANCE_FIXED_RESOLUTION_MODELS = {
  "jiuyue-sd25-flash-480p": "480p",
  "jiuyue-sd25-flash-720p": "720p",
  "bt-2.5-480p": "480p",
  "bt-2.5-720p": "720p",
  "sd-2.5-480p-pro": "480p",
  "sd-2.5-720p-pro": "720p",
  "sd-2.5-720p-pro-cx": "720p",
  "sd-2.5-480p-plus": "480p",
  "sd-2.5-720p-plus": "720p",
  "sd-2.5-1080p-plus": "1080p",
  "sd2.5-m9-720p": "720p",
  "sd2.5-xx-1080p": "1080p",
  "sd2.5-flash-m9-720p": "720p",
  "sd2.5-ab-720p": "720p",
  "tejiasd2-2.5-720p": "720p",
  "jiuyue-sd2.6-720p": "720p",
  "jiuyue-sd2.6-flash": "480p",
  "jiuyue-sd2.6-flash-720p": "720p",
  "sd2.6-ca720p": "720p",
  "sd2.6-ca1080p": "1080p",
  "sd2.6-ca4k": "4k",
  "sd2.6-ca-flash-720p": "720p",
  "sd2.6-ca-flash-1080p": "1080p",
  "sd2.6-j1-720": "720p",
  "sd2.6-j1-flash-720": "720p",
  "sd2.6-j3-720p": "720p",
  "sd2.6-m9-720p": "720p",
  "sd2.6-m9-1080p": "1080p",
  "sd2.6-xx-1080p": "1080p",
  "sd2.6-m9-4k": "4k",
  "sd2.6-flash-m9-480p": "480p",
  "sd2.6-flash-m9-720p": "720p",
  "sd2.6-flash-m9-1080p": "1080p",
  "sd2.6-vg-flash-720p": "720p",
};
const SEEDANCE_FLASH_FIXED_RATIOS = ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"];

export const meta = {
  apiVersion: 1,
  key: "sora",
  name: "Sora",
  icon: "Sora.Color",
  description: {
    en: "OpenAI Sora video generation (text-to-video, image-to-video, and remix)",
    zh: "OpenAI Sora 视频生成（文生视频、图生视频、remix）",
  },
  version: "1.1.0",
  channelTypes: [55, 1], // OpenAI-type channels natively serve sora with the same wire format
  author: { name: "QuantumNous" },
  models: [...SORA_MODELS, MUSE_VIDEO_MODEL],
  fetchMode: "per_task",
  // A New API gateway serves /v1/videos as a host protocol, so no URL changes.
  upstreams: ["vendor", "new_api"],
  usageSchema: {
    // Requested video duration in seconds.
    seconds: {
      type: "number",
      unit: "second",
      description: { en: "Video generation unit price", zh: "视频生成单价" },
    },
    // Requested output video dimensions.
    size: {
      enum: ["720x1280", "1280x720", "1792x1024", "1024x1792"],
      enumLabels: {
        "720x1280": { en: "720x1280", zh: "720x1280" },
        "1280x720": { en: "1280x720", zh: "1280x720" },
        "1792x1024": { en: "1792x1024", zh: "1792x1024" },
        "1024x1792": { en: "1024x1792", zh: "1024x1792" },
      },
      description: { en: "Output video dimensions", zh: "输出视频尺寸" },
    },
  },
  protocols: [{ name: "openai_responses", models: SORA_MODELS, supports: ["stream", "sync", "background"] }, "openai_video"],
};

function trimmed(value) {
  return String(value || "").trim();
}

function responsesInput(req) {
  const texts = [],
    images = [];
  const input = req.input;
  if (typeof input === "string") texts.push(input);
  else if (Array.isArray(input)) {
    for (const item of input) {
      if (typeof item === "string") {
        texts.push(item);
        continue;
      }
      if (!item || typeof item !== "object" || Array.isArray(item)) continue;
      const content = item.content === undefined ? [item] : Array.isArray(item.content) ? item.content : [item.content];
      for (const part of content) {
        if (typeof part === "string") {
          texts.push(part);
          continue;
        }
        if (!part || typeof part !== "object" || Array.isArray(part)) continue;
        if (["input_text", "text"].includes(part.type) && typeof part.text === "string") texts.push(part.text);
        if (["input_image", "image_url"].includes(part.type)) {
          let image = part.image_url;
          if (image && typeof image === "object") image = image.url;
          if (trimmed(image)) images.push(trimmed(image));
        }
      }
    }
  }
  return {
    prompt: texts
      .filter(function (text) {
        return trimmed(text);
      })
      .join("\n"),
    images: images,
  };
}

function responsesVideoText(ctx) {
  const artifact = ctx && ctx.artifacts && ctx.artifacts.video;
  const url = trimmed(artifact && artifact.url);
  if (!url) throw new Error("video artifact is unavailable");
  const escaped = url.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return '<video controls src="' + escaped + '"></video>';
}

function requestValues(req, model) {
  const values = Object.assign({}, req || {});
  values.model = model;
  return values;
}

function validateGenericSeconds(req) {
  const hasSeconds = req && req.seconds !== undefined && req.seconds !== null && !(typeof req.seconds === "string" && req.seconds.trim() === "");
  const hasDuration = req && req.duration !== undefined && req.duration !== null && !(typeof req.duration === "string" && req.duration.trim() === "");
  if (!hasSeconds && !hasDuration) return undefined;
  const parseOne = function (raw) {
    const n = typeof raw === "boolean" ? NaN : Number(raw);
    if (!Number.isFinite(n) || n <= 0 || n > 3600) throw new Error("seconds must be between 1 and 3600");
    return n;
  };
  const s = hasSeconds ? parseOne(req.seconds) : undefined;
  const d = hasDuration ? parseOne(req.duration) : undefined;
  if (s !== undefined && d !== undefined && s !== d) {
    throw new Error("seconds and duration must match when both are provided");
  }
  return s !== undefined ? s : d;
}

function seedanceFlashCAResolution(upstreamModel) {
  return SEEDANCE_FLASH_CA_RESOLUTIONS[trimmed(upstreamModel).toLowerCase()] || "";
}

function seedanceFixedResolution(upstreamModel) {
  return SEEDANCE_FIXED_RESOLUTION_MODELS[trimmed(upstreamModel).toLowerCase()] || "";
}

function happywanPerSecondResolution(model) {
  return HAPPY_WAN_PER_SECOND_MODELS[trimmed(model).toLowerCase()] || "";
}

function happywanFixedResolution(model) {
  return HAPPY_WAN_FIXED_MODELS[trimmed(model).toLowerCase()] || "";
}

function wanFixedResolution(model) {
  return WAN_FIXED_RESOLUTION_MODELS[trimmed(model).toLowerCase()] || "";
}

function isWan30OpenAIContext(model, upstreamModel) {
  const m = trimmed(model).toLowerCase();
  return (
    m === "wan-3.0" ||
    m === "wan3.0" ||
    upstreamModel === WAN_OPENAI_DECODER ||
    Boolean(wanFixedResolution(upstreamModel)) ||
    Boolean(wanFixedResolution(model))
  );
}

function happywanOpenAIResolution(model) {
  return happywanPerSecondResolution(model) || happywanFixedResolution(model);
}

function isHappyWanTaskContext(model, upstreamModel) {
  return trimmed(model).toLowerCase() === "happywan-task" || Boolean(happywanFixedResolution(upstreamModel)) || Boolean(happywanFixedResolution(model));
}

function isHappyWanPerSecondContext(model, upstreamModel) {
  if (isHappyWanTaskContext(model, upstreamModel)) return false;
  return (
    trimmed(model).toLowerCase() === "happywan" ||
    upstreamModel === HAPPY_WAN_OPENAI_DECODER ||
    Boolean(happywanPerSecondResolution(upstreamModel)) ||
    Boolean(happywanPerSecondResolution(model))
  );
}

function kling45FixedResolution(model) {
  return KLING45_FIXED_RESOLUTION_MODELS[trimmed(model).toLowerCase()] || "";
}

function isKling45OpenAIContext(model, upstreamModel) {
  const m = trimmed(model).toLowerCase();
  const u = trimmed(upstreamModel).toLowerCase();
  return (
    m === "kling-4-5" ||
    m === "kling-4.5" ||
    u === KLING45_OPENAI_DECODER ||
    Boolean(kling45FixedResolution(u)) ||
    Boolean(kling45FixedResolution(m)) ||
    KLING45_UNIFIED_MODELS.includes(u) ||
    KLING45_UNIFIED_MODELS.includes(m)
  );
}

function parseKling45Seconds(req, requireExplicit) {
  const hasSeconds = hasExplicitScalarInput(req.seconds);
  const hasDuration = hasExplicitScalarInput(req.duration);
  if (!hasSeconds && !hasDuration) {
    if (requireExplicit) throw new Error("Kling 4.5 video duration must be an integer from 10 to 45 seconds");
    return 10;
  }
  const parsed = [];
  if (hasSeconds) parsed.push(parseStrictSeedanceFlashInt(req.seconds));
  if (hasDuration) parsed.push(parseStrictSeedanceFlashInt(req.duration));
  if (parsed.some((v) => !Number.isInteger(v) || v < 10 || v > 45)) {
    throw new Error("Kling 4.5 video duration must be an integer from 10 to 45 seconds");
  }
  if (parsed.length > 1 && parsed[0] !== parsed[1]) {
    throw new Error("duration and seconds must specify the same integer from 10 to 45");
  }
  return parsed[0];
}

function validateKling45Prompt(prompt) {
  if (typeof prompt !== "string" || !prompt.trim()) {
    throw new Error("field prompt is required");
  }
  let enCount = 0;
  let nonEnCount = 0;
  for (const ch of prompt) {
    if (ch.codePointAt(0) < 128) enCount++;
    else nonEnCount++;
  }
  // Exact integer form of enCount/52000 + nonEnCount/22000 <= 1.
  if (enCount * 11 + nonEnCount * 26 > 572000) {
    throw new Error("prompt exceeds kling-4-5 length limit (52000 ASCII / 22000 non-ASCII proportional limit)");
  }
}

function rejectKling45UnsupportedFields(req) {
  if (req.stream !== undefined && req.stream !== false) {
    throw new Error("Unsupported field stream for this Kling 4.5 video route");
  }
  if (req.draft !== undefined && req.draft !== null && req.draft !== false) {
    throw new Error("draft is not supported for Kling 4.5");
  }
  if (req.draft_task_id !== undefined && req.draft_task_id !== null && trimmed(req.draft_task_id) !== "") {
    throw new Error("draft_task_id is not supported for Kling 4.5");
  }
  if (req.prompt_mode !== undefined && req.prompt_mode !== null && trimmed(req.prompt_mode) !== "") {
    throw new Error("prompt_mode is not supported for Kling 4.5");
  }
  if (req.audio === false || req.generate_audio === false) {
    throw new Error("synchronized audio cannot be disabled for Kling 4.5");
  }
  if (req.audio !== undefined && req.audio !== null && req.audio !== true) {
    throw new Error("audio must be boolean true when provided for Kling 4.5");
  }
  if (req.generate_audio !== undefined && req.generate_audio !== null && req.generate_audio !== true) {
    throw new Error("generate_audio must be boolean true when provided for Kling 4.5");
  }
  for (const field of ["file_url", "link_url"]) {
    if (req[field] !== undefined && req[field] !== null && trimmed(req[field]) !== "") {
      throw new Error(field + " is not supported for Kling 4.5");
    }
  }
  for (const field of ["video_urls", "audio_urls", "reference_image_urls", "reference_images", "reference_video_urls", "reference_audio_urls", "videos", "audios"]) {
    const v = req[field];
    if (v !== undefined && v !== null && (!Array.isArray(v) || v.length > 0)) {
      throw new Error(field + " is not supported for Kling 4.5");
    }
  }
  for (const field of ["image_tail", "video_url", "audio_url"]) {
    if (req[field] !== undefined && req[field] !== null && trimmed(req[field]) !== "") {
      throw new Error(field + " is not supported for Kling 4.5");
    }
  }
}

function extractKling45Frames(req) {
  const asOptionalURL = function (field) {
    const val = req[field];
    if (val === undefined || val === null) return "";
    if (typeof val !== "string") throw new Error(field + " must be a URL string");
    return val.trim();
  };
  const firstCandidates = [
    ["first_frame", asOptionalURL("first_frame")],
    ["first_frame_image", asOptionalURL("first_frame_image")],
    ["input_reference", asOptionalURL("input_reference")],
    ["image", asOptionalURL("image")],
  ].filter((pair) => pair[1] !== "");
  if (firstCandidates.length > 1) {
    throw new Error("supply at most one first_frame source for Kling 4.5");
  }
  const lastCandidates = [
    ["last_frame", asOptionalURL("last_frame")],
    ["last_frame_image", asOptionalURL("last_frame_image")],
  ].filter((pair) => pair[1] !== "");
  if (lastCandidates.length > 1) {
    throw new Error("supply at most one last_frame source for Kling 4.5");
  }
  const listFields = ["image_urls", "images"].filter((k) => req[k] !== undefined && req[k] !== null);
  if (listFields.length > 1) {
    throw new Error("supply only one of image_urls or images for Kling 4.5");
  }
  const hasRoles = req.image_with_roles !== undefined && req.image_with_roles !== null;
  let firstFrame = firstCandidates.length ? firstCandidates[0][1] : "";
  let lastFrame = lastCandidates.length ? lastCandidates[0][1] : "";
  if ((firstFrame || lastFrame) && (hasRoles || listFields.length > 0)) {
    throw new Error("cannot mix frame fields with image_with_roles or image_urls/images for Kling 4.5");
  }
  if (hasRoles && listFields.length > 0) {
    throw new Error("cannot mix image_with_roles with image_urls/images for Kling 4.5");
  }
  if (hasRoles) {
    if (!Array.isArray(req.image_with_roles)) throw new Error("image_with_roles must be an array");
    for (const row of req.image_with_roles) {
      if (!row || typeof row !== "object") throw new Error("image_with_roles entries must be objects");
      const url = typeof row.url === "string" ? row.url.trim() : "";
      if (!url) throw new Error("image_with_roles url is required");
      const role = trimmed(row.role).toLowerCase();
      if (role === "first" || role === "first_frame") {
        if (firstFrame) throw new Error("at most one first_frame image is allowed");
        firstFrame = url;
      } else if (role === "last" || role === "last_frame") {
        if (lastFrame) throw new Error("at most one last_frame image is allowed");
        lastFrame = url;
      } else {
        throw new Error("unsupported image_with_roles role for Kling 4.5: " + role);
      }
    }
  } else if (listFields.length === 1) {
    const urls = parseUrlList(req[listFields[0]], listFields[0]);
    if (urls.length > 2) throw new Error("Kling 4.5 accepts at most 2 frame images");
    if (urls.length >= 1) firstFrame = urls[0];
    if (urls.length === 2) lastFrame = urls[1];
  }
  if (lastFrame && !firstFrame) {
    throw new Error("last_frame requires first_frame for Kling 4.5");
  }
  return { firstFrame, lastFrame, hasFrames: Boolean(firstFrame || lastFrame) };
}

function validateKling45OpenAIParams(req, skuResolution, requireExplicitSeconds, requireResolution, hasUploadedFiles) {
  if (hasUploadedFiles) {
    throw new Error("multipart file uploads are not supported for Kling 4.5");
  }
  rejectKling45UnsupportedFields(req);
  validateKling45Prompt(req.prompt);
  const seconds = parseKling45Seconds(req, requireExplicitSeconds);
  const { resolution: reqResolution, pixel, rawSize } = resolveHappyWanRequestResolution(req);
  if (reqResolution && !["480p", "1080p"].includes(reqResolution)) {
    throw new Error("resolution " + reqResolution + " is not supported for Kling 4.5 (use 480p or 1080p)");
  }
  if (skuResolution && reqResolution && reqResolution !== skuResolution) {
    throw new Error("resolution " + reqResolution + " does not match " + skuResolution + " route");
  }
  const resolution = skuResolution || reqResolution;
  if (requireResolution && !["480p", "1080p"].includes(resolution)) {
    throw new Error("Select a Kling 4.5 resolution group or specify resolution as 480p or 1080p");
  }
  const explicitAspect = trimmed(req.aspect_ratio);
  const explicitRatio = trimmed(req.ratio);
  if (explicitAspect && explicitRatio && explicitAspect !== explicitRatio) {
    throw new Error("aspect_ratio and ratio must match when both are provided");
  }
  const rawAspect = explicitAspect || explicitRatio;
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio && rawAspect !== "adaptive") {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const aspectRatio = rawAspect || effectiveSizeRatio;
  const { firstFrame, lastFrame, hasFrames } = extractKling45Frames(req);
  if (aspectRatio === "adaptive") {
    if (!hasFrames) {
      throw new Error("aspect_ratio adaptive is not supported for Kling 4.5 text_to_video; use one of " + KLING45_FIXED_RATIOS.join(", "));
    }
  } else if (aspectRatio) {
    if (hasFrames) {
      throw new Error("aspect_ratio must be adaptive or omitted for first_frame and first_last_frame on Kling 4.5");
    }
    if (!KLING45_FIXED_RATIOS.includes(aspectRatio)) {
      throw new Error("aspect_ratio " + aspectRatio + " is not supported for Kling 4.5; use one of " + KLING45_FIXED_RATIOS.join(", "));
    }
  }
  const inferredOp = firstFrame && lastFrame ? "first_last_frame" : firstFrame ? "first_frame" : "text_to_video";
  let operation = inferredOp;
  if (req.operation !== undefined && req.operation !== null && trimmed(req.operation) !== "") {
    const explicitOp = trimmed(req.operation);
    if (!["text_to_video", "first_frame", "first_last_frame"].includes(explicitOp) || explicitOp !== inferredOp) {
      throw new Error("operation " + explicitOp + " conflicts with the supplied Kling 4.5 media inputs");
    }
    operation = explicitOp;
  }
  return { seconds, resolution, aspectRatio, firstFrame, lastFrame, hasFrames, operation };
}

function muse20FixedResolution(model) {
  return MUSE20_FIXED_RESOLUTION_MODELS[trimmed(model).toLowerCase()] || "";
}

function isMuse20OpenAIContext(model, upstreamModel) {
  const m = trimmed(model).toLowerCase();
  const u = trimmed(upstreamModel).toLowerCase();
  return (
    m === "muse-video-2-0" ||
    m === "muse-video-2.0" ||
    u === MUSE20_OPENAI_DECODER ||
    Boolean(muse20FixedResolution(u)) ||
    Boolean(muse20FixedResolution(m)) ||
    MUSE20_UNIFIED_MODELS.includes(u) ||
    MUSE20_UNIFIED_MODELS.includes(m)
  );
}

function parseMuse20Seconds(req, minSec, maxSec, defaultSec) {
  const hasSeconds = hasExplicitScalarInput(req.seconds);
  const hasDuration = hasExplicitScalarInput(req.duration);
  if (!hasSeconds && !hasDuration) {
    if (defaultSec !== undefined) return defaultSec;
    throw new Error("Muse Video 2.0 duration must be an integer from " + minSec + " to " + maxSec + " seconds");
  }
  const parsed = [];
  if (hasSeconds) parsed.push(parseStrictSeedanceFlashInt(req.seconds));
  if (hasDuration) parsed.push(parseStrictSeedanceFlashInt(req.duration));
  if (parsed.some((v) => !Number.isInteger(v) || v < minSec || v > maxSec)) {
    throw new Error("Muse Video 2.0 duration must be an integer from " + minSec + " to " + maxSec + " seconds");
  }
  if (parsed.length > 1 && parsed[0] !== parsed[1]) {
    throw new Error("duration and seconds must specify the same integer");
  }
  return parsed[0];
}

function extractMuse20MediaInputs(req) {
  const asList = function (fields, label, urlKeys) {
    const present = fields.filter((k) => req[k] !== undefined && req[k] !== null);
    if (present.length > 1) throw new Error("supply only one set of Muse Video 2.0 " + label + " inputs");
    if (!present.length) return [];
    const raw = req[present[0]];
    if (!Array.isArray(raw)) throw new Error("Muse Video 2.0 " + label + " references must be an array");
    return raw.map((item) => {
      let url = "";
      if (typeof item === "string") {
        url = item;
      } else if (item && typeof item === "object") {
        for (const uk of urlKeys) {
          if (typeof item[uk] === "string" && item[uk].trim()) {
            url = item[uk];
            break;
          }
        }
      }
      if (typeof url !== "string" || !url.trim()) {
        throw new Error("Muse Video 2.0 " + label + " reference entries must be non-empty URLs");
      }
      return url.trim();
    });
  };
  const refImages = asList(["reference_image_urls", "reference_images", "image_urls", "images"], "image", ["url", "image_url"]);
  const refVideos = asList(["reference_video_urls", "reference_videos", "video_urls", "videos"], "video", ["url", "video_url"]);
  const refAudios = asList(["reference_audio_urls", "reference_audios", "audio_urls", "audios"], "audio", ["url", "audio_url"]);

  const asOptUrl = function (field) {
    const val = req[field];
    if (val === undefined || val === null) return "";
    if (typeof val !== "string") throw new Error(field + " must be a URL string");
    return val.trim();
  };
  const firstCandidates = [
    ["first_frame", asOptUrl("first_frame")],
    ["first_frame_image", asOptUrl("first_frame_image")],
    ["input_reference", asOptUrl("input_reference")],
    ["image", asOptUrl("image")],
    ["image_url", asOptUrl("image_url")],
  ].filter((p) => p[1] !== "");
  if (firstCandidates.length > 1) throw new Error("supply at most one first_frame source for Muse Video 2.0");
  const lastCandidates = [
    ["last_frame", asOptUrl("last_frame")],
    ["last_frame_image", asOptUrl("last_frame_image")],
  ].filter((p) => p[1] !== "");
  if (lastCandidates.length > 1) throw new Error("supply at most one last_frame source for Muse Video 2.0");

  let firstFrame = firstCandidates.length ? firstCandidates[0][1] : "";
  let lastFrame = lastCandidates.length ? lastCandidates[0][1] : "";
  if (req.image_with_roles !== undefined && req.image_with_roles !== null) {
    if (!Array.isArray(req.image_with_roles)) throw new Error("image_with_roles must be an array");
    for (const row of req.image_with_roles) {
      if (!row || typeof row !== "object") throw new Error("image_with_roles entries must be objects");
      const url = typeof row.url === "string" ? row.url.trim() : "";
      if (!url) throw new Error("image_with_roles url is required");
      const role = trimmed(row.role).toLowerCase();
      if (role === "first" || role === "first_frame") {
        if (firstFrame) throw new Error("at most one first_frame image is allowed");
        firstFrame = url;
      } else if (role === "last" || role === "last_frame") {
        if (lastFrame) throw new Error("at most one last_frame image is allowed");
        lastFrame = url;
      } else if (role === "reference" || role === "reference_image") {
        refImages.push(url);
      } else {
        throw new Error("unsupported image_with_roles role: " + role);
      }
    }
  }
  if (lastFrame && !firstFrame) throw new Error("last_frame requires first_frame");
  const hasFrames = Boolean(firstFrame || lastFrame);
  const totalRefs = refImages.length + refVideos.length + refAudios.length;
  if (hasFrames && totalRefs > 0) {
    throw new Error("frame inputs and reference media arrays are mutually exclusive");
  }
  return { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames, totalRefs };
}

function buildMuse20OpenAIBody(req, upstreamModel, files) {
  if ((files || []).length > 0) {
    throw new Error("multipart file uploads are not supported on this Muse Video 2.0 route");
  }
  const upstream = trimmed(upstreamModel).toLowerCase();
  if (typeof req.prompt !== "string" || !req.prompt.trim()) {
    throw new Error("field prompt is required");
  }
  const { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames, totalRefs } = extractMuse20MediaInputs(req);
  const explicitAspect = trimmed(req.aspect_ratio);
  const explicitRatio = trimmed(req.ratio);
  if (explicitAspect && explicitRatio && explicitAspect !== explicitRatio) {
    throw new Error("aspect_ratio and ratio must match when both are provided");
  }
  const rawAspect = explicitAspect || explicitRatio;
  const pixelOrSize = resolveHappyWanRequestResolution(req);
  if (pixelOrSize.resolution && pixelOrSize.resolution !== "720p") {
    throw new Error("resolution " + pixelOrSize.resolution + " is not supported for Muse Video 2.0 (only 720p)");
  }
  const effectiveSizeRatio = pixelOrSize.pixel ? pixelOrSize.pixel.ratio : pixelOrSize.rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio && rawAspect !== "adaptive") {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const aspectRatio = rawAspect || effectiveSizeRatio;
  const hasGenAudio = req.generate_audio !== undefined && req.generate_audio !== null;
  if (hasGenAudio && typeof req.generate_audio !== "boolean") {
    throw new Error("generate_audio must be a boolean");
  }
  const hasAudio = req.audio !== undefined && req.audio !== null;
  if (hasAudio && typeof req.audio !== "boolean") {
    throw new Error("audio must be a boolean");
  }
  if (hasGenAudio && hasAudio && req.generate_audio !== req.audio) {
    throw new Error("generate_audio and audio must agree for Muse Video 2.0");
  }
  const wantGenAudio = hasGenAudio ? req.generate_audio : hasAudio ? req.audio : undefined;

  // Self-hosted pool upstream: matches legacy muse-video wire shape.
  if (upstream === MUSE_VIDEO_MODEL) {
    if (wantGenAudio === false) throw new Error("generate_audio cannot be disabled on the Muse Video 2.0 pool route");
    if (lastFrame) throw new Error("last_frame is not supported on the Muse Video 2.0 pool route");
    if (totalRefs > 10) throw new Error("Muse Video 2.0 pool route supports at most 10 total references");
    if (aspectRatio && !MUSE20_POOL_RATIOS.includes(aspectRatio) && aspectRatio !== "adaptive") {
      throw new Error("aspect_ratio " + aspectRatio + " is not supported on the Muse Video 2.0 pool route");
    }
    const duration = parseMuse20Seconds(req, 4, 30, 5);
    const body = { model: MUSE_VIDEO_MODEL, prompt: req.prompt, duration };
    if (aspectRatio === "16:9") body.size = "1280x720";
    else if (aspectRatio === "9:16") body.size = "720x1280";
    else if (aspectRatio === "1:1") body.size = "1:1";
    if (firstFrame) body.image = firstFrame;
    if (refImages.length) body.images = refImages;
    if (refVideos.length) body.videos = refVideos;
    if (refAudios.length) body.audios = refAudios;
    return body;
  }

  // Unified (muse-video-2.0) and fixed-resolution (muse-2.0-m9-720p) OpenAI routes:
  // both reject first_frame/last_frame and 21:9, and require 720p.
  if (hasFrames) {
    throw new Error("first_frame and last_frame are not supported on this Muse Video 2.0 route; pass reference images instead");
  }
  if (refImages.length > 20 || refVideos.length > 5 || refAudios.length > 5) {
    throw new Error("reference media exceeds 20 images / 5 videos / 5 audios");
  }
  if (aspectRatio && !MUSE20_EXT_RATIOS.includes(aspectRatio)) {
    throw new Error("aspect_ratio " + aspectRatio + " is not supported on this Muse Video 2.0 route; use one of " + MUSE20_EXT_RATIOS.join(", "));
  }
  if (upstream === "muse-video-2.0") {
    const seconds = parseMuse20Seconds(req, 4, 30, 5);
    const body = {
      model: upstreamModel,
      prompt: req.prompt,
      resolution: "720p",
      seconds: String(seconds),
    };
    if (aspectRatio) body.aspect_ratio = aspectRatio;
    if (refImages.length) body.reference_image_urls = refImages;
    if (refVideos.length) body.reference_videos = refVideos;
    if (refAudios.length) body.audio_urls = refAudios;
    if (wantGenAudio !== undefined) body.generate_audio = wantGenAudio;
    return body;
  }
  if (upstream === "muse-2.0-m9-720p") {
    if (wantGenAudio === false) throw new Error("generate_audio cannot be disabled on this Muse Video 2.0 route");
    if (Array.from(req.prompt).length > 10000) {
      throw new Error("prompt exceeds 10000 characters on this Muse Video 2.0 route");
    }
    const seconds = parseMuse20Seconds(req, 4, 30, 5);
    const body = {
      model: upstreamModel,
      prompt: req.prompt,
      resolution: "720p",
      seconds,
    };
    if (aspectRatio) body.aspect_ratio = aspectRatio;
    if (refImages.length) body.images = refImages;
    if (refVideos.length) body.videos = refVideos;
    if (refAudios.length) body.audios = refAudios;
    return body;
  }
  throw new Error("unsupported upstream model for Muse Video 2.0 OpenAI route: " + upstreamModel);
}

function buildKling45OpenAIBody(req, upstreamModel, files) {
  const skuResolution = kling45FixedResolution(upstreamModel);
  const hasUploadedFiles = (files || []).length > 0;
  const { seconds, resolution, aspectRatio, firstFrame, lastFrame, hasFrames } = validateKling45OpenAIParams(
    req,
    skuResolution,
    true,
    !skuResolution,
    hasUploadedFiles,
  );
  const usesImagesArray = KLING45_IMAGES_ARRAY_MODELS.includes(trimmed(upstreamModel).toLowerCase());
  if (usesImagesArray && Array.from(String(req.prompt)).length > 22000) {
    throw new Error("prompt exceeds 22000 characters for this Kling 4.5 route");
  }
  const body = requestValues(req, upstreamModel);
  for (const key of [
    "operation",
    "omni_reference_task_type",
    "generation_type",
    "duration",
    "resolution",
    "quality",
    "size",
    "ratio",
    "image_with_roles",
    "image_urls",
    "images",
    "video_urls",
    "audio_urls",
    "reference_image_urls",
    "reference_video_urls",
    "reference_audio_urls",
    "input_reference",
    "image",
    "first_frame",
    "first_frame_image",
    "last_frame",
    "last_frame_image",
    "output_format",
    "watermark",
    "return_last_frame",
    "nsfw_check",
    "draft",
    "draft_task_id",
    "prompt_mode",
    "generate_audio",
    "audio",
    "group",
  ]) {
    delete body[key];
  }
  body.seconds = seconds;
  if (!skuResolution && resolution) {
    body.resolution = resolution;
  }
  if (!hasFrames && aspectRatio && aspectRatio !== "adaptive") {
    body.aspect_ratio = aspectRatio;
  } else {
    delete body.aspect_ratio;
  }
  if (usesImagesArray) {
    const frames = [];
    if (firstFrame) frames.push(firstFrame);
    if (lastFrame) frames.push(lastFrame);
    if (frames.length) body.images = frames;
  } else {
    if (firstFrame) body.first_frame = firstFrame;
    if (lastFrame) body.last_frame = lastFrame;
  }
  return body;
}

function parseHappyWanSeconds(req, requireExplicit) {
  const hasSeconds = req.seconds !== undefined && req.seconds !== null && String(req.seconds).trim() !== "";
  const hasDuration = req.duration !== undefined && req.duration !== null && String(req.duration).trim() !== "";
  if (!hasSeconds && !hasDuration) {
    if (requireExplicit) throw new Error("HappyWan video duration must be an integer from 4 to 45 seconds");
    return 5;
  }
  const parsed = [];
  if (hasSeconds) parsed.push(parseStrictSeedanceFlashInt(req.seconds));
  if (hasDuration) parsed.push(parseStrictSeedanceFlashInt(req.duration));
  if (parsed.some((v) => !Number.isInteger(v) || v < 4 || v > 45)) {
    throw new Error("HappyWan video duration must be an integer from 4 to 45 seconds");
  }
  if (parsed.length > 1 && parsed[0] !== parsed[1]) {
    throw new Error("duration and seconds must specify the same integer from 4 to 45");
  }
  return parsed[0];
}

function normalizeHappyWanBillingResolution(raw) {
  const res = trimmed(raw).toLowerCase();
  return ["480p", "720p", "1080p"].includes(res) ? res.toUpperCase() : "";
}

function resolveHappyWanRequestResolution(req) {
  const resText = trimmed(req.resolution).toLowerCase();
  const qualText = trimmed(req.quality).toLowerCase();
  if (resText && qualText && resText !== qualText) {
    throw new Error("resolution and quality must match when both are provided");
  }
  const declared = resText || qualText;
  const rawSize = trimmed(req.size);
  const pixel = parsePixelSize(rawSize);
  if (rawSize && isPixelSizeText(rawSize) && !pixel) {
    throw new Error("size " + rawSize + " is not supported on this route");
  }
  if (declared && pixel && declared !== pixel.resolution) {
    throw new Error("size resolution " + pixel.resolution + " does not match " + declared);
  }
  return {
    resolution: declared || (pixel ? pixel.resolution : ""),
    pixel: pixel,
    rawSize: rawSize,
  };
}

function isSeedanceOpenAIUpstream(upstreamModel) {
  return Boolean(seedanceFlashCAResolution(upstreamModel)) || Boolean(seedanceFixedResolution(upstreamModel));
}

function normalizedSeedanceModelId(model) {
  return trimmed(model).toLowerCase().replace(/\./g, "-");
}

function isSeedanceMultimodalUsageContext(ctx) {
  const model = normalizedSeedanceModelId(ctx && ctx.model);
  if (!["seedance-2-5", "seedance-2-5-flash", "seedance-2-6", "seedance-2-6-flash"].includes(model)) return false;
  if (ctx && ctx.upstreamModel === SEEDANCE_MULTIMODAL_DECODER) return true;
  if (trimmed(ctx && ctx.fixedResolution)) return true;
  const req = (ctx && ctx.requestBody) || {};
  const res = trimmed(req.resolution).toLowerCase();
  return ["480p", "720p", "1080p", "4k"].includes(res) && !trimmed(req.size);
}

function hasExplicitScalarInput(value) {
  if (value === undefined || value === null) return false;
  if (typeof value === "string") return value.trim() !== "";
  return true;
}

function parseWan30Seconds(req, requireExplicit) {
  const hasSeconds = hasExplicitScalarInput(req.seconds);
  const hasDuration = hasExplicitScalarInput(req.duration);
  if (!hasSeconds && !hasDuration) {
    if (requireExplicit) throw new Error("Wan 3.0 video duration must be an integer from 4 to 30 seconds");
    return 5;
  }
  const parsed = [];
  if (hasSeconds) parsed.push(parseStrictSeedanceFlashInt(req.seconds));
  if (hasDuration) parsed.push(parseStrictSeedanceFlashInt(req.duration));
  if (parsed.some((v) => !Number.isInteger(v) || v < 4 || v > 30)) {
    throw new Error("Wan 3.0 video duration must be an integer from 4 to 30 seconds");
  }
  if (parsed.length > 1 && parsed[0] !== parsed[1]) {
    throw new Error("duration and seconds must specify the same integer from 4 to 30");
  }
  return parsed[0];
}

function parseStrictSeedanceFlashInt(value) {
  if (typeof value === "number") return Number.isInteger(value) ? value : NaN;
  if (typeof value === "string") {
    const text = value.trim();
    if (/^-?\d+$/.test(text)) return Number(text);
  }
  return NaN;
}

function parseSeedanceFlashSeconds(req, requireExplicit) {
  const hasSeconds = req.seconds !== undefined && req.seconds !== null && String(req.seconds).trim() !== "";
  const hasDuration = req.duration !== undefined && req.duration !== null && String(req.duration).trim() !== "";
  if (!hasSeconds && !hasDuration) {
    if (requireExplicit) throw new Error("Seedance video duration must be an integer from 4 to 30 seconds");
    return 5;
  }
  const parsed = [];
  if (hasSeconds) parsed.push(parseStrictSeedanceFlashInt(req.seconds));
  if (hasDuration) parsed.push(parseStrictSeedanceFlashInt(req.duration));
  if (parsed.some((v) => !Number.isInteger(v) || v < 4 || v > 30)) {
    throw new Error("Seedance video duration must be an integer from 4 to 30 seconds");
  }
  if (parsed.length > 1 && parsed[0] !== parsed[1]) {
    throw new Error("duration and seconds must specify the same integer from 4 to 30");
  }
  return parsed[0];
}

function parseUrlList(value, fieldName) {
  if (value === undefined || value === null) return [];
  if (!Array.isArray(value)) throw new Error(fieldName + " must be an array of URLs");
  return value.map((item) => {
    if (typeof item !== "string" || !item.trim()) {
      throw new Error(fieldName + " entries must be non-empty strings");
    }
    return item.trim();
  });
}

function parsePixelSize(raw) {
  const normalized = trimmed(raw).toLowerCase().replace(/[×*]/g, "x").replace(/\s+/g, "");
  const match = /^(\d+)x(\d+)$/.exec(normalized);
  if (!match) return null;
  const width = Number(match[1]);
  const height = Number(match[2]);
  if (!Number.isInteger(width) || !Number.isInteger(height) || width <= 0 || height <= 0) return null;
  const shorter = Math.min(width, height);
  const resolution = shorter === 480 ? "480p" : shorter === 720 ? "720p" : shorter === 1080 ? "1080p" : shorter === 2160 ? "4k" : "";
  if (!resolution) return null;
  const ratio = width > height ? "16:9" : height > width ? "9:16" : "1:1";
  return { resolution, ratio };
}

function isPixelSizeText(raw) {
  return /^\d+x\d+$/i.test(trimmed(raw).replace(/[×*]/g, "x").replace(/\s+/g, ""));
}

function assertSeedanceFlashResolutionMatches(req, skuResolution, pixelRes) {
  const resText = trimmed(req.resolution).toLowerCase();
  const qualText = trimmed(req.quality).toLowerCase();
  if (resText && qualText && resText !== qualText) {
    throw new Error("resolution and quality must match when both are provided");
  }
  const declared = resText || qualText;
  if (declared && declared !== skuResolution) {
    throw new Error("resolution " + declared + " does not match " + skuResolution + " route");
  }
  if (pixelRes && pixelRes !== skuResolution) {
    throw new Error("size resolution " + pixelRes + " does not match " + skuResolution + " route");
  }
}

function rejectUnsupportedSeedanceFlashOperations(req) {
  const op = trimmed(req.operation).toLowerCase();
  const taskType = trimmed(req.omni_reference_task_type).toLowerCase();
  if (op === "video_edit" || op === "video_extend" || taskType === "edit" || taskType === "extend") {
    throw new Error("video_edit and video_extend are not supported on this route");
  }
}

function buildSeedanceFlashMultipartParts(values, files) {
  const parts = [];
  for (const key of Object.keys(values)) {
    const val = values[key];
    if (val === undefined || val === null) continue;
    if (Array.isArray(val)) {
      parts.push({ name: key, value: JSON.stringify(val) });
    } else if (typeof val === "object") {
      parts.push({ name: key, value: JSON.stringify(val) });
    } else {
      parts.push({ name: key, value: val });
    }
  }
  for (const file of files) parts.push({ name: file.field, fileRef: file.ref, filename: file.filename });
  return parts;
}

function resolveSeedanceFirstFrame(req) {
  if (req.input_reference !== undefined && req.input_reference !== null && typeof req.input_reference !== "string") {
    throw new Error("input_reference must be a URL string");
  }
  if (req.image !== undefined && req.image !== null && typeof req.image !== "string") {
    throw new Error("image must be a URL string");
  }
  const firstFrame = trimmed(req.input_reference);
  const imageFirstFrame = trimmed(req.image);
  if (firstFrame && imageFirstFrame) {
    throw new Error("at most one first_frame image is allowed");
  }
  return { firstFrame: firstFrame || imageFirstFrame, fromImageAlias: !firstFrame && Boolean(imageFirstFrame) };
}

function extractSeedanceMediaInputs(req, hasUploadedFiles) {
  const imageSources = ["reference_image_urls", "image_urls", "images"].filter((k) => req[k] !== undefined && req[k] !== null);
  if (imageSources.length > 1) throw new Error("supply only one reference image array");
  const refImages = imageSources.length ? parseUrlList(req[imageSources[0]], imageSources[0]) : [];

  const videoSources = ["reference_video_urls", "video_urls"].filter((k) => req[k] !== undefined && req[k] !== null);
  if (videoSources.length > 1) throw new Error("supply only one reference video array");
  const refVideos = videoSources.length ? parseUrlList(req[videoSources[0]], videoSources[0]) : [];

  const audioSources = ["reference_audio_urls", "audio_urls"].filter((k) => req[k] !== undefined && req[k] !== null);
  if (audioSources.length > 1) throw new Error("supply only one reference audio array");
  const refAudios = audioSources.length ? parseUrlList(req[audioSources[0]], audioSources[0]) : [];

  if (req.last_frame !== undefined && req.last_frame !== null && typeof req.last_frame !== "string") {
    throw new Error("last_frame must be a URL string");
  }
  let { firstFrame } = resolveSeedanceFirstFrame(req);
  let lastFrame = trimmed(req.last_frame);
  if (req.image_with_roles !== undefined && req.image_with_roles !== null) {
    if (!Array.isArray(req.image_with_roles)) throw new Error("image_with_roles must be an array");
    for (const row of req.image_with_roles) {
      if (!row || typeof row !== "object") throw new Error("image_with_roles entries must be objects");
      const url = typeof row.url === "string" ? row.url.trim() : "";
      if (!url) throw new Error("image_with_roles url is required");
      const role = trimmed(row.role).toLowerCase();
      if (role === "first" || role === "first_frame") {
        if (firstFrame) throw new Error("at most one first_frame image is allowed");
        firstFrame = url;
      } else if (role === "last" || role === "last_frame") {
        if (lastFrame) throw new Error("at most one last_frame image is allowed");
        lastFrame = url;
      } else if (role === "reference" || role === "reference_image") {
        refImages.push(url);
      } else {
        throw new Error("unsupported image_with_roles role: " + role);
      }
    }
  }
  if (lastFrame && !firstFrame && !hasUploadedFiles) throw new Error("last_frame requires first_frame");
  const hasFrames = Boolean(firstFrame || lastFrame || hasUploadedFiles);
  const totalRefs = refImages.length + refVideos.length + refAudios.length;
  if (hasFrames && totalRefs > 0) {
    throw new Error("frame inputs and reference media arrays are mutually exclusive");
  }
  return { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames, totalRefs };
}

function buildSeedanceFlashCABody(req, upstreamModel, skuResolution, files) {
  const prompt = String(req.prompt || "");
  if (!prompt.trim()) throw new Error("field prompt is required");
  if (Array.from(prompt).length > 10000) {
    throw new Error("prompt exceeds 10000 characters for this route");
  }
  rejectUnsupportedSeedanceFlashOperations(req);
  const seconds = parseSeedanceFlashSeconds(req);

  const rawAspect = trimmed(req.aspect_ratio);
  const rawSize = trimmed(req.size);
  const pixel = parsePixelSize(rawSize);
  if (rawSize && isPixelSizeText(rawSize) && !pixel) {
    throw new Error("size " + rawSize + " is not supported on this route");
  }
  assertSeedanceFlashResolutionMatches(req, skuResolution, pixel ? pixel.resolution : "");

  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio && rawAspect !== "adaptive") {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const ratio = rawAspect || effectiveSizeRatio;

  const hasUploadedFiles = (files || []).length > 0;
  const { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames, totalRefs } = extractSeedanceMediaInputs(req, hasUploadedFiles);
  if (refImages.length > 10 || refVideos.length > 5 || refAudios.length > 5 || totalRefs > 20) {
    throw new Error("reference media exceeds 10 images / 5 videos / 5 audios (total 20)");
  }

  let normalizedRatio = ratio;
  if (normalizedRatio === "adaptive") {
    if (hasFrames) {
      // Frame-locked gateway contracts send aspect_ratio="adaptive"; omit so upstream follows the frame.
      normalizedRatio = "";
    } else {
      throw new Error("aspect_ratio adaptive is not supported on this route; use one of " + SEEDANCE_FLASH_FIXED_RATIOS.join(", "));
    }
  } else if (normalizedRatio && !SEEDANCE_FLASH_FIXED_RATIOS.includes(normalizedRatio)) {
    throw new Error("aspect_ratio " + normalizedRatio + " is not supported on this route; use one of " + SEEDANCE_FLASH_FIXED_RATIOS.join(", "));
  }

  const body = requestValues(req, upstreamModel);
  for (const key of [
    "operation",
    "omni_reference_task_type",
    "duration",
    "size",
    "quality",
    "image_with_roles",
    "image_urls",
    "images",
    "video_urls",
    "audio_urls",
    "reference_image_urls",
    "reference_video_urls",
    "reference_audio_urls",
    "input_reference",
    "image",
    "last_frame",
    "output_format",
    "watermark",
    "return_last_frame",
    "nsfw_check",
    "draft",
    "draft_task_id",
    "group",
  ]) {
    delete body[key];
  }
  body.seconds = seconds;
  body.resolution = skuResolution;
  if (normalizedRatio) body.aspect_ratio = normalizedRatio;
  else delete body.aspect_ratio;
  if (firstFrame) body.input_reference = firstFrame;
  if (lastFrame) body.last_frame = lastFrame;
  if (refImages.length) body.reference_image_urls = refImages;
  if (refVideos.length) body.reference_video_urls = refVideos;
  if (refAudios.length) body.reference_audio_urls = refAudios;
  return body;
}

function resolveSeedanceMetadataResolution(req, skuResolution) {
  const normalizedSkuRes = trimmed(skuResolution).toLowerCase();
  const rawSize = trimmed(req.size);
  const pixel = parsePixelSize(rawSize);
  if (rawSize && isPixelSizeText(rawSize) && !pixel) {
    throw new Error("size " + rawSize + " is not supported on this route");
  }
  const resText = trimmed(req.resolution).toLowerCase();
  const qualText = trimmed(req.quality).toLowerCase();
  const declared = resText || qualText;
  if (normalizedSkuRes) {
    assertSeedanceFlashResolutionMatches(req, normalizedSkuRes, pixel ? pixel.resolution : "");
  } else {
    if (resText && qualText && resText !== qualText) {
      throw new Error("resolution and quality must match when both are provided");
    }
    if (declared && pixel && declared !== pixel.resolution) {
      throw new Error("size resolution " + pixel.resolution + " does not match " + declared);
    }
  }
  const resolution = normalizedSkuRes || declared || (pixel ? pixel.resolution : "");
  if (!resolution) {
    throw new Error("resolution is required for metadata OpenAI video route");
  }
  if (!SEEDANCE_METADATA_ALLOWED_RESOLUTIONS.includes(resolution)) {
    throw new Error("resolution " + resolution + " is not supported on this metadata OpenAI video route");
  }
  return { resolution, pixel, rawSize };
}

// Metadata-envelope OpenAI video routes require string seconds,
// metadata.resolution, metadata.reference_videos/audios, and non-overlapping
// image fields (either image_url or images). Multipart uploads are rejected.
function buildSeedanceMetadataOpenAIBody(req, upstreamModel, skuResolution, files, model) {
  if ((files || []).length > 0) {
    throw new Error("multipart file uploads are not supported on this metadata OpenAI video route");
  }
  if (typeof req.prompt !== "string" || !req.prompt.trim()) {
    throw new Error("field prompt is required");
  }
  const isHappyWan = isHappyWanPerSecondContext(model, upstreamModel);
  const isMuse20 = isMuse20OpenAIContext(model, upstreamModel);
  const prompt = req.prompt;
  const maxPromptChars = isHappyWan ? 20000 : 10000;
  if (Array.from(prompt).length > maxPromptChars) {
    throw new Error("prompt exceeds " + maxPromptChars + " characters for this route");
  }
  rejectUnsupportedSeedanceFlashOperations(req);
  const seconds = isHappyWan
    ? parseHappyWanSeconds(req, false)
    : isMuse20
      ? parseMuse20Seconds(req, 4, 30, 5)
      : parseSeedanceFlashSeconds(req);
  const { resolution, pixel, rawSize } = resolveSeedanceMetadataResolution(req, skuResolution);

  const rawAspect = trimmed(req.aspect_ratio);
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio) {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const ratio = rawAspect || effectiveSizeRatio;

  const { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames, totalRefs } = extractSeedanceMediaInputs(req, false);
  if (lastFrame) {
    throw new Error("first_last_frame is not supported on this metadata OpenAI video route");
  }
  if (refImages.length > 10 || refVideos.length > 5 || refAudios.length > 5 || totalRefs > 20) {
    throw new Error("reference media exceeds 10 images / 5 videos / 5 audios (total 20)");
  }

  let normalizedRatio = ratio;
  if (normalizedRatio === "adaptive") {
    if (hasFrames) {
      normalizedRatio = "";
    } else {
      throw new Error("aspect_ratio adaptive is not supported on this route; use one of " + SEEDANCE_FLASH_FIXED_RATIOS.join(", "));
    }
  } else if (normalizedRatio && !SEEDANCE_FLASH_FIXED_RATIOS.includes(normalizedRatio)) {
    throw new Error("aspect_ratio " + normalizedRatio + " is not supported on this route; use one of " + SEEDANCE_FLASH_FIXED_RATIOS.join(", "));
  }

  const metadata = { resolution };
  if (refVideos.length) metadata.reference_videos = refVideos;
  if (refAudios.length) metadata.reference_audios = refAudios;
  const body = {
    model: upstreamModel,
    prompt,
    seconds: String(seconds),
    metadata,
  };
  if (normalizedRatio) body.aspect_ratio = normalizedRatio;
  if (firstFrame) {
    body.image_url = firstFrame;
  } else if (refImages.length) {
    body.images = refImages;
  }
  return body;
}

function buildSeedanceFixedResBody(req, upstreamModel, skuResolution) {
  if (!String(req.prompt || "").trim()) throw new Error("field prompt is required");
  rejectUnsupportedSeedanceFlashOperations(req);
  const seconds = parseSeedanceFlashSeconds(req);
  const rawAspect = trimmed(req.aspect_ratio);
  const rawSize = trimmed(req.size);
  const pixel = parsePixelSize(rawSize);
  if (rawSize && isPixelSizeText(rawSize) && !pixel) {
    throw new Error("size " + rawSize + " is not supported on this route");
  }
  assertSeedanceFlashResolutionMatches(req, skuResolution, pixel ? pixel.resolution : "");

  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio) {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const ratio = rawAspect || effectiveSizeRatio;
  const allowedRatios = SEEDANCE_FLASH_FIXED_RATIOS.concat(["adaptive"]);
  if (ratio && !allowedRatios.includes(ratio)) {
    throw new Error("aspect_ratio " + ratio + " is not supported on this route");
  }
  const { firstFrame, fromImageAlias } = resolveSeedanceFirstFrame(req);
  if (
    fromImageAlias &&
    Array.isArray(req.image_with_roles) &&
    req.image_with_roles.some((row) => row && typeof row === "object" && ["first", "first_frame"].includes(trimmed(row.role).toLowerCase()))
  ) {
    throw new Error("at most one first_frame image is allowed");
  }

  const body = requestValues(req, upstreamModel);
  for (const key of [
    "operation",
    "omni_reference_task_type",
    "duration",
    "quality",
    "size",
    "image",
    "output_format",
    "watermark",
    "return_last_frame",
    "nsfw_check",
    "draft",
    "draft_task_id",
    "group",
  ]) {
    delete body[key];
  }
  body.seconds = seconds;
  body.resolution = skuResolution;
  if (fromImageAlias) body.input_reference = firstFrame;
  if (ratio) body.aspect_ratio = ratio;
  else delete body.aspect_ratio;
  return body;
}

function buildHappyWanOpenAIBody(req, upstreamModel, skuResolution, files) {
  const prompt = String(req.prompt || "");
  if (!prompt.trim()) throw new Error("field prompt is required");
  if (Array.from(prompt).length > 20000) {
    throw new Error("prompt exceeds 20000 characters for happywan");
  }
  rejectUnsupportedSeedanceFlashOperations(req);
  if (trimmed(req.operation).toLowerCase() === "end_frame") {
    throw new Error("end_frame is not supported on this HappyWan route");
  }
  const seconds = parseHappyWanSeconds(req, true);
  const { resolution, pixel, rawSize } = resolveHappyWanRequestResolution(req);
  if (resolution && resolution !== skuResolution) {
    throw new Error("resolution " + resolution + " does not match " + skuResolution + " route");
  }

  const rawAspect = trimmed(req.aspect_ratio) || trimmed(req.ratio);
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio && rawAspect !== "adaptive") {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const ratio = rawAspect || effectiveSizeRatio;

  const hasUploadedFiles = (files || []).length > 0;
  const { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames } = extractSeedanceMediaInputs(req, hasUploadedFiles);
  if (refVideos.length > 0) {
    throw new Error("reference videos are not supported on this HappyWan route");
  }
  if (refImages.length > 50 || refAudios.length > 10) {
    throw new Error("reference media exceeds 50 images / 10 audios");
  }

  let normalizedRatio = ratio;
  if (normalizedRatio === "adaptive") {
    if (hasFrames) {
      // Frame-locked gateway contracts send aspect_ratio="adaptive"; omit so upstream follows the frame.
      normalizedRatio = "";
    } else {
      throw new Error("aspect_ratio adaptive is not supported on this HappyWan route; use one of " + HAPPY_WAN_FIXED_RATIOS.join(", "));
    }
  } else if (normalizedRatio && !HAPPY_WAN_FIXED_RATIOS.includes(normalizedRatio)) {
    throw new Error("aspect_ratio " + normalizedRatio + " is not supported on this HappyWan route; use one of " + HAPPY_WAN_FIXED_RATIOS.join(", "));
  }

  const body = requestValues(req, upstreamModel);
  for (const key of [
    "operation",
    "omni_reference_task_type",
    "duration",
    "size",
    "quality",
    "ratio",
    "image_with_roles",
    "image_urls",
    "images",
    "video_urls",
    "audio_urls",
    "reference_image_urls",
    "reference_video_urls",
    "reference_audio_urls",
    "input_reference",
    "image",
    "last_frame",
    "output_format",
    "watermark",
    "return_last_frame",
    "nsfw_check",
    "draft",
    "draft_task_id",
    "generate_audio",
    "audio",
    "group",
  ]) {
    delete body[key];
  }
  body.seconds = seconds;
  body.resolution = skuResolution;
  if (normalizedRatio) body.aspect_ratio = normalizedRatio;
  else delete body.aspect_ratio;
  if (firstFrame) body.input_reference = firstFrame;
  if (lastFrame) body.last_frame = lastFrame;
  if (refImages.length) body.images = refImages;
  if (refAudios.length) body.audio_urls = refAudios;
  return body;
}

function validateWan30OpenAIParams(req, skuResolution, allowedResolutions, hasUploadedFiles) {
  const seconds = parseWan30Seconds(req, true);
  const { resolution: reqResolution, pixel, rawSize } = resolveHappyWanRequestResolution(req);
  if (skuResolution && reqResolution && reqResolution !== skuResolution) {
    throw new Error("resolution " + reqResolution + " does not match " + skuResolution + " route");
  }
  const resolution = skuResolution || reqResolution;
  if (!allowedResolutions.includes(resolution)) {
    throw new Error("Select a Wan 3.0 resolution group or specify resolution as " + allowedResolutions.join(" or "));
  }

  const rawAspect = trimmed(req.aspect_ratio) || trimmed(req.ratio);
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio) {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const aspectRatio = rawAspect || effectiveSizeRatio;
  const allowedRatios = ["16:9", "4:3", "1:1", "3:4", "9:16", "adaptive"];
  if (aspectRatio && !allowedRatios.includes(aspectRatio)) {
    throw new Error("aspect_ratio " + aspectRatio + " is not supported on this route");
  }

  const { firstFrame, lastFrame, refImages, refVideos, refAudios, totalRefs } = extractSeedanceMediaInputs(req, hasUploadedFiles);
  if (lastFrame) {
    throw new Error("first_last_frame is not supported on this Wan 3.0 OpenAI route");
  }
  if (refImages.length > 10 || refVideos.length > 5 || refAudios.length > 5) {
    throw new Error("reference media exceeds 10 images / 5 videos / 5 audios");
  }
  return { seconds, resolution, aspectRatio, firstFrame, refImages, refVideos, refAudios, totalRefs };
}

function buildWanOpenAIBody(req, upstreamModel, skuResolution, files) {
  const hasUploadedFiles = (files || []).length > 0;
  const { seconds, resolution, aspectRatio, firstFrame, refImages, refVideos, refAudios } = validateWan30OpenAIParams(
    req,
    skuResolution,
    ["480p", "720p", "1080p"],
    hasUploadedFiles,
  );
  const body = requestValues(req, upstreamModel);
  for (const key of [
    "operation",
    "omni_reference_task_type",
    "duration",
    "size",
    "quality",
    "ratio",
    "image_with_roles",
    "image_urls",
    "images",
    "video_urls",
    "audio_urls",
    "reference_image_urls",
    "reference_video_urls",
    "reference_audio_urls",
    "input_reference",
    "image",
    "last_frame",
    "output_format",
    "watermark",
    "return_last_frame",
    "nsfw_check",
    "draft",
    "draft_task_id",
    "generate_audio",
    "audio",
    "group",
  ]) {
    delete body[key];
  }
  body.seconds = seconds;
  body.resolution = resolution;
  if (aspectRatio) body.aspect_ratio = aspectRatio;
  else delete body.aspect_ratio;
  if (firstFrame) body.input_reference = firstFrame;
  if (refImages.length) body.images = refImages;
  if (refVideos.length) body.video_urls = refVideos;
  if (refAudios.length) body.audio_urls = refAudios;
  return body;
}

export function buildSubmitRequest(ctx) {
  const req = ctx.requestBody || {};
  if (!String(req.prompt || "").trim()) throw new Error("field prompt is required");
  const action = ctx.action === "remix" ? "remix" : ctx.action;
  const headers = { Authorization: "Bearer " + ctx.apiKey };
  if (action === "remix") {
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos/" + ctx.originTaskId + "/remix", method: "POST", headers, body: requestValues(req, ctx.upstreamModel), action };
  }
  const files = ctx.files || [];
  if (ctx.videoProfile === SEEDANCE_METADATA_VIDEO_PROFILE) {
    const body = buildSeedanceMetadataOpenAIBody(req, ctx.upstreamModel, trimmed(ctx.fixedResolution), files, ctx.model);
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  const caRes = seedanceFlashCAResolution(ctx.upstreamModel);
  if (caRes) {
    const body = buildSeedanceFlashCABody(req, ctx.upstreamModel, caRes, files);
    if (files.length) {
      return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, bodyType: "multipart", parts: buildSeedanceFlashMultipartParts(body, files) };
    }
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  const fixedRes = seedanceFixedResolution(ctx.upstreamModel);
  if (fixedRes) {
    const body = buildSeedanceFixedResBody(req, ctx.upstreamModel, fixedRes);
    if (files.length) {
      return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, bodyType: "multipart", parts: buildSeedanceFlashMultipartParts(body, files) };
    }
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  const happywanRes = happywanOpenAIResolution(ctx.upstreamModel);
  if (happywanRes) {
    const body = buildHappyWanOpenAIBody(req, ctx.upstreamModel, happywanRes, files);
    if (files.length) {
      return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, bodyType: "multipart", parts: buildSeedanceFlashMultipartParts(body, files) };
    }
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  if (isWan30OpenAIContext(ctx.model, ctx.upstreamModel)) {
    const body = buildWanOpenAIBody(req, ctx.upstreamModel, wanFixedResolution(ctx.upstreamModel) || wanFixedResolution(ctx.model), files);
    if (files.length) {
      return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, bodyType: "multipart", parts: buildSeedanceFlashMultipartParts(body, files) };
    }
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  if (isKling45OpenAIContext(ctx.model, ctx.upstreamModel)) {
    const body = buildKling45OpenAIBody(req, ctx.upstreamModel, files);
    if (files.length) {
      return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, bodyType: "multipart", parts: buildSeedanceFlashMultipartParts(body, files) };
    }
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  if (isMuse20OpenAIContext(ctx.model, ctx.upstreamModel)) {
    const body = buildMuse20OpenAIBody(req, ctx.upstreamModel, files);
    headers["Content-Type"] = "application/json";
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body };
  }
  if (!isAsyncImageModel(ctx.upstreamModel || ctx.model || req.model)) {
    validateGenericSeconds(req);
  }
  if ((ctx.files || []).length) {
    const parts = [];
    const values = requestValues(req, ctx.upstreamModel);
    for (const key of Object.keys(values)) {
      if (values[key] !== undefined && values[key] !== null && typeof values[key] !== "object") parts.push({ name: key, value: values[key] });
    }
    if (values.metadata && typeof values.metadata === "object" && !Array.isArray(values.metadata)) {
      parts.push({ name: "metadata", value: JSON.stringify(values.metadata) });
    }
    for (const file of ctx.files) parts.push({ name: file.field, fileRef: file.ref, filename: file.filename });
    return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, bodyType: "multipart", parts };
  }
  headers["Content-Type"] = "application/json";
  return { url: ctx.baseUrl + "/v1/videos", method: "POST", headers, body: requestValues(req, ctx.upstreamModel) };
}

export function parseSubmitResponse(ctx, resp) {
  const body = resp.body || {};
  const taskId = body.id || body.task_id;
  if (!taskId) throw new Error("task_id is empty");
  return { taskId, taskData: body };
}

function isSeedanceEconomyVideo(ctx) {
  return (
    ctx.action === "video_multi_ref" &&
    String(ctx.model || "")
      .toLowerCase()
      .replace(/\./g, "-") === "seedance-2-5"
  );
}

function resolveSeedanceUsageResolution(req, ctx) {
  const skuResolution =
    seedanceFlashCAResolution(ctx.upstreamModel) ||
    seedanceFixedResolution(ctx.upstreamModel) ||
    trimmed(ctx.fixedResolution).toLowerCase();
  const reqResolution = resolveHappyWanRequestResolution(req).resolution;
  if (skuResolution && reqResolution && reqResolution !== skuResolution) {
    throw new Error("resolution " + reqResolution + " does not match " + skuResolution + " route");
  }
  const resolved = skuResolution || reqResolution;
  if (resolved && !SEEDANCE_METADATA_ALLOWED_RESOLUTIONS.includes(resolved)) {
    throw new Error("resolution " + resolved + " is not supported for Seedance billing");
  }
  return resolved;
}

export function extractUsage(ctx) {
  if (ctx.action === "remix") return {};
  const req = ctx.requestBody || {};
  if (isHappyWanTaskContext(ctx.model, ctx.upstreamModel)) {
    const resolution = normalizeHappyWanBillingResolution(happywanFixedResolution(ctx.upstreamModel) || resolveHappyWanRequestResolution(req).resolution);
    if (!resolution) throw new Error("HappyWan resolution is required for billing");
    return { units: 1, resolution };
  }
  if (isHappyWanPerSecondContext(ctx.model, ctx.upstreamModel)) {
    const fixedRes = happywanPerSecondResolution(ctx.upstreamModel) || trimmed(ctx.fixedResolution).toLowerCase();
    const reqRes = resolveHappyWanRequestResolution(req).resolution;
    if (fixedRes && reqRes && fixedRes !== reqRes) {
      throw new Error("resolution " + reqRes + " does not match " + fixedRes + " route");
    }
    const resolution = normalizeHappyWanBillingResolution(fixedRes || reqRes);
    if (!resolution) throw new Error("HappyWan resolution is required for billing");
    return { seconds: parseHappyWanSeconds(req, false), resolution };
  }
  if (isWan30OpenAIContext(ctx.model, ctx.upstreamModel)) {
    const skuResolution = wanFixedResolution(ctx.upstreamModel) || wanFixedResolution(ctx.model);
    const reqResolution = resolveHappyWanRequestResolution(req).resolution;
    if (skuResolution && reqResolution && reqResolution !== skuResolution) {
      throw new Error("resolution " + reqResolution + " does not match " + skuResolution + " route");
    }
    const resolution = normalizeHappyWanBillingResolution(skuResolution || reqResolution);
    if (!resolution) throw new Error("Wan 3.0 resolution is required for billing");
    return { seconds: parseWan30Seconds(req, false), resolution };
  }
  if (isKling45OpenAIContext(ctx.model, ctx.upstreamModel)) {
    const skuResolution = kling45FixedResolution(ctx.upstreamModel) || kling45FixedResolution(ctx.model);
    const reqResolution = resolveHappyWanRequestResolution(req).resolution;
    if (reqResolution && !["480p", "1080p"].includes(reqResolution)) {
      throw new Error("resolution " + reqResolution + " is not supported for Kling 4.5");
    }
    if (skuResolution && reqResolution && reqResolution !== skuResolution) {
      throw new Error("resolution " + reqResolution + " does not match " + skuResolution + " route");
    }
    const resolution = skuResolution || reqResolution;
    if (!resolution) throw new Error("Kling 4.5 resolution is required for billing");
    return { seconds: parseKling45Seconds(req, false), resolution };
  }
  if (isMuse20OpenAIContext(ctx.model, ctx.upstreamModel)) {
    const reqResolution = resolveHappyWanRequestResolution(req).resolution;
    if (reqResolution && reqResolution !== "720p") {
      throw new Error("resolution " + reqResolution + " is not supported for Muse Video 2.0 (only 720p)");
    }
    return { seconds: parseMuse20Seconds(req, 4, 30, 5), resolution: "720p" };
  }
  if (ctx.videoProfile === SEEDANCE_METADATA_VIDEO_PROFILE) {
    const { resolution } = resolveSeedanceMetadataResolution(req, trimmed(ctx.fixedResolution));
    return { seconds: parseSeedanceFlashSeconds(req), resolution };
  }
  if (isSeedanceEconomyVideo(ctx)) {
    // The decoder validates seconds and resolution. The resolution tier does not establish Sora pixel dimensions.
    const resolution = resolveSeedanceUsageResolution(req, ctx);
    return resolution ? { seconds: req.seconds, resolution } : { seconds: req.seconds };
  }
  if (isSeedanceOpenAIUpstream(ctx.upstreamModel) || isSeedanceMultimodalUsageContext(ctx)) {
    const resolution = resolveSeedanceUsageResolution(req, ctx);
    const facts = { seconds: parseSeedanceFlashSeconds(req) };
    if (resolution) facts.resolution = resolution;
    return facts;
  }
  const validated = validateGenericSeconds(req);
  return { seconds: validated === undefined ? 4 : validated, size: req.size || "720x1280" };
}

export function extractUsageOnComplete(task, taskResult, body) {
  const facts = {};
  const payload = body || {};
  const taskUpstream = trimmed(task && (task.upstreamModel || task.upstream_model || (task.properties && task.properties.upstream_model_name)));
  const rawTaskOrigin = trimmed(task && (task.model || task.originModel || (task.properties && task.properties.origin_model_name)));
  const taskOrigin = normalizedSeedanceModelId(rawTaskOrigin);
  const payloadModel = trimmed(payload.model);
  if (isHappyWanTaskContext(rawTaskOrigin, taskUpstream) || isHappyWanTaskContext(payloadModel, "")) {
    // Per-request fixed HappyWan SKUs settle solely on the submit-time unit tier.
    return facts;
  }
  if (isHappyWanPerSecondContext(rawTaskOrigin, taskUpstream) || isHappyWanPerSecondContext(payloadModel, "")) {
    // Some HappyWan upstreams omit seconds in poll responses; keep submit seconds when absent.
    const seconds = Number(payload.seconds || payload.video_duration || payload.actual_duration || 0);
    if (Number.isFinite(seconds) && seconds > 0) facts.seconds = Math.min(seconds, 3600);
    return facts;
  }
  if (isWan30OpenAIContext(rawTaskOrigin, taskUpstream) || isWan30OpenAIContext(payloadModel, "")) {
    // Ignore ambiguous outer `duration` (often wall-clock elapsed time); accept explicit media seconds only.
    const seconds = Number(payload.seconds || payload.video_duration || payload.actual_duration || 0);
    if (Number.isFinite(seconds) && seconds > 0) facts.seconds = Math.min(seconds, 3600);
    return facts;
  }
  if (isKling45OpenAIContext(rawTaskOrigin, taskUpstream) || isKling45OpenAIContext(payloadModel, "")) {
    // Ignore ambiguous outer `duration` (often wall-clock elapsed time); accept explicit media seconds only.
    const seconds = Number(payload.seconds || payload.video_duration || payload.actual_duration || 0);
    if (Number.isFinite(seconds) && seconds > 0) facts.seconds = Math.min(seconds, 3600);
    return facts;
  }
  if (isMuse20OpenAIContext(rawTaskOrigin, taskUpstream) || isMuse20OpenAIContext(payloadModel, "")) {
    // Ignore ambiguous outer `duration` (often wall-clock elapsed time); accept explicit media seconds only, capped at contract max 30s.
    for (const candidate of [payload.seconds, payload.video_duration, payload.actual_duration]) {
      if (candidate === undefined || candidate === null || candidate === "") continue;
      const seconds = Number(candidate);
      if (Number.isFinite(seconds) && seconds > 0) {
        facts.seconds = Math.min(seconds, 30);
        break;
      }
    }
    return facts;
  }
  if (
    isSeedanceOpenAIUpstream(payloadModel) ||
    isSeedanceOpenAIUpstream(taskUpstream) ||
    ["seedance-2-5", "seedance-2-5-flash", "seedance-2-6", "seedance-2-6-flash"].includes(taskOrigin) ||
    ["seedance-2-5", "seedance-2-5-flash", "seedance-2-6", "seedance-2-6-flash"].includes(normalizedSeedanceModelId(payloadModel))
  ) {
    // Ignore ambiguous outer `duration` (often wall-clock elapsed time); accept explicit media seconds only.
    const seconds = Number(payload.seconds || payload.video_duration || payload.actual_duration || 0);
    if (Number.isFinite(seconds) && seconds > 0) facts.seconds = Math.min(seconds, 3600);
    return facts;
  }
  const envelope = unwrapDataEnvelope(payload);
  const hasVideoField = Boolean(firstUrl(envelope.video_url) || firstUrl(payload.video_url));
  const hasImageModelHint =
    isAsyncImageModel(rawTaskOrigin) || isAsyncImageModel(taskOrigin) || isAsyncImageModel(taskUpstream) || isAsyncImageModel(payloadModel);
  const hasVideoModelHint =
    rawTaskOrigin.toLowerCase().includes("video") || taskUpstream.toLowerCase().includes("video") || payloadModel.toLowerCase().includes("video");
  const hasVideoHint = hasVideoField || hasVideoModelHint || (!hasImageModelHint && Boolean(artifactVideoUrl(envelope) || artifactVideoUrl(payload)));
  if (!hasVideoHint && (isImageTaskData(envelope) || hasImageModelHint)) {
    return facts;
  }
  const seconds = Number(payload.seconds || payload.duration || 0);
  if (Number.isFinite(seconds) && seconds > 0) facts.seconds = Math.min(seconds, 3600);
  const size = trimmed(payload.size);
  if (["720x1280", "1280x720", "1792x1024", "1024x1792"].includes(size)) facts.size = size;
  return facts;
}

function isMJV82Model(model) {
  const m = String(model || "")
    .trim()
    .toLowerCase();
  return m === "mj-v8-2" || m === "midjourney-mj-v8.2";
}

function isAsyncImageModel(model) {
  const m = String(model || "")
    .trim()
    .toLowerCase();
  return (
    m.includes("image") ||
    m.includes("seedream") ||
    m.includes("banana") ||
    m.includes("dall-e") ||
    isMJV82Model(m) ||
    [
      "nano-banana-pro",
      "nano-banana-2",
      "nano-banana-2-pro",
      "seedream-5-0-pro",
      "qwen-image-3-0",
      "gpt-image-2.5",
      "gemini-3.1-flash-image",
      "nano-banana-2-lite",
    ].includes(m)
  );
}

// firstUrl digs a media URL out of string / array / object shapes. Upstreams
// disagree on this: APIMart's completed image payload carries the URL as
// result.images[0].url = ["https://…"] (an ARRAY of one), Evolink-style flat
// payloads use result.images = ["https://…"], and some use a bare string.
function firstUrl(value) {
  if (typeof value === "string") return value.trim();
  if (Array.isArray(value)) {
    for (const item of value) {
      const found = firstUrl(item);
      if (found) return found;
    }
    return "";
  }
  if (value && typeof value === "object") {
    for (const key of ["url", "image_url", "video_url"]) {
      const found = firstUrl(value[key]);
      if (found) return found;
    }
  }
  return "";
}

function artifactImageUrl(data, allowResultURL) {
  if (!data) return "";
  const candidates = [data.results, data.result_data, data.result && data.result.images, data.images, data.data && data.data.images, data.data];
  if (allowResultURL) candidates.push(data.result_url);
  for (const candidate of candidates) {
    const url = firstUrl(candidate);
    if (url) return url;
  }
  return "";
}

// unwrapDataEnvelope returns the payload that actually carries status / progress /
// result. APIMart nests them one level down ({"code":200,"data":{…}}) while
// Evolink-style upstreams keep them flat. `data` is unwrapped only when it is an
// OBJECT: the submit response uses an ARRAY there, and unwrapping that would throw
// the envelope away.
function unwrapDataEnvelope(body) {
  if (!body || typeof body !== "object") return {};
  const data = body.data;
  if (data && typeof data === "object" && !Array.isArray(data)) return data;
  return body;
}

function artifactVideoUrl(data) {
  if (!data) return "";
  for (const value of [data.video_url, data.result_url, data.url]) {
    const url = firstUrl(value);
    if (/^https?:\/\/[^\s/?#]+(?:[/?#]|$)/i.test(url)) return url;
  }
  return "";
}

function isImageTaskData(data) {
  if (!data) return false;
  if (data.type === "image" || data.object === "image.generation.task") return true;
  if (firstUrl(data.video_url)) return false;
  if (artifactImageUrl(data) !== "") return true;
  return false;
}

export function buildQueryRequest(ctx) {
  if (isMJV82Model(ctx.model) || isMJV82Model(ctx.upstreamModel)) {
    return { url: ctx.baseUrl + "/v1/image/generations/" + ctx.taskId, method: "GET", headers: { Authorization: "Bearer " + ctx.apiKey } };
  }
  if (!isSeedanceEconomyVideo(ctx) && (isAsyncImageModel(ctx.model) || isAsyncImageModel(ctx.upstreamModel))) {
    return { url: ctx.baseUrl + "/v1/tasks/" + ctx.taskId, method: "GET", headers: { Authorization: "Bearer " + ctx.apiKey } };
  }
  return { url: ctx.baseUrl + "/v1/videos/" + ctx.taskId, method: "GET", headers: { Authorization: "Bearer " + ctx.apiKey } };
}

export function parseTaskResult(ctx, body) {
  const statuses = {
    queued: "QUEUED",
    pending: "QUEUED",
    submitted: "QUEUED",
    processing: "IN_PROGRESS",
    in_progress: "IN_PROGRESS",
    completed: "SUCCESS",
    succeeded: "SUCCESS",
    success: "SUCCESS",
    done: "SUCCESS",
    failed: "FAILURE",
    failure: "FAILURE",
    error: "FAILURE",
    cancelled: "FAILURE",
    expired: "FAILURE",
  };
  const envelope = unwrapDataEnvelope(body);
  const rawStatus = envelope.status !== undefined ? envelope.status : body && body.status;
  const mapped = statuses[String(rawStatus || "").toLowerCase()];
  const result = { status: mapped || "UNKNOWN" };
  if (!mapped) result.reason = "unrecognized status: " + String(rawStatus || "");
  const rawProgress = envelope.progress !== undefined ? envelope.progress : body && body.progress;
  const progress =
    rawProgress !== undefined && rawProgress !== null && String(rawProgress).trim() !== "" ? Number(String(rawProgress).replace("%", "").trim()) : NaN;
  if (Number.isFinite(progress) && progress > 0 && progress < 100) result.progress = progress + "%";
  if (result.status === "FAILURE") {
    const err = (envelope && envelope.error) || (body && body.error);
    const failReason = (envelope && envelope.fail_reason) || (body && body.fail_reason);
    const trimmedFail = typeof failReason === "string" ? failReason.trim() : "";
    result.reason = (err && err.message) || trimmedFail || "task failed";
  }
  if (result.status === "SUCCESS") {
    const isImageCtx = isAsyncImageModel(ctx && ctx.model) || isAsyncImageModel(ctx && ctx.upstreamModel) || isImageTaskData(envelope) || isImageTaskData(body);
    const rawUrl = isImageCtx
      ? artifactImageUrl(envelope, true) || artifactImageUrl(body, true) || artifactVideoUrl(envelope) || artifactVideoUrl(body)
      : artifactVideoUrl(envelope) || artifactVideoUrl(body) || artifactImageUrl(envelope) || artifactImageUrl(body);
    if (rawUrl) {
      result.url = rawUrl;
    }
  }
  return result;
}

function inferImageMimeType(url) {
  const path = String(url || "")
    .split(/[?#]/)[0]
    .toLowerCase();
  if (path.endsWith(".png")) return "image/png";
  if (path.endsWith(".webp")) return "image/webp";
  if (path.endsWith(".jpg") || path.endsWith(".jpeg")) return "image/jpeg";
  return "image/jpeg";
}

function hasImageDataPayload(raw) {
  if (!raw || typeof raw !== "object") return false;
  const envelope = unwrapDataEnvelope(raw);
  if (isImageTaskData(envelope)) return true;
  if (!raw.data && isImageTaskData(raw)) return true;
  const modelHint = envelope.model || raw.model;
  if (!isAsyncImageModel(modelHint) && !isMJV82Model(modelHint)) return false;
  if (firstUrl(envelope.video_url) || firstUrl(raw.video_url)) return false;
  return Boolean(artifactImageUrl(envelope, true) || firstUrl(raw.images) || firstUrl(raw.results) || firstUrl(raw.result_data) || firstUrl(raw.result_url));
}

export function listArtifacts(task) {
  if (task.status !== "SUCCESS") return [];
  const raw = task.data;
  const envelope = unwrapDataEnvelope(raw);
  if (hasImageDataPayload(raw)) {
    const imgUrl = artifactImageUrl(envelope, true) || artifactImageUrl(raw, true);
    return [{ key: "image", type: "image", mimeType: inferImageMimeType(imgUrl) }];
  }
  return [{ key: "video", type: "video" }];
}

function isSameOriginVideoContentUrl(videoUrl, baseUrl) {
  const rawUrl = trimmed(videoUrl);
  const rawBase = trimmed(baseUrl).replace(/\/+$/, "");
  if (!rawUrl || !rawBase) return false;
  const lowerUrl = rawUrl.toLowerCase();
  const lowerBase = rawBase.toLowerCase();
  if (!lowerUrl.startsWith(lowerBase + "/v1/videos/")) return false;
  const pathOnly = lowerUrl.split(/[?#]/)[0];
  return pathOnly.endsWith("/content");
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey === "image") {
    const raw = ctx.data;
    const envelope = unwrapDataEnvelope(raw);
    const imgUrl = artifactImageUrl(envelope, true) || artifactImageUrl(raw, true);
    if (!imgUrl) throw new Error("artifact_not_found");
    return { url: imgUrl, method: ctx.clientRequest.method, credentialless: true };
  }
  if (ctx.artifactKey !== "video") throw new Error("artifact_not_found");
  const videoUrl = artifactVideoUrl(unwrapDataEnvelope(ctx.data)) || artifactVideoUrl(ctx.data);
  if (videoUrl && !(ctx.upstream && ctx.upstream.kind === "new_api") && !isSameOriginVideoContentUrl(videoUrl, ctx.baseUrl)) {
    return { url: videoUrl, method: ctx.clientRequest.method, credentialless: true };
  }
  const baseUrl = trimmed(ctx.baseUrl).replace(/\/+$/, "");
  return {
    url: baseUrl + "/v1/videos/" + encodeURIComponent(ctx.upstreamTaskId) + "/content",
    method: ctx.clientRequest.method,
    headers: { Authorization: "Bearer " + ctx.apiKey },
  };
}

export const protocols = {
  openai_responses: {
    decodeRequest: function (ctx) {
      if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
      const req = ctx.body.value;
      if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("request body must be an object");
      const model = trimmed(req.model);
      if (!model) throw new Error("model is required");
      if (req.input !== undefined && typeof req.input !== "string" && !Array.isArray(req.input)) throw new Error("input must be a string or array");
      if (req.images !== undefined && !Array.isArray(req.images)) throw new Error("images must be an array");
      if (req.metadata !== undefined && (!req.metadata || typeof req.metadata !== "object" || Array.isArray(req.metadata)))
        throw new Error("metadata must be an object");
      const input = responsesInput(req);
      const prompt = input.prompt || trimmed(req.prompt);
      if (!prompt) throw new Error("input is required");
      const images = [];
      for (const image of [req.image, req.input_reference].concat(req.images || [], input.images)) {
        if (trimmed(image) && !images.includes(trimmed(image))) images.push(trimmed(image));
      }
      const requestBody = { model: model, prompt: prompt };
      if (images.length) requestBody.input_reference = images[0];
      if (Object.prototype.hasOwnProperty.call(req, "seconds")) requestBody.seconds = req.seconds;
      else if (Object.prototype.hasOwnProperty.call(req, "duration")) requestBody.seconds = req.duration;
      if (Object.prototype.hasOwnProperty.call(req, "size")) requestBody.size = req.size;
      if (Object.prototype.hasOwnProperty.call(req, "metadata")) requestBody.metadata = req.metadata;
      const validated = validateGenericSeconds(requestBody);
      if (validated !== undefined) requestBody.seconds = validated;
      return { kind: "submit", model: model, action: images.length ? "image_to_video" : "text_to_video", requestBody: requestBody };
    },
    renderEvents: function (ctx, task, previousState) {
      const status = String(task.status || "UNKNOWN").toUpperCase();
      const value = Number(String(task.progress || "").replace("%", ""));
      const progress = Number.isFinite(value) && value >= 0 && value <= 100 ? value : null;
      const state = { status: status, progress: progress };
      if (status === "SUCCESS") {
        const text = responsesVideoText(ctx);
        const events = previousState && previousState.status === status ? [] : [{ type: "output", data: text }];
        return { events: events, state: state, done: true };
      }
      if (status === "FAILURE")
        return { events: [{ type: "error", code: "task_failed", message: task.fail_reason || "task failed" }], state: state, done: true };
      if (previousState && previousState.status === status && previousState.progress === progress) return { events: [], state: state, done: false };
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
            content: [{ type: "output_text", text: responsesVideoText(ctx), annotations: [], logprobs: [] }],
          },
        ],
        metadata: { vendor: "sora" },
      };
    },
  },
};

const legacyRenderers = {
  openai_video: function (task) {
    const statuses = { NOT_START: "queued", SUBMITTED: "queued", QUEUED: "queued", IN_PROGRESS: "in_progress", SUCCESS: "completed", FAILURE: "failed" };
    const output = {
      id: task.task_id,
      object: "video",
      model: (task.properties || {}).origin_model_name || "",
      status: statuses[task.status] || "unknown",
      progress: Number(String(task.progress || "0").replace("%", "")),
      created_at: Number(task.created_at || 0),
    };
    const completedAt = Number(task.finished_at || task.updated_at || 0);
    if (completedAt > 0) output.completed_at = completedAt;
    if (task.status === "FAILURE") {
      output.error = { code: "video_generation_failed", message: "The video generation task failed." };
    }
    return output;
  },
};

// Muse accepts JSON attachments in order. Translate the gateway's media slots
// before submission. The host enforces the published multi-reference count.
function decodeMuseVideo(ctx) {
  if (ctx.body?.kind !== "json" || !ctx.body.value || Array.isArray(ctx.body.value)) {
    throw new Error("Muse video requires a JSON request");
  }
  const request = { ...ctx.body.value, model: ctx.model };
  const duration = Number(request.duration ?? request.seconds ?? 5);
  if (!Number.isInteger(duration) || duration < 1 || duration > 60 || (request.seconds !== undefined && Number(request.seconds) !== duration)) {
    throw new Error("Muse video duration must be an integer from 1 to 60 seconds");
  }
  request.duration = duration;
  delete request.seconds;
  if (request.size === "16:9" || (!request.size && request.aspect_ratio === "16:9")) request.size = "1280x720";
  if (request.size === "9:16" || (!request.size && request.aspect_ratio === "9:16")) request.size = "720x1280";

  const mediaFields = ["images", "image_urls", "image_with_roles", "image", "image_url", "reference_image", "input_reference"];
  const provided = mediaFields.filter((field) => request[field] != null);
  if (provided.length > 1) {
    throw new Error("Supply only one set of Muse video image inputs");
  }
  const field = provided[0];
  let references = [];
  if (field === "image_with_roles") {
    const frames = request[field];
    if (!Array.isArray(frames) || frames.length !== 1 || frames[0]?.role !== "first_frame") {
      throw new Error("Muse video first-frame mode requires one image");
    }
    references = [frames[0].url];
  } else if (field === "images" || field === "image_urls") {
    if (!Array.isArray(request[field])) throw new Error("Muse video references must be an array of images");
    references = request[field];
  } else if (field) {
    references = [request[field]];
  }
  references = references.map((reference) => {
    const url = typeof reference === "string" ? reference : (reference?.url ?? reference?.image_url);
    if (typeof url !== "string" || !url.trim()) throw new Error("Muse video reference images must be non-empty");
    return url.trim();
  });

  if (request.files != null) {
    throw new Error("Muse video does not support document file references");
  }
  const nonImageSlots = [
    { key: "videos", fields: ["videos", "video_urls", "reference_videos"], urlKeys: ["url", "video_url"], label: "video" },
    { key: "audios", fields: ["audios", "audio_urls", "reference_audios"], urlKeys: ["url", "audio_url"], label: "audio" },
  ];
  const slotValues = { videos: [], audios: [] };
  for (const slot of nonImageSlots) {
    const slotProvided = slot.fields.filter((name) => request[name] != null);
    if (slotProvided.length > 1) {
      throw new Error(`Supply only one set of Muse video ${slot.label} inputs`);
    }
    const slotField = slotProvided[0];
    if (slotField) {
      const rawList = request[slotField];
      if (!Array.isArray(rawList)) {
        throw new Error(`Muse video ${slot.label} references must be an array`);
      }
      slotValues[slot.key] = rawList.map((item) => {
        const url = typeof item === "string"
          ? item
          : (item?.[slot.urlKeys[0]] ?? item?.[slot.urlKeys[1]]);
        if (typeof url !== "string" || !url.trim()) {
          throw new Error(`Muse video reference ${slot.label}s must be non-empty`);
        }
        return url.trim();
      });
      for (const name of slotProvided) delete request[name];
    }
  }

  const hasNonImageRefs = slotValues.videos.length > 0 || slotValues.audios.length > 0;
  const totalRefs = references.length + slotValues.videos.length + slotValues.audios.length;

  let operation = request.operation;
  if (operation === undefined) {
    operation = "text_to_video";
    if (hasNonImageRefs || references.length > 1) {
      operation = "video_multi_ref";
    } else if (references.length === 1) {
      operation = "first_frame";
    }
  }
  if (!["text_to_video", "first_frame", "video_multi_ref"].includes(operation)) {
    throw new Error("Muse video generation mode is unsupported");
  }
  if (operation === "first_frame") {
    if (hasNonImageRefs) throw new Error("Muse video first-frame mode only accepts a single image");
    if (references.length !== 1) throw new Error("Muse video first-frame mode requires one image");
  } else if (operation === "text_to_video" && totalRefs !== 0) {
    if (hasNonImageRefs) throw new Error("Muse text-to-video does not accept reference media");
    throw new Error("Muse text-to-video does not accept reference images");
  } else if (operation === "video_multi_ref" && (totalRefs < 1 || totalRefs > 10)) {
    throw new Error("Muse multi-reference mode supports 1 to 10 total references");
  }

  for (const key of provided) delete request[key];
  delete request.operation;
  if (operation === "first_frame") request.image = references[0];
  if (operation === "video_multi_ref") {
    if (references.length > 0) request.images = references;
    if (slotValues.videos.length > 0) request.videos = slotValues.videos;
    if (slotValues.audios.length > 0) request.audios = slotValues.audios;
  }
  return { kind: "submit", model: ctx.model, action: operation, requestBody: request };
}

// The economy route takes a single unroled image in the images array. Keep
// the prepared body on the same wire keys used by the submit and usage hooks.
function decodeSeedanceVideo(ctx) {
  const request = ctx.body?.value;
  if (ctx.body?.kind !== "json" || !request || typeof request !== "object" || Array.isArray(request)) {
    throw new Error("Seedance video requires a JSON object");
  }
  const fields = ["model", "group", "prompt", "operation", "images", "image_urls", "duration", "seconds", "aspect_ratio", "size", "resolution", "stream"];
  if (Object.keys(request).some((field) => !fields.includes(field)) || (request.stream !== undefined && request.stream !== false)) {
    throw new Error("Unsupported field for this Seedance video route");
  }
  if (request.operation !== undefined && request.operation !== "video_multi_ref") {
    throw new Error("This Seedance video route requires single-image reference mode");
  }
  if (typeof request.prompt !== "string" || !request.prompt.trim()) throw new Error("field prompt is required");

  const imageFields = ["images", "image_urls"].filter((field) => request[field] !== undefined);
  const images = request[imageFields[0]];
  if (
    imageFields.length !== 1 ||
    !Array.isArray(images) ||
    images.length !== 1 ||
    typeof images[0] !== "string" ||
    !/^https?:\/\/[^\s/?#]+(?:[/?#][^\s]*)?$/i.test(images[0].trim())
  ) {
    throw new Error("This Seedance video route requires exactly one image URL");
  }
  const durations = [request.duration, request.seconds]
    .filter((value) => value !== undefined)
    .map((value) => (typeof value === "string" && /^\d+$/.test(value) ? Number(value) : value));
  if (!durations.length || durations.some((value) => !Number.isInteger(value) || value < 4 || value > 30 || value !== durations[0])) {
    throw new Error("Seedance video duration and seconds must specify the same integer from 4 to 30");
  }
  const aspectRatio = request.aspect_ratio === undefined ? request.size : request.aspect_ratio;
  if (aspectRatio !== "9:16" || (request.size !== undefined && request.size !== aspectRatio)) {
    throw new Error("This Seedance video route requires a 9:16 aspect ratio");
  }
  if (!["480p", "720p"].includes(request.resolution)) {
    throw new Error("Select a Seedance resolution group or specify resolution as 480p or 720p");
  }
  return {
    kind: "submit",
    model: ctx.model,
    action: "video_multi_ref",
    requestBody: {
      model: ctx.model,
      prompt: request.prompt,
      seconds: durations[0],
      resolution: request.resolution,
      aspect_ratio: aspectRatio,
      images: [images[0].trim()],
    },
  };
}

function decodeSeedanceMultimodalVideo(ctx) {
  const request = ctx.body?.value;
  if (ctx.body?.kind !== "json" || !request || typeof request !== "object" || Array.isArray(request)) {
    throw new Error("Seedance video requires a JSON object");
  }
  if (request.stream !== undefined && request.stream !== false) {
    throw new Error("Unsupported field for this Seedance video route");
  }
  if (typeof request.prompt !== "string" || !request.prompt.trim()) {
    throw new Error("field prompt is required");
  }
  rejectUnsupportedSeedanceFlashOperations(request);
  const seconds = parseSeedanceFlashSeconds(request, true);

  const resText = trimmed(request.resolution).toLowerCase();
  const qualText = trimmed(request.quality).toLowerCase();
  if (resText && qualText && resText !== qualText) {
    throw new Error("resolution and quality must match when both are provided");
  }
  const declared = resText || qualText;
  const rawSize = trimmed(request.size);
  const pixel = parsePixelSize(rawSize);
  if (rawSize && isPixelSizeText(rawSize) && !pixel) {
    throw new Error("size " + rawSize + " is not supported on this route");
  }
  if (declared && pixel && declared !== pixel.resolution) {
    throw new Error("size resolution " + pixel.resolution + " does not match " + declared);
  }
  const resolution = declared || (pixel ? pixel.resolution : "");
  const normalizedModel = normalizedSeedanceModelId(ctx.model);
  const allowedRes = normalizedModel === "seedance-2-6"
    ? ["720p", "1080p", "4k"]
    : normalizedModel === "seedance-2-6-flash"
      ? ["480p", "720p", "1080p"]
      : normalizedModel === "seedance-2-5-flash"
        ? ["480p", "720p"]
        : ["480p", "720p", "1080p"];
  if (!allowedRes.includes(resolution)) {
    throw new Error("Select a Seedance resolution group or specify resolution as " + allowedRes.join(", "));
  }

  const rawAspect = trimmed(request.aspect_ratio);
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio) {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const aspectRatio = rawAspect || effectiveSizeRatio;
  const allowedRatios = SEEDANCE_FLASH_FIXED_RATIOS.concat(["adaptive"]);
  if (aspectRatio && !allowedRatios.includes(aspectRatio)) {
    throw new Error("aspect_ratio " + aspectRatio + " is not supported on this route");
  }

  const { firstFrame, lastFrame, refImages, refVideos, refAudios, totalRefs } = extractSeedanceMediaInputs(request, false);
  const limits = (normalizedModel === "seedance-2-5-flash" || normalizedModel === "seedance-2-6-flash")
    ? { images: 10, videos: 5, audios: 5 }
    : { images: 30, videos: 10, audios: 10 };
  if (refImages.length > limits.images || refVideos.length > limits.videos || refAudios.length > limits.audios) {
    throw new Error("reference media exceeds " + limits.images + " images / " + limits.videos + " videos / " + limits.audios + " audios");
  }

  const inferredOp = firstFrame && lastFrame ? "first_last_frame" : firstFrame ? "first_frame" : totalRefs > 0 ? "video_multi_ref" : "text_to_video";
  let operation = inferredOp;
  if (request.operation !== undefined && request.operation !== null && trimmed(request.operation) !== "") {
    const explicitOp = trimmed(request.operation);
    if (!["text_to_video", "first_frame", "first_last_frame", "video_multi_ref"].includes(explicitOp) || explicitOp !== inferredOp) {
      throw new Error("operation " + explicitOp + " conflicts with the supplied media inputs");
    }
    operation = explicitOp;
  }

  const requestBody = {
    model: ctx.model,
    prompt: request.prompt,
    seconds: seconds,
    resolution: resolution,
  };
  if (aspectRatio) requestBody.aspect_ratio = aspectRatio;
  if (firstFrame) requestBody.input_reference = firstFrame;
  if (lastFrame) requestBody.last_frame = lastFrame;
  if (refImages.length) requestBody.images = refImages;
  if (refVideos.length) requestBody.video_urls = refVideos;
  if (refAudios.length) requestBody.audio_urls = refAudios;
  if (request.generate_audio !== undefined && request.generate_audio !== null) {
    if (typeof request.generate_audio !== "boolean") {
      throw new Error("generate_audio must be a boolean");
    }
    requestBody.generate_audio = request.generate_audio;
  }
  return { kind: "submit", model: ctx.model, action: operation, requestBody };
}

function decodeWanOpenAIVideo(ctx) {
  const request = ctx.body?.value;
  if (ctx.body?.kind !== "json" || !request || typeof request !== "object" || Array.isArray(request)) {
    throw new Error("Wan video requires a JSON object");
  }
  if (request.stream !== undefined && request.stream !== false) {
    throw new Error("Unsupported field for this Wan video route");
  }
  if (typeof request.prompt !== "string" || !request.prompt.trim()) {
    throw new Error("field prompt is required");
  }
  const { seconds, resolution, aspectRatio, firstFrame, refImages, refVideos, refAudios, totalRefs } = validateWan30OpenAIParams(
    request,
    "",
    ["720p", "1080p"],
    false,
  );
  const inferredOp = firstFrame ? "first_frame" : totalRefs > 0 ? "video_multi_ref" : "text_to_video";
  let operation = inferredOp;
  if (request.operation !== undefined && request.operation !== null && trimmed(request.operation) !== "") {
    const explicitOp = trimmed(request.operation);
    if (!["text_to_video", "first_frame", "video_multi_ref"].includes(explicitOp) || explicitOp !== inferredOp) {
      throw new Error("operation " + explicitOp + " conflicts with the supplied media inputs");
    }
    operation = explicitOp;
  }

  const requestBody = {
    model: ctx.model,
    prompt: request.prompt,
    seconds: seconds,
    resolution: resolution,
  };
  if (aspectRatio) requestBody.aspect_ratio = aspectRatio;
  if (firstFrame) requestBody.input_reference = firstFrame;
  if (refImages.length) requestBody.images = refImages;
  if (refVideos.length) requestBody.video_urls = refVideos;
  if (refAudios.length) requestBody.audio_urls = refAudios;
  return { kind: "submit", model: ctx.model, action: operation, requestBody };
}

function decodeHappyWanOpenAIVideo(ctx) {
  const request = ctx.body?.value;
  if (ctx.body?.kind !== "json" || !request || typeof request !== "object" || Array.isArray(request)) {
    throw new Error("HappyWan video requires a JSON object");
  }
  if (request.stream !== undefined && request.stream !== false) {
    throw new Error("Unsupported field for this HappyWan video route");
  }
  if (typeof request.prompt !== "string" || !request.prompt.trim()) {
    throw new Error("field prompt is required");
  }
  if (Array.from(request.prompt).length > 20000) {
    throw new Error("prompt exceeds 20000 characters for happywan");
  }
  rejectUnsupportedSeedanceFlashOperations(request);
  if (trimmed(request.operation).toLowerCase() === "end_frame") {
    throw new Error("end_frame is not supported on this HappyWan route");
  }
  const seconds = parseHappyWanSeconds(request, true);
  const { resolution, pixel, rawSize } = resolveHappyWanRequestResolution(request);
  if (!["480p", "720p", "1080p"].includes(resolution)) {
    throw new Error("Select a HappyWan resolution group or specify resolution as 480P, 720P, or 1080P");
  }

  const rawAspect = trimmed(request.aspect_ratio) || trimmed(request.ratio);
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio && rawAspect !== "adaptive") {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const aspectRatio = rawAspect || effectiveSizeRatio;

  const { firstFrame, lastFrame, refImages, refVideos, refAudios, hasFrames, totalRefs } = extractSeedanceMediaInputs(request, false);
  if (refVideos.length > 0) {
    throw new Error("reference videos are not supported on this HappyWan route");
  }
  if (refImages.length > 50 || refAudios.length > 10) {
    throw new Error("reference media exceeds 50 images / 10 audios");
  }
  if (aspectRatio === "adaptive") {
    if (!hasFrames) {
      throw new Error("aspect_ratio adaptive is not supported on this HappyWan route; use one of " + HAPPY_WAN_FIXED_RATIOS.join(", "));
    }
  } else if (aspectRatio) {
    if (hasFrames) {
      throw new Error("aspect_ratio must be adaptive or omitted for first_frame and first_last_frame on this HappyWan route");
    }
    if (!HAPPY_WAN_FIXED_RATIOS.includes(aspectRatio)) {
      throw new Error("aspect_ratio " + aspectRatio + " is not supported on this HappyWan route; use one of " + HAPPY_WAN_FIXED_RATIOS.join(", "));
    }
  }

  const inferredOp = firstFrame && lastFrame ? "first_last_frame" : firstFrame ? "first_frame" : totalRefs > 0 ? "video_multi_ref" : "text_to_video";
  let operation = inferredOp;
  if (request.operation !== undefined && request.operation !== null && trimmed(request.operation) !== "") {
    const explicitOp = trimmed(request.operation);
    if (!["text_to_video", "first_frame", "first_last_frame", "video_multi_ref"].includes(explicitOp) || explicitOp !== inferredOp) {
      throw new Error("operation " + explicitOp + " conflicts with the supplied media inputs");
    }
    operation = explicitOp;
  }

  const requestBody = {
    model: ctx.model,
    prompt: request.prompt,
    seconds: seconds,
    resolution: resolution,
  };
  if (aspectRatio) requestBody.aspect_ratio = aspectRatio;
  if (firstFrame) requestBody.input_reference = firstFrame;
  if (lastFrame) requestBody.last_frame = lastFrame;
  if (refImages.length) requestBody.images = refImages;
  if (refAudios.length) requestBody.audio_urls = refAudios;
  return { kind: "submit", model: ctx.model, action: operation, requestBody };
}

function decodeKling45OpenAIVideo(ctx) {
  const request = ctx.body?.value;
  if (ctx.body?.kind !== "json" || !request || typeof request !== "object" || Array.isArray(request)) {
    throw new Error("Kling 4.5 video requires a JSON object");
  }
  const { seconds, resolution, aspectRatio, firstFrame, lastFrame, operation } = validateKling45OpenAIParams(
    request,
    "",
    true,
    true,
    false,
  );
  const requestBody = {
    model: ctx.model,
    prompt: request.prompt,
    seconds: seconds,
    resolution: resolution,
  };
  if (aspectRatio) requestBody.aspect_ratio = aspectRatio;
  if (firstFrame) requestBody.input_reference = firstFrame;
  if (lastFrame) requestBody.last_frame = lastFrame;
  return { kind: "submit", model: ctx.model, action: operation, requestBody };
}

function decodeMuse20OpenAIVideo(ctx) {
  const request = ctx.body?.value;
  if (ctx.body?.kind !== "json" || !request || typeof request !== "object" || Array.isArray(request)) {
    throw new Error("Muse Video 2.0 requires a JSON object");
  }
  if (request.stream !== undefined && request.stream !== false) {
    throw new Error("Unsupported field stream for this Muse Video 2.0 route");
  }
  if (typeof request.prompt !== "string" || !request.prompt.trim()) {
    throw new Error("field prompt is required");
  }
  if (request.files != null) {
    throw new Error("Muse Video 2.0 does not support document file references");
  }
  if (request.output_format !== undefined && request.output_format !== null && trimmed(request.output_format) !== "") {
    if (trimmed(request.output_format).toLowerCase() !== "mp4") {
      throw new Error("output_format only supports mp4 for Muse Video 2.0");
    }
  }
  const seconds = parseMuse20Seconds(request, 4, 30, 5);
  const { resolution: reqResolution, pixel, rawSize } = resolveHappyWanRequestResolution(request);
  if (reqResolution && reqResolution !== "720p") {
    throw new Error("resolution " + reqResolution + " is not supported for Muse Video 2.0 (only 720p)");
  }
  const explicitAspect = trimmed(request.aspect_ratio);
  const explicitRatio = trimmed(request.ratio);
  if (explicitAspect && explicitRatio && explicitAspect !== explicitRatio) {
    throw new Error("aspect_ratio and ratio must match when both are provided");
  }
  const rawAspect = explicitAspect || explicitRatio;
  const effectiveSizeRatio = pixel ? pixel.ratio : rawSize;
  if (rawAspect && effectiveSizeRatio && rawAspect !== effectiveSizeRatio && rawAspect !== "adaptive") {
    throw new Error("aspect_ratio and size must match when both are provided");
  }
  const aspectRatio = rawAspect || effectiveSizeRatio;
  const allowedRatios = ["1:1", "16:9", "9:16", "4:3", "3:4", "2:3", "3:2", "21:9", "adaptive"];
  if (aspectRatio && !allowedRatios.includes(aspectRatio)) {
    throw new Error("aspect_ratio " + aspectRatio + " is not supported for Muse Video 2.0");
  }
  const { firstFrame, lastFrame, refImages, refVideos, refAudios, totalRefs } = extractMuse20MediaInputs(request);
  if (refImages.length > 20 || refVideos.length > 5 || refAudios.length > 5) {
    throw new Error("reference media exceeds Muse Video 2.0 limits");
  }
  const inferredOp = firstFrame && lastFrame ? "first_last_frame" : firstFrame ? "first_frame" : totalRefs > 0 ? "video_multi_ref" : "text_to_video";
  let operation = inferredOp;
  if (request.operation !== undefined && request.operation !== null && trimmed(request.operation) !== "") {
    const explicitOp = trimmed(request.operation);
    if (!["text_to_video", "first_frame", "first_last_frame", "video_multi_ref"].includes(explicitOp) || explicitOp !== inferredOp) {
      throw new Error("operation " + explicitOp + " conflicts with the supplied Muse Video 2.0 media inputs");
    }
    operation = explicitOp;
  }
  const requestBody = {
    model: ctx.model,
    prompt: request.prompt,
    seconds,
    resolution: "720p",
  };
  if (aspectRatio) requestBody.aspect_ratio = aspectRatio;
  if (firstFrame) requestBody.input_reference = firstFrame;
  if (lastFrame) requestBody.last_frame = lastFrame;
  if (refImages.length) requestBody.images = refImages;
  if (refVideos.length) requestBody.video_urls = refVideos;
  if (refAudios.length) requestBody.audio_urls = refAudios;
  const hasGenAudio = request.generate_audio !== undefined && request.generate_audio !== null;
  if (hasGenAudio && typeof request.generate_audio !== "boolean") {
    throw new Error("generate_audio must be a boolean");
  }
  const hasAudio = request.audio !== undefined && request.audio !== null;
  if (hasAudio && typeof request.audio !== "boolean") {
    throw new Error("audio must be a boolean");
  }
  if (hasGenAudio && hasAudio && request.generate_audio !== request.audio) {
    throw new Error("generate_audio and audio must agree for Muse Video 2.0");
  }
  if (hasGenAudio || hasAudio) {
    requestBody.generate_audio = hasGenAudio ? request.generate_audio : request.audio;
  }
  return { kind: "submit", model: ctx.model, action: operation, requestBody };
}

protocols.openai_video = {
  decodeRequest: function (ctx) {
    if (ctx.upstreamModel === SEEDANCE_VIDEO_DECODER) return decodeSeedanceVideo(ctx);
    if (ctx.upstreamModel === SEEDANCE_MULTIMODAL_DECODER) return decodeSeedanceMultimodalVideo(ctx);
    if (ctx.upstreamModel === WAN_OPENAI_DECODER) return decodeWanOpenAIVideo(ctx);
    if (ctx.upstreamModel === HAPPY_WAN_OPENAI_DECODER) return decodeHappyWanOpenAIVideo(ctx);
    if (ctx.upstreamModel === KLING45_OPENAI_DECODER) return decodeKling45OpenAIVideo(ctx);
    if (ctx.upstreamModel === MUSE20_OPENAI_DECODER) return decodeMuse20OpenAIVideo(ctx);
    if (ctx.model === MUSE_VIDEO_MODEL || ctx.upstreamModel === MUSE_VIDEO_MODEL) return decodeMuseVideo(ctx);
    if (!ctx.body || (ctx.body.kind !== "json" && ctx.body.kind !== "multipart")) throw new Error("JSON or multipart body required");
    if (ctx.body.kind === "json") {
      if (!ctx.body.value || Array.isArray(ctx.body.value)) throw new Error("JSON object required");
      const req = ctx.body.value;
      validateGenericSeconds(req);
      return {
        kind: "submit",
        model: ctx.model,
        action: req.input_reference || req.image ? "image_to_video" : "text_to_video",
        requestBody: Object.assign({}, req, { model: ctx.model }),
      };
    }
    const first = function (name) {
      const values = (ctx.body.fields || {})[name] || [];
      if (values.length > 1) throw new Error(name + " must be provided once");
      return values[0];
    };
    const req = {};
    const fields = ctx.body.fields || {};
    for (const name of Object.keys(fields)) {
      req[name] = first(name);
    }
    let hasInputReferenceFile = false;
    for (const file of ctx.body.files || []) {
      if (file.field !== "input_reference") throw new Error("unexpected file field: " + file.field);
      if (hasInputReferenceFile) throw new Error("input_reference must be provided once");
      hasInputReferenceFile = true;
    }
    if (req.metadata !== undefined) {
      let parsed;
      try {
        parsed = JSON.parse(req.metadata);
      } catch (e) {
        throw new Error("metadata must be a JSON object string");
      }
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("metadata must be a JSON object string");
      req.metadata = parsed;
    }
    const validated = validateGenericSeconds(req);
    if (validated !== undefined) req.seconds = validated;
    return {
      kind: "submit",
      model: ctx.model,
      action: hasInputReferenceFile || req.input_reference || req.image ? "image_to_video" : "text_to_video",
      requestBody: Object.assign({}, req, { model: ctx.model }),
    };
  },
  render: function (ctx, task) {
    if (task.data && typeof task.data === "object" && !Array.isArray(task.data)) return task.data;
    return legacyRenderers.openai_video(task);
  },
};
