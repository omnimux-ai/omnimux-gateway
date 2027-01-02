"""Unit tests for pure URL validation and payload helpers in face_lock_service."""

import os
import socket
import sys
import types
import unittest
from unittest.mock import patch

sys.path.insert(0, os.path.dirname(__file__))

if "modal" not in sys.modules:
    modal_stub = types.ModuleType("modal")

    class _Dummy:
        def __init__(self, *args, **kwargs):
            pass

        def __getattr__(self, _name):
            return self

        def __call__(self, *args, **kwargs):
            if args and callable(args[0]) and len(args) == 1 and not kwargs:
                return args[0]
            return self

    modal_stub.App = _Dummy
    modal_stub.Image = _Dummy()
    modal_stub.Secret = _Dummy()
    modal_stub.asgi_app = _Dummy()
    modal_stub.fastapi_endpoint = _Dummy()
    modal_stub.enter = _Dummy()
    modal_stub.cls = _Dummy()
    sys.modules["modal"] = modal_stub

import face_lock_service  # noqa: E402


class FaceLockHelperTests(unittest.TestCase):
    def test_validate_public_url_rejects_malformed_and_disallowed_schemes(self):
        for bad in [
            "",
            "   ",
            "https://example.com/" + ("a" * 2050),
            "http://93.184.216.34/a.mp4",
            "ftp://93.184.216.34/a.mp4",
            "https://user:pass@93.184.216.34/a.mp4",
            "https:///missing-host.mp4",
        ]:
            with self.subTest(url=bad[:40]):
                with self.assertRaises(ValueError):
                    face_lock_service._validate_public_url(bad, label="video_url")

        self.assertEqual(
            face_lock_service._validate_public_url(
                "http://93.184.216.34/a.mp4", label="video_url", allow_http=True
            ),
            "http://93.184.216.34/a.mp4",
        )

    def test_validate_public_url_blocks_non_public_ips_and_private_dns(self):
        for ip in [
            "127.0.0.1",
            "10.0.0.1",
            "172.16.0.1",
            "192.168.1.1",
            "169.254.169.254",
            "::1",
            "fc00::1",
            "224.0.0.1",
        ]:
            with self.subTest(ip=ip):
                host = f"[{ip}]" if ":" in ip else ip
                with self.assertRaises(ValueError):
                    face_lock_service._validate_public_url(
                        f"https://{host}/a.mp4", label="video_url"
                    )

        self.assertEqual(
            face_lock_service._validate_public_url(
                "https://93.184.216.34/a.mp4", label="video_url"
            ),
            "https://93.184.216.34/a.mp4",
        )

        private_addr = [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("10.20.30.40", 0))]
        with patch.object(socket, "getaddrinfo", return_value=private_addr):
            with self.assertRaises(ValueError):
                face_lock_service._validate_public_url(
                    "https://internal.example/a.mp4", label="video_url"
                )

        public_addr = [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("93.184.216.34", 0))]
        with patch.object(socket, "getaddrinfo", return_value=public_addr):
            self.assertEqual(
                face_lock_service._validate_public_url(
                    "https://cdn.example/a.mp4", label="video_url"
                ),
                "https://cdn.example/a.mp4",
            )

    def test_guess_image_ext(self):
        self.assertEqual(face_lock_service._guess_image_ext("photo.PNG"), ".png")
        self.assertEqual(face_lock_service._guess_image_ext("file", "image/png"), ".png")
        self.assertEqual(face_lock_service._guess_image_ext("avatar.WebP"), ".webp")
        self.assertEqual(face_lock_service._guess_image_ext("file", "image/webp"), ".webp")
        self.assertEqual(face_lock_service._guess_image_ext("portrait.jpeg"), ".jpg")
        self.assertEqual(face_lock_service._guess_image_ext("unknown"), ".jpg")

    def test_clamp_float(self):
        self.assertEqual(face_lock_service._clamp_float(None, 0.9, 0.0, 1.0), 0.9)
        self.assertEqual(face_lock_service._clamp_float("   ", 0.35, 0.0, 1.0), 0.35)
        self.assertEqual(face_lock_service._clamp_float(-5, 0.5, 0.0, 1.0), 0.0)
        self.assertEqual(face_lock_service._clamp_float(150, 35, 0, 100), 100.0)
        self.assertEqual(face_lock_service._clamp_float("0.75", 0.5, 0.0, 1.0), 0.75)
        with self.assertRaises(ValueError):
            face_lock_service._clamp_float("not-a-number", 0.5, 0.0, 1.0)


if __name__ == "__main__":
    unittest.main()
