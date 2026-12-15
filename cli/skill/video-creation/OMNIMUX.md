# OmniMux runtime binding — video-creation

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`) for auth, `doctor`, `discover`/`inspect`/`run`, `voices`, and `influencer` (`docs/actions-influencer.md`). Never paste `sk-` keys into chat.

## CLI prerequisites

```bash
omnimux doctor
omnimux discover --family=video --pretty
omnimux voices --scene=电商带货 --limit=10 --pretty
omnimux influencer options
```

## Capability map

| Goal | Surface |
| --- | --- |
| Scripts / talking-head planning / shot structure | This skill (`SKILL.md`) |
| Character sheet, 8-slot styling, motion/replace/recreate video, video upscale | `omnimux influencer ...` |
| Voiceover timbre lookup & TTS generation | `omnimux voices` + `omnimux run <tts-model> --prompt "<script>" -o ./vo.mp3` |
| Generic `/v1/*` video & image generation | `omnimux discover` -> `omnimux inspect <model>` -> `omnimux run <model> -w 600` |

## Optional generation

Only after explicit user intent. Confirm paid / long-running runs before removing `--dry-run`.

- **Path A: AI Influencer Studio (character / reference video / upscale)**
  Use `omnimux influencer character create` (`gpt-image-2.6`), `omnimux influencer video create --mode motion|replace|recreate` (`seedance-2-5`, `480p`/`720p`/`1080p`), and `omnimux influencer upscale create` (`volc-video-upscale-*`). Always preview with `--dry-run`, get user confirmation before `--yes`, keep `--request-id` stable, and download with `influencer task download <task_id> --output ./out.mp4`.
- **Path B: Generic `/v1/*` model invocation**
  ```bash
  omnimux inspect <video-model-id> --pretty
  omnimux run <video-model-id> --prompt "<prompt>" --dry-run
  omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./result.json
  ```

## Long-running task UX

Talking-head / multi-take UGC often runs for minutes. Keep the user informed; do not go silent.

1. **Plan first** (after explicit generate intent): takes count, character reuse vs new face, captions on/off, rough duration, model choice.
2. **Confirm** paid or long-running runs after `--dry-run` and before `--yes` / live `omnimux run`.
3. **Submit** -> report `task_id` and `request_id` as **in progress**, never as finished video.
4. **Wait / Poll** via `omnimux influencer task wait <task_id>` or `omnimux runs get <task_id> --wait 300`; narrate status changes plainly.
5. **Success evidence**: downloaded local file path or verified `runs artifacts` / `videoUrl` — never `task_id` alone.
6. **Multi-take**: report each take, then summarize the set.
7. **Failure / Unknown**: preserve `request_id` (`influencer request get <id>`) or check `runs get <task_id>`; never switch IDs to re-charge blindly.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Analysis/script/storyboard modes must not force generation.
- Captions stay off unless the user asked (see talking-head contract in `SKILL.md`).
