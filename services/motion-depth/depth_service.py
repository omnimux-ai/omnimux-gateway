"""Serverless GPU depth-video conversion service (Modal sidecar).

Converts an input reference video into a near-white / far-black grayscale depth
video using Depth Anything V2 Small (FP16) with GPU batch pre/post-processing
and preserves the original AAC audio track.
"""

from urllib.parse import urljoin, urlparse
import asyncio
import hmac
import ipaddress
import os
import socket
import subprocess
import tempfile
import threading
import time

import modal

try:
    from fastapi import Request
except ImportError:
    from typing import Any as Request

APP_NAME = "omnimux-depth-video"
MODEL_ID = "depth-anything/Depth-Anything-V2-Small-hf"
MODEL_DIR = "/opt/models/depth-anything-v2-small"
DEFAULT_SECRET_NAME = "omnimux-depth-secret"
MAX_VIDEO_BYTES = 200 * 1024 * 1024
MAX_REDIRECTS = 5

_SECRET_NAME = os.environ.get("DEPTH_SERVICE_MODAL_SECRET", DEFAULT_SECRET_NAME).strip()
_CLS_SECRETS = [modal.Secret.from_name(_SECRET_NAME)] if _SECRET_NAME else []


def bake_model() -> None:
    """Download and persist model weights into the container image layer."""
    from transformers import AutoImageProcessor, AutoModelForDepthEstimation

    processor = AutoImageProcessor.from_pretrained(MODEL_ID)
    model = AutoModelForDepthEstimation.from_pretrained(MODEL_ID)
    processor.save_pretrained(MODEL_DIR)
    model.save_pretrained(MODEL_DIR)


image = (
    modal.Image.debian_slim(python_version="3.11")
    .apt_install("ffmpeg")
    .pip_install(
        "torch==2.5.1",
        "transformers>=4.46.0,<5.0.0",
        "accelerate>=1.0.0",
        "opencv-python-headless>=4.10.0",
        "numpy>=1.26.0,<2.3.0",
        "pillow>=10.4.0",
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
    )
    .run_function(bake_model)
)

app = modal.App(APP_NAME)


def _validate_video_url(raw_url: str, *, allow_http: bool = False) -> str:
    """Validate URL syntax and enforce public non-private resolved IPs."""
    url = (raw_url or "").strip()
    if not url or len(url) > 2048:
        raise ValueError("Missing or oversized video_url")
    parsed = urlparse(url)
    allowed_schemes = ("https", "http") if allow_http else ("https",)
    if parsed.scheme.lower() not in allowed_schemes:
        raise ValueError("video_url must use https")
    if parsed.username is not None or parsed.password is not None:
        raise ValueError("video_url must not contain credentials")
    host = parsed.hostname
    if not host:
        raise ValueError("video_url hostname is required")

    try:
        ip_obj = ipaddress.ip_address(host)
        ips = [ip_obj]
    except ValueError:
        try:
            infos = socket.getaddrinfo(host, None, type=socket.SOCK_STREAM)
        except OSError as exc:
            raise ValueError(f"Failed to resolve host {host}") from exc
        ips = []
        for info in infos:
            addr = info[4][0]
            # Strip IPv6 zone identifier if present.
            addr = addr.split("%", 1)[0]
            ips.append(ipaddress.ip_address(addr))
    if not ips:
        raise ValueError("Host resolved to no IP addresses")
    for ip_obj in ips:
        if not ip_obj.is_global or ip_obj.is_multicast or ip_obj.is_reserved:
            raise ValueError(f"Blocked non-public IP for video_url: {ip_obj}")
    return url


def _parse_fps_ratio(avg_rate: str, fallback_rate: str = "") -> str:
    """Select a positive bounded rational FPS string from ffprobe rates."""
    from fractions import Fraction

    for raw in (avg_rate, fallback_rate):
        cand = (raw or "").strip()
        if not cand or cand in ("0/0", "N/A"):
            continue
        try:
            frac = Fraction(cand)
        except (ValueError, ZeroDivisionError):
            continue
        if frac > 0 and 1 <= float(frac) <= 120:
            if "/" in cand:
                return cand
            return f"{frac.numerator}/{frac.denominator}"
    return "24/1"


def _probe_video_timing(video_path: str) -> tuple[str, bool]:
    import json

    cmd = [
        "ffprobe",
        "-v",
        "error",
        "-show_entries",
        "stream=codec_type,avg_frame_rate,r_frame_rate",
        "-of",
        "json",
        video_path,
    ]
    res = subprocess.run(cmd, capture_output=True, text=True, check=True)
    info = json.loads(res.stdout)
    streams = info.get("streams", [])
    v_stream = next((s for s in streams if s.get("codec_type") == "video"), None)
    if v_stream is None:
        raise ValueError("Input video does not contain a video stream")
    fps_str = _parse_fps_ratio(
        str(v_stream.get("avg_frame_rate") or ""),
        str(v_stream.get("r_frame_rate") or ""),
    )
    has_audio = any(s.get("codec_type") == "audio" for s in streams)
    return fps_str, has_audio


def _postprocess_batch_gpu(
    depth_batch,
    prev_depth,
    alpha: float,
    invert: bool,
    bg_crush: float,
    subject_boost: float,
    gamma: float,
):
    """Run TemporalSmoother, uint8 grayscale mapping, and tone curve on GPU tensors."""
    import math
    import torch

    bsz, height, width = depth_batch.shape
    smoothed_list = []
    for k in range(bsz):
        cur = depth_batch[k]
        if prev_depth is None:
            prev_depth = cur.clone()
        else:
            prev_depth = alpha * cur + (1.0 - alpha) * prev_depth
        smoothed_list.append(prev_depth)
    smoothed = torch.stack(smoothed_list, dim=0)

    flat = smoothed.reshape(bsz, -1)
    d_min = flat.amin(dim=1, keepdim=True)
    d_max = flat.amax(dim=1, keepdim=True)
    span = d_max - d_min
    norm = torch.where(
        span >= 1e-6,
        ((flat - d_min) / span.clamp_min(1e-6) * 255.0).clamp(0.0, 255.0),
        torch.zeros_like(flat),
    )
    gray_u8 = norm.to(torch.uint8)
    if invert:
        gray_u8 = 255 - gray_u8

    g = gray_u8.float().mul_(1.0 / 255.0)
    if bg_crush > 0:
        pct = min(45.0, bg_crush * 0.45)
        n_pix = gray_u8.shape[1]
        idx_f = (pct / 100.0) * (n_pix - 1)
        idx_lo = int(math.floor(idx_f))
        idx_hi = int(math.ceil(idx_f))
        frac = idx_f - idx_lo

        counts = torch.zeros((bsz, 256), device=gray_u8.device, dtype=torch.int32)
        counts.scatter_add_(1, gray_u8.long(), torch.ones_like(gray_u8, dtype=torch.int32))
        cdf = counts.cumsum(dim=1)
        val_lo = (cdf <= idx_lo).sum(dim=1, keepdim=True).float() / 255.0
        val_hi = (cdf <= idx_hi).sum(dim=1, keepdim=True).float() / 255.0
        lo = val_lo + frac * (val_hi - val_lo)
        g = ((g - lo) / (1.0 - lo).clamp_min(1e-6)).clamp(0.0, 1.0)

    if subject_boost > 0:
        t = 0.12 + (1.0 - subject_boost / 100.0) * 0.28
        gam = max(0.2, 1.0 - (subject_boost / 100.0) * 0.55)
        g = ((g - t) / max(1e-6, 1.0 - t)).clamp(0.0, 1.0).pow(gam)

    if abs(gamma - 1.0) >= 1e-3:
        g = g.clamp(0.0, 1.0).pow(gamma)

    out_u8 = (g.clamp(0.0, 1.0) * 255.0).to(torch.uint8).reshape(bsz, height, width)
    return out_u8.cpu().numpy(), prev_depth


async def _download_video_safe(raw_url: str, in_path: str, allow_http: bool) -> int:
    import httpx

    current_url = _validate_video_url(raw_url, allow_http=allow_http)
    async with httpx.AsyncClient(follow_redirects=False, timeout=60.0) as client:
        for _ in range(MAX_REDIRECTS + 1):
            async with client.stream("GET", current_url) as resp:
                if resp.status_code in (301, 302, 303, 307, 308):
                    location = resp.headers.get("location", "").strip()
                    if not location:
                        raise ValueError("Redirect missing Location header")
                    current_url = _validate_video_url(
                        urljoin(current_url, location), allow_http=allow_http
                    )
                    continue
                if resp.status_code >= 400:
                    raise RuntimeError(f"Failed to download video_url: HTTP {resp.status_code}")
                content_len = resp.headers.get("content-length")
                if content_len:
                    try:
                        parsed_len = int(content_len)
                    except ValueError:
                        parsed_len = 0
                    if parsed_len > MAX_VIDEO_BYTES:
                        raise ValueError("Input video exceeds 200 MiB size limit")
                downloaded = 0
                with open(in_path, "wb") as f:
                    async for chunk in resp.aiter_bytes():
                        downloaded += len(chunk)
                        if downloaded > MAX_VIDEO_BYTES:
                            raise ValueError("Input video exceeds 200 MiB size limit")
                        f.write(chunk)
                if downloaded == 0:
                    raise ValueError("Downloaded video is empty")
                return downloaded
    raise ValueError("Too many redirects downloading video_url")


@app.cls(
    image=image,
    gpu="L4",
    secrets=_CLS_SECRETS,
    scaledown_window=60,
    timeout=300,
    enable_memory_snapshot=True,
    experimental_options={"enable_gpu_snapshot": True},
)
class DepthVideoService:
    @modal.enter(snap=True)
    def load_model(self) -> None:
        import numpy as np
        import torch
        from transformers import AutoImageProcessor, AutoModelForDepthEstimation

        t0 = time.perf_counter()
        self.device = "cuda" if torch.cuda.is_available() else "cpu"
        self.processor = AutoImageProcessor.from_pretrained(MODEL_DIR)
        self.model = AutoModelForDepthEstimation.from_pretrained(MODEL_DIR).to(self.device)
        self.model.eval()

        self.norm_mean = torch.tensor(
            self.processor.image_mean, device=self.device, dtype=torch.float32
        ).view(1, 3, 1, 1)
        self.norm_std = torch.tensor(
            self.processor.image_std, device=self.device, dtype=torch.float32
        ).view(1, 3, 1, 1)

        dummy = np.zeros((64, 64, 3), dtype=np.uint8)
        sample_hw = self.processor(images=[dummy], return_tensors="pt")["pixel_values"].shape[-2:]
        with torch.inference_mode(), torch.autocast(
            device_type="cuda" if self.device == "cuda" else "cpu",
            dtype=torch.float16 if self.device == "cuda" else torch.float32,
        ):
            d_u8 = torch.from_numpy(dummy).unsqueeze(0).to(self.device)
            d_x = d_u8.permute(0, 3, 1, 2).float().mul_(1.0 / 255.0)
            d_x = torch.nn.functional.interpolate(
                d_x, size=sample_hw, mode="bicubic", align_corners=False, antialias=True
            )
            d_x = (d_x - self.norm_mean) / self.norm_std
            _ = self.model(pixel_values=d_x)
        if self.device == "cuda":
            torch.cuda.synchronize()

        self.snap_load_ms = (time.perf_counter() - t0) * 1000.0
        self.snap_created_at = time.time()
        self.req_seq = 0

    @modal.enter(snap=False)
    def on_restore(self) -> None:
        import uuid

        self.restore_id = uuid.uuid4().hex[:8]
        self.restored_at = time.time()

    def _process_video_sync(
        self,
        in_path: str,
        out_path: str,
        *,
        smoothing: float,
        subject_boost: float,
        bg_crush: float,
        gamma: float,
        invert: bool,
        preserve_audio: bool,
        batch_size: int,
    ) -> tuple[float, float, float, float, int, int, int, str]:
        import cv2
        import numpy as np
        import torch

        t_probe = time.perf_counter()
        fps_str, has_audio = _probe_video_timing(in_path)

        cap = cv2.VideoCapture(in_path)
        proc = None
        stderr_thread = None
        stderr_chunks: list[bytes] = []
        alpha = 1.0 - (smoothing / 100.0) * 0.95
        prev_depth = None
        frame_count = 0
        decode_ms = (time.perf_counter() - t_probe) * 1000.0
        infer_ms = 0.0
        postprocess_ms = 0.0
        encode_ms = 0.0
        rc = -1

        try:
            if not cap.isOpened():
                raise ValueError("Failed to open video with OpenCV")

            ok, first_bgr = cap.read()
            if not ok or first_bgr is None:
                raise ValueError("No video frames decoded")

            # Derive output dimensions from the OpenCV auto-oriented decoded frame so
            # 90/270-degree rotated mobile portraits are preserved rather than squashed.
            even_w = int(first_bgr.shape[1]) & ~1
            even_h = int(first_bgr.shape[0]) & ~1
            if even_w < 2 or even_h < 2:
                raise ValueError("Video resolution is too small")

            if first_bgr.shape[1] != even_w or first_bgr.shape[0] != even_h:
                first_bgr = cv2.resize(first_bgr, (even_w, even_h))

            first_rgb = cv2.cvtColor(first_bgr, cv2.COLOR_BGR2RGB)
            proc_hw = self.processor(images=[first_rgb], return_tensors="pt")["pixel_values"].shape[
                -2:
            ]
            proc_h, proc_w = int(proc_hw[0]), int(proc_hw[1])

            cmd = [
                "ffmpeg",
                "-y",
                "-loglevel",
                "error",
                "-f",
                "rawvideo",
                "-vcodec",
                "rawvideo",
                "-pix_fmt",
                "gray",
                "-s",
                f"{even_w}x{even_h}",
                "-r",
                fps_str,
                "-i",
                "pipe:0",
            ]
            if preserve_audio and has_audio:
                cmd.extend(
                    [
                        "-i",
                        in_path,
                        "-map",
                        "0:v:0",
                        "-map",
                        "1:a:0",
                        "-c:v",
                        "libx264",
                        "-preset",
                        "fast",
                        "-crf",
                        "18",
                        "-pix_fmt",
                        "yuv420p",
                        "-c:a",
                        "aac",
                        "-b:a",
                        "192k",
                        "-shortest",
                        "-movflags",
                        "+faststart",
                        out_path,
                    ]
                )
            else:
                cmd.extend(
                    [
                        "-c:v",
                        "libx264",
                        "-preset",
                        "fast",
                        "-crf",
                        "18",
                        "-pix_fmt",
                        "yuv420p",
                        "-an",
                        "-movflags",
                        "+faststart",
                        out_path,
                    ]
                )

            proc = subprocess.Popen(cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE)

            def _drain_stderr() -> None:
                assert proc is not None
                if proc.stderr is not None:
                    while True:
                        chunk = proc.stderr.read(4096)
                        if not chunk:
                            break
                        stderr_chunks.append(chunk)

            stderr_thread = threading.Thread(target=_drain_stderr, daemon=True)
            stderr_thread.start()

            def _flush_batch(batch: list) -> None:
                nonlocal prev_depth, infer_ms, postprocess_ms, encode_ms
                t_inf0 = time.perf_counter()
                batch_u8 = torch.from_numpy(np.stack(batch, axis=0)).to(
                    self.device, non_blocking=True
                )
                x = batch_u8.flip(-1).permute(0, 3, 1, 2).float().mul_(1.0 / 255.0)
                x = torch.nn.functional.interpolate(
                    x,
                    size=(proc_h, proc_w),
                    mode="bicubic",
                    align_corners=False,
                    antialias=True,
                )
                x = (x - self.norm_mean) / self.norm_std
                outputs = self.model(pixel_values=x)
                resized = torch.nn.functional.interpolate(
                    outputs.predicted_depth.unsqueeze(1).float(),
                    size=(even_h, even_w),
                    mode="bicubic",
                    align_corners=False,
                ).squeeze(1)
                if self.device == "cuda":
                    torch.cuda.synchronize()
                infer_ms += (time.perf_counter() - t_inf0) * 1000.0

                t_post0 = time.perf_counter()
                out_u8, prev_depth = _postprocess_batch_gpu(
                    resized,
                    prev_depth=prev_depth,
                    alpha=alpha,
                    invert=invert,
                    bg_crush=bg_crush,
                    subject_boost=subject_boost,
                    gamma=gamma,
                )
                if self.device == "cuda":
                    torch.cuda.synchronize()
                postprocess_ms += (time.perf_counter() - t_post0) * 1000.0

                t_enc0 = time.perf_counter()
                assert proc is not None and proc.stdin is not None
                proc.stdin.write(out_u8.tobytes())
                encode_ms += (time.perf_counter() - t_enc0) * 1000.0

            batch = [first_bgr]
            frame_count = 1
            with torch.inference_mode(), torch.autocast(
                device_type="cuda" if self.device == "cuda" else "cpu",
                dtype=torch.float16 if self.device == "cuda" else torch.float32,
            ):
                while True:
                    t_dec0 = time.perf_counter()
                    ok, frame_bgr = cap.read()
                    decode_ms += (time.perf_counter() - t_dec0) * 1000.0
                    if not ok:
                        break
                    if frame_bgr.shape[1] != even_w or frame_bgr.shape[0] != even_h:
                        frame_bgr = cv2.resize(frame_bgr, (even_w, even_h))
                    batch.append(frame_bgr)
                    frame_count += 1
                    if len(batch) >= batch_size:
                        _flush_batch(batch)
                        batch.clear()
                if batch:
                    _flush_batch(batch)
        finally:
            cap.release()
            t_fin = time.perf_counter()
            if proc is not None:
                if proc.stdin is not None:
                    try:
                        proc.stdin.close()
                    except OSError:
                        pass
                rc = proc.wait()
            if stderr_thread is not None:
                stderr_thread.join(timeout=5.0)
            encode_ms += (time.perf_counter() - t_fin) * 1000.0

        if rc != 0:
            err_msg = b"".join(stderr_chunks).decode("utf-8", errors="replace")
            raise RuntimeError(f"ffmpeg encode failed: {err_msg}")

        return decode_ms, infer_ms, postprocess_ms, encode_ms, frame_count, even_w, even_h, fps_str

    @modal.fastapi_endpoint(method="POST", label="depth-video")
    async def convert(self, request: Request):
        from fastapi import Response
        from fastapi.responses import JSONResponse

        expected_token = os.environ.get("DEPTH_SERVICE_AUTH_TOKEN", "").strip()
        allow_unauth_dev = os.environ.get("DEPTH_ALLOW_UNAUTHENTICATED_DEV", "").strip().lower() in (
            "1",
            "true",
            "yes",
        )
        if not expected_token:
            if not allow_unauth_dev:
                return JSONResponse(
                    {"error": "DEPTH_SERVICE_AUTH_TOKEN is required"},
                    status_code=503,
                )
        else:
            auth_header = request.headers.get("authorization", "")
            scheme, _, provided = auth_header.partition(" ")
            if scheme.lower() != "bearer" or not hmac.compare_digest(
                provided.strip().encode("utf-8"), expected_token.encode("utf-8")
            ):
                return JSONResponse({"error": "Unauthorized"}, status_code=401)

        try:
            payload = await request.json()
            if not isinstance(payload, dict):
                raise ValueError("JSON body must be an object")
            video_url = str(payload.get("video_url") or "").strip()
            smoothing = max(0.0, min(100.0, float(payload.get("smoothing", 60))))
            subject_boost = max(0.0, min(100.0, float(payload.get("subject_boost", 70))))
            bg_crush = max(0.0, min(100.0, float(payload.get("bg_crush", 55))))
            gamma = max(0.1, min(5.0, float(payload.get("gamma", 0.85))))
            invert = bool(payload.get("invert", False))
            preserve_audio = bool(payload.get("preserve_audio", True))
            batch_size = max(1, min(32, int(payload.get("batch_size", 24))))
        except (TypeError, ValueError) as exc:
            return JSONResponse({"error": f"Invalid request payload: {exc}"}, status_code=400)

        allow_http_dev = os.environ.get("DEPTH_ALLOW_HTTP_DEV", "").strip().lower() in (
            "1",
            "true",
            "yes",
        )

        t_start = time.perf_counter()
        with tempfile.TemporaryDirectory() as tmpdir:
            in_path = os.path.join(tmpdir, "input.mp4")
            out_path = os.path.join(tmpdir, "depth.mp4")

            t0 = time.perf_counter()
            try:
                await _download_video_safe(video_url, in_path, allow_http=allow_http_dev)
            except ValueError as exc:
                return JSONResponse({"error": str(exc)}, status_code=400)
            except Exception as exc:
                return JSONResponse({"error": str(exc)}, status_code=502)
            download_ms = (time.perf_counter() - t0) * 1000.0

            try:
                (
                    decode_ms,
                    infer_ms,
                    postprocess_ms,
                    encode_ms,
                    frame_count,
                    even_w,
                    even_h,
                    fps_str,
                ) = await asyncio.to_thread(
                    self._process_video_sync,
                    in_path,
                    out_path,
                    smoothing=smoothing,
                    subject_boost=subject_boost,
                    bg_crush=bg_crush,
                    gamma=gamma,
                    invert=invert,
                    preserve_audio=preserve_audio,
                    batch_size=batch_size,
                )
            except (ValueError, subprocess.CalledProcessError) as exc:
                return JSONResponse({"error": f"Invalid input video: {exc}"}, status_code=400)
            except Exception as exc:
                return JSONResponse({"error": str(exc)}, status_code=500)

            with open(out_path, "rb") as f:
                mp4_bytes = f.read()
            total_ms = (time.perf_counter() - t_start) * 1000.0

        self.req_seq += 1
        headers = {
            "X-Download-Ms": f"{download_ms:.1f}",
            "X-Decode-Ms": f"{decode_ms:.1f}",
            "X-Depth-Infer-Ms": f"{infer_ms:.1f}",
            "X-Postprocess-Ms": f"{postprocess_ms:.1f}",
            "X-Encode-Ms": f"{encode_ms:.1f}",
            "X-Total-Ms": f"{total_ms:.1f}",
            "X-Frame-Count": str(frame_count),
            "X-Video-Resolution": f"{even_w}x{even_h}",
            "X-Video-FPS": fps_str,
            "X-Model": MODEL_ID,
            "X-Gpu": "L4",
            "X-Snapshot-Mode": "gpu",
            "X-Restore-Id": self.restore_id,
            "X-Req-Seq": str(self.req_seq),
            "X-Snap-Load-Ms": f"{self.snap_load_ms:.1f}",
            "X-Snap-Age-S": f"{time.time() - self.snap_created_at:.1f}",
        }
        return Response(content=mp4_bytes, media_type="video/mp4", headers=headers)
