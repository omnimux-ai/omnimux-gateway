// OmniMux X Tweet Writer Task Plugin (Task Plugin API v1, channel type 65).
// Orchestrates single or batch (1..20) tweet remake and reply generation
// through a configured sidecar upstream. Generative AI only: third-party URL
// scraping fields are strictly rejected.
const MODELS = ["x-tweet-writer"];
const MAX_ITEMS = 20;
const MAX_SOURCE_CHARS = 4000;
const MAX_SPARK_CHARS = 500;
const MAX_CANDIDATES = 6;
const MAX_IDEMPOTENCY_KEY_LEN = 128;
const CONTROL_CHAR_RE = /[\x00-\x1f\x7f]/;
const FORBIDDEN_SCRAPE_FIELDS = ["source_url", "post_url", "quote_url", "tweet_url", "url", "urls"];
const TOP_LEVEL_FIELDS = ["model", "idempotency_key", "defaults", "items"];
const DEFAULTS_FIELDS = ["lang", "candidate_count", "enable_rank"];
const ITEM_FIELDS = ["item_id", "mode", "source_text", "spark", "lang", "candidate_count", "enable_rank"];

export const meta = {
  apiVersion: 1,
  key: "x-tweet-writer",
  name: "X Tweet Writer",
  icon: "text:XW",
  description: {
    en: "Batch X post remake and reply orchestration",
    zh: "X 推文复刻与评论批量编排",
  },
  version: "1.0.0",
  author: { name: "OmniMux" },
  models: MODELS,
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  usageSchema: {
    item_count: {
      type: "number",
      unit: "count",
      unitLabel: { en: "item", zh: "条", "zh-TW": "條" },
      description: { en: "Tweet writing item unit price", zh: "推文写作条目单价" },
    },
    rank_enabled: {
      type: "boolean",
      description: { en: "Whether follower-conversion ranking is enabled", zh: "是否启用吸粉排序" },
    },
  },
  usageExamples: [{ label: "Single item with ranking", facts: { item_count: 1, rank_enabled: true } }],
  routes: [
    { method: "POST", path: "/x-tweet-writer/v1/jobs", type: "submit", decode: "createJob", render: "jobCreated" },
    { method: "GET", path: "/x-tweet-writer/v1/jobs/:task_id", type: "query", render: "jobStatus" },
  ],
  protocols: [{ name: "openai_responses", supports: ["stream", "sync", "background"] }],
};

function isObject(value) {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function trimmed(value) {
  return typeof value === "string" ? value.trim() : "";
}

function assertAllowedFields(obj, allowed, scope) {
  for (const key of Object.keys(obj)) {
    const normalized = String(key).trim().toLowerCase();
    if (FORBIDDEN_SCRAPE_FIELDS.includes(normalized)) {
      throw new Error("Third-party URL scraping is prohibited; pass source_text directly instead of " + key);
    }
    if (!allowed.includes(key)) {
      throw new Error(scope + " does not accept unknown field " + key);
    }
  }
}

function validateLang(value, scope) {
  if (value !== "zh" && value !== "en") {
    throw new Error(scope + " must be 'zh' or 'en'");
  }
  return value;
}

function validateCandidateCount(value, scope) {
  if (typeof value !== "number" || !Number.isInteger(value) || value < 1 || value > MAX_CANDIDATES) {
    throw new Error(scope + " must be an integer between 1 and " + MAX_CANDIDATES);
  }
  return value;
}

function validateAndNormalize(rawBody) {
  if (!isObject(rawBody)) throw new Error("Request body must be a JSON object");
  assertAllowedFields(rawBody, TOP_LEVEL_FIELDS, "request");

  let idempotencyKey;
  if (rawBody.idempotency_key !== undefined && rawBody.idempotency_key !== null) {
    if (typeof rawBody.idempotency_key !== "string") {
      throw new Error("idempotency_key must be a string");
    }
    const key = rawBody.idempotency_key.trim();
    if (!key || key.length > MAX_IDEMPOTENCY_KEY_LEN || CONTROL_CHAR_RE.test(key)) {
      throw new Error("idempotency_key must be a non-empty string up to " + MAX_IDEMPOTENCY_KEY_LEN + " characters");
    }
    idempotencyKey = key;
  }

  const defaults = { lang: "zh", candidate_count: 3, enable_rank: true };
  if (rawBody.defaults !== undefined && rawBody.defaults !== null) {
    if (!isObject(rawBody.defaults)) throw new Error("defaults must be an object");
    assertAllowedFields(rawBody.defaults, DEFAULTS_FIELDS, "defaults");
    if (rawBody.defaults.lang !== undefined && rawBody.defaults.lang !== null) {
      defaults.lang = validateLang(rawBody.defaults.lang, "defaults.lang");
    }
    if (rawBody.defaults.candidate_count !== undefined && rawBody.defaults.candidate_count !== null) {
      defaults.candidate_count = validateCandidateCount(rawBody.defaults.candidate_count, "defaults.candidate_count");
    }
    if (rawBody.defaults.enable_rank !== undefined && rawBody.defaults.enable_rank !== null) {
      if (typeof rawBody.defaults.enable_rank !== "boolean") throw new Error("defaults.enable_rank must be a boolean");
      defaults.enable_rank = rawBody.defaults.enable_rank;
    }
  }

  if (!Array.isArray(rawBody.items) || rawBody.items.length < 1 || rawBody.items.length > MAX_ITEMS) {
    throw new Error("items must be an array with 1 to " + MAX_ITEMS + " entries");
  }

  const seenIds = {};
  const normalizedItems = [];
  for (let i = 0; i < rawBody.items.length; i++) {
    const rawItem = rawBody.items[i];
    const scope = "items[" + i + "]";
    if (!isObject(rawItem)) throw new Error(scope + " must be an object");
    assertAllowedFields(rawItem, ITEM_FIELDS, scope);

    if (typeof rawItem.item_id !== "string") throw new Error(scope + ".item_id is required");
    const itemId = rawItem.item_id.trim();
    if (!itemId || itemId.length > 128 || CONTROL_CHAR_RE.test(itemId)) {
      throw new Error(scope + ".item_id must be a non-empty string without control characters");
    }
    if (Object.prototype.hasOwnProperty.call(seenIds, itemId)) {
      throw new Error("duplicate item_id: " + itemId);
    }
    seenIds[itemId] = true;

    if (rawItem.mode !== "remake" && rawItem.mode !== "reply") {
      throw new Error(scope + ".mode must be 'remake' or 'reply'");
    }
    if (typeof rawItem.source_text !== "string") throw new Error(scope + ".source_text is required");
    const sourceText = rawItem.source_text.trim();
    if (!sourceText || sourceText.length > MAX_SOURCE_CHARS) {
      throw new Error(scope + ".source_text must be non-empty and at most " + MAX_SOURCE_CHARS + " characters");
    }

    const item = {
      item_id: itemId,
      mode: rawItem.mode,
      source_text: sourceText,
    };
    if (rawItem.spark !== undefined && rawItem.spark !== null) {
      if (typeof rawItem.spark !== "string") throw new Error(scope + ".spark must be a string");
      const spark = rawItem.spark.trim();
      if (spark.length > MAX_SPARK_CHARS) {
        throw new Error(scope + ".spark must be at most " + MAX_SPARK_CHARS + " characters");
      }
      if (spark) item.spark = spark;
    }
    if (rawItem.lang !== undefined && rawItem.lang !== null) {
      item.lang = validateLang(rawItem.lang, scope + ".lang");
    }
    if (rawItem.candidate_count !== undefined && rawItem.candidate_count !== null) {
      item.candidate_count = validateCandidateCount(rawItem.candidate_count, scope + ".candidate_count");
    }
    if (rawItem.enable_rank !== undefined && rawItem.enable_rank !== null) {
      if (typeof rawItem.enable_rank !== "boolean") throw new Error(scope + ".enable_rank must be a boolean");
      item.enable_rank = rawItem.enable_rank;
    }
    normalizedItems.push(item);
  }

  const normalized = {
    defaults: defaults,
    items: normalizedItems,
  };
  if (idempotencyKey) {
    normalized.idempotency_key = idempotencyKey;
  }
  return normalized;
}

function hasRankEnabled(normalized) {
  return normalized.items.some(function (item) {
    return item.enable_rank !== undefined ? Boolean(item.enable_rank) : Boolean(normalized.defaults.enable_rank);
  });
}

function endpointRoot(ctx) {
  const baseUrl = String(ctx.baseUrl || "").replace(/\/+$/, "");
  const prefix = ctx.upstream && ctx.upstream.kind === "new_api" ? "/x-tweet-writer" : "";
  return baseUrl + prefix;
}

export function buildSubmitRequest(ctx) {
  const normalized = validateAndNormalize(ctx.requestBody);
  const body = {
    defaults: normalized.defaults,
    items: normalized.items,
  };
  const normalizedId = trimmed(ctx.publicTaskId);
  if (normalizedId) {
    // Scope upstream idempotency per gateway publicTaskId to avoid cross-tenant collisions.
    body.idempotency_key = normalizedId;
  } else if (normalized.idempotency_key) {
    body.idempotency_key = normalized.idempotency_key;
  }
  return {
    url: endpointRoot(ctx) + "/v1/jobs",
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Accept: "application/json",
      Authorization: "Bearer " + String(ctx.apiKey || ""),
    },
    body: body,
  };
}

export function parseSubmitResponse(ctx, resp) {
  const body = resp && resp.body;
  if (!isObject(body) || !trimmed(body.task_id)) {
    throw new Error("x-tweet-writer upstream returned empty task_id");
  }
  return {
    taskId: trimmed(body.task_id),
    taskData: body,
  };
}

export function buildQueryRequest(ctx) {
  return {
    url: endpointRoot(ctx) + "/v1/jobs/" + encodeURIComponent(String(ctx.taskId || "")),
    method: "GET",
    headers: {
      Accept: "application/json",
      Authorization: "Bearer " + String(ctx.apiKey || ""),
    },
  };
}

export function parseTaskResult(ctx, body) {
  if (!isObject(body)) return { status: "UNKNOWN" };
  const upstreamId = trimmed(body.task_id) || String(ctx.taskId || "");
  const rawStatus = trimmed(body.status).toLowerCase();
  if (rawStatus === "queued") {
    return { taskId: upstreamId, status: "QUEUED", progress: "10%", data: body };
  }
  if (rawStatus === "running") {
    return { taskId: upstreamId, status: "IN_PROGRESS", progress: "50%", data: body };
  }
  if (rawStatus === "succeeded") {
    return { taskId: upstreamId, status: "SUCCESS", progress: "100%", data: body };
  }
  if (rawStatus === "partial_failed") {
    const usage = isObject(body.usage) ? body.usage : {};
    const succeededCount = usage.item_count;
    if (typeof succeededCount === "number" && Number.isInteger(succeededCount) && succeededCount > 0 && succeededCount <= MAX_ITEMS) {
      return { taskId: upstreamId, status: "SUCCESS", progress: "100%", data: body };
    }
    return {
      taskId: upstreamId,
      status: "FAILURE",
      progress: "100%",
      reason: trimmed(body.error) || "All batch items failed",
      data: body,
    };
  }
  if (rawStatus === "failed") {
    return {
      taskId: upstreamId,
      status: "FAILURE",
      progress: "100%",
      reason: trimmed(body.error) || "Task failed",
      data: body,
    };
  }
  return { status: "UNKNOWN" };
}

export function extractUsage(ctx) {
  const normalized = validateAndNormalize(ctx.requestBody);
  if (ctx.usagePurpose === "billing_ratios") return null;
  return {
    item_count: normalized.items.length,
    rank_enabled: hasRankEnabled(normalized),
  };
}

export function extractUsageOnComplete(ctx, result, body) {
  const usage = isObject(body) && isObject(body.usage) ? body.usage : null;
  if (!usage || typeof usage.item_count !== "number" || !Number.isInteger(usage.item_count) || usage.item_count < 0 || usage.item_count > MAX_ITEMS) {
    throw new Error("x-tweet-writer completion usage.item_count is missing or out of bounds");
  }
  return {
    item_count: usage.item_count,
    rank_enabled: Boolean(usage.rank_enabled),
  };
}

function responsesInputText(req) {
  const texts = [];
  const input = req.input;
  if (typeof input === "string") {
    texts.push(input);
  } else if (Array.isArray(input)) {
    for (const item of input) {
      if (typeof item === "string") {
        texts.push(item);
        continue;
      }
      if (!isObject(item)) continue;
      const content = item.content === undefined ? [item] : Array.isArray(item.content) ? item.content : [item.content];
      for (const part of content) {
        if (typeof part === "string") {
          texts.push(part);
          continue;
        }
        if (!isObject(part)) continue;
        if ((part.type === "input_text" || part.type === "text") && typeof part.text === "string") {
          texts.push(part.text);
        }
      }
    }
  }
  return texts
    .filter(function (value) {
      return trimmed(value);
    })
    .join("\n");
}

function detectLanguage(text) {
  return /[\u4e00-\u9fff]/.test(text) ? "zh" : "en";
}

function formatResponsesOutput(task) {
  const data = isObject(task.data) ? task.data : {};
  const results = Array.isArray(data.results) ? data.results : [];
  if (results.length === 0) {
    return "Task completed with no items.";
  }
  return results
    .map(function (item) {
      if (!isObject(item)) return "";
      const head = "[" + String(item.item_id || "item") + " | " + String(item.mode || "") + " | " + String(item.status || "") + "]";
      if (item.status === "succeeded" && trimmed(item.winner)) {
        return head + "\n" + trimmed(item.winner);
      }
      return head + "\nError: " + (trimmed(item.error) || "failed");
    })
    .filter(Boolean)
    .join("\n\n");
}

export const protocols = {
  openai_responses: {
    decodeRequest: function (ctx) {
      if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
      const req = ctx.body.value;
      if (!isObject(req)) throw new Error("Request body must be a JSON object");
      for (const key of Object.keys(req)) {
        if (FORBIDDEN_SCRAPE_FIELDS.includes(String(key).trim().toLowerCase())) {
          throw new Error("Third-party URL scraping is prohibited; pass source_text directly instead of " + key);
        }
      }
      if (req.metadata !== undefined && req.metadata !== null && !isObject(req.metadata)) {
        throw new Error("metadata must be an object");
      }

      const metaObj = isObject(req.metadata) ? req.metadata : {};
      let candidatePayload;
      if (Array.isArray(metaObj.items)) {
        candidatePayload = metaObj;
      } else {
        assertAllowedFields(metaObj, ["mode", "lang", "spark", "candidate_count", "enable_rank", "idempotency_key", "defaults"], "metadata");
        const inputText = responsesInputText(req);
        if (!inputText) throw new Error("input is required");
        const lang = metaObj.lang || (isObject(metaObj.defaults) && metaObj.defaults.lang) || detectLanguage(inputText);
        const mode = metaObj.mode || "remake";
        const item = {
          item_id: "item_1",
          mode: mode,
          lang: lang,
          source_text: inputText,
        };
        if (metaObj.spark !== undefined) item.spark = metaObj.spark;
        if (metaObj.candidate_count !== undefined) item.candidate_count = metaObj.candidate_count;
        if (metaObj.enable_rank !== undefined) item.enable_rank = metaObj.enable_rank;
        if (metaObj.defaults !== undefined && metaObj.defaults !== null && !isObject(metaObj.defaults)) {
          throw new Error("metadata.defaults must be an object");
        }
        candidatePayload = {
          defaults: isObject(metaObj.defaults) ? metaObj.defaults : { lang: lang, candidate_count: 3, enable_rank: true },
          items: [item],
        };
        if (metaObj.idempotency_key !== undefined) candidatePayload.idempotency_key = metaObj.idempotency_key;
      }

      const normalized = validateAndNormalize(candidatePayload);
      return {
        kind: "submit",
        model: ctx.model,
        action: "orchestrate",
        requestBody: normalized,
      };
    },
    renderEvents: function (ctx, task, previousState) {
      const status = String(task.status || "UNKNOWN").toUpperCase();
      const value = Number(String(task.progress || "").replace("%", ""));
      const progress = Number.isFinite(value) && value >= 0 && value <= 100 ? value : null;
      const state = { status: status, progress: progress };
      if (status === "SUCCESS") {
        const text = formatResponsesOutput(task);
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
    renderFinal: function (ctx, task) {
      const data = isObject(task.data) ? task.data : {};
      return {
        output: [
          {
            type: "message",
            status: "completed",
            role: "assistant",
            content: [{ type: "output_text", text: formatResponsesOutput(task), annotations: [], logprobs: [] }],
          },
        ],
        metadata: {
          status: data.status || "succeeded",
        },
      };
    },
  },
};

function hostStatusFallback(status) {
  const upper = String(status || "").toUpperCase();
  if (upper === "QUEUED" || upper === "SUBMITTED" || upper === "NOT_START" || upper === "WAITING") return "queued";
  if (upper === "IN_PROGRESS" || upper === "CLAIMED" || upper === "DISPATCHING") return "running";
  if (upper === "SUCCESS") return "succeeded";
  if (upper === "FAILURE") return "failed";
  return "queued";
}

export const native = {
  createJob: function (ctx) {
    if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
    const raw = ctx.body.value;
    const normalized = validateAndNormalize(raw);
    const model = isObject(raw) && typeof raw.model === "string" && raw.model.trim() ? raw.model.trim() : "x-tweet-writer";
    const intent = {
      kind: "submit",
      model: model,
      action: "orchestrate",
      requestBody: normalized,
    };
    if (normalized.idempotency_key) {
      intent.idempotencyKey = normalized.idempotency_key;
    }
    return intent;
  },
  jobCreated: function (ctx, task) {
    const data = isObject(task.data) ? task.data : {};
    return {
      task_id: String(task.task_id || ""),
      status: trimmed(data.status) || hostStatusFallback(task.status),
      created_at: task.created_at || 0,
      usage: isObject(data.usage) ? data.usage : { item_count: 0, failed_count: 0, rank_enabled: true },
    };
  },
  jobStatus: function (ctx, task) {
    const data = isObject(task.data) ? Object.assign({}, task.data) : {};
    data.task_id = String(task.task_id || "");
    if (!trimmed(data.status) || (String(task.status || "").toUpperCase() === "FAILURE" && data.status !== "failed" && data.status !== "partial_failed")) {
      data.status = hostStatusFallback(task.status);
    }
    if (String(task.status || "").toUpperCase() === "FAILURE" && !trimmed(data.error) && trimmed(task.fail_reason)) {
      data.error = task.fail_reason;
    }
    if (data.created_at === undefined) data.created_at = task.created_at || 0;
    if (data.updated_at === undefined) data.updated_at = task.updated_at || 0;
    return data;
  },
  error: function (ctx, error) {
    return {
      error: {
        code: error.code,
        message: error.message,
      },
    };
  },
};
