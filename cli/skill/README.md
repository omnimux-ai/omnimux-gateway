# OmniMux package skill tree

**One skill = one top-level directory = one Agent-discoverable `name`.**

```text
skill/
├── manifest.json                 # 21 skills (9 core + 12 library)
├── omnimux/                      # [core / shared] CLI hub, auth, doctor, discover/run, secrets
├── omnimux-research/             # [core] multi-platform search, hooks, comments, 8-platform MP4 extract, reader
├── omnimux-influencer/           # [core] character design, 8-slot styling, 4K/video upscale, recreate & motion
├── omnimux-social/               # [core] official TikTok direct drafts & inspiration sharing
├── recreate-viral-video/         # [core] reference-video safe adaptation methodology
├── video-analysis/               # [core] video structure, hook & shot breakdown
├── video-creation/               # [core] talking-head & multi-take video production
├── image-creation/               # [core] general image creative direction
├── slideshow-creation/           # [core] multi-page social carousels
├── video-script-creation/        # [library] short-video scripts & hooks
├── video-prompt-generation/      # [library] storyboard to model prompt packs
├── ugc-commerce-video-skill/     # [library] UGC commerce video conversion scripts
├── video-storyboard/             # [library] lightweight shot list
├── video-storyboard-planning/    # [library] deep storyboard & scene planning
├── image-recreation/             # [library] reference-image safe adaptation
├── social-card/                  # [library] social covers & card decks
├── product-image-set/            # [library] e-commerce listing image sets
├── multi-angle-product-image/    # [library] same-SKU multi-angle consistency
├── a-plus-content/               # [library] A+ / detail-page modules
├── infographic/                  # [library] structured knowledge visuals
└── app-social-video/             # [library] mobile App/SaaS short videos & launch carousels
```

## Install

```bash
omnimux skill install --user                        # Core (9 skills) -> ~/.agents/skills/<id>
omnimux skill install --user --target auto          # Core -> ~/.agents + detected ~/.claude, ~/.codex, ~/.workbuddy-ai
omnimux skill install --user --profile all          # All 21 skills (Core + Library)
omnimux skill install --dir /path/to/skills         # Custom directory
omnimux skill install --project                     # <repo>/.agents/skills/<id>
omnimux skill status
omnimux skill update
```

Default **link** → each target `<skillId>` points at package `skill/<id>`.

## Tiers & Roles

| Tier | Role | IDs |
| --- | --- | --- |
| `core` | Shared CLI hub | `omnimux` |
| `core` | CLI domain workflows | `omnimux-research`, `omnimux-influencer`, `omnimux-social` |
| `core` | Flagship creative packs | `recreate-viral-video`, `video-analysis`, `video-creation`, `image-creation`, `slideshow-creation` |
| `library` | Video & storyboard specialists | `video-script-creation`, `video-prompt-generation`, `ugc-commerce-video-skill`, `video-storyboard`, `video-storyboard-planning`, `app-social-video` |
| `library` | E-commerce image & visual specialists | `image-recreation`, `social-card`, `product-image-set`, `multi-angle-product-image`, `a-plus-content`, `infographic` |
