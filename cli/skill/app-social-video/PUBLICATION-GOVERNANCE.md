# App Social Video Publication Governance

## Status

- Publication status: public.
- Catalog status: shipped under OmniMux CLI `cli/skill/app-social-video` (tier: `library`, role: `business`, canonicalId: `app-social-video`).
- Runtime binding: see `OMNIMUX.md` (CLI / OpenAI-compatible API); methodology remains in `SKILL.md` and `references/01..04-*.md`.
- Runtime role: public business-methodology skill package with cross-repo shared knowledge kernel.
- Code-execution role: none (`codeExecutionCore: false`). The optional root helper `validate-app-social-plan.mjs` is a zero-dependency deterministic JSON plan validator mirroring `social-card/validate-social-deck.mjs`; there is no `scripts/` directory.

## Directory Governance

Allowed folders and files:

- `SKILL.md`: methodology entry and CLI boundaries.
- `OMNIMUX.md`: host-runtime binding for OmniMux CLI only.
- `PUBLICATION-GOVERNANCE.md`: this document.
- `references/01..04-*.md`: host-agnostic methodology kernel synced from `omnimux-client` (verified via `cli/skill/kernel-checksums.json` and `cli/scripts/verify-skill-kernel-sync.mjs`).
- `schemas/app-social-video-plan.schema.json`: shared JSON Schema contract.
- `validate-app-social-plan.mjs`: optional zero-dependency validator at skill root.

Disallowed: `scripts/`, `tests/`, `workflows/`, `adapters/`, private endpoints, or operator local paths.

## Overlap Boundaries

- `app-social-video`: mobile App / SaaS social short videos (`1 core demo x 3-5 hooks`) and delayed-entry launch carousels with paywall alignment and boost-trap audits.
- `video-creation`: general talking-head and multi-take video production.
- `ugc-commerce-video-skill`: physical e-commerce UGC conversion video scripts and TikTok Shop ad breakdowns.
- `slideshow-creation`: general multi-page social carousels without App paywall/UI-fidelity contracts.
- `recreate-viral-video`: general reference-video safe adaptation across non-App or physical-product verticals.
