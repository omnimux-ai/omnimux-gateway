/**
 * omnimux run <model> — invoke any OmniMux `/v1/*` model endpoint
 * (data APIs, media generation, audio TTS/ASR, chat) using secret-safe in-memory
 * key resolution, optional async `--wait` polling, and file output (`-o`).
 */

const fs = require("fs");
const path = require("path");
const { UsageError } = require("../lib/errors");
const { relayRequest } = require("../lib/relay");
const { sanitizeDeep } = require("../lib/output");

function takeValue(args, idx, flagName) {
  if (idx + 1 >= args.length || String(args[idx + 1]).startsWith("--")) {
    throw new UsageError(`${flagName} requires a value`, { param: flagName });
  }
  return args[idx + 1];
}

function parseRunFlags(args, globalFlags = {}) {
  const opts = {
    model: globalFlags.model ? String(globalFlags.model).trim() : "",
    inputJson: undefined,
    inputFile: undefined,
    prompt: undefined,
    endpoint: undefined,
    tokenId: undefined,
    wait: false,
    waitSec: 120,
    output: undefined,
    dryRun: Boolean(globalFlags.dryRun),
  };

  for (let i = 0; i < args.length; i++) {
    const a = String(args[i]);
    if (a === "--model" || a === "-m") {
      opts.model = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--model=")) {
      opts.model = a.slice("--model=".length).trim();
    } else if (a === "--input" || a === "-i") {
      opts.inputJson = takeValue(args, i, a);
      i++;
    } else if (a.startsWith("--input=")) {
      opts.inputJson = a.slice("--input=".length);
    } else if (a === "--input-file" || a === "-f") {
      opts.inputFile = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--input-file=")) {
      opts.inputFile = a.slice("--input-file=".length).trim();
    } else if (a === "--prompt") {
      opts.prompt = String(takeValue(args, i, a));
      i++;
    } else if (a.startsWith("--prompt=")) {
      opts.prompt = a.slice("--prompt=".length);
    } else if (a === "--endpoint") {
      opts.endpoint = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--endpoint=")) {
      opts.endpoint = a.slice("--endpoint=".length).trim();
    } else if (a === "--token-id") {
      opts.tokenId = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--token-id=")) {
      opts.tokenId = a.slice("--token-id=".length).trim();
    } else if (a === "--output" || a === "-o") {
      opts.output = String(takeValue(args, i, a)).trim();
      i++;
    } else if (a.startsWith("--output=")) {
      opts.output = a.slice("--output=".length).trim();
    } else if (a === "--wait" || a === "-w") {
      opts.wait = true;
      const next = i + 1 < args.length ? String(args[i + 1]) : "";
      const hasRemainingPositional = i + 2 < args.length && !String(args[i + 2]).startsWith("-");
      if (/^[1-9]\d{0,2}$/.test(next) && Number(next) <= 600 && (opts.model || hasRemainingPositional)) {
        opts.waitSec = Number(args[++i]);
      }
    } else if (a.startsWith("--wait=")) {
      opts.wait = true;
      opts.waitSec = Number(a.slice("--wait=".length));
    } else if (a === "--dry-run") {
      opts.dryRun = true;
    } else if (a.startsWith("-")) {
      throw new UsageError(`unknown flag for run: ${a}`, { param: a });
    } else if (!opts.model) {
      opts.model = a.trim();
    } else {
      throw new UsageError(`unexpected argument: ${a}`, { param: "arg" });
    }
  }

  if (!opts.model) {
    throw new UsageError("usage: omnimux run <model> [-i '<json>'] [-f input.json] [--prompt <text>] [-w [sec]] [-o file]", { param: "model" });
  }
  if (opts.wait && (!Number.isInteger(opts.waitSec) || opts.waitSec < 1 || opts.waitSec > 600)) {
    throw new UsageError("--wait timeout must be an integer between 1 and 600 seconds", { param: "--wait" });
  }
  if (opts.endpoint && !opts.endpoint.startsWith("/v1/") && !opts.endpoint.startsWith("/suno/")) {
    throw new UsageError("--endpoint must start with /v1/ or /suno/", { param: "--endpoint" });
  }
  return opts;
}

function loadInputPayload(opts) {
  let payload = {};
  if (opts.inputFile) {
    if (!fs.existsSync(opts.inputFile)) {
      throw new UsageError(`input file not found: ${opts.inputFile}`, { param: "--input-file" });
    }
    try {
      const raw = JSON.parse(fs.readFileSync(opts.inputFile, "utf8"));
      if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
        throw new Error("root must be a JSON object");
      }
      payload = { ...raw };
    } catch (err) {
      throw new UsageError(`invalid JSON in ${opts.inputFile}: ${err.message}`, { param: "--input-file" });
    }
  }
  if (opts.inputJson !== undefined) {
    try {
      const parsed = JSON.parse(opts.inputJson);
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        throw new Error("root must be a JSON object");
      }
      payload = { ...payload, ...parsed };
    } catch (err) {
      throw new UsageError(`invalid JSON in --input: ${err.message}`, { param: "--input" });
    }
  }
  return payload;
}

function inferEndpointOffline(model) {
  const m = String(model || "").toLowerCase();
  if (m.includes("reader")) return "/v1/reader";
  if (m.startsWith("gpt-image") || m.includes("seedream")) return "/v1/images/generations";
  if (m === "suno_lyrics") return "/suno/submit/lyrics";
  if (m.startsWith("suno")) return "/suno/submit/music";
  if (m.includes("sora")) return "/v1/videos";
  if (
    m.startsWith("wan-") ||
    m.startsWith("seedance") ||
    m.startsWith("minimax-h3") ||
    m.startsWith("happywan") ||
    m.startsWith("magi-") ||
    m.includes("veo") ||
    m.includes("kling") ||
    m.includes("hailuo") ||
    m.includes("vidu") ||
    m.includes("jimeng")
  ) {
    return "/v1/video/generations";
  }
  if (m.includes("tts")) return "/v1/audio/speech";
  if (m.includes("asr") || m.includes("whisper")) return "/v1/audio/transcriptions";
  return "/v1/chat/completions";
}

function resolveContractEndpoint(model, contractOrData) {
  const data = contractOrData && typeof contractOrData === "object" ? contractOrData : null;
  const contract = data && data.contract && typeof data.contract === "object" ? data.contract : data;
  const effectiveVideo = data && data.effective_video ? data.effective_video : null;

  if (contract && Array.isArray(contract.endpoints)) {
    for (const ep of contract.endpoints) {
      if (ep && typeof ep.path === "string" && (ep.path.startsWith("/v1/") || ep.path.startsWith("/suno/"))) {
        return ep.path;
      }
    }
  }
  const proto = String(
    (contract && contract.gateway_protocol) ||
    (contract && Array.isArray(contract.operations) && contract.operations[0]?.gateway_protocol) ||
    ""
  ).trim();
  if (proto === "video_generations") return "/v1/video/generations";
  if (proto === "openai_video") return "/v1/videos";
  if (proto === "openai_image" || proto === "images_generations") return "/v1/images/generations";
  if (proto === "openai_responses") return "/v1/responses";
  if (effectiveVideo) return "/v1/video/generations";
  if (contract && contract.family === "video") return "/v1/video/generations";
  if (contract && contract.family === "image") return "/v1/images/generations";
  return inferEndpointOffline(model);
}

function shapeRequestBody(model, endpoint, basePayload, opts, contract) {
  const body = { ...basePayload, model };
  const isDataFamily =
    (contract && contract.family === "data") ||
    /^(tiktok|youtube|x|instagram)-/.test(String(model).toLowerCase());

  if (endpoint === "/v1/chat/completions") {
    if (opts.prompt && !body.messages) {
      body.messages = [{ role: "user", content: opts.prompt }];
    } else if (!body.messages && isDataFamily) {
      const cleanCopy = { ...basePayload };
      body.messages = [{ role: "user", content: Object.keys(cleanCopy).length > 0 ? JSON.stringify(cleanCopy) : String(model) }];
    } else if (!body.messages) {
      body.messages = [{ role: "user", content: Object.keys(basePayload).length > 0 ? JSON.stringify(basePayload) : "hello" }];
    }
  } else if (endpoint === "/v1/audio/speech") {
    if (opts.prompt && !body.input) body.input = opts.prompt;
  } else if (endpoint === "/v1/reader") {
    if (opts.prompt && !body.url) body.url = opts.prompt;
  } else if (opts.prompt && !body.prompt) {
    body.prompt = opts.prompt;
  }
  return body;
}

function extractTaskId(json) {
  if (!json || typeof json !== "object") return null;
  if (typeof json.task_id === "string" && json.task_id) return json.task_id;
  if (typeof json.id === "string" && json.id && json.status) return json.id;
  if (json.data && typeof json.data === "object") {
    if (typeof json.data.task_id === "string" && json.data.task_id) return json.data.task_id;
    if (typeof json.data.id === "string" && json.data.id && json.data.status) return json.data.id;
  }
  return null;
}

function isTerminalTaskStatus(status) {
  const s = String(status || "").toUpperCase();
  return ["SUCCESS", "SUCCEEDED", "COMPLETED", "FAILURE", "FAILED", "CANCELLED", "CANCELED", "ERROR"].includes(s);
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

async function pollTaskUntilDone(ctx, taskId, tokenId, waitSec) {
  const deadline = Date.now() + waitSec * 1000;
  let delayMs = 2000;
  let last = null;
  while (true) {
    const res = await relayRequest(ctx, "GET", `/v1/tasks/${encodeURIComponent(taskId)}`, null, {
      tokenId,
      timeoutMs: 30000,
    });
    last = res.json;
    const status = String(last?.status || last?.data?.status || "").toUpperCase();
    if (isTerminalTaskStatus(status)) {
      let artifacts = null;
      if (status === "SUCCESS" || status === "SUCCEEDED" || status === "COMPLETED") {
        try {
          const artRes = await relayRequest(ctx, "GET", `/v1/tasks/${encodeURIComponent(taskId)}/artifacts`, null, {
            tokenId,
            timeoutMs: 30000,
          });
          artifacts = artRes.json;
        } catch {
          artifacts = null;
        }
      }
      return { timed_out: false, status, task: last, artifacts };
    }
    if (Date.now() >= deadline) {
      return { timed_out: true, status: status || "UNKNOWN", task: last, artifacts: null };
    }
    const remaining = Math.max(500, deadline - Date.now());
    await sleep(Math.min(delayMs, remaining));
    delayMs = Math.min(5000, Math.round(delayMs * 1.5));
  }
}

async function run(ctx) {
  const opts = parseRunFlags(ctx.args, ctx.flags);
  const inputPayload = loadInputPayload(opts);

  if (opts.output) {
    const parent = path.dirname(path.resolve(opts.output));
    if (!fs.existsSync(parent)) {
      throw new UsageError(`output parent directory does not exist: ${parent}`, { param: "--output" });
    }
  }

  if (ctx.dryRun || opts.dryRun) {
    const endpoint = opts.endpoint || inferEndpointOffline(opts.model);
    const body = shapeRequestBody(opts.model, endpoint, inputPayload, opts, null);
    ctx.out.ok({
      dry_run: true,
      model: opts.model,
      endpoint,
      method: "POST",
      body,
      wait_requested: opts.wait,
      cost_usd: 0,
    });
    return;
  }

  let contractData = null;
  try {
    const cRes = await ctx.api("GET", `/api/model_contract/${encodeURIComponent(opts.model)}`);
    contractData = cRes?.data || cRes || null;
  } catch {
    contractData = null;
  }
  const contract = contractData && contractData.contract && typeof contractData.contract === "object"
    ? contractData.contract
    : contractData;

  const endpoint = opts.endpoint || resolveContractEndpoint(opts.model, contractData);
  const body = shapeRequestBody(opts.model, endpoint, inputPayload, opts, contract);
  const res = await relayRequest(ctx, "POST", endpoint, body, {
    tokenId: opts.tokenId,
    model: opts.model,
    timeoutMs: 120000,
  });

  if (res.binary) {
    let savedTo = null;
    if (opts.output) {
      fs.writeFileSync(opts.output, res.bytes);
      savedTo = opts.output;
    }
    ctx.out.ok({
      model: opts.model,
      endpoint,
      request_id: res.requestId || null,
      binary: true,
      content_type: res.contentType,
      bytes: res.bytes ? res.bytes.length : 0,
      ...(savedTo ? { saved_to: savedTo } : { hint: "pass -o <file> to write binary audio/media output" }),
    });
    return;
  }

  const taskId = extractTaskId(res.json);
  let waitResult = null;
  if (opts.wait && taskId) {
    waitResult = await pollTaskUntilDone(ctx, taskId, res.tokenId || opts.tokenId, opts.waitSec);
  }

  const finalPayload = waitResult
    ? {
        model: opts.model,
        endpoint,
        request_id: res.requestId || null,
        task_id: taskId,
        status: waitResult.status,
        timed_out: waitResult.timed_out,
        task: waitResult.task,
        ...(waitResult.artifacts ? { artifacts: waitResult.artifacts } : {}),
      }
    : {
        model: opts.model,
        endpoint,
        request_id: res.requestId || null,
        ...(taskId ? { task_id: taskId } : {}),
        result: res.json !== null ? res.json : res.text,
      };

  if (opts.output) {
    const outText = JSON.stringify(sanitizeDeep(finalPayload), null, 2) + "\n";
    fs.writeFileSync(opts.output, outText, "utf8");
    finalPayload.saved_to = opts.output;
  }

  ctx.out.ok(finalPayload);
}

module.exports = {
  run,
  parseRunFlags,
  shapeRequestBody,
  inferEndpointOffline,
  resolveContractEndpoint,
  extractTaskId,
  isTerminalTaskStatus,
};
