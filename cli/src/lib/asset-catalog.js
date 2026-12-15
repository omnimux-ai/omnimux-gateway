const { ApiError, UsageError } = require("./errors");

const ASSET_PATH = "/api/assets/v1";
const TOKEN = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const USAGES = ["scene", "costume", "style", "hair", "pose", "portrait", "animal", "furniture", "accessory", "save", "share", "preview", "download"];

function listAssets(api, filters) {
  const query = new URLSearchParams({ surface: "cli", ...filters });
  return requestCatalog(api, "GET", "/items?" + query);
}

async function requestCatalog(api, method, path, body) {
  const response = await api(method, ASSET_PATH + path, body);
  if (response?.success !== true || typeof response.data?.version !== "string" || !response.data.version) {
    throw new ApiError("public asset catalog returned an invalid response", { subtype: "invalid_response" });
  }
  return response.data;
}

function validateReference(input) {
  if (!input || !TOKEN.test(input.asset_id || "") || !TOKEN.test(input.revision || "")) {
    throw new UsageError("asset ID and revision are required");
  }
  if (!USAGES.includes(input.usage)) throw new UsageError("provide a supported --usage for resolution");
  if (input.variant !== undefined && !TOKEN.test(input.variant || "")) {
    throw new UsageError("invalid asset variant");
  }
  return {
    asset_id: input.asset_id,
    revision: input.revision,
    ...(input.variant === undefined ? {} : { variant: input.variant }),
    usage: input.usage,
  };
}

module.exports = { TOKEN, USAGES, listAssets, requestCatalog, validateReference };
