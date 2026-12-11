/**
 * omnimux whoami — display the signed-in account profile, group membership, and
 * USD quota summary without leaking credentials.
 */

const { resolveBaseUrl, resolveDefaultTokenId } = require("../lib/config");
const { QUOTA_PER_USD } = require("./balance");

async function run(ctx) {
  const [selfRes, groupsRes] = await Promise.allSettled([
    ctx.api("GET", "/api/user/self"),
    ctx.api("GET", "/api/user/self/groups"),
  ]);
  if (selfRes.status === "rejected") {
    throw selfRes.reason;
  }
  const self = selfRes.value?.data || {};
  const groups = groupsRes.status === "fulfilled" ? groupsRes.value?.data || null : null;
  const defTok = resolveDefaultTokenId();
  const base = resolveBaseUrl(ctx.flags.baseUrl);

  ctx.out.ok({
    id: self.id ?? null,
    username: self.username || null,
    display_name: self.display_name || null,
    role: self.role ?? null,
    group: self.group || null,
    quota_usd: typeof self.quota === "number" ? self.quota / QUOTA_PER_USD : null,
    used_quota_usd: typeof self.used_quota === "number" ? self.used_quota / QUOTA_PER_USD : null,
    request_count: self.request_count ?? null,
    aff_code: self.aff_code || null,
    base_url: base.value || null,
    default_token_id: defTok.value ? Number(defTok.value) : null,
    ...(groups ? { available_groups: groups } : {}),
  });
}

module.exports = { run };
