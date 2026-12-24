"""Serverless GPU post-generation face-lock sidecar (Modal).

Applies pinned FaceFusion (hyperswap_1c_256 + xseg_2 occlusion + bisenet_resnet_34
parsing + gentle gfpgan_1.4 blending) on L4 CUDA to lock facial identity back to the
target character reference portrait while preserving hands, occlusions, and lighting.
"""

from collections import deque
from urllib.parse import urljoin, urlparse
import asyncio
import hmac
import ipaddress
import os
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time

import modal

try:
    from fastapi import Request
except ImportError:
    from typing import Any as Request

APP_NAME = "omnimux-face-lock"
DEFAULT_SECRET_NAME = "omnimux-face-lock-secret"
FACEFUSION_DIR = "/opt/facefusion"
FACEFUSION_COMMIT = "816ece1dace81bb70ba670e35f5cc997dfb490a0"
SWAPPER_MODEL = "hyperswap_1c_256"
ENHANCER_MODEL = "gfpgan_1.4"
DETECTOR_MODEL = "yolo_face"
OCCLUDER_MODEL = "xseg_2"
PARSER_MODEL = "bisenet_resnet_34"
MAX_VIDEO_BYTES = 200 * 1024 * 1024
MAX_IMAGE_BYTES = 25 * 1024 * 1024
MAX_REDIRECTS = 5

_SECRET_NAME = os.environ.get("FACE_LOCK_SERVICE_MODAL_SECRET", DEFAULT_SECRET_NAME).strip()
_CLS_SECRETS = [modal.Secret.from_name(_SECRET_NAME)] if _SECRET_NAME else []


def bake_models() -> None:
    """Pre-download and hash-verify the exact FaceFusion models required at runtime."""
    import onnxruntime as ort

    if "CUDAExecutionProvider" not in ort.get_available_providers():
        raise RuntimeError(
            f"CUDAExecutionProvider missing from onnxruntime: {ort.get_available_providers()}"
        )
    sys.path.insert(0, FACEFUSION_DIR)
    os.chdir(FACEFUSION_DIR)

    from facefusion import (
        content_analyser,
        download,
        face_classifier,
        face_detector,
        face_landmarker,
        face_masker,
        face_recognizer,
        state_manager,
        voice_extractor,
    )
    from facefusion.processors.modules.face_enhancer import core as face_enhancer_core
    from facefusion.processors.modules.face_swapper import core as face_swapper_core

    state_manager.init_item("download_providers", ["github", "huggingface"])
    state_manager.init_item("download_scope", "full")
    state_manager.init_item("face_detector_model", DETECTOR_MODEL)
    state_manager.init_item("face_landmarker_model", "2dfan4")
    state_manager.init_item("face_occluder_model", OCCLUDER_MODEL)
    state_manager.init_item("face_parser_model", PARSER_MODEL)
    state_manager.init_item("face_swapper_model", SWAPPER_MODEL)
    state_manager.init_item("face_enhancer_model", ENHANCER_MODEL)
    state_manager.init_item("voice_extractor_model", "kim_vocal_2")

    model_sets = [
        face_detector.create_static_model_set("full")[DETECTOR_MODEL],
        face_landmarker.create_static_model_set("full")["2dfan4"],
        face_landmarker.create_static_model_set("full")["fan_68_5"],
        face_classifier.create_static_model_set("full")["fairface"],
        face_recognizer.create_static_model_set("full")["arcface"],
        face_masker.create_static_model_set("full")[OCCLUDER_MODEL],
        face_masker.create_static_model_set("full")[PARSER_MODEL],
        face_swapper_core.create_static_model_set("full")[SWAPPER_MODEL],
        face_enhancer_core.create_static_model_set("full")[ENHANCER_MODEL],
        voice_extractor.create_static_model_set("full")["kim_vocal_2"],
    ]
    ca_set = content_analyser.create_static_model_set("full")
    for key in ca_set:
        model_sets.append(ca_set[key])

    for mset in model_sets:
        hashes = mset.get("hashes")
        sources = mset.get("sources")
        if hashes:
            ok = download.conditional_download_hashes(hashes)
            if not ok:
                raise RuntimeError(f"Failed downloading model hashes: {list(hashes.keys())}")
        if sources:
            ok = download.conditional_download_sources(sources)
            if not ok:
                raise RuntimeError(f"Failed downloading model sources: {list(sources.keys())}")

    models_dir = os.path.join(FACEFUSION_DIR, ".assets", "models")
    required_files = [
        "hyperswap_1c_256.onnx",
        "gfpgan_1.4.onnx",
        "yoloface_8n.onnx",
        "2dfan4.onnx",
        "arcface_w600k_r50.onnx",
        "xseg_2.onnx",
        "bisenet_resnet_34.onnx",
    ]
    missing = [f for f in required_files if not os.path.exists(os.path.join(models_dir, f))]
    if missing:
        raise RuntimeError(f"Missing baked FaceFusion models: {missing}")


image = (
    modal.Image.from_registry(
        "nvidia/cuda:12.4.1-cudnn-runtime-ubuntu22.04", add_python="3.12"
    )
    .apt_install("git", "libgl1", "libglib2.0-0", "curl", "xz-utils", "ca-certificates")
    .run_commands(
        # FaceFusion requires FFmpeg >= 5.1 (-fps_mode passthrough); Ubuntu 22.04 apt ships 4.4.
        "curl -fsSL https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/download/latest/ffmpeg-n8.1-latest-linux64-gpl-8.1.tar.xz -o /tmp/ffmpeg.tar.xz",
        "rm -rf /tmp/ffmpeg-extract && mkdir -p /tmp/ffmpeg-extract",
        "tar -xJf /tmp/ffmpeg.tar.xz -C /tmp/ffmpeg-extract --strip-components=1",
        "cp /tmp/ffmpeg-extract/bin/ffmpeg /tmp/ffmpeg-extract/bin/ffprobe /usr/local/bin/",
        "chmod +x /usr/local/bin/ffmpeg /usr/local/bin/ffprobe",
        "rm -rf /tmp/ffmpeg.tar.xz /tmp/ffmpeg-extract",
        "ffmpeg -version | head -n 1 && ffprobe -version | head -n 1",
        f"git clone --no-checkout https://github.com/facefusion/facefusion.git {FACEFUSION_DIR}",
        f"git -C {FACEFUSION_DIR} checkout {FACEFUSION_COMMIT}",
        # Default cuDNN exhaustive search stalls across 10+ ONNX models on L4 + cuDNN 9 cold subprocesses.
        f"python3 -c \"p='{FACEFUSION_DIR}/facefusion/execution.py'; s=open(p).read(); assert \\\"return 'EXHAUSTIVE'\\\" in s; open(p,'w').write(s.replace(\\\"return 'EXHAUSTIVE'\\\", \\\"return 'HEURISTIC'\\\", 1))\"",
        f"grep -q \"return 'HEURISTIC'\" {FACEFUSION_DIR}/facefusion/execution.py",
    )
    .pip_install(
        "numpy==2.5.5",
        "onnx==1.23.2",
        "opencv-python-headless==5.1.0.95",
        "tqdm==4.70.1",
        "scipy==1.18.1",
        "gradio==5.50.0",
        "gradio-rangeslider==0.0.8",
        "fastapi[standard]>=0.115.0",
        "httpx>=0.27.0",
        "python-multipart>=0.0.9",
    )
    .run_commands(
        "pip uninstall -y onnxruntime || true",
        # Align with FaceFusion installer.py cuda@12 matrix (1.32.0 requires CUDA 13).
        "pip install --no-cache-dir 'onnxruntime-gpu==1.24.4'",
    )
    .run_function(bake_models)
)

app = modal.App(APP_NAME)


def _validate_public_url(raw_url: str, *, label: str, allow_http: bool = False) -> str:
    url = (raw_url or "").strip()
    if not url or len(url) > 2048:
        raise ValueError(f"Missing or oversized {label}")
    parsed = urlparse(url)
    allowed_schemes = ("https", "http") if allow_http else ("https",)
    if parsed.scheme.lower() not in allowed_schemes:
        raise ValueError(f"{label} must use https")
    if parsed.username is not None or parsed.password is not None:
        raise ValueError(f"{label} must not contain credentials")
    host = parsed.hostname
    if not host:
        raise ValueError(f"{label} hostname is required")

    try:
        ips = [ipaddress.ip_address(host)]
    except ValueError:
        try:
            infos = socket.getaddrinfo(host, None, type=socket.SOCK_STREAM)
        except OSError as exc:
            raise ValueError(f"Failed to resolve host {host}") from exc
        ips = [ipaddress.ip_address(info[4][0].split("%", 1)[0]) for info in infos]
    if not ips:
        raise ValueError(f"{label} resolved to no IP addresses")
    for ip_obj in ips:
        if not ip_obj.is_global or ip_obj.is_multicast or ip_obj.is_reserved:
            raise ValueError(f"Blocked non-public IP for {label}: {ip_obj}")
    return url


async def _download_safe(raw_url: str, out_path: str, *, label: str, max_bytes: int, allow_http: bool) -> int:
    import httpx

    current_url = _validate_public_url(raw_url, label=label, allow_http=allow_http)
    async with httpx.AsyncClient(follow_redirects=False, timeout=60.0) as client:
        for _ in range(MAX_REDIRECTS + 1):
            async with client.stream("GET", current_url) as resp:
                if resp.status_code in (301, 302, 303, 307, 308):
                    location = resp.headers.get("location", "").strip()
                    if not location:
                        raise ValueError("Redirect missing Location header")
                    current_url = _validate_public_url(
                        urljoin(current_url, location), label=label, allow_http=allow_http
                    )
                    continue
                if resp.status_code >= 400:
                    raise RuntimeError(f"Failed downloading {label}: HTTP {resp.status_code}")
                content_len = resp.headers.get("content-length")
                if content_len:
                    try:
                        parsed_len = int(content_len)
                    except ValueError:
                        parsed_len = 0
                    if parsed_len > max_bytes:
                        raise ValueError(f"{label} exceeds size limit")
                total = 0
                with open(out_path, "wb") as f:
                    async for chunk in resp.aiter_bytes():
                        total += len(chunk)
                        if total > max_bytes:
                            raise ValueError(f"{label} exceeds size limit")
                        f.write(chunk)
                if total == 0:
                    raise ValueError(f"Downloaded {label} is empty")
                return total
    raise ValueError(f"Too many redirects downloading {label}")


def _guess_image_ext(path_or_name: str, content_type: str = "") -> str:
    ct = (content_type or "").lower()
    if "png" in ct or path_or_name.lower().endswith(".png"):
        return ".png"
    if "webp" in ct or path_or_name.lower().endswith(".webp"):
        return ".webp"
    return ".jpg"


def _clamp_float(raw, default: float, lo: float, hi: float) -> float:
    if raw is None or str(raw).strip() == "":
        return default
    return max(lo, min(hi, float(raw)))


@app.cls(
    image=image,
    gpu="L4",
    secrets=_CLS_SECRETS,
    scaledown_window=120,
    timeout=300,
    enable_memory_snapshot=True,
)
class FaceLockService:
    @modal.enter(snap=True)
    def prepare_runtime(self) -> None:
        self.req_seq = 0

    @modal.enter(snap=False)
    def on_restore(self) -> None:
        import uuid

        self.restore_id = uuid.uuid4().hex[:8]
        self.restored_at = time.time()
        probe_model = os.path.join(FACEFUSION_DIR, ".assets", "models", "yoloface_8n.onnx")
        probe_code = (
            "import json, onnxruntime as ort; "
            f"s = ort.InferenceSession({probe_model!r}, providers=['CUDAExecutionProvider', 'CPUExecutionProvider']); "
            "print(json.dumps({'ort': ort.__version__, 'providers': s.get_providers()}))"
        )
        res = subprocess.run(
            [sys.executable, "-c", probe_code],
            capture_output=True,
            text=True,
            timeout=30,
        )
        if res.returncode != 0:
            raise RuntimeError(f"CUDA probe subprocess failed ({res.returncode}): {(res.stderr or res.stdout)[-800:]}")
        out_line = (res.stdout or "").strip().splitlines()[-1]
        print(f"[face-lock] restore={self.restore_id} probe={out_line}", flush=True)
        if "CUDAExecutionProvider" not in out_line:
            raise RuntimeError(f"CUDAExecutionProvider failed to initialize on runtime GPU: {out_line}")

    def _source_has_face(self, source_path: str) -> bool:
        """Quick face presence check via OpenCV / FaceFusion yolo_face on CPU."""
        check_code = (
            "import os, sys;"
            f"sys.path.insert(0, {FACEFUSION_DIR!r});"
            f"os.chdir({FACEFUSION_DIR!r});"
            "from facefusion import face_detector, state_manager, vision;"
            f"state_manager.init_item('face_detector_model', {DETECTOR_MODEL!r});"
            "state_manager.init_item('face_detector_size', '640x640');"
            "state_manager.init_item('face_detector_angles', [0]);"
            "state_manager.init_item('face_detector_score', 0.35);"
            "state_manager.init_item('face_detector_margin', [0, 0, 0, 0]);"
            "state_manager.init_item('execution_providers', ['cpu']);"
            "state_manager.init_item('execution_device_ids', [0]);"
            "state_manager.init_item('download_providers', []);"
            f"img = vision.read_static_image({source_path!r});"
            "bboxes, _, _ = face_detector.detect_faces(img) if img is not None else ([], [], []);"
            "print(len(bboxes))"
        )
        res = subprocess.run(
            [sys.executable, "-c", check_code],
            cwd=FACEFUSION_DIR,
            capture_output=True,
            text=True,
            timeout=30,
        )
        if res.returncode != 0:
            return True  # Do not wrongly skip if precheck script fails; let main run decide.
        tail = (res.stdout or "").strip().splitlines()
        if not tail:
            return True
        try:
            return int(tail[-1]) > 0
        except ValueError:
            return True

    def _run_face_lock_sync(
        self,
        source_path: str,
        in_video_path: str,
        out_video_path: str,
        tmpdir: str,
        *,
        swapper_weight: float,
        enhancer_blend: int,
        mask_blur: float,
    ) -> tuple[str, float]:
        t_pre = time.perf_counter()
        print("[face-lock] start precheck", flush=True)
        has_face = self._source_has_face(source_path)
        print(f"[face-lock] precheck={has_face} ms={(time.perf_counter() - t_pre) * 1000.0:.1f}", flush=True)
        if not has_face:
            return "skipped_no_source_face", 0.0

        t0 = time.perf_counter()
        ff_tmp = os.path.join(tmpdir, "ff_tmp")
        ff_jobs = os.path.join(tmpdir, "ff_jobs")
        os.makedirs(ff_tmp, exist_ok=True)
        os.makedirs(ff_jobs, exist_ok=True)

        cmd = [
            sys.executable,
            "facefusion.py",
            "headless-run",
            "--temp-path", ff_tmp,
            "--jobs-path", ff_jobs,
            "-s", source_path,
            "-t", in_video_path,
            "-o", out_video_path,
            "--processors", "face_swapper", "face_enhancer",
            "--face-swapper-model", SWAPPER_MODEL,
            "--face-swapper-pixel-boost", "512x512",
            "--face-swapper-weight", f"{swapper_weight:.2f}",
            "--face-enhancer-model", ENHANCER_MODEL,
            "--face-enhancer-blend", str(enhancer_blend),
            "--face-enhancer-weight", "0.50",
            "--face-detector-model", DETECTOR_MODEL,
            "--face-detector-score", "0.40",
            "--face-selector-mode", "one",
            "--face-selector-order", "large-small",
            "--face-occluder-model", OCCLUDER_MODEL,
            "--face-parser-model", PARSER_MODEL,
            "--face-mask-types", "box", "occlusion", "region",
            "--face-mask-blur", f"{mask_blur:.2f}",
            "--face-mask-padding", "0", "0", "0", "0",
            "--output-video-encoder", "libx264",
            "--output-video-preset", "fast",
            "--output-video-quality", "85",
            "--execution-providers", "cuda",
            "--execution-thread-count", "4",
            "--download-providers", "github",
            "--log-level", "info",
        ]
        env = os.environ.copy()
        env["CUDA_MODULE_LOADING"] = "LAZY"
        proc = subprocess.Popen(
            cmd,
            cwd=FACEFUSION_DIR,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            bufsize=1,
            start_new_session=True,
        )
        timed_out = threading.Event()

        def _kill_proc() -> None:
            timed_out.set()
            if proc.poll() is None:
                try:
                    os.killpg(proc.pid, signal.SIGTERM)
                except OSError:
                    pass
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    try:
                        os.killpg(proc.pid, signal.SIGKILL)
                    except OSError:
                        pass

        timer = threading.Timer(210.0, _kill_proc)
        timer.start()
        tail: deque[str] = deque(maxlen=80)
        try:
            assert proc.stdout is not None
            for raw_line in proc.stdout:
                line = raw_line.rstrip("\r\n")
                if line:
                    tail.append(line)
                    print(f"[face-lock] {line}", flush=True)
            rc = proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            _kill_proc()
            rc = proc.wait(timeout=10)
        finally:
            timer.cancel()
            if proc.stdout is not None:
                try:
                    proc.stdout.close()
                except OSError:
                    pass

        swap_ms = (time.perf_counter() - t0) * 1000.0
        if timed_out.is_set():
            err_tail = "\n".join(tail)[-1600:]
            raise RuntimeError(f"FaceFusion timed out after 210s: {err_tail}")
        if rc != 0 or not os.path.exists(out_video_path) or os.path.getsize(out_video_path) == 0:
            err_tail = "\n".join(tail)[-1600:]
            raise RuntimeError(f"FaceFusion exited {rc}: {err_tail}")
        print(f"[face-lock] done status=locked swap_ms={swap_ms:.1f}", flush=True)
        return "locked", swap_ms

    @modal.fastapi_endpoint(method="POST", label="face-lock")
    async def lock(self, request: Request):
        from fastapi import Response
        from fastapi.responses import JSONResponse

        expected_token = os.environ.get("FACE_LOCK_SERVICE_AUTH_TOKEN", "").strip()
        allow_unauth_dev = os.environ.get("FACE_LOCK_ALLOW_UNAUTHENTICATED_DEV", "").strip().lower() in (
            "1",
            "true",
            "yes",
        )
        if not expected_token:
            if not allow_unauth_dev:
                return JSONResponse(
                    {"error": "FACE_LOCK_SERVICE_AUTH_TOKEN is required"},
                    status_code=503,
                )
        else:
            auth_header = request.headers.get("authorization", "")
            scheme, _, provided = auth_header.partition(" ")
            if scheme.lower() != "bearer" or not hmac.compare_digest(
                provided.strip().encode("utf-8"), expected_token.encode("utf-8")
            ):
                return JSONResponse({"error": "Unauthorized"}, status_code=401)

        allow_http_dev = os.environ.get("FACE_LOCK_ALLOW_HTTP_DEV", "").strip().lower() in (
            "1",
            "true",
            "yes",
        )
        content_type = (request.headers.get("content-type") or "").lower()
        t_start = time.perf_counter()

        with tempfile.TemporaryDirectory() as tmpdir:
            in_video_path = os.path.join(tmpdir, "input.mp4")
            out_video_path = os.path.join(tmpdir, "locked.mp4")
            source_path = os.path.join(tmpdir, "source.jpg")

            try:
                if "multipart/form-data" in content_type:
                    form = await request.form()
                    swapper_weight = _clamp_float(form.get("swapper_weight"), 0.90, 0.0, 1.0)
                    enhancer_blend = int(round(_clamp_float(form.get("enhancer_blend"), 35, 0, 100)))
                    mask_blur = _clamp_float(form.get("mask_blur"), 0.35, 0.0, 1.0)

                    video_upload = form.get("video")
                    video_url = str(form.get("video_url") or "").strip()
                    if video_upload is not None and hasattr(video_upload, "read"):
                        v_bytes = await video_upload.read(MAX_VIDEO_BYTES + 1)
                        if not v_bytes or len(v_bytes) > MAX_VIDEO_BYTES:
                            raise ValueError("Uploaded video is empty or exceeds 200 MiB")
                        with open(in_video_path, "wb") as vf:
                            vf.write(v_bytes)
                    elif video_url:
                        await _download_safe(
                            video_url, in_video_path, label="video_url", max_bytes=MAX_VIDEO_BYTES, allow_http=allow_http_dev
                        )
                    else:
                        raise ValueError("Missing video or video_url")

                    src_upload = form.get("source_image")
                    src_url = str(form.get("source_image_url") or "").strip()
                    if src_upload is not None and hasattr(src_upload, "read"):
                        s_bytes = await src_upload.read(MAX_IMAGE_BYTES + 1)
                        if not s_bytes or len(s_bytes) > MAX_IMAGE_BYTES:
                            raise ValueError("Uploaded source_image is empty or exceeds 25 MiB")
                        ext = _guess_image_ext(
                            getattr(src_upload, "filename", ""),
                            getattr(src_upload, "content_type", ""),
                        )
                        source_path = os.path.join(tmpdir, f"source{ext}")
                        with open(source_path, "wb") as sf:
                            sf.write(s_bytes)
                    elif src_url:
                        ext = _guess_image_ext(urlparse(src_url).path)
                        source_path = os.path.join(tmpdir, f"source{ext}")
                        await _download_safe(
                            src_url, source_path, label="source_image_url", max_bytes=MAX_IMAGE_BYTES, allow_http=allow_http_dev
                        )
                    else:
                        raise ValueError("Missing source_image or source_image_url")
                else:
                    payload = await request.json()
                    if not isinstance(payload, dict):
                        raise ValueError("JSON body must be an object")
                    swapper_weight = _clamp_float(payload.get("swapper_weight"), 0.90, 0.0, 1.0)
                    enhancer_blend = int(round(_clamp_float(payload.get("enhancer_blend"), 35, 0, 100)))
                    mask_blur = _clamp_float(payload.get("mask_blur"), 0.35, 0.0, 1.0)
                    video_url = str(payload.get("video_url") or "").strip()
                    src_url = str(payload.get("source_image_url") or "").strip()
                    await _download_safe(
                        video_url, in_video_path, label="video_url", max_bytes=MAX_VIDEO_BYTES, allow_http=allow_http_dev
                    )
                    ext = _guess_image_ext(urlparse(src_url).path)
                    source_path = os.path.join(tmpdir, f"source{ext}")
                    await _download_safe(
                        src_url, source_path, label="source_image_url", max_bytes=MAX_IMAGE_BYTES, allow_http=allow_http_dev
                    )
            except ValueError as exc:
                return JSONResponse({"error": f"Invalid request payload: {exc}"}, status_code=400)
            except Exception as exc:
                return JSONResponse({"error": str(exc)}, status_code=502)

            try:
                status, swap_ms = await asyncio.to_thread(
                    self._run_face_lock_sync,
                    source_path,
                    in_video_path,
                    out_video_path,
                    tmpdir,
                    swapper_weight=swapper_weight,
                    enhancer_blend=enhancer_blend,
                    mask_blur=mask_blur,
                )
            except Exception as exc:
                return JSONResponse({"error": str(exc)}, status_code=422)

            result_path = out_video_path if status == "locked" else in_video_path
            with open(result_path, "rb") as f:
                mp4_bytes = f.read()
            total_ms = (time.perf_counter() - t_start) * 1000.0

        self.req_seq += 1
        headers = {
            "X-Face-Lock-Status": status,
            "X-Total-Ms": f"{total_ms:.1f}",
            "X-Swap-Ms": f"{swap_ms:.1f}",
            "X-Gpu": "L4",
            "X-Model": SWAPPER_MODEL,
            "X-Restore-Id": self.restore_id,
            "X-Req-Seq": str(self.req_seq),
        }
        return Response(content=mp4_bytes, media_type="video/mp4", headers=headers)
