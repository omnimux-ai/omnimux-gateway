# OmniMux runtime binding — video-script-creation

Methodology stays in `SKILL.md` and support files. This file is host runtime only.

## Shared

Read sibling skill **`omnimux`** first (`omnimux skill read omnimux`). Never paste `sk-` into chat.

## CLI discovery & research helpers

```bash
omnimux doctor
omnimux research transcript "<url>" --head-sec=15 --pretty
omnimux read "<product_url>" --format=markdown
omnimux voices --scene=电商带货 --limit=10 --pretty
omnimux discover --family=video --pretty
```

## Capability map

| Goal | Surface |
| --- | --- |
| Hooks / VO scripts / structural adaptation (text-first) | This skill (`SKILL.md`) |
| Reference hook transcripts & webpage product extraction | `omnimux research transcript` / `omnimux read` |
| TTS voice selection & audio generation | `omnimux voices` + `omnimux run <tts-model> --prompt "<line>" -o ./vo.mp3` |
| Optional video / image generation | `omnimux influencer` or `omnimux discover` -> `omnimux inspect` -> `omnimux run` |

## Optional generation

Only after explicit user intent. Confirm paid / long-running runs after `--dry-run`:

```bash
omnimux inspect <video-model-id> --pretty
omnimux run <video-model-id> --prompt "<prompt>" --dry-run
omnimux run <video-model-id> --prompt "<prompt>" -w 600 -o ./result.json
```

`task_id` alone is partial — poll via `omnimux runs get <task_id> --wait 300` and inspect `omnimux runs artifacts <task_id>`.
Talking-head / UGC generation follows **Long-running task UX** in sibling `video-creation/OMNIMUX.md`.

## Hard rules

- No admin endpoints.
- Do not invent OmniMux/editor workflow tool names.
- Script modes must not force video or audio generation.
