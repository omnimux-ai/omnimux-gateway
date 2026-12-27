# Motion Depth Sidecar (`services/motion-depth`)

Serverless L4 GPU microservice (built for Modal) that converts a reference MP4/MOV video into a near-white / far-black grayscale depth video (stripping audio when `preserve_audio` is `false`). When `closeup_pose_fallback` is enabled (decoupled from `soft_head`), close-up shots with `median_face_ratio >= 0.35` emit a black-background OpenPose skeleton driver (`X-Motion-Driver: pose`) instead of depth to avoid jaw-shape pull-in. Non-closeup shots emit native clean depth (`X-Motion-Driver: depth`) by default because the legacy 2D soft-head / outer-hair ellipse carve is gated behind opt-in env `DEPTH_ENABLE_SOFT_HEAD_CARVE` (disabled by default to prevent neck/back craters on turning shots).

## Deployment

1. Authenticate Modal CLI and create the Modal Secret bound by `DepthVideoService` (defaults to `omnimux-depth-secret`, overridable via `DEPTH_SERVICE_MODAL_SECRET`):

```bash
modal secret create omnimux-depth-secret DEPTH_SERVICE_AUTH_TOKEN=<strong-random-token>
```

The endpoint fails closed with HTTP 503 when `DEPTH_SERVICE_AUTH_TOKEN` is unset (set `DEPTH_SERVICE_MODAL_SECRET=""` and `DEPTH_ALLOW_UNAUTHENTICATED_DEV=true` only for local unauthenticated development).

2. Deploy:

```bash
modal deploy depth_service.py
```

3. Point `omnimux-gateway` to the deployed HTTPS endpoint:

```env
INFLUENCER_MOTION_DEPTH_URL=https://<workspace>--<endpoint>.modal.run
INFLUENCER_MOTION_DEPTH_TOKEN=<bearer-token>
INFLUENCER_MOTION_DEPTH_TIMEOUT=180
INFLUENCER_MOTION_DEPTH_SOFT_HEAD=true
# INFLUENCER_MOTION_DEPTH_STYLE_BLUR=true  # optional opt-in (defaults to false)
```

> **Planner Group Requirement (PR #264+):** Depth video conversion runs concurrently with the internal multimodal motion planner (`INFLUENCER_MOTION_PLANNER_MODEL` / `INFLUENCER_PLANNER_MODEL`, default `gemini-4-hydrogen`). Leave `INFLUENCER_MOTION_PLANNER_GROUP` / `INFLUENCER_PLANNER_GROUP` unset (default `gemini-4-multimodal`) or set a single low-cost group name without commas and never `auto`, and ensure matching gateway channels exist for that group. Legacy comma-separated multi-group values are flagged at startup and fail closed before calling this sidecar.

## HTTP Contract

- **Request**: `POST /` with `Content-Type: application/json` and required `Authorization: Bearer <DEPTH_SERVICE_AUTH_TOKEN>`.
- Only public `https://` `video_url` targets resolving to non-private IP addresses are accepted (every redirect hop is re-validated; bounded to 200 MiB).

```json
{
  "video_url": "https://example.com/reference.mp4",
  "smoothing": 60,
  "subject_boost": 70,
  "bg_crush": 55,
  "gamma": 0.85,
  "invert": false,
  "preserve_audio": false,
  "soft_head": true,
  "suppress_outer_hair": true,
  "closeup_pose_fallback": true,
  "return_face_blur_style": false,
  "batch_size": 24
}
```

- **Response**:
  - When `return_face_blur_style` is `false` (default): `200 OK` with `Content-Type: video/mp4` containing the driver MP4 (backwards compatible).
  - When `return_face_blur_style` is `true`: `200 OK` with `Content-Type: multipart/mixed; boundary=<boundary>` containing `name="driver"` (`driver.mp4`) and, only when face-blur coverage meets fail-closed thresholds (at least 3 detected frames, `>= 25%` detection ratio, and `>= 40%` blurred non-dark frame coverage), `name="style"` (`face_blur.mp4`). Only contiguous near-black rows anchored at top/bottom frame edges remain unblurred (so dark-stage interior rows across the face stay protected); short bright arm-wipe transition frames (bounded at 18 consecutive frames) remain sharp without freezing the baseline on a cut into a bright shot. The Gateway attaches `@视频2` only when `INFLUENCER_MOTION_DEPTH_STYLE_BLUR` is explicitly enabled (opt-in, defaults to `false`) for pure default human remakes with source duration `<= 15s` so combined reference-video duration stays within the `30s` contract cap.
  - Timing/diagnostic headers:
    - `X-Download-Ms`, `X-Decode-Ms`, `X-Depth-Infer-Ms`, `X-Pose-Infer-Ms`, `X-Postprocess-Ms`, `X-Encode-Ms`, `X-Style-Blur-Ms`, `X-Total-Ms`
    - `X-Frame-Count`, `X-Soft-Head`, `X-Suppress-Outer-Hair`, `X-Soft-Head-Frames`
    - `X-Style-Video-Included`, `X-Style-Blur-Frames`
    - `X-Motion-Driver`, `X-Median-Face-Ratio`
    - `X-Video-Resolution`, `X-Video-FPS`, `X-Model`, `X-Gpu`
    - `X-Snapshot-Mode`, `X-Restore-Id`, `X-Req-Seq`, `X-Snap-Load-Ms`, `X-Snap-Age-S`
