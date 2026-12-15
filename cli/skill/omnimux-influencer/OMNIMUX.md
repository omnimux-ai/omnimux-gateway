# OmniMux runtime binding — omnimux-influencer

Full parameter details and media size limits live in sibling skill `omnimux` (`docs/actions-influencer.md`).

## Typical end-to-end recipes

```bash
# 0. Public discovery (no login needed)
omnimux influencer taxonomy --kind all --tier normal
omnimux influencer templates list --slot costume --page-size 12
omnimux influencer explore list --surface web --shelf presets --limit 10
omnimux influencer styles list --kind motion

# 1. Check live studio toggles
omnimux influencer options

# 2. Character design (gpt-image-2.6 with identity lock)
omnimux influencer character create \
  --model gpt-image-2.6 --view-mode portrait --aspect-ratio 3:4 --framing half_body \
  --ref front=./face.png --identity-lock --request-id char-001 --dry-run
omnimux influencer character create \
  --model gpt-image-2.6 --view-mode portrait --aspect-ratio 3:4 --framing half_body \
  --ref front=./face.png --identity-lock --request-id char-001 --yes

# 3. Styling (subject + up to 8 template slots incl. furniture & animal)
omnimux influencer styling create \
  --subject ./portrait.png --template costume=costume-smart-trench:default \
  --aspect-ratio 3:4 --request-id style-001 --yes

# 4. Upscale (image 4K or video AI enhance)
omnimux influencer upscale create --media-type image --source-task <task_id> --resolution 4K --request-id upscale-001 --yes
omnimux influencer upscale create --media-type video --video ./clip.mp4 --model volc-video-upscale-standard --scene ugc --enhance-style hd --request-id upscale-002 --yes

# 5. Video inspect (pre-flight metadata, no billing) & Viral recreate (2-step: analyze -> recreate mode video)
omnimux influencer video inspect --video ./ref.mp4 --mode motion
omnimux influencer recreate analyze --video ./ref.mp4 --image ./product.jpg --image-tag hero --prompt "Adapt for skincare serum"
omnimux influencer recreate wait <analysis_task_id> --timeout 600
omnimux influencer video create --mode recreate --image ./product.jpg --duration-sec <duration> --prompt "<compiled_prompt>" --request-id recreate-001 --yes

# 6. Wait & verified download
omnimux influencer task wait <task_id> --timeout 600
omnimux influencer task download <task_id> --output ./output.mp4
```

## Hard rules

- Never run `*.create` or `character multiview` with `--yes` without explicit user approval.
- Never omit `--request-id` or rotate it after an uncertain response; always inspect `influencer request get <request_id>` first.
