const { test } = require("node:test");
const assert = require("node:assert/strict");
const { parseArgs, COMMANDS } = require("../src/bin");
const { ApiError } = require("../src/lib/errors");
const { getLeaf } = require("../src/lib/registry");

async function runAssets(args, respond) {
  const parsed = parseArgs(["assets", ...args]);
  let output;
  await COMMANDS.assets.run({
    ...parsed,
    args: parsed.args.slice(1),
    api: async (...request) => ({ success: true, data: await respond(...request) }),
    out: { ok: (value) => { output = value; } },
  });
  return output;
}

test("assets list pins the CLI surface and passes encoded flags with a version", async () => {
  assert.equal(COMMANDS.assets.auth, "base");
  assert.equal(getLeaf("assets.resolve").risk, "read");
  const query = ["list", "-q", "城市 & 街景", "--category", "scene", "--subcategory=city", "--market=cn",
    "--media-type", "image", "--usage=scene", "--facet.gender=female", "--collection=featured",
    "--variant", "back", "--modality=photo", "--page", "2", "--page-size=4", "--catalog-version=r1"];
  const data = { version: "r1", items: [], page: 2, has_more: false };
  assert.deepEqual(await runAssets(query, (method, path) => {
    assert.equal(method, "GET");
    const url = new URL(path, "https://example.test");
    assert.equal(url.pathname, "/api/assets/v1/items");
    assert.deepEqual(Object.fromEntries(url.searchParams), {
      surface: "cli", q: "城市 & 街景", category: "scene", subcategory: "city", market: "cn", media_type: "image",
      usage: "scene", "facet.gender": "female", collection: "featured", variant: "back", modality: "photo",
      page: "2", page_size: "4", version: "r1",
    });
    return data;
  }), data);
});

test("assets returns a fresh first-page recovery when a pinned version expires", async () => {
  const args = ["list", "--page=3", "--query=coat", "--catalog-version=old", "--base-url=https://example.test", "--no-auto-update"];
  await assert.rejects(runAssets(args, () => {
    throw new ApiError("catalog moved", { status: 409, requestId: "request-id" });
  }), {
    subtype: "catalog_version_changed", status: 409, requestId: "request-id",
    recovery: { command: "omnimux", args: ["assets", "list", "--query=coat", "--base-url=https://example.test/", "--no-auto-update"] },
  });
});

test("assets combines structured and dotted filters when recovering an expired catalog version", async () => {
  const args = ["list", '--facets={"gender":"any","category":"modern & casual"}', "--facet.gender=female",
    "--page=2", "--catalog-version=old"];
  await assert.rejects(runAssets(args, (method, path) => {
    assert.equal(method, "GET");
    const url = new URL(path, "https://example.test");
    assert.deepEqual(Object.fromEntries(url.searchParams), {
      surface: "cli", "facet.gender": "female", "facet.category": "modern & casual", page: "2", version: "old",
    });
    throw new ApiError("catalog moved", { status: 409 });
  }), {
    subtype: "catalog_version_changed",
    recovery: {
      command: "omnimux",
      args: ["assets", "list", "--facet.gender=female", "--facet.category=modern & casual"],
    },
  });
});

test("assets catalog, detail, and collections use the public CLI view", async () => {
  for (const [args, expected] of [
    [[], "/api/assets/v1/catalog?surface=cli"],
    [["get", "my-coat"], "/api/assets/v1/items/my-coat?surface=cli"],
    [["collections", "--catalog-version=r1"], "/api/assets/v1/collections?surface=cli&version=r1"],
  ]) {
    await runAssets(args, (method, path) => {
      assert.equal(method, "GET");
      assert.equal(path, expected);
      return { version: "r1" };
    });
  }
});

test("assets resolve sends the selected revision and rejects an unexpected variant", async () => {
  const args = ["resolve", "my-coat", "--revision", "rev-1", "--variant=back", "--usage", "costume"];
  const resolved = { asset_id: "my-coat", revision: "rev-1", variant: "back", url: "https://example.test/back.webp" };
  const data = await runAssets(args, (method, path, payload) => {
    assert.equal(method, "POST");
    assert.equal(path, "/api/assets/v1/resolve");
    assert.deepEqual(payload, {
      surface: "cli", items: [{ asset_id: "my-coat", revision: "rev-1", variant: "back", usage: "costume" }],
    });
    return { version: "r2", items: [resolved] };
  });
  assert.deepEqual(data.items, [resolved]);
  await assert.rejects(runAssets(args, () => ({ version: "r2", items: [{ ...resolved, variant: "front" }] })),
    { subtype: "invalid_response" });
});

test("assets rejects invalid pagination, surface overrides, and incomplete references before calling the API", async () => {
  for (const args of [
    ["list", "--page-size", "61"], ["list", "--surface=app"], ["list", "--market=bad"], ["list", "--market"], ["get", "../draft"],
    ["list", "--category", "--page=2"], ["list", "--category"], ["list", "--query"], ["list", "-q"],
    ["list", "--facets=malformed"], ["list", "--facets=null"], ["list", "--facets=[]"],
    ["list", '--facets={"gender":false}'], ["list", '--facets={"gender":" "}'],
    ["list", '--facets={"bad.key":"value"}'], ["get", "my-coat", "--facets={}"],
    ["resolve", "my-coat", "--usage=costume"], ["resolve", "my-coat", "--revision=rev-1"],
  ]) {
    await assert.rejects(runAssets(args, () => assert.fail("unexpected API call")), { type: "usage" });
  }
});

test("browse is a listing filter only", async () => {
  await runAssets(["list", "--usage=browse"], (_, path) => {
    assert.match(path, /usage=browse/);
    return { version: "r1", items: [] };
  });
  await assert.rejects(runAssets(["resolve", "coat", "--revision=r1", "--usage=browse"], () => assert.fail()), /usage/);
});
