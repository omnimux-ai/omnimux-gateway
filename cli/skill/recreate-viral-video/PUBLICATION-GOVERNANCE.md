# Recreate Viral Video Publication Governance

## Status

- Publication status: public.
- Catalog status: shipped under OmniMux CLI `cli/skill/recreate-viral-video` (indexed from hub skill `omnimux`; `canonicalId: "replicate-viral-video"`).
- Runtime binding: see `OMNIMUX.md` (CLI / OpenAI-compatible API); methodology remains `SKILL.md`.
- Runtime role: public business-methodology skill package.
- Code-execution role: none (optional generation uses hub `omnimux` CLI + user API token, not bundled scripts).

## Public Product Role

`recreate-viral-video` is the public business skill for turning a reference video's hook, pacing, proof pattern, and conversion logic into an original plan for the user's own product, brand, or topic.

It answers:

- what makes the reference video effective;
- which parts are transferable and which must be replaced;
- how strongly the structure fits the user's product;
- what original script, storyboard, prompt pack, or handoff should follow.

## Directory Governance

The root directory is the only skill package entry. There is no nested template package.

Allowed runtime-support folders:

- `docs/`: usage, input/output, and compliance guidance.
- `examples/`: calibration fixtures.
- `prompts/`: guidance for analysis, fit grading, prompt composition, and report structure.
- `references/`: shared host-agnostic methodology kernel (`references/kernel-methodology.md`, SHA-256 synced with `omnimux-client`).
- `schemas/`: structured input and output references (including shared `schemas/video-replication-plan.schema.json`).
- `templates/`: Markdown delivery templates.
- `validate-video-replication-plan.mjs`: zero-dependency root validator (no `scripts/` directory).
- `OMNIMUX.md`: host-runtime binding for OmniMux CLI / APIs only (not methodology).

Disallowed for this public skill package:

- `scripts/`
- `tests/`
- `workflows/`
- `adapters/`
- source-site capture records
- package-source metadata such as license, changelog, export manifest, or marketplace manifest files

If a package requires any disallowed directory to produce its core result, it is not eligible for OmniMux's public methodology skill packs.

## Why It Is Publishable

- It owns a clear user-facing business job: safe adaptation of a reference video into an original plan.
- It stays separate from `video-analysis`: that skill explains the reference evidence, while this skill decides how to reuse the structure safely.
- It stays separate from `video-prompt-generation`: this skill owns the mapping from reference structure to new creative direction before prompt conversion.
- Its public value is methodology-first: evidence review, fit grading, originality protection, and delivery guidance.
- The runtime entrypoint is `SKILL.md`; support files are static context and output-shape guidance.
- It does not create hidden routing, fixed phases, sticky skill state, or completion gates.

## Evidence Rules

- `raw-video`: analyze visible or audible content only; do not invent missing shots or lines.
- `transcript-plus-frames`: analyze spoken structure and partial visual strategy; do not claim full pacing certainty.
- `transcript-only`: analyze text structure and persuasion logic; do not claim camera, editing, actor, or visual details.
- `summary-only`: label conclusions as assumptions and provide a validation checklist.
- `url-only`: do not claim the video has been watched, transcribed, downloaded, or fully analyzed.

## Overlap Boundaries

- `video-analysis`: use when the user only wants analysis or extraction from a video.
- `recreate-viral-video`: use when the user wants to turn a reference structure into an original version for their own product or topic.
- `video-script-creation`: use when the user wants scriptwriting without a reference-video adaptation job.
- `video-storyboard-planning`: use when the user wants a shot plan after the adaptation direction is already decided.
- `video-prompt-generation`: use when the user already has script, storyboard, or shot list and only needs prompt conversion.
- `video-creation` (or OmniMux video generation via `OMNIMUX.md`): use when the user explicitly wants a generation-ready execution path or final video output.

Sibling skill ids above are flat sibling packages under `cli/skill/` (or conceptual job boundaries when not installed).

## Migration Review Checklist

Use this checklist for the next skill packages:

1. Copy the real package contents into `cli/skill/<skillId>/` after removing host-only wrappers.
2. Prefer 100% original methodology text; change only brand names, exclusive host tools/workflows, and catalog paths.
3. Classify each root file or folder as public support material or code-execution dependency.
4. Remove code-execution dependencies from public methodology packages, or classify the package as a code-execution candidate instead.
5. Keep strong package structure when it supports method guidance: docs, prompts, schemas, templates, and examples.
6. Add or update `OMNIMUX.md` for CLI/API binding; index the pack from hub `cli/skill/SKILL.md`.
