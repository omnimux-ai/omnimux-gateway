"use strict";

const { test } = require("node:test");
const assert = require("node:assert/strict");
const { spawnSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");

const CLI_ROOT = path.join(__dirname, "..");
const SKILL_DIR = path.join(CLI_ROOT, "skill", "app-social-video");
const VALIDATOR = path.join(SKILL_DIR, "validate-app-social-plan.mjs");

function createValidVideoPlan() {
  return {
    schemaVersion: "1.0",
    mode: "social-video",
    productionTier: "faceless",
    distributionChannel: "tiktok-organic",
    language: "zh",
    aspectRatio: "9:16",
    title: "SnapMeal 热量扫描冷启动短视频",
    app: {
      name: "SnapMeal",
      brand: "SnapMeal Studio",
      category: "健康饮食",
      monetizationModel: "hard-paywall",
      realUiAssets: ["assets/snapmeal-scan-home.png", "assets/snapmeal-result.mp4"],
      forbiddenClaims: ["根治糖尿病", "包瘦十斤"],
    },
    visualPayoff2s: "对准便当盒拍照，1.5 秒内屏幕标出米饭与鸡胸肉估算热量卡",
    benchmarks: [
      {
        id: "bm-01",
        platform: "tiktok",
        sourceUrl: "https://example.com/tiktok/1001",
        plays: 240000,
        likeRatePct: 2.8,
        boostSuspected: false,
        borrowedCraft: "0.8 秒先展示识别结果页再倒切手指点击拍照键",
      },
      {
        id: "bm-02",
        platform: "instagram",
        sourceUrl: "https://example.com/reels/2002",
        plays: 180000,
        likeRatePct: 0.3,
        boostSuspected: true,
        borrowedCraft: "单屏只突出 1 个数字卡减少阅读负担",
        trapWarning: "赞播比低于 0.5%，疑似付费助推，仅借构图骨架，不把总播放当自然冷启动预期",
      },
    ],
    evidence: [
      {
        id: "ev-01",
        claim: "实测从打开相机到弹出营养成分卡片约 2 秒",
        source: "真机录屏 assets/snapmeal-result.mp4 时间码",
        verified: true,
      },
    ],
    hooks: [
      {
        id: "hook-01",
        angle: "friction-contrast",
        durationSec: 2.5,
        visualHook: "手写算热量便签摊满桌面，随后硬切手机对焦界面",
        overlayText: "还在逐克搜食材？",
        speechText: "还在逐克搜热量？",
        showsDenseAppUi: false,
        uiFidelity: "none",
        hasVisibleLipSync: false,
        forbidMouthMovement: true,
        videoPrompt: "Overhead desk shot of notebook with notes, natural light, no talking, mouth closed",
        evidenceIds: [],
      },
      {
        id: "hook-02",
        angle: "payoff-first",
        durationSec: 2.0,
        visualHook: "首帧直接放大真实识别结果卡片弹出瞬间",
        overlayText: "拍一张直接出明细",
        speechText: "拍一下就能看清。",
        showsDenseAppUi: true,
        uiFidelity: "motion-code-ui",
        evidenceIds: ["ev-01"],
      },
      {
        id: "hook-03",
        angle: "common-mistake",
        durationSec: 3.0,
        visualHook: "手指连续在多个旧表格页面来回切换的轻实拍片段",
        overlayText: "记饮食别再填长表",
        speechText: "记一顿饭其实不用填表。",
        showsDenseAppUi: true,
        uiFidelity: "real-screen-recording",
        evidenceIds: ["ev-01"],
      },
    ],
    coreDemoShots: [
      {
        shotId: "demo-01",
        durationSec: 4.0,
        action: "打开拍照页对准便当盒轻点快门",
        showsDenseAppUi: true,
        uiFidelity: "real-screen-recording",
        isPayoffShot: true,
        overlayText: "实机录屏演示",
        speechText: "打开相机对准午餐拍一张。",
        evidenceIds: ["ev-01"],
      },
      {
        shotId: "demo-02",
        durationSec: 4.5,
        action: "60fps 局部推镜高亮热量明细卡与估算标签",
        showsDenseAppUi: true,
        uiFidelity: "motion-code-ui",
        overlayText: "估算参考，支持手动微调",
        speechText: "几秒列出食材和热量估算。",
        evidenceIds: ["ev-01"],
      },
    ],
    visualPayoffAtSec: 1.5,
    closingCta: "想试拍一顿午餐，可在商店搜索 SnapMeal 查看详情。",
    canvasPlan: {
      workspaceTitle: "SnapMeal 社媒短视频画布",
      maxParallel: 4,
      maxPoints: 80,
      pilotHookId: "hook-01",
    },
    clipPlan: {
      useMotionCodeUi: true,
      exportConfirmed: false,
      loudnessTargetLufs: -14,
      deliverCleanVariant: true,
    },
  };
}

function runValidator(planObj) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "omx-gw-app-social-"));
  const file = path.join(dir, "plan.json");
  try {
    fs.writeFileSync(file, JSON.stringify(planObj, null, 2));
    return spawnSync(process.execPath, [VALIDATOR, "--plan", file, "--json"], { encoding: "utf8" });
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

test("app-social-video gateway package obeys layout, manifest, and checksum invariants", () => {
  assert.equal(fs.existsSync(path.join(SKILL_DIR, "scripts")), false, "gateway business skill must not have scripts/");
  assert.equal(fs.existsSync(VALIDATOR), true, "root validate-app-social-plan.mjs must exist");
  assert.equal(fs.existsSync(path.join(SKILL_DIR, "OMNIMUX.md")), true);
  assert.equal(fs.existsSync(path.join(SKILL_DIR, "PUBLICATION-GOVERNANCE.md")), true);

  const manifest = JSON.parse(fs.readFileSync(path.join(CLI_ROOT, "skill", "manifest.json"), "utf8"));
  const appEntry = manifest.skills.find((s) => s.id === "app-social-video");
  assert.ok(appEntry);
  assert.equal(appEntry.tier, "library");
  assert.equal(appEntry.canonicalId, "app-social-video");

  const recreateEntry = manifest.skills.find((s) => s.id === "recreate-viral-video");
  assert.equal(recreateEntry.canonicalId, "replicate-viral-video");

  const syncCheck = spawnSync(
    process.execPath,
    [path.join(CLI_ROOT, "scripts", "verify-skill-kernel-sync.mjs")],
    { encoding: "utf8" }
  );
  assert.equal(syncCheck.status, 0, `${syncCheck.stdout}\n${syncCheck.stderr}`);
});

test("validate-app-social-plan.mjs accepts valid plan and blocks core policy violations", () => {
  const valid = runValidator(createValidVideoPlan());
  assert.equal(valid.status, 0, `${valid.stdout}\n${valid.stderr}`);

  const paywallMismatch = createValidVideoPlan();
  paywallMismatch.hooks[0].overlayText = "完全免费无限制使用！";
  const resPaywall = runValidator(paywallMismatch);
  assert.equal(resPaywall.status, 1);
  assert.match(resPaywall.stdout, /paywall|free/i);

  const boostUnwarned = createValidVideoPlan();
  boostUnwarned.benchmarks[1].boostSuspected = false;
  boostUnwarned.benchmarks[1].trapWarning = "";
  const resBoost = runValidator(boostUnwarned);
  assert.equal(resBoost.status, 1);
  assert.match(resBoost.stdout, /boost/i);

  const fakeUi = createValidVideoPlan();
  fakeUi.coreDemoShots[0].uiFidelity = "ai-generated-ui";
  const resUi = runValidator(fakeUi);
  assert.equal(resUi.status, 1);
  assert.match(resUi.stdout, /ai-generated-ui|ui/i);
});
