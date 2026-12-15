#!/usr/bin/env python3
"""
Zero-dependency local file inspection and presigned upload helper for OmniMux MCP.

Security properties:
- Enforces https:// upload URLs (blocks plain http:// by default).
- Resolves target hostname and blocks private/loopback/link-local/reserved IPs (anti-SSRF).
- Explicitly rejects symlink inputs and prepare files on both inspect and put.
- Rejects expired presign tickets when `expires_at` is present.
- Refuses all HTTP redirects (3xx) so credentials or uploads never cross origins.
- Strips Authorization and Cookie headers unconditionally before uploading.
- Explicit test opt-in (--allow-localhost-http) works ONLY when OMNIMUX_TEST_ALLOW_LOCALHOST=1.
"""

from __future__ import annotations

import argparse
import hashlib
import ipaddress
import json
import mimetypes
import os
import socket
import sys
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from pathlib import Path


MAX_UPLOAD_BYTES = 2 * 1024 * 1024 * 1024  # 2 GiB
SENSITIVE_HEADER_KEYS = {"authorization", "cookie", "proxy-authorization"}
SKIP_PRESIGN_HEADER_KEYS = SENSITIVE_HEADER_KEYS | {"host", "content-length"}


class NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        raise urllib.error.HTTPError(
            req.full_url,
            code,
            f"refusing redirect ({code}) during presigned upload",
            headers,
            fp,
        )


def allow_localhost_test_mode(cli_flag: bool) -> bool:
    return cli_flag and os.environ.get("OMNIMUX_TEST_ALLOW_LOCALHOST") == "1"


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


def validate_upload_url(raw_url: str, allow_local_test: bool) -> None:
    parsed = urllib.parse.urlparse(str(raw_url or "").strip())
    if parsed.username or parsed.password:
        raise ValueError("upload URL must not embed userinfo credentials")
    host = (parsed.hostname or "").strip()
    if not host:
        raise ValueError("upload URL missing hostname")

    scheme = parsed.scheme.lower()
    if scheme == "https":
        pass
    elif scheme == "http" and allow_local_test and host in {"127.0.0.1", "localhost", "::1"}:
        return
    else:
        raise ValueError("upload URL must use https://")

    if allow_local_test and host in {"127.0.0.1", "localhost", "::1"}:
        return

    port = parsed.port or 443
    try:
        infos = socket.getaddrinfo(host, port, type=socket.SOCK_STREAM)
    except socket.gaierror as exc:
        raise ValueError(f"cannot resolve upload hostname {host}: {exc}") from exc

    if not infos:
        raise ValueError(f"no addresses resolved for {host}")

    for info in infos:
        addr_str = info[4][0].split("%")[0]
        ip = ipaddress.ip_address(addr_str)
        if not _is_public_ip(ip):
            raise ValueError(f"refusing upload to non-global IP address: {ip}")


def parse_iso8601_utc(raw: str) -> datetime | None:
    text = str(raw or "").strip()
    if not text:
        return None
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    dt = datetime.fromisoformat(text)
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc)


def cmd_inspect(file_path: Path) -> dict:
    if file_path.is_symlink():
        raise ValueError(f"refusing symlink input: {file_path}")
    if not file_path.exists() or not file_path.is_file():
        raise ValueError(f"file does not exist or is not a regular file: {file_path}")
    size = file_path.stat().st_size
    mime, _ = mimetypes.guess_type(file_path.name)
    if not mime:
        mime = "application/octet-stream"
    h = hashlib.sha256()
    with file_path.open("rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return {
        "ok": True,
        "file_name": file_path.name,
        "file_size": size,
        "mime_type": mime,
        "sha256": h.hexdigest(),
    }


def extract_presign_fields(doc: dict) -> tuple[str, str, dict[str, str], str]:
    data = doc.get("data") if isinstance(doc.get("data"), dict) else doc
    url = ""
    for key in ("upload_url", "presigned_url", "presign_url", "put_url", "url"):
        val = data.get(key)
        if isinstance(val, str) and val.strip():
            url = val.strip()
            break
    if not url:
        raise ValueError("prepare JSON missing upload_url / presigned_url")

    method = str(data.get("upload_method") or data.get("method") or "PUT").strip().upper()
    if method not in {"PUT", "POST"}:
        raise ValueError(f"unsupported upload HTTP method: {method}")

    merged_raw: dict = {}
    for hdr_key in ("headers", "upload_headers"):
        candidate = data.get(hdr_key)
        if isinstance(candidate, dict):
            merged_raw.update(candidate)

    headers: dict[str, str] = {}
    lower_seen: dict[str, str] = {}
    for k, v in merged_raw.items():
        ks = str(k).strip()
        lk = ks.lower()
        if not lk or lk in SKIP_PRESIGN_HEADER_KEYS:
            continue
        if not isinstance(v, str) or v == "":
            continue
        if lk in lower_seen:
            headers.pop(lower_seen[lk], None)
        lower_seen[lk] = ks
        headers[ks] = v

    expires_at = str(data.get("expires_at") or "").strip()
    return url, method, headers, expires_at


def cmd_put(prepare_json: Path, file_path: Path, allow_local_test: bool) -> dict:
    if prepare_json.is_symlink():
        raise ValueError(f"refusing symlink prepare JSON: {prepare_json}")
    if file_path.is_symlink():
        raise ValueError(f"refusing symlink input: {file_path}")
    if not prepare_json.exists() or not prepare_json.is_file():
        raise ValueError(f"prepare JSON not found: {prepare_json}")
    if not file_path.exists() or not file_path.is_file():
        raise ValueError(f"media file not found: {file_path}")

    doc = json.loads(prepare_json.read_text(encoding="utf-8"))
    if not isinstance(doc, dict):
        raise ValueError("prepare JSON must be an object")

    url, method, headers, expires_at = extract_presign_fields(doc)
    if expires_at:
        exp_dt = parse_iso8601_utc(expires_at)
        if exp_dt and datetime.now(timezone.utc) >= exp_dt:
            raise ValueError(f"presigned ticket already expired at {expires_at}")

    size = file_path.stat().st_size
    if size > MAX_UPLOAD_BYTES:
        raise ValueError(f"file size {size} exceeds 2 GiB upload safety cap ({MAX_UPLOAD_BYTES} bytes)")

    validate_upload_url(url, allow_local_test)

    payload = file_path.read_bytes()
    if "Content-Type" not in headers and "content-type" not in {k.lower() for k in headers}:
        mime, _ = mimetypes.guess_type(file_path.name)
        headers["Content-Type"] = mime or "application/octet-stream"
    headers["Content-Length"] = str(len(payload))

    opener = urllib.request.build_opener(NoRedirectHandler())
    req = urllib.request.Request(url, data=payload, method=method, headers=headers)
    # Remove any implicit Cookie / Authorization headers just in case.
    for hkey in list(req.headers.keys()):
        if hkey.lower() in SENSITIVE_HEADER_KEYS:
            req.remove_header(hkey)

    with opener.open(req, timeout=120) as resp:
        status = getattr(resp, "status", 200)
        etag = resp.headers.get("ETag") or ""
        return {
            "ok": True,
            "status": status,
            "etag": etag,
            "bytes_uploaded": len(payload),
        }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="OmniMux MCP local file inspect and presigned upload helper")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_inspect = sub.add_parser("inspect", help="Inspect a local file before requesting a presign ticket")
    p_inspect.add_argument("file_path", type=Path)

    p_put = sub.add_parser("put", help="Upload a file to a presigned storage URL")
    p_put.add_argument("prepare_json", type=Path)
    p_put.add_argument("file_path", type=Path)
    p_put.add_argument("--allow-localhost-http", action="store_true", help="Test-only flag (requires OMNIMUX_TEST_ALLOW_LOCALHOST=1)")

    args = parser.parse_args(argv)
    try:
        if args.cmd == "inspect":
            result = cmd_inspect(args.file_path)
        else:
            result = cmd_put(args.prepare_json, args.file_path, allow_localhost_test_mode(args.allow_localhost_http))
        print(json.dumps(result))
        return 0
    except Exception as exc:
        print(json.dumps({"ok": False, "error": str(exc)}), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
