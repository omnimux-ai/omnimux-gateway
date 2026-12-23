"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("fs");
const path = require("path");

const skillRoot = path.join(__dirname, "..", "skill");

const EXPECTED_BUSINESS = [
  "omnimux-research",
  "omnimux-influencer",
  "omnimux-social",
  "recreate-viral-video",
  "slideshow-creation",
  "video-script-creation",
  "video-analysis",
  "video-creation",
  "video-prompt-generation",
  "video-storyboard",
  "video-storyboard-planning",
  "ugc-commerce-video-skill",
  "image-creation",
  "image-recreation",
  "social-card",
  "product-image-set",
  "multi-angle-product-image",
  "a-plus-content",
  "infographic",
  "app-social-video",
];

const EXPECTED_CORE = new Set([
  "omnimux",
  "omnimux-research",
  "omnimux-influencer",
  "omnimux-social",
  "recreate-viral-video",
  "video-analysis",
  "video-creation",
  "image-creation",
  "slideshow-creation",
]);

test("package skill tree is flat with full P0-P2 catalog", () => {
  assert.equal(fs.existsSync(path.join(skillRoot, "packs")), false);
  assert.ok(fs.existsSync(path.join(skillRoot, "manifest.json")));
  const manifest = JSON.parse(fs.readFileSync(path.join(skillRoot, "manifest.json"), "utf8"));
  assert.ok(Array.isArray(manifest.skills));
  // shared + 20 business (9 core + 12 library)
  assert.ok(manifest.skills.length >= 21, `expected >=21 skills, got ${manifest.skills.length}`);

  const ids = new Set(manifest.skills.map((s) => s.id));
  assert.ok(ids.has("omnimux"));
  for (const id of EXPECTED_BUSINESS) {
    assert.ok(ids.has(id), `manifest missing ${id}`);
  }

  for (const s of manifest.skills) {
    assert.ok(s.tier === "core" || s.tier === "library", `${s.id} invalid tier: ${s.tier}`);
    if (EXPECTED_CORE.has(s.id)) {
      assert.equal(s.tier, "core", `${s.id} should be core tier`);
    }
    const dir = path.join(skillRoot, s.path);
    assert.ok(fs.existsSync(path.join(dir, "SKILL.md")), `${s.id} SKILL.md`);
    const body = fs.readFileSync(path.join(dir, "SKILL.md"), "utf8");
    const lines = body.split(/\r?\n/);
    assert.equal(lines[0], "---", `${s.id} frontmatter start`);
    const closingIdx = lines.indexOf("---", 1);
    assert.ok(closingIdx > 1, `${s.id} frontmatter closing delimiter`);
    assert.match(body, new RegExp(`^name:\\s*${s.id}\\s*$`, "m"));
    const markdownBody = lines.slice(closingIdx + 1).join("\n").trim();
    assert.ok(markdownBody.length > 0, `${s.id} non-empty body after frontmatter`);
  }
});

test("business skills are methodology-first with OMNIMUX.md", () => {
  for (const id of EXPECTED_BUSINESS) {
    const body = fs.readFileSync(path.join(skillRoot, id, "SKILL.md"), "utf8");
    assert.match(body, /codeExecutionCore:\s*false/, id);
    assert.match(body, /OmniMux shared|omnimux/, id);
    assert.equal(fs.existsSync(path.join(skillRoot, id, "scripts")), false, id);
    assert.ok(fs.existsSync(path.join(skillRoot, id, "OMNIMUX.md")), id);
  }
});

test("no Gxgen exclusive relatedTools blocks or stale OMNIMUX bindings in business skills", () => {
  const hubMd = fs.readFileSync(path.join(skillRoot, "omnimux", "SKILL.md"), "utf8");
  assert.doesNotMatch(hubMd, /GeeLark/i, "omnimux SKILL.md must not contain vendor names");

  for (const id of EXPECTED_BUSINESS) {
    const body = fs.readFileSync(path.join(skillRoot, id, "SKILL.md"), "utf8");
    assert.doesNotMatch(body, /^  relatedTools:/m, id);
    const omMd = fs.readFileSync(path.join(skillRoot, id, "OMNIMUX.md"), "utf8");
    assert.doesNotMatch(omMd, /cli\/skill\/SKILL\.md/, `${id}/OMNIMUX.md stale hub path`);
    assert.doesNotMatch(omMd, /api\.example\.com/, `${id}/OMNIMUX.md stale example host`);
    assert.doesNotMatch(omMd, /GeeLark/i, `${id}/OMNIMUX.md vendor name`);
  }
});

test("skill docs and registry have no unshipped watermark claims or short --request-id examples", () => {
  const researchSkillMd = fs.readFileSync(path.join(skillRoot, "omnimux-research", "SKILL.md"), "utf8");
  assert.doesNotMatch(researchSkillMd, /无水印|watermark-free|without watermark/i);

  const registrySrc = fs.readFileSync(path.join(__dirname, "..", "src", "lib", "registry.js"), "utf8");
  const filesToCheck = [{ name: "cli/src/lib/registry.js", text: registrySrc }];
  for (const dir of [skillRoot, path.join(skillRoot, "omnimux", "docs")]) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isFile() && ent.name.endsWith(".md")) {
        filesToCheck.push({ name: full, text: fs.readFileSync(full, "utf8") });
      } else if (ent.isDirectory()) {
        for (const sub of fs.readdirSync(full)) {
          if (sub.endsWith(".md")) {
            const subPath = path.join(full, sub);
            filesToCheck.push({ name: subPath, text: fs.readFileSync(subPath, "utf8") });
          }
        }
      }
    }
  }

  for (const file of filesToCheck) {
    for (const m of file.text.matchAll(/--request-id(?:=|\s+)["']?([A-Za-z0-9._:-]+)["']?/g)) {
      assert.ok(
        m[1].length >= 8 && m[1].length <= 128,
        `${file.name} literal --request-id ${m[1]} must be 8-128 chars`
      );
    }
  }
});
