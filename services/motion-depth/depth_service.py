"""Serverless GPU depth-video conversion service (Modal sidecar).

Converts an input reference video into a near-white / far-black grayscale depth
video using Depth Anything V2 Small (FP16) with GPU batch pre/post-processing,
optional Wholebody-guided soft-head / close-up widened-jaw decoupling and outer
hair-wing suppression, and optional original AAC audio track preservation.
"""

from urllib.parse import urljoin, urlparse
import asyncio
import glob
import hmac
import ipaddress
import math
import os
import shutil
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
RTMLIB_DIR = "/opt/models/rtmlib"
DET_MODEL_NAME = "yolox_m_8xb8-300e_humanart-c2c7a14a.onnx"
POSE_MODEL_NAME = "rtmw-dw-x-l_simcc-cocktail14_270e-256x192_20231122.onnx"
DEFAULT_SECRET_NAME = "omnimux-depth-secret"
MAX_VIDEO_BYTES = 200 * 1024 * 1024
MAX_REDIRECTS = 5

HAND_EDGES = (
    (0, 1), (1, 2), (2, 3), (3, 4),
    (0, 5), (5, 6), (6, 7), (7, 8),
    (0, 9), (9, 10), (10, 11), (11, 12),
    (0, 13), (13, 14), (14, 15), (15, 16),
    (0, 17), (17, 18), (18, 19), (19, 20),
)

BODY_LIMBS = (
    (1, 2), (1, 5), (2, 3), (3, 4), (5, 6), (6, 7),
    (1, 8), (8, 9), (9, 10), (1, 11), (11, 12), (12, 13),
    (1, 0), (0, 14), (14, 16), (0, 15), (15, 17),
)
LIMB_COLORS_RGB = (
    (255, 0, 0), (255, 85, 0), (255, 170, 0), (255, 255, 0), (170, 255, 0), (85, 255, 0),
    (0, 255, 0), (0, 255, 85), (0, 255, 170), (0, 255, 255), (0, 170, 255), (0, 85, 255),
    (0, 0, 255), (85, 0, 255), (170, 0, 255), (255, 0, 255), (255, 0, 170),
)
FINGER_COLORS_RGB = (
    (255, 0, 0), (255, 128, 0), (255, 255, 0), (0, 255, 0), (0, 170, 255),
)
CLOSEUP_POSE_FACE_RATIO_THRESHOLD = 0.35
CLOSEUP_POSE_MIN_VALID_SAMPLES = 3
STYLE_BLUR_MIN_FACE_FRAMES = 3
STYLE_BLUR_MIN_DETECTION_RATIO = 0.25
STYLE_BLUR_MIN_COVERED_RATIO = 0.40
STYLE_BLUR_MAX_HOLD_FRAMES = 24
STYLE_BLUR_MAX_WIPE_FRAMES = 18
STYLE_BLUR_NON_DARK_LUMA = 12.0
STYLE_BLUR_WIPE_DELTA_LUMA = 28.0
DEFAULT_OUTPUT_MAX_SHORT_SIDE = 576
MIN_OUTPUT_SHORT_SIDE = 300
MAX_OUTPUT_SHORT_SIDE = 2160
MIN_OUTPUT_PIXELS_FLOOR = 450_000
DEFAULT_OUTPUT_CRF = 24
MIN_OUTPUT_CRF = 18
MAX_OUTPUT_CRF = 32


def _clamp_output_max_short_side(raw) -> int:
    """Validate and clamp optional output_max_short_side (0 disables downscaling)."""
    if raw is None:
        return DEFAULT_OUTPUT_MAX_SHORT_SIDE
    if isinstance(raw, bool) or not isinstance(raw, int):
        raise ValueError("output_max_short_side must be an integer")
    if raw <= 0:
        return 0
    return max(MIN_OUTPUT_SHORT_SIDE, min(MAX_OUTPUT_SHORT_SIDE, raw))


def _clamp_output_crf(raw) -> int:
    """Validate and clamp optional H.264 CRF for driver and style outputs."""
    if raw is None:
        return DEFAULT_OUTPUT_CRF
    if isinstance(raw, bool) or not isinstance(raw, int):
        raise ValueError("output_crf must be an integer")
    return max(MIN_OUTPUT_CRF, min(MAX_OUTPUT_CRF, raw))


def _compute_output_dimensions(
    src_w: int,
    src_h: int,
    *,
    max_short_side: int = DEFAULT_OUTPUT_MAX_SHORT_SIDE,
    min_pixels: int = MIN_OUTPUT_PIXELS_FLOOR,
    min_side: int = MIN_OUTPUT_SHORT_SIDE,
) -> tuple[int, int]:
    """Compute even output dimensions preserving aspect ratio and upstream pixel floors."""
    base_w = int(src_w) & ~1
    base_h = int(src_h) & ~1
    if base_w < 2 or base_h < 2:
        raise ValueError("Video resolution is too small")

    short_side = min(base_w, base_h)
    if max_short_side <= 0 or short_side <= max_short_side:
        return base_w, base_h

    scale = max_short_side / float(short_side)
    src_pixels = base_w * base_h
    if src_pixels >= min_pixels:
        scale = max(scale, math.sqrt(min_pixels / float(src_pixels)))
    if short_side >= min_side:
        scale = max(scale, min_side / float(short_side))
    scale = min(1.0, scale)

    out_w = max(2, min(base_w, int(round(base_w * scale / 2.0)) * 2))
    out_h = max(2, min(base_h, int(round(base_h * scale / 2.0)) * 2))

    if src_pixels >= min_pixels:
        while out_w * out_h < min_pixels and (out_w < base_w or out_h < base_h):
            if base_w >= base_h:
                next_w = min(base_w, out_w + 2)
                next_h = max(2, min(base_h, int(round(next_w * base_h / float(base_w) / 2.0)) * 2))
                if next_h == out_h and next_w == out_w:
                    next_h = min(base_h, out_h + 2)
                out_w, out_h = next_w, next_h
            else:
                next_h = min(base_h, out_h + 2)
                next_w = max(2, min(base_w, int(round(next_h * base_w / float(base_h) / 2.0)) * 2))
                if next_w == out_w and next_h == out_h:
                    next_w = min(base_w, out_w + 2)
                out_w, out_h = next_w, next_h

    return out_w, out_h

_SECRET_NAME = os.environ.get("DEPTH_SERVICE_MODAL_SECRET", DEFAULT_SECRET_NAME).strip()
_CLS_SECRETS = [modal.Secret.from_name(_SECRET_NAME)] if _SECRET_NAME else []


def bake_model() -> None:
    """Download and persist depth and Wholebody ONNX weights into the image layer."""
    import onnxruntime as ort
    from rtmlib import Wholebody
    from transformers import AutoImageProcessor, AutoModelForDepthEstimation

    if "CUDAExecutionProvider" not in ort.get_available_providers():
        raise RuntimeError(
            f"CUDAExecutionProvider missing from onnxruntime: {ort.get_available_providers()}"
        )

    processor = AutoImageProcessor.from_pretrained(MODEL_ID)
    model = AutoModelForDepthEstimation.from_pretrained(MODEL_ID)
    processor.save_pretrained(MODEL_DIR)
    model.save_pretrained(MODEL_DIR)

    # Trigger rtmlib download once at build time and copy ONNX weights to fixed paths
    # so runtime container startup never accesses external model CDNs.
    _ = Wholebody(to_openpose=True, mode="balanced", backend="onnxruntime", device="cpu")
    os.makedirs(RTMLIB_DIR, exist_ok=True)
    cache_root = os.path.expanduser("~/.cache/rtmlib/hub/checkpoints")
    for fname in (DET_MODEL_NAME, POSE_MODEL_NAME):
        matches = glob.glob(os.path.join(cache_root, fname))
        if not matches:
            matches = glob.glob(os.path.join(cache_root, "**", fname), recursive=True)
        if not matches:
            raise RuntimeError(f"Expected rtmlib checkpoint not found after bake: {fname}")
        shutil.copy2(matches[0], os.path.join(RTMLIB_DIR, fname))


image = (
    modal.Image.from_registry(
        "nvidia/cuda:12.4.1-cudnn-runtime-ubuntu22.04", add_python="3.11"
    )
    .apt_install("ffmpeg", "libgl1", "libglib2.0-0")
    .pip_install(
        "torch==2.5.1",
        "transformers>=4.46.0,<5.0.0",
        "accelerate>=1.0.0",
        "opencv-python-headless>=4.10.0",
        "numpy>=1.26.0,<2.3.0",
        "pillow>=10.4.0",
        "rtmlib==0.0.16",
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
    )
    .run_commands(
        # rtmlib pulls in CPU onnxruntime; replace it cleanly with CUDA onnxruntime-gpu.
        "pip uninstall -y onnxruntime || true",
        "pip install --no-cache-dir 'onnxruntime-gpu>=1.19.0,<1.22.0'",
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
            addr = info[4][0].split("%", 1)[0]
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


def _fast_blur(arr, sigma: float, scale: float = 0.5):
    import cv2

    if sigma <= 1.0:
        return arr
    h, w = arr.shape[:2]
    sw = max(8, int(round(w * scale)))
    sh = max(8, int(round(h * scale)))
    small = cv2.resize(arr, (sw, sh), interpolation=cv2.INTER_AREA)
    small = cv2.GaussianBlur(small, (0, 0), sigma * scale)
    return cv2.resize(small, (w, h), interpolation=cv2.INTER_LINEAR)


def _pick_primary_person(kps, scores, w: int, h: int, prev_center):
    import numpy as np

    if kps is None or len(kps) == 0:
        return None, None
    best_idx = 0
    best_rank = -1e9
    for idx in range(len(kps)):
        p = kps[idx]
        s = scores[idx]
        body_s = s[:18]
        valid = body_s > 0.25
        if valid.sum() == 0:
            continue
        pts = p[:18][valid]
        bw = float(pts[:, 0].max() - pts[:, 0].min())
        bh = float(pts[:, 1].max() - pts[:, 1].min())
        cx = float(pts[:, 0].mean())
        cy = float(pts[:, 1].mean())
        area_score = (bw * bh) / max(1.0, float(w * h))
        conf_score = float(body_s[valid].mean())
        center_pen = abs(cx - w * 0.5) / max(1.0, float(w)) * 0.25
        cont_bonus = 0.0
        if prev_center is not None:
            dist = float(np.hypot(cx - prev_center[0], cy - prev_center[1])) / max(
                1.0, float(np.hypot(w, h))
            )
            cont_bonus = max(0.0, 0.25 - dist)
        rank = area_score * 2.5 + conf_score * 0.5 - center_pen + cont_bonus
        if rank > best_rank:
            best_rank = rank
            best_idx = idx
    return kps[best_idx].astype(np.float32), scores[best_idx].astype(np.float32)


def _build_hand_mask(kps, scores, h: int, w: int):
    import cv2
    import numpy as np

    mask = np.zeros((h, w), dtype=np.uint8)
    if kps.shape[0] < 134:
        return np.zeros((h, w), dtype=np.float32)
    for start in (92, 113):
        hs = scores[start : start + 21]
        hp = kps[start : start + 21]
        valid = hs > 0.35
        if valid.sum() >= 5:
            pts = hp[valid].astype(np.int32)
            span = float(
                np.hypot(pts[:, 0].max() - pts[:, 0].min(), pts[:, 1].max() - pts[:, 1].min())
            )
            if span < 14:
                continue
            hull = cv2.convexHull(pts)
            cv2.fillConvexPoly(mask, hull, 255)
            pad = max(8, int(span * 0.08))
            for a, b in HAND_EDGES:
                if hs[a] > 0.35 and hs[b] > 0.35:
                    pa = (int(round(float(hp[a, 0]))), int(round(float(hp[a, 1]))))
                    pb = (int(round(float(hp[b, 0]))), int(round(float(hp[b, 1]))))
                    cv2.line(mask, pa, pb, 255, max(6, int(span * 0.14)))
            k = pad * 2 + 1
            mask = cv2.dilate(mask, cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (k, k)))
    if mask.max() > 0:
        return _fast_blur(mask.astype(np.float32) / 255.0, 8.0, 0.5)
    return np.zeros((h, w), dtype=np.float32)


def _build_arm_sweeper_mask(kps, scores, h: int, w: int):
    import cv2
    import numpy as np

    mask = np.zeros((h, w), dtype=np.float32)
    for e_idx, w_idx in ((3, 4), (6, 7)):
        if scores[e_idx] > 0.45 and scores[w_idx] > 0.45:
            p1 = (int(round(float(kps[e_idx, 0]))), int(round(float(kps[e_idx, 1]))))
            p2 = (int(round(float(kps[w_idx, 0]))), int(round(float(kps[w_idx, 1]))))
            cv2.line(mask, p1, p2, 1.0, max(36, int(w * 0.12)))
    if mask.max() > 0:
        return np.clip(_fast_blur(mask, 14.0, 0.5), 0.0, 1.0)
    return mask


class _SoftHeadState:
    """Streaming EMA state for Wholebody keypoints and face-box tracking."""

    def __init__(self) -> None:
        self.prev_center = None
        self.last_good = None
        self.has_good = None
        self.miss_count = None
        self.ema_box = None

    def smooth(self, raw_kps, raw_scores, conf_thr: float = 0.25):
        import numpy as np

        n = raw_kps.shape[0]
        if self.last_good is None or self.last_good.shape[0] != n:
            self.last_good = np.zeros((n, 2), dtype=np.float32)
            self.has_good = np.zeros((n,), dtype=bool)
            self.miss_count = np.zeros((n,), dtype=np.int32)
        out_kps = raw_kps.copy()
        out_scores = raw_scores.copy()
        for j in range(n):
            alpha = 0.55 if j >= 92 else 0.45
            if raw_scores[j] >= conf_thr:
                if self.has_good[j] and self.miss_count[j] <= 4:
                    self.last_good[j] = alpha * raw_kps[j] + (1.0 - alpha) * self.last_good[j]
                else:
                    self.last_good[j] = raw_kps[j]
                self.has_good[j] = True
                self.miss_count[j] = 0
                out_kps[j] = self.last_good[j]
            else:
                self.miss_count[j] += 1
                if self.has_good[j] and self.miss_count[j] <= 3:
                    out_kps[j] = self.last_good[j]
                    out_scores[j] = conf_thr + 0.01
                else:
                    out_scores[j] = 0.0
        return out_kps, out_scores


def _extract_face_box_ratio(kps, scores, w: int) -> float | None:
    import numpy as np

    face_pts = kps[24:92]
    face_sc = scores[24:92]
    valid_f = face_sc > 0.30
    if valid_f.sum() >= 15:
        fp = face_pts[valid_f]
        fw = max(40.0, float(fp[:, 0].max() - fp[:, 0].min()))
        return fw / max(1.0, float(w))
    vp = [kps[j] for j in (0, 14, 15, 16, 17) if scores[j] > 0.35]
    if len(vp) >= 2:
        vp_arr = np.array(vp)
        bw = max(40.0, float(vp_arr[:, 0].max() - vp_arr[:, 0].min()) * 1.4)
        return bw / max(1.0, float(w))
    return None


def _probe_closeup_face_ratio(
    in_path: str, wholebody, even_w: int, even_h: int, max_samples: int = 8
) -> tuple[float, int]:
    import cv2
    import numpy as np

    cap = cv2.VideoCapture(in_path)
    if not cap.isOpened():
        return 0.0, 0
    total = int(cap.get(cv2.CAP_PROP_FRAME_COUNT) or 0)
    if total <= 0:
        cap.release()
        return 0.0, 0
    if total <= max_samples:
        indices = list(range(total))
    else:
        lo = int(total * 0.05)
        hi = max(lo, int(total * 0.95) - 1)
        indices = sorted({int(round(v)) for v in np.linspace(lo, hi, max_samples)})
    ratios: list[float] = []
    prev_center = None
    try:
        for idx in indices:
            cap.set(cv2.CAP_PROP_POS_FRAMES, idx)
            ok, fr = cap.read()
            if not ok or fr is None:
                continue
            if fr.shape[1] != even_w or fr.shape[0] != even_h:
                interp = (
                    cv2.INTER_AREA
                    if (even_w < fr.shape[1] or even_h < fr.shape[0])
                    else cv2.INTER_LINEAR
                )
                fr = cv2.resize(fr, (even_w, even_h), interpolation=interp)
            kps_all, sc_all = wholebody(fr)
            p, s = _pick_primary_person(kps_all, sc_all, even_w, even_h, prev_center)
            if p is None:
                continue
            valid = s[:18] > 0.25
            if valid.any():
                pts = p[:18][valid]
                prev_center = (float(pts[:, 0].mean()), float(pts[:, 1].mean()))
            ratio = _extract_face_box_ratio(p, s, even_w)
            if ratio is not None:
                ratios.append(ratio)
    finally:
        cap.release()
    if not ratios:
        return 0.0, 0
    return float(np.median(ratios)), len(ratios)


def _render_pose_skeleton_frame(kps, scores, w: int, h: int, conf_thr: float = 0.25):
    """Render black-background OpenPose-18 + 21x2 hand skeleton without jaw or hair contours."""
    import cv2
    import numpy as np

    scale = max(1.0, min(w, h) / 720.0)
    limb_thick = max(4, int(round(7 * scale)))
    joint_r = max(4, int(round(6 * scale)))
    hand_thick = max(2, int(round(3 * scale)))
    hand_r = max(2, int(round(3 * scale)))
    canvas = np.zeros((h, w, 3), dtype=np.uint8)

    for idx, (a, b) in enumerate(BODY_LIMBS):
        if scores[a] >= conf_thr and scores[b] >= conf_thr:
            pa = (int(round(float(kps[a, 0]))), int(round(float(kps[a, 1]))))
            pb = (int(round(float(kps[b, 0]))), int(round(float(kps[b, 1]))))
            r, g, bl = LIMB_COLORS_RGB[idx % len(LIMB_COLORS_RGB)]
            cv2.line(canvas, pa, pb, (bl, g, r), limb_thick, lineType=cv2.LINE_AA)

    for j in range(18):
        if scores[j] >= conf_thr:
            pj = (int(round(float(kps[j, 0]))), int(round(float(kps[j, 1]))))
            r, g, bl = LIMB_COLORS_RGB[j % len(LIMB_COLORS_RGB)]
            cv2.circle(canvas, pj, joint_r, (bl, g, r), -1, lineType=cv2.LINE_AA)

    if kps.shape[0] >= 134:
        for start in (92, 113):
            hp = kps[start : start + 21]
            hs = scores[start : start + 21]
            for e_idx, (a, b) in enumerate(HAND_EDGES):
                if hs[a] >= conf_thr and hs[b] >= conf_thr:
                    pa = (int(round(float(hp[a, 0]))), int(round(float(hp[a, 1]))))
                    pb = (int(round(float(hp[b, 0]))), int(round(float(hp[b, 1]))))
                    r, g, bl = FINGER_COLORS_RGB[e_idx // 4]
                    cv2.line(canvas, pa, pb, (bl, g, r), hand_thick, lineType=cv2.LINE_AA)
            for j in range(21):
                if hs[j] >= conf_thr:
                    pj = (int(round(float(hp[j, 0]))), int(round(float(hp[j, 1]))))
                    cv2.circle(canvas, pj, hand_r, (255, 255, 255), -1, lineType=cv2.LINE_AA)

    return canvas


def _apply_soft_head_frame(
    dep_orig_u8,
    kps,
    scores,
    state: _SoftHeadState,
    *,
    suppress_outer_hair: bool,
):
    """Decouple skull/jaw/hair contours while protecting hands, arms, and torso depth.

    Threshold 0.38 cleanly separates tight close-up headshots (which get a widened
    rounded lower-jaw pad) from medium-close/full shots (which use a compact head oval
    and fade wide outer hair wings down toward background depth).
    """
    import cv2
    import numpy as np

    h, w = dep_orig_u8.shape[:2]
    dep_f = np.power(np.clip(dep_orig_u8.astype(np.float32) / 255.0, 0.0, 1.0), 1.12) * 232.0

    face_pts = kps[24:92]
    face_sc = scores[24:92]
    valid_f = face_sc > 0.30
    box = None
    if valid_f.sum() >= 15:
        fp = face_pts[valid_f]
        x0, y0 = float(fp[:, 0].min()), float(fp[:, 1].min())
        x1, y1 = float(fp[:, 0].max()), float(fp[:, 1].max())
        box = ((x0 + x1) * 0.5, (y0 + y1) * 0.5, max(40.0, x1 - x0), max(40.0, y1 - y0))
    else:
        vp = [kps[j] for j in (0, 14, 15, 16, 17) if scores[j] > 0.35]
        if len(vp) >= 2:
            vp_arr = np.array(vp)
            bw = max(40.0, float(vp_arr[:, 0].max() - vp_arr[:, 0].min()) * 1.4)
            box = (float(vp_arr[:, 0].mean()), float(vp_arr[:, 1].mean()) + bw * 0.14, bw, bw * 1.2)

    if box is not None:
        if state.ema_box is None:
            state.ema_box = box
        else:
            a = 0.32
            state.ema_box = tuple(a * box[k] + (1.0 - a) * state.ema_box[k] for k in range(4))

    if state.ema_box is None:
        return np.clip(dep_f, 0, 255).astype(np.uint8), False

    cx, cy, fw, fh = state.ema_box
    face_ratio = fw / max(1.0, float(w))
    is_closeup = face_ratio >= 0.38

    sh_ys = [float(kps[j, 1]) for j in (2, 5) if scores[j] > 0.35]
    sh_y = float(np.mean(sh_ys)) if sh_ys else (cy + fh * 1.15)
    sh_xs = [float(kps[j, 0]) for j in (2, 5) if scores[j] > 0.35]
    sh_span = abs(sh_xs[1] - sh_xs[0]) if len(sh_xs) == 2 else fw * 2.5

    hand_mask = _build_hand_mask(kps, scores, h, w)
    protect = hand_mask
    if scores[4] > 0.45 or scores[7] > 0.45:
        arm_mask = _build_arm_sweeper_mask(kps, scores, h, w)
        chin_y = cy + fh * 0.56
        arm_mask[: max(0, int(chin_y)), :] = 0.0
        protect = np.clip(np.maximum(hand_mask, arm_mask), 0.0, 1.0)

    yy, xx = np.ogrid[:h, :w]

    jaw_pad_eff = None
    if is_closeup:
        head_cx = cx
        head_cy = cy - fh * 0.22
        core_rx = max(18.0, fw * 0.98)
        core_ry = max(24.0, fh * 1.18)
        sigma_head = float(np.clip(fw * 0.34, 24.0, 125.0))
        core_mask = np.zeros((h, w), dtype=np.float32)
        cv2.ellipse(
            core_mask,
            (int(round(head_cx)), int(round(head_cy))),
            (int(round(core_rx)), int(round(core_ry))),
            0, 0, 360, 1.0, -1,
        )
        core_mask = _fast_blur(core_mask, max(12.0, fw * 0.16), 0.5)

        jaw_pad = np.zeros((h, w), dtype=np.float32)
        jaw_cx = cx
        jaw_cy = cy + fh * 0.16
        jaw_rx = max(16.0, fw * 0.72)
        jaw_ry = max(16.0, fh * 0.62)
        cv2.ellipse(
            jaw_pad,
            (int(round(jaw_cx)), int(round(jaw_cy))),
            (int(round(jaw_rx)), int(round(jaw_ry))),
            0, 0, 360, 1.0, -1,
        )
        jaw_pad = _fast_blur(jaw_pad, max(14.0, fw * 0.14), 0.5)
        jaw_pad_eff = jaw_pad * (1.0 - protect)

        blurred_fg_alpha = np.clip(
            _fast_blur((dep_orig_u8 > 22).astype(np.float32), max(8.0, fw * 0.14), 0.5),
            0.0, 1.0,
        )
        fg_alpha = np.maximum(blurred_fg_alpha, jaw_pad_eff * 0.90)
        effective_head_mask = np.maximum(core_mask, jaw_pad_eff)
        do_outer_hair = suppress_outer_hair and (sh_y <= h * 0.72)
    else:
        head_cx = cx
        head_cy = cy - fh * 0.24
        core_rx = max(18.0, fw * 0.72)
        core_ry = max(24.0, fh * 0.92)
        sigma_head = float(np.clip(fw * 0.30, 20.0, 115.0))
        core_mask = np.zeros((h, w), dtype=np.float32)
        cv2.ellipse(
            core_mask,
            (int(round(head_cx)), int(round(head_cy + fh * 0.06))),
            (int(round(core_rx)), int(round(core_ry))),
            0, 0, 360, 1.0, -1,
        )
        core_mask = _fast_blur(core_mask, max(8.0, fw * 0.12), 0.5)
        fg_alpha = np.clip(
            _fast_blur((dep_orig_u8 > 22).astype(np.float32), max(8.0, fw * 0.14), 0.5),
            0.0, 1.0,
        )
        effective_head_mask = core_mask
        do_outer_hair = suppress_outer_hair

    blurred_head = _fast_blur(dep_f, sigma_head, 0.5)
    head_samples = dep_f[(core_mask > 0.5) & (dep_f > 40)]
    head_level = float(np.percentile(head_samples, 62)) if head_samples.size > 50 else 185.0
    dist_ell = ((xx - head_cx) / max(12.0, core_rx * 0.92)) ** 2 + (
        (yy - head_cy) / max(12.0, core_ry * 0.95)
    ) ** 2
    neutral_dome = np.clip(1.0 - np.clip(dist_ell, 0.0, 1.5) * 0.22, 0.0, 1.0) * head_level
    if is_closeup and jaw_pad_eff is not None:
        jaw_dome_dist = ((xx - jaw_cx) / max(12.0, jaw_rx * 1.08)) ** 2 + (
            (yy - jaw_cy) / max(12.0, jaw_ry * 1.08)
        ) ** 2
        jaw_dome = (
            np.clip(1.0 - np.clip(jaw_dome_dist, 0.0, 1.5) * 0.18, 0.0, 1.0)
            * head_level
            * 0.92
        )
        soft_dome = np.maximum(neutral_dome, jaw_dome * jaw_pad_eff)
        soft_head_val = 0.45 * blurred_head + 0.55 * soft_dome * fg_alpha
    else:
        soft_head_val = 0.55 * blurred_head + 0.45 * neutral_dome * fg_alpha

    out = dep_f.copy()
    if do_outer_hair:
        hair_zone = np.zeros((h, w), dtype=np.float32)
        cv2.ellipse(
            hair_zone,
            (int(round(head_cx)), int(round(cy + fh * 0.15))),
            (int(round(max(fw * 1.55, sh_span * 0.72))), int(round(fh * 1.65))),
            0, 0, 360, 1.0, -1,
        )
        keep_skull = np.zeros((h, w), dtype=np.float32)
        cv2.ellipse(
            keep_skull,
            (int(round(head_cx)), int(round(head_cy + fh * 0.08))),
            (int(round(fw * 0.72)), int(round(fh * 0.88))),
            0, 0, 360, 1.0, -1,
        )
        cv2.ellipse(
            keep_skull,
            (int(round(head_cx)), int(round(cy + fh * 0.85))),
            (int(round(fw * 0.32)), int(round(fh * 0.55))),
            0, 0, 360, 1.0, -1,
        )
        y_torso_top = int(round(sh_y + fh * 0.10))
        torso_w = max(fw * 0.9, sh_span * 0.52)
        cv2.rectangle(
            keep_skull,
            (max(0, int(round(head_cx - torso_w))), max(0, y_torso_top)),
            (min(w, int(round(head_cx + torso_w))), h),
            1.0, -1,
        )
        keep_skull = _fast_blur(keep_skull, max(8.0, fw * 0.12), 0.5)
        hair_wings = np.clip(hair_zone * (1.0 - keep_skull), 0.0, 1.0)
        hair_wings = _fast_blur(hair_wings, max(8.0, fw * 0.10), 0.5)
        hair_eff = hair_wings * (1.0 - protect)
        out = out * (1.0 - hair_eff * 0.92)

    head_eff = np.clip(effective_head_mask * (1.0 - protect), 0.0, 1.0)
    out = out * (1.0 - head_eff * 0.92) + soft_head_val * (head_eff * 0.92)
    return np.clip(out, 0, 255).astype(np.uint8), True


def _heavy_ambient_blur(frame_bgr):
    """Destroy facial identity cues while keeping ambient exposure and color tone."""
    import cv2
    import numpy as np

    h, w = frame_bgr.shape[:2]
    tiny_h = max(12, int(round(10 * h / max(1, w))))
    tiny = cv2.resize(frame_bgr, (10, tiny_h), interpolation=cv2.INTER_AREA)
    up = cv2.resize(tiny, (w, h), interpolation=cv2.INTER_CUBIC)
    return np.clip(_fast_blur(up.astype(np.float32), 55.0, 0.25), 0, 255).astype(np.uint8)


class _FaceBlurState:
    """Streaming state for face-desensitized style-reference video generation."""

    def __init__(self) -> None:
        self.ema_box = None
        self.miss_frames = 0
        self.consecutive_wipe_frames = 0
        self.frame_means: list[float] = []
        self.detected_frames = 0
        self.blurred_frames = 0
        self.non_dark_frames = 0


def _letterbox_edge_mask(
    frame_bgr,
    mean_threshold: float = 6.0,
    p99_threshold: float = 12.0,
    row_luma=None,
    row_p99=None,
):
    """Return a boolean mask marking only contiguous uniform near-black rows at top/bottom edges.

    Checking p99 alongside row mean ensures dimly lit subjects on dark-stage or spotlight
    backgrounds (where the full-width mean may drop below 6.0) are never treated as letterbox bars.
    """
    import numpy as np

    if row_luma is None or row_p99 is None:
        gray = frame_bgr.mean(axis=2)
        if row_luma is None:
            row_luma = gray.mean(axis=1)
        if row_p99 is None:
            row_p99 = np.percentile(gray, 99, axis=1)
    is_bar_row = (row_luma < mean_threshold) & (row_p99 < p99_threshold)
    h = len(row_luma)
    edge_rows = np.zeros((h,), dtype=bool)
    top = 0
    while top < h and is_bar_row[top]:
        edge_rows[top] = True
        top += 1
    bot = h - 1
    while bot >= top and is_bar_row[bot]:
        edge_rows[bot] = True
        bot -= 1
    return edge_rows


def _apply_face_blur_frame(frame_bgr, kps, scores, state: _FaceBlurState):
    """Apply an ambient blur oval over the primary face/neck while preserving transitions and black bars."""
    import cv2
    import numpy as np

    h, w = frame_bgr.shape[:2]
    gray = frame_bgr.mean(axis=2)
    row_luma = gray.mean(axis=1)
    row_p99 = np.percentile(gray, 99, axis=1)
    mean_luma = float(row_luma.mean())

    detected = False
    if kps is not None and scores is not None and kps.shape[0] >= 92 and scores.shape[0] >= 92:
        face_sc = scores[24:92]
        valid_f = face_sc > 0.28
        if int(valid_f.sum()) >= 18:
            pts = kps[24:92][valid_f]
            x0, y0 = float(pts[:, 0].min()), float(pts[:, 1].min())
            x1, y1 = float(pts[:, 0].max()), float(pts[:, 1].max())
            box = (
                (x0 + x1) * 0.5,
                (y0 + y1) * 0.5,
                max(40.0, x1 - x0),
                max(40.0, y1 - y0),
            )
            if state.ema_box is None:
                state.ema_box = box
            else:
                a = 0.35
                state.ema_box = tuple(a * box[k] + (1.0 - a) * state.ema_box[k] for k in range(4))
            state.miss_frames = 0
            state.consecutive_wipe_frames = 0
            state.detected_frames += 1
            detected = True

    if (
        mean_luma >= STYLE_BLUR_NON_DARK_LUMA
        or bool((row_p99 >= STYLE_BLUR_NON_DARK_LUMA).any())
        or detected
    ):
        state.non_dark_frames += 1

    if not detected:
        state.miss_frames += 1
        # Keep short bright arm-wipe transition frames sharp without contaminating the luminance baseline;
        # bound consecutive skips so a cut into a bright shot resets the baseline instead of freezing unblurred.
        if (
            len(state.frame_means) >= 5
            and state.consecutive_wipe_frames < STYLE_BLUR_MAX_WIPE_FRAMES
            and mean_luma > (float(np.median(state.frame_means)) + STYLE_BLUR_WIPE_DELTA_LUMA)
        ):
            state.consecutive_wipe_frames += 1
            return frame_bgr, False
        if state.consecutive_wipe_frames >= STYLE_BLUR_MAX_WIPE_FRAMES:
            state.frame_means.clear()
        state.consecutive_wipe_frames = 0
    else:
        state.consecutive_wipe_frames = 0

    state.frame_means.append(mean_luma)
    if len(state.frame_means) > 90:
        state.frame_means.pop(0)

    if state.ema_box is None or state.miss_frames > STYLE_BLUR_MAX_HOLD_FRAMES:
        return frame_bgr, False

    cx, cy, fw, fh = state.ema_box
    mask = np.zeros((h, w), dtype=np.float32)
    cv2.ellipse(
        mask,
        (int(round(cx)), int(round(cy + fh * 0.04))),
        (int(round(fw * 0.78)), int(round(fh * 0.88))),
        0, 0, 360, 1.0, -1,
    )
    if kps is not None and scores is not None and kps.shape[0] >= 6 and scores.shape[0] >= 6:
        sh_ys = [float(kps[j, 1]) for j in (2, 5) if scores[j] > 0.35]
        if sh_ys:
            sh_y = min(float(h), float(np.mean(sh_ys)))
            neck_top = cy + fh * 0.55
            if sh_y > neck_top + 4.0:
                neck_cy = (neck_top + sh_y) * 0.5
                neck_ry = max(8.0, (sh_y - neck_top) * 0.55)
                cv2.ellipse(
                    mask,
                    (int(round(cx)), int(round(neck_cy))),
                    (int(round(fw * 0.58)), int(round(neck_ry))),
                    0, 0, 360, 0.95, -1,
                )
    mask = np.clip(_fast_blur(mask, max(20.0, fw * 0.10), 0.5), 0.0, 1.0)

    core = np.zeros((h, w), dtype=np.float32)
    cv2.ellipse(
        core,
        (int(round(cx)), int(round(cy + fh * 0.02))),
        (int(round(fw * 0.62)), int(round(fh * 0.70))),
        0, 0, 360, 1.0, -1,
    )
    mask = np.maximum(mask, core)

    edge_bars = _letterbox_edge_mask(frame_bgr, row_luma=row_luma, row_p99=row_p99)
    if edge_bars.any():
        mask[edge_bars, :] = 0.0

    blurred = _heavy_ambient_blur(frame_bgr)
    m3 = mask[:, :, None]
    comp = (
        frame_bgr.astype(np.float32) * (1.0 - m3) + blurred.astype(np.float32) * m3
    ).clip(0, 255).astype(np.uint8)
    state.blurred_frames += 1
    return comp, True


def _style_blur_coverage_sufficient(state: _FaceBlurState) -> bool:
    """Fail closed when too few visible non-black frames received face desensitization."""
    if state.non_dark_frames <= 0:
        return False
    denom = max(state.non_dark_frames, state.detected_frames)
    return (
        state.detected_frames >= STYLE_BLUR_MIN_FACE_FRAMES
        and (state.detected_frames / denom) >= STYLE_BLUR_MIN_DETECTION_RATIO
        and (state.blurred_frames / denom) >= STYLE_BLUR_MIN_COVERED_RATIO
    )


def _build_multipart_response(
    driver_bytes: bytes, style_bytes: bytes | None, boundary: str
) -> bytes:
    """Encode driver MP4 and optional face-blurred style MP4 as multipart/mixed."""
    parts = [
        (
            f"--{boundary}\r\n"
            f'Content-Disposition: form-data; name="driver"; filename="driver.mp4"\r\n'
            f"Content-Type: video/mp4\r\n"
            f"Content-Length: {len(driver_bytes)}\r\n"
            f"\r\n"
        ).encode("ascii"),
        driver_bytes,
        b"\r\n",
    ]
    if style_bytes is not None:
        parts.extend(
            [
                (
                    f"--{boundary}\r\n"
                    f'Content-Disposition: form-data; name="style"; filename="face_blur.mp4"\r\n'
                    f"Content-Type: video/mp4\r\n"
                    f"Content-Length: {len(style_bytes)}\r\n"
                    f"\r\n"
                ).encode("ascii"),
                style_bytes,
                b"\r\n",
            ]
        )
    parts.append(f"--{boundary}--\r\n".encode("ascii"))
    return b"".join(parts)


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
    timeout=420,
    enable_memory_snapshot=True,
    experimental_options={"enable_gpu_snapshot": True},
)
class DepthVideoService:
    @modal.enter(snap=True)
    def load_model(self) -> None:
        import numpy as np
        import torch
        from rtmlib import Wholebody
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

        self.wholebody = Wholebody(
            det=os.path.join(RTMLIB_DIR, DET_MODEL_NAME),
            det_input_size=(640, 640),
            pose=os.path.join(RTMLIB_DIR, POSE_MODEL_NAME),
            pose_input_size=(192, 256),
            to_openpose=True,
            backend="onnxruntime",
            device="cuda" if self.device == "cuda" else "cpu",
        )
        _ = self.wholebody(np.zeros((256, 256, 3), dtype=np.uint8))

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
        style_out_path: str | None = None,
        smoothing: float,
        subject_boost: float,
        bg_crush: float,
        gamma: float,
        invert: bool,
        preserve_audio: bool,
        soft_head: bool,
        suppress_outer_hair: bool,
        closeup_pose_fallback: bool,
        return_face_blur_style: bool = False,
        output_max_short_side: int = DEFAULT_OUTPUT_MAX_SHORT_SIDE,
        output_crf: int = DEFAULT_OUTPUT_CRF,
        batch_size: int,
    ) -> tuple[
        float, float, float, float, float, float, int, int, int, int, int, int, int, str, str, float, bool
    ]:
        import cv2
        import numpy as np
        import torch

        t_probe = time.perf_counter()
        fps_str, has_audio = _probe_video_timing(in_path)

        cap = cv2.VideoCapture(in_path)
        proc = None
        stderr_thread = None
        stderr_chunks: list[bytes] = []
        style_proc = None
        style_stderr_thread = None
        style_stderr_chunks: list[bytes] = []
        style_rc = -1
        style_active = bool(return_face_blur_style and style_out_path)
        blur_state = _FaceBlurState()
        style_blur_ms = 0.0
        alpha = 1.0 - (smoothing / 100.0) * 0.95
        prev_depth = None
        frame_count = 0
        soft_head_frames = 0
        decode_ms = (time.perf_counter() - t_probe) * 1000.0
        infer_ms = 0.0
        pose_ms = 0.0
        postprocess_ms = 0.0
        encode_ms = 0.0
        rc = -1
        head_state = _SoftHeadState()
        driver_mode = "depth"
        median_face_ratio = 0.0

        def _detect_primary_smoothed(frame_bgr):
            kps_all, sc_all = self.wholebody(frame_bgr)
            p, s = _pick_primary_person(kps_all, sc_all, even_w, even_h, head_state.prev_center)
            if p is None:
                p = np.zeros((134, 2), dtype=np.float32)
                s = np.zeros((134,), dtype=np.float32)
            else:
                valid = s[:18] > 0.25
                if valid.any():
                    pts = p[:18][valid]
                    head_state.prev_center = (
                        float(pts[:, 0].mean()),
                        float(pts[:, 1].mean()),
                    )
            return head_state.smooth(p, s)

        def _write_style_frame(frame_bgr, p_sm, s_sm) -> None:
            nonlocal style_blur_ms, style_active
            if not style_active or style_proc is None or style_proc.stdin is None:
                return
            t_sb0 = time.perf_counter()
            blurred_bgr, _ = _apply_face_blur_frame(frame_bgr, p_sm, s_sm, blur_state)
            style_blur_ms += (time.perf_counter() - t_sb0) * 1000.0
            try:
                style_proc.stdin.write(blurred_bgr.tobytes())
            except OSError:
                style_active = False

        try:
            if not cap.isOpened():
                raise ValueError("Failed to open video with OpenCV")

            ok, first_bgr = cap.read()
            if not ok or first_bgr is None:
                raise ValueError("No video frames decoded")

            # Derive output dimensions from the OpenCV auto-oriented decoded frame so
            # 90/270-degree rotated mobile portraits are preserved rather than squashed.
            src_w = int(first_bgr.shape[1])
            src_h = int(first_bgr.shape[0])
            even_w, even_h = _compute_output_dimensions(
                src_w, src_h, max_short_side=output_max_short_side
            )

            if first_bgr.shape[1] != even_w or first_bgr.shape[0] != even_h:
                interp = (
                    cv2.INTER_AREA
                    if (even_w < first_bgr.shape[1] or even_h < first_bgr.shape[0])
                    else cv2.INTER_LINEAR
                )
                first_bgr = cv2.resize(first_bgr, (even_w, even_h), interpolation=interp)

            if closeup_pose_fallback:
                t_shot0 = time.perf_counter()
                median_face_ratio, valid_samples = _probe_closeup_face_ratio(
                    in_path, self.wholebody, even_w, even_h
                )
                pose_ms += (time.perf_counter() - t_shot0) * 1000.0
                if (
                    valid_samples >= CLOSEUP_POSE_MIN_VALID_SAMPLES
                    and median_face_ratio >= CLOSEUP_POSE_FACE_RATIO_THRESHOLD
                ):
                    driver_mode = "pose"

            proc_h, proc_w = 0, 0
            if driver_mode == "depth":
                first_rgb = cv2.cvtColor(first_bgr, cv2.COLOR_BGR2RGB)
                proc_hw = self.processor(images=[first_rgb], return_tensors="pt")["pixel_values"].shape[
                    -2:
                ]
                proc_h, proc_w = int(proc_hw[0]), int(proc_hw[1])

            raw_pix_fmt = "bgr24" if driver_mode == "pose" else "gray"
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
                raw_pix_fmt,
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
                        str(output_crf),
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
                        str(output_crf),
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

            if style_active and style_out_path is not None:
                style_cmd = [
                    "ffmpeg",
                    "-y",
                    "-loglevel",
                    "error",
                    "-f",
                    "rawvideo",
                    "-vcodec",
                    "rawvideo",
                    "-pix_fmt",
                    "bgr24",
                    "-s",
                    f"{even_w}x{even_h}",
                    "-r",
                    fps_str,
                    "-i",
                    "pipe:0",
                    "-c:v",
                    "libx264",
                    "-preset",
                    "fast",
                    "-crf",
                    str(output_crf),
                    "-pix_fmt",
                    "yuv420p",
                    "-an",
                    "-movflags",
                    "+faststart",
                    style_out_path,
                ]
                try:
                    style_proc = subprocess.Popen(
                        style_cmd, stdin=subprocess.PIPE, stderr=subprocess.PIPE
                    )

                    def _drain_style_stderr() -> None:
                        assert style_proc is not None
                        if style_proc.stderr is not None:
                            while True:
                                chunk = style_proc.stderr.read(4096)
                                if not chunk:
                                    break
                                style_stderr_chunks.append(chunk)

                    style_stderr_thread = threading.Thread(
                        target=_drain_style_stderr, daemon=True
                    )
                    style_stderr_thread.start()
                except OSError:
                    style_proc = None
                    style_active = False

            def _flush_batch(batch: list) -> None:
                nonlocal prev_depth, infer_ms, pose_ms, postprocess_ms, encode_ms, soft_head_frames
                if driver_mode == "pose":
                    t_pose0 = time.perf_counter()
                    skeletons = []
                    pose_results = []
                    for frame_bgr in batch:
                        p_sm, s_sm = _detect_primary_smoothed(frame_bgr)
                        pose_results.append((p_sm, s_sm))
                        skeletons.append(_render_pose_skeleton_frame(p_sm, s_sm, even_w, even_h))
                        soft_head_frames += 1
                    pose_ms += (time.perf_counter() - t_pose0) * 1000.0
                    if style_active:
                        for frame_bgr, (p_sm, s_sm) in zip(batch, pose_results):
                            _write_style_frame(frame_bgr, p_sm, s_sm)
                    t_enc0 = time.perf_counter()
                    assert proc is not None and proc.stdin is not None
                    for skel in skeletons:
                        proc.stdin.write(skel.tobytes())
                    encode_ms += (time.perf_counter() - t_enc0) * 1000.0
                    return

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

                soft_head_carve_enabled = os.environ.get(
                    "DEPTH_ENABLE_SOFT_HEAD_CARVE", ""
                ).strip().lower() in ("1", "true", "yes")
                need_soft_carve = soft_head and soft_head_carve_enabled
                if need_soft_carve or style_active:
                    t_pose0 = time.perf_counter()
                    pose_results = [_detect_primary_smoothed(frame_bgr) for frame_bgr in batch]
                    pose_ms += (time.perf_counter() - t_pose0) * 1000.0

                    if need_soft_carve:
                        softened = []
                        for k, (p_sm, s_sm) in enumerate(pose_results):
                            frame_soft, applied = _apply_soft_head_frame(
                                out_u8[k],
                                p_sm,
                                s_sm,
                                head_state,
                                suppress_outer_hair=suppress_outer_hair,
                            )
                            if applied:
                                soft_head_frames += 1
                            softened.append(frame_soft)
                        out_u8 = np.stack(softened, axis=0)

                    if style_active:
                        for frame_bgr, (p_sm, s_sm) in zip(batch, pose_results):
                            _write_style_frame(frame_bgr, p_sm, s_sm)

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
                        interp = (
                            cv2.INTER_AREA
                            if (even_w < frame_bgr.shape[1] or even_h < frame_bgr.shape[0])
                            else cv2.INTER_LINEAR
                        )
                        frame_bgr = cv2.resize(frame_bgr, (even_w, even_h), interpolation=interp)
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
            if style_proc is not None:
                if style_proc.stdin is not None:
                    try:
                        style_proc.stdin.close()
                    except OSError:
                        pass
                style_rc = style_proc.wait()
            if style_stderr_thread is not None:
                style_stderr_thread.join(timeout=5.0)
            encode_ms += (time.perf_counter() - t_fin) * 1000.0

        if rc != 0:
            err_msg = b"".join(stderr_chunks).decode("utf-8", errors="replace")
            raise RuntimeError(f"ffmpeg encode failed: {err_msg}")

        style_included = False
        if style_out_path is not None:
            if (
                style_active
                and style_rc == 0
                and os.path.exists(style_out_path)
                and os.path.getsize(style_out_path) > 0
                and _style_blur_coverage_sufficient(blur_state)
            ):
                style_included = True
            elif os.path.exists(style_out_path):
                try:
                    os.remove(style_out_path)
                except OSError:
                    pass

        return (
            decode_ms,
            infer_ms,
            pose_ms,
            postprocess_ms,
            encode_ms,
            style_blur_ms,
            frame_count,
            soft_head_frames,
            blur_state.blurred_frames,
            src_w,
            src_h,
            even_w,
            even_h,
            fps_str,
            driver_mode,
            median_face_ratio,
            style_included,
        )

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
            soft_head = bool(payload.get("soft_head", False))
            suppress_outer_hair = bool(payload.get("suppress_outer_hair", False))
            closeup_pose_fallback = bool(payload.get("closeup_pose_fallback", False))
            return_face_blur_style = bool(payload.get("return_face_blur_style", False))
            output_max_short_side = _clamp_output_max_short_side(
                payload.get("output_max_short_side")
            )
            output_crf = _clamp_output_crf(payload.get("output_crf"))
            batch_size = max(1, min(32, int(payload.get("batch_size", 24))))
        except (TypeError, ValueError) as exc:
            return JSONResponse({"error": f"Invalid request payload: {exc}"}, status_code=400)

        allow_http_dev = os.environ.get("DEPTH_ALLOW_HTTP_DEV", "").strip().lower() in (
            "1",
            "true",
            "yes",
        )

        t_start = time.perf_counter()
        style_bytes: bytes | None = None
        with tempfile.TemporaryDirectory() as tmpdir:
            in_path = os.path.join(tmpdir, "input.mp4")
            out_path = os.path.join(tmpdir, "depth.mp4")
            style_out_path = os.path.join(tmpdir, "style_blur.mp4") if return_face_blur_style else None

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
                    pose_ms,
                    postprocess_ms,
                    encode_ms,
                    style_blur_ms,
                    frame_count,
                    soft_head_frames,
                    style_blur_frames,
                    src_w,
                    src_h,
                    even_w,
                    even_h,
                    fps_str,
                    driver_mode,
                    median_face_ratio,
                    style_included,
                ) = await asyncio.to_thread(
                    self._process_video_sync,
                    in_path,
                    out_path,
                    style_out_path=style_out_path,
                    smoothing=smoothing,
                    subject_boost=subject_boost,
                    bg_crush=bg_crush,
                    gamma=gamma,
                    invert=invert,
                    preserve_audio=preserve_audio,
                    soft_head=soft_head,
                    suppress_outer_hair=suppress_outer_hair,
                    closeup_pose_fallback=closeup_pose_fallback,
                    return_face_blur_style=return_face_blur_style,
                    output_max_short_side=output_max_short_side,
                    output_crf=output_crf,
                    batch_size=batch_size,
                )
            except (ValueError, subprocess.CalledProcessError) as exc:
                return JSONResponse({"error": f"Invalid input video: {exc}"}, status_code=400)
            except Exception as exc:
                return JSONResponse({"error": str(exc)}, status_code=500)

            with open(out_path, "rb") as f:
                mp4_bytes = f.read()
            if (
                style_included
                and style_out_path is not None
                and os.path.exists(style_out_path)
                and os.path.getsize(style_out_path) <= MAX_VIDEO_BYTES
            ):
                with open(style_out_path, "rb") as f:
                    style_bytes = f.read()
            total_ms = (time.perf_counter() - t_start) * 1000.0

        self.req_seq += 1
        headers = {
            "X-Download-Ms": f"{download_ms:.1f}",
            "X-Decode-Ms": f"{decode_ms:.1f}",
            "X-Depth-Infer-Ms": f"{infer_ms:.1f}",
            "X-Pose-Infer-Ms": f"{pose_ms:.1f}",
            "X-Postprocess-Ms": f"{postprocess_ms:.1f}",
            "X-Encode-Ms": f"{encode_ms:.1f}",
            "X-Style-Blur-Ms": f"{style_blur_ms:.1f}",
            "X-Total-Ms": f"{total_ms:.1f}",
            "X-Frame-Count": str(frame_count),
            "X-Soft-Head": "true" if soft_head else "false",
            "X-Suppress-Outer-Hair": "true" if suppress_outer_hair else "false",
            "X-Soft-Head-Frames": str(soft_head_frames),
            "X-Style-Video-Included": "true" if style_bytes is not None else "false",
            "X-Style-Blur-Frames": str(style_blur_frames),
            "X-Motion-Driver": driver_mode,
            "X-Median-Face-Ratio": f"{median_face_ratio:.3f}",
            "X-Source-Resolution": f"{src_w}x{src_h}",
            "X-Video-Resolution": f"{even_w}x{even_h}",
            "X-Output-Crf": str(output_crf),
            "X-Video-FPS": fps_str,
            "X-Model": MODEL_ID,
            "X-Gpu": "L4",
            "X-Snapshot-Mode": "gpu",
            "X-Restore-Id": self.restore_id,
            "X-Req-Seq": str(self.req_seq),
            "X-Snap-Load-Ms": f"{self.snap_load_ms:.1f}",
            "X-Snap-Age-S": f"{time.time() - self.snap_created_at:.1f}",
        }
        if not return_face_blur_style:
            return Response(content=mp4_bytes, media_type="video/mp4", headers=headers)
        import uuid

        boundary = f"omnimux-{uuid.uuid4().hex}"
        body = _build_multipart_response(mp4_bytes, style_bytes, boundary)
        return Response(
            content=body,
            media_type=f"multipart/mixed; boundary={boundary}",
            headers=headers,
        )
