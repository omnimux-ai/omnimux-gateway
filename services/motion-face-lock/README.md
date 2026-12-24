# Motion Face Lock Sidecar (`services/motion-face-lock`)

Serverless L4 GPU microservice (built for Modal) that runs pinned FaceFusion (`hyperswap_1c_256` + `xseg_2` occlusion masking + `bisenet_resnet_34` face parsing + gentle `gfpgan_1.4` blending) to restore target facial identity on completed human motion-transfer videos without disturbing foreground hands, occlusions, or lighting.

## Deployment

1. Create the Modal Secret bound by `FaceLockService` (defaults to `omnimux-face-lock-secret`, overridable via `FACE_LOCK_SERVICE_MODAL_SECRET`):

```bash
modal secret create omnimux-face-lock-secret FACE_LOCK_SERVICE_AUTH_TOKEN=<strong-random-token>
```

The endpoint fails closed with HTTP 503 when `FACE_LOCK_SERVICE_AUTH_TOKEN` is unset (set `FACE_LOCK_SERVICE_MODAL_SECRET=""` and `FACE_LOCK_ALLOW_UNAUTHENTICATED_DEV=true` only for local unauthenticated development).

2. Deploy:

```bash
modal deploy face_lock_service.py
```

3. Point `omnimux-gateway` to the deployed HTTPS endpoint:

```env
INFLUENCER_MOTION_FACE_LOCK_URL=https://<workspace>--<endpoint>.modal.run
INFLUENCER_MOTION_FACE_LOCK_TOKEN=<bearer-token>
INFLUENCER_MOTION_FACE_LOCK_TIMEOUT=120
```

## HTTP Contract

- **Request**: `POST /` with required `Authorization: Bearer <FACE_LOCK_SERVICE_AUTH_TOKEN>`.
  - Supports `multipart/form-data` (`video` file or `video_url`, plus `source_image` file or `source_image_url`, and optional `swapper_weight`, `enhancer_blend`, `mask_blur`) or `application/json` (`video_url`, `source_image_url`, optional tuning parameters).
  - Remote URLs must be public `https://` resolving to non-private IP addresses (every redirect hop is re-validated; videos bounded to 200 MiB, images bounded to 25 MiB).
- **Response**: `200 OK` with `Content-Type: video/mp4` and headers:
  - `X-Face-Lock-Status`: `locked` or `skipped_no_source_face` (passes through input video bytes when the reference image has no detected human face)
  - `X-Total-Ms`, `X-Swap-Ms`, `X-Gpu`, `X-Model`, `X-Restore-Id`, `X-Req-Seq`
- Execution errors return HTTP `422` JSON so callers can fail open and retain the original video.
