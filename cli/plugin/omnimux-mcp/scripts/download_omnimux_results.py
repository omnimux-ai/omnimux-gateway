#!/usr/bin/env python3
"""
Zero-dependency result downloader for OmniMux MCP task outputs.

Security properties:
- Enforces https:// download URLs and blocks non-global / private / loopback IPs (anti-SSRF).
- Re-validates any HTTP redirects through the same HTTPS + anti-SSRF guard and strips credentials.
- Caps maximum downloaded bytes per file at 2 GiB (fail-closed on oversized streams).
- Sanitizes task_id and output filenames to prevent directory traversal.
- Writes atomically via temporary `.part` files and os.replace inside <out_dir>/omnimux_output/<task_id>/.
"""

from __future__ import annotations

import argparse
import hashlib
import ipaddress
import json
import os
import re
import socket
import sys
import urllib.parse
import urllib.request
from pathlib import Path


MAX_FILE_BYTES = 2 * 1024 * 1024 * 1024  # 2 GiB
SAFE_SEGMENT_RE = re.compile(r"[^A-Za-z0-9._-]+")
SENSITIVE_HEADERS = {"authorization", "cookie", "proxy-authorization"}


def allow_localhost_test_mode(cli_flag: bool) -> bool:
    return cli_flag and os.environ.get("OMNIMUX_TEST_ALLOW_LOCALHOST") == "1"


def sanitize_segment(raw: str, fallback: str) -> str:
    text = str(raw or "").strip()
    if text in {"", ".", ".."} or "/" in text or "\\" in text:
        if "/" in text or "\\" in text or ".." in text:
            raise ValueError(f"invalid path segment: {raw!r}")
        return fallback
    cleaned = SAFE_SEGMENT_RE.sub("_", text).strip("._")
    if not cleaned or cleaned in {".", ".."}:
        return fallback
    return cleaned[:120]


def _is_public_ip(ip: ipaddress.IPv4Address | ipaddress.IPv6Address) -> bool:
    if isinstance(ip, ipaddress.IPv6Address) and ip.ipv4_mapped is not None:
        if not _is_public_ip(ip.ipv4_mapped):
            return False
    if (
        ip.is_private
        or ip.is_loopback
        or ip.is_link_local
        or ip.is_multicast
        or ip.is_reserved
        or ip.is_unspecified
        or not ip.is_global
    ):
        return False
    return True


def validate_download_url(raw_url: str, allow_local_test: bool) -> None:
    parsed = urllib.parse.urlparse(str(raw_url or "").strip())
    if parsed.username or parsed.password:
        raise ValueError("download URL must not embed userinfo")
    host = (parsed.hostname or "").strip()
    if not host:
        raise ValueError("download URL missing hostname")

    scheme = parsed.scheme.lower()
    if scheme == "https":
        pass
    elif scheme == "http" and allow_local_test and host in {"127.0.0.1", "localhost", "::1"}:
        return
    else:
        raise ValueError("download URL must use https://")

    if allow_local_test and host in {"127.0.0.1", "localhost", "::1"}:
        return

    port = parsed.port or 443
    try:
        infos = socket.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    except socket.gaierror as exc:
        raise ValueError(f"cannot resolve hostname {host}: {exc}") from exc

    if not infos:
        raise ValueError(f"no addresses resolved for {host}")

    for info in infos:
        addr_str = info[4][0].split("%")[0]
        ip = ipaddress.ip_address(addr_str)
        if not _is_public_ip(ip):
            raise ValueError(f"refusing download from non-global IP address: {ip}")


class SafeRedirectHandler(urllib.request.HTTPRedirectHandler):
    def __init__(self, allow_local_test: bool) -> None:
        super().__init__()
        self.allow_local_test = allow_local_test

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        resolved = urllib.parse.urljoin(req.full_url, newurl)
        validate_download_url(resolved, self.allow_local_test)
        next_req = super().redirect_request(req, fp, code, msg, headers, resolved)
        if next_req is not None:
            for k in list(next_req.headers.keys()):
                if k.lower() in SENSITIVE_HEADERS:
                    next_req.remove_header(k)
        return next_req


def extract_urls(doc: dict) -> list[tuple[str, str]]:
    data = doc.get("data") if isinstance(doc.get("data"), dict) else doc
    out: list[tuple[str, str]] = []
    for key in ("artifacts", "result_assets", "results"):
        items = data.get(key)
        if isinstance(items, list):
            for idx, item in enumerate(items):
                if not isinstance(item, dict):
                    continue
                u = item.get("content_url") or item.get("url")
                if isinstance(u, str) and u.strip():
                    name = str(item.get("filename") or item.get("name") or f"asset_{idx+1}")
                    out.append((name, u.strip()))
    if not out:
        for key in ("result_url", "legacy_content_url", "content_url", "url"):
            u = data.get(key)
            if isinstance(u, str) and u.strip():
                out.append(("output", u.strip()))
                break
    return out


def infer_filename(hint: str, url_str: str, index: int) -> str:
    parsed_path = Path(urllib.parse.urlparse(url_str).path).name
    candidate = parsed_path or hint or f"asset_{index + 1}"
    return sanitize_segment(candidate, f"asset_{index + 1}")


def deduplicate_filename(filename: str, used_names: set[str]) -> str:
    if filename not in used_names:
        used_names.add(filename)
        return filename
    p = Path(filename)
    stem = p.stem or "asset"
    suffix = p.suffix
    counter = 2
    while True:
        candidate = f"{stem[: max(1, 110 - len(suffix))]}_{counter}{suffix}"
        if candidate not in used_names:
            used_names.add(candidate)
            return candidate
        counter += 1


def cmd_download(result_json: Path, out_dir: Path, task_id_override: str, allow_local_test: bool, max_bytes: int) -> dict:
    if not result_json.exists() or not result_json.is_file():
        raise ValueError(f"result JSON not found: {result_json}")
    doc = json.loads(result_json.read_text(encoding="utf-8"))
    if not isinstance(doc, dict):
        raise ValueError("result JSON must be an object")

    data = doc.get("data") if isinstance(doc.get("data"), dict) else doc
    raw_task_id = task_id_override or str(data.get("task_id") or data.get("id") or "task")
    task_id = sanitize_segment(raw_task_id, "task")

    urls = extract_urls(doc)
    if not urls:
        raise ValueError("no downloadable asset URLs found in result JSON")

    base_out = out_dir.resolve()
    dest_dir = (base_out / "omnimux_output" / task_id).resolve()
    dest_dir.relative_to(base_out)
    dest_dir.mkdir(parents=True, exist_ok=True)

    opener = urllib.request.build_opener(SafeRedirectHandler(allow_local_test))
    downloaded = []
    used_names: set[str] = set()
    for idx, (hint, url_str) in enumerate(urls):
        validate_download_url(url_str, allow_local_test)
        filename = deduplicate_filename(infer_filename(hint, url_str, idx), used_names)
        dest_file = (dest_dir / filename).resolve()
        dest_file.relative_to(dest_dir)
        tmp_file = (dest_dir / f".{filename}.{os.getpid()}.part").resolve()
        tmp_file.relative_to(dest_dir)

        req = urllib.request.Request(url_str, method="GET")
        total = 0
        h = hashlib.sha256()
        try:
            with opener.open(req, timeout=180) as resp:
                raw_len = resp.headers.get("Content-Length")
                if raw_len is not None:
                    try:
                        declared_len = int(str(raw_len).strip())
                    except ValueError:
                        declared_len = -1
                    if declared_len > max_bytes:
                        raise ValueError(f"declared Content-Length ({declared_len} bytes) exceeds max limit ({max_bytes} bytes)")
                with tmp_file.open("wb") as out_f:
                    while True:
                        chunk = resp.read(1024 * 1024)
                        if not chunk:
                            break
                        total += len(chunk)
                        if total > max_bytes:
                            raise ValueError(f"download exceeds max byte limit ({max_bytes} bytes)")
                        h.update(chunk)
                        out_f.write(chunk)
            os.replace(tmp_file, dest_file)
        except Exception:
            if tmp_file.exists():
                tmp_file.unlink(missing_ok=True)
            raise

        downloaded.append({
            "path": str(dest_file),
            "bytes": total,
            "sha256": h.hexdigest(),
        })

    return {
        "ok": True,
        "task_id": task_id,
        "output_dir": str(dest_dir),
        "files": downloaded,
    }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="OmniMux MCP output downloader")
    parser.add_argument("result_json", type=Path)
    parser.add_argument("--out-dir", type=Path, default=Path("."))
    parser.add_argument("--task-id", type=str, default="")
    parser.add_argument("--max-bytes", type=int, default=MAX_FILE_BYTES)
    parser.add_argument("--allow-localhost-http", action="store_true", help="Test-only flag (requires OMNIMUX_TEST_ALLOW_LOCALHOST=1)")

    args = parser.parse_args(argv)
    try:
        res = cmd_download(
            args.result_json,
            args.out_dir,
            args.task_id,
            allow_localhost_test_mode(args.allow_localhost_http),
            min(max(1, args.max_bytes), MAX_FILE_BYTES),
        )
        print(json.dumps(res))
        return 0
    except Exception as exc:
        print(json.dumps({"ok": False, "error": str(exc)}), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
