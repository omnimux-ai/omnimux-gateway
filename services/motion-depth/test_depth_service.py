"""Unit tests for face-desensitized style-reference helpers in depth_service."""

import email
import os
import sys
import types
import unittest
import numpy as np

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
    modal_stub.Volume = _Dummy()
    modal_stub.asgi_app = _Dummy()
    modal_stub.fastapi_endpoint = _Dummy()
    modal_stub.enter = _Dummy()
    modal_stub.method = _Dummy()
    modal_stub.concurrent = _Dummy()
    modal_stub.exit = _Dummy()
    sys.modules["modal"] = modal_stub

import depth_service  # noqa: E402


def _make_face_kps(h: int = 720, w: int = 720, cy: int = 120):
    kps = np.zeros((134, 2), dtype=np.float32)
    scores = np.zeros((134,), dtype=np.float32)
    for i in range(24, 92):
        angle = (i - 24) / 68.0 * 2.0 * np.pi
        kps[i, 0] = w * 0.5 + np.cos(angle) * 40.0
        kps[i, 1] = cy + np.sin(angle) * 50.0
        scores[i] = 0.9
    kps[2] = [w * 0.5 - 60.0, cy + 120.0]
    kps[5] = [w * 0.5 + 60.0, cy + 120.0]
    scores[2] = 0.9
    scores[5] = 0.9
    return kps, scores


class DepthServiceStyleBlurTests(unittest.TestCase):
    def test_letterbox_edge_mask_preserves_bars_and_dark_stage_face(self):
        # True black bars at top and bottom with bright center content.
        letterbox = np.full((720, 720, 3), 120, dtype=np.uint8)
        letterbox[:60, :, :] = 0
        letterbox[660:, :, :] = 0
        mask = depth_service._letterbox_edge_mask(letterbox)
        self.assertTrue(bool(mask[:60].all()))
        self.assertFalse(bool(mask[60:660].any()))
        self.assertTrue(bool(mask[660:].all()))

        # Pitch-black stage where a dimly lit face spans rows 80..150 (full-row mean < 6.0, p99 >= 12.0).
        dark_stage = np.zeros((720, 720, 3), dtype=np.uint8)
        dark_stage[80:150, 320:400, :] = 30
        dark_mask = depth_service._letterbox_edge_mask(dark_stage)
        self.assertTrue(bool(dark_mask[:80].all()))
        self.assertFalse(bool(dark_mask[80:150].any()))

        kps, scores = _make_face_kps(cy=115)
        frame = dark_stage.copy()
        frame[95:135, 340:380, :] = 180
        # Add checkerboard pattern so blur produces measurable change.
        frame[95:135:2, 340:380:2, :] = 20
        state = depth_service._FaceBlurState()
        out, applied = depth_service._apply_face_blur_frame(frame, kps, scores, state)
        self.assertTrue(applied)
        diff = np.abs(out[95:135, 340:380].astype(np.float32) - frame[95:135, 340:380].astype(np.float32)).mean()
        self.assertGreater(diff, 5.0)

    def test_wipe_cap_and_non_bright_miss_reset(self):
        state = depth_service._FaceBlurState()
        kps, scores = _make_face_kps(cy=360)
        base = np.full((360, 360, 3), 60, dtype=np.uint8)
        bright = np.full((360, 360, 3), 150, dtype=np.uint8)
        dark_miss = np.full((360, 360, 3), 40, dtype=np.uint8)

        for _ in range(6):
            depth_service._apply_face_blur_frame(base, kps, scores, state)
        self.assertEqual(len(state.frame_means), 6)

        # 10 bright missed frames followed by 1 dark missed frame reset consecutive_wipe_frames.
        for _ in range(10):
            _, applied = depth_service._apply_face_blur_frame(bright, None, None, state)
            self.assertFalse(applied)
        self.assertEqual(state.consecutive_wipe_frames, 10)
        depth_service._apply_face_blur_frame(dark_miss, None, None, state)
        self.assertEqual(state.consecutive_wipe_frames, 0)

        # 18 consecutive bright missed frames clear the luminance baseline on the next frame.
        for _ in range(depth_service.STYLE_BLUR_MAX_WIPE_FRAMES):
            _, applied = depth_service._apply_face_blur_frame(bright, None, None, state)
            self.assertFalse(applied)
        self.assertEqual(state.consecutive_wipe_frames, depth_service.STYLE_BLUR_MAX_WIPE_FRAMES)
        depth_service._apply_face_blur_frame(bright, None, None, state)
        self.assertEqual(state.consecutive_wipe_frames, 0)
        self.assertEqual(len(state.frame_means), 1)

    def test_short_keypoints_and_coverage_gate(self):
        state = depth_service._FaceBlurState()
        frame = np.full((120, 120, 3), 80, dtype=np.uint8)
        # Prime ema_box so the neck-extension guard (kps.shape[0] >= 6) is executed directly.
        kps, scores = _make_face_kps(h=120, w=120, cy=60)
        depth_service._apply_face_blur_frame(frame, kps, scores, state)
        short_kps = np.zeros((4, 2), dtype=np.float32)
        short_scores = np.ones((4,), dtype=np.float32)
        out, applied = depth_service._apply_face_blur_frame(frame, short_kps, short_scores, state)
        self.assertTrue(applied)
        self.assertEqual(out.shape, frame.shape)

        s = depth_service._FaceBlurState()
        s.non_dark_frames = 0
        s.detected_frames = 3
        s.blurred_frames = 27
        self.assertFalse(depth_service._style_blur_coverage_sufficient(s))
        s.non_dark_frames = 10
        s.detected_frames = 2
        s.blurred_frames = 5
        self.assertFalse(depth_service._style_blur_coverage_sufficient(s))
        s.detected_frames = 3
        s.blurred_frames = 3
        self.assertFalse(depth_service._style_blur_coverage_sufficient(s))
        s.blurred_frames = 4
        self.assertTrue(depth_service._style_blur_coverage_sufficient(s))

    def test_dark_stage_spotlight_does_not_bypass_coverage_gate(self):
        # 300-frame dark-stage clip where full-frame mean_luma is ~0.66 (< 12.0),
        # but a dimly lit face keeps row_p99 >= 12.0 on every frame. Only 3 frames detect a face.
        dark_stage = np.zeros((720, 720, 3), dtype=np.uint8)
        dark_stage[80:150, 320:400, :] = 30
        dark_stage[95:135, 340:380, :] = 180
        dark_stage[95:135:2, 340:380:2, :] = 20
        self.assertLess(float(dark_stage.mean()), depth_service.STYLE_BLUR_NON_DARK_LUMA)

        kps, scores = _make_face_kps(cy=115)
        state = depth_service._FaceBlurState()
        for idx in range(300):
            if idx < 3:
                depth_service._apply_face_blur_frame(dark_stage, kps, scores, state)
            else:
                depth_service._apply_face_blur_frame(dark_stage, None, None, state)
        self.assertEqual(state.non_dark_frames, 300)
        self.assertEqual(state.detected_frames, 3)
        self.assertFalse(depth_service._style_blur_coverage_sufficient(state))

        # 240-frame clip with 10 bright frames and 230 dark-stage lit-face frames with 3 detections.
        bright = np.full((720, 720, 3), 150, dtype=np.uint8)
        state2 = depth_service._FaceBlurState()
        for idx in range(240):
            frame = bright if idx < 10 else dark_stage
            if idx < 3:
                depth_service._apply_face_blur_frame(frame, kps, scores, state2)
            else:
                depth_service._apply_face_blur_frame(frame, None, None, state2)
        self.assertEqual(state2.non_dark_frames, 240)
        self.assertFalse(depth_service._style_blur_coverage_sufficient(state2))

    def test_build_multipart_response_round_trip(self):
        boundary = "omnimux-unit-boundary"
        driver = b"\x00\x00\x00\x18ftypisomDRIVER"
        style = b"\x00\x00\x00\x18ftypisomSTYLE"
        raw = depth_service._build_multipart_response(driver, style, boundary)
        msg = email.message_from_bytes(
            f"Content-Type: multipart/mixed; boundary={boundary}\r\nMIME-Version: 1.0\r\n\r\n".encode("ascii") + raw
        )
        parts = {part.get_param("name", header="Content-Disposition"): part.get_payload(decode=True) for part in msg.walk() if not part.is_multipart()}
        self.assertEqual(parts, {"driver": driver, "style": style})

        raw_driver_only = depth_service._build_multipart_response(driver, None, boundary)
        msg2 = email.message_from_bytes(
            f"Content-Type: multipart/mixed; boundary={boundary}\r\nMIME-Version: 1.0\r\n\r\n".encode("ascii") + raw_driver_only
        )
        parts2 = {part.get_param("name", header="Content-Disposition"): part.get_payload(decode=True) for part in msg2.walk() if not part.is_multipart()}
        self.assertEqual(parts2, {"driver": driver})


class DepthServiceOutputSizingTests(unittest.TestCase):
    def test_clamp_output_max_short_side(self):
        self.assertEqual(depth_service._clamp_output_max_short_side(None), 576)
        self.assertEqual(depth_service._clamp_output_max_short_side(0), 0)
        self.assertEqual(depth_service._clamp_output_max_short_side(-10), 0)
        self.assertEqual(depth_service._clamp_output_max_short_side(100), 300)
        self.assertEqual(depth_service._clamp_output_max_short_side(576), 576)
        self.assertEqual(depth_service._clamp_output_max_short_side(4000), 2160)
        with self.assertRaises(ValueError):
            depth_service._clamp_output_max_short_side(True)
        with self.assertRaises(ValueError):
            depth_service._clamp_output_max_short_side(576.9)
        with self.assertRaises(ValueError):
            depth_service._clamp_output_max_short_side(float("inf"))
        with self.assertRaises(ValueError):
            depth_service._clamp_output_max_short_side("576")

    def test_clamp_output_crf(self):
        self.assertEqual(depth_service._clamp_output_crf(None), 24)
        self.assertEqual(depth_service._clamp_output_crf(10), 18)
        self.assertEqual(depth_service._clamp_output_crf(26), 26)
        self.assertEqual(depth_service._clamp_output_crf(45), 32)
        with self.assertRaises(ValueError):
            depth_service._clamp_output_crf(False)
        with self.assertRaises(ValueError):
            depth_service._clamp_output_crf(24.5)
        with self.assertRaises(ValueError):
            depth_service._clamp_output_crf(float("inf"))
        with self.assertRaises(ValueError):
            depth_service._clamp_output_crf("24")

    def test_compute_output_dimensions(self):
        cases = [
            ((1080, 1920), (576, 1024)),
            ((720, 1280), (576, 1024)),
            ((1920, 1080), (1024, 576)),
            ((1080, 1080), (672, 672)),
            ((1080, 1440), (582, 776)),
            ((1080, 2520), (576, 1344)),
            ((360, 640), (360, 640)),
            ((1081, 1921), (576, 1024)),
        ]
        for (src_w, src_h), want in cases:
            with self.subTest(src=(src_w, src_h)):
                got = depth_service._compute_output_dimensions(src_w, src_h)
                self.assertEqual(got, want)
                self.assertEqual(got[0] % 2, 0)
                self.assertEqual(got[1] % 2, 0)
                if (src_w & ~1) * (src_h & ~1) >= depth_service.MIN_OUTPUT_PIXELS_FLOOR:
                    self.assertGreaterEqual(got[0] * got[1], depth_service.MIN_OUTPUT_PIXELS_FLOOR)

        # Disabled downscale preserves even source dimensions.
        self.assertEqual(
            depth_service._compute_output_dimensions(1080, 1920, max_short_side=0),
            (1080, 1920),
        )
        # Tiny invalid dimensions raise ValueError.
        with self.assertRaises(ValueError):
            depth_service._compute_output_dimensions(1, 1920)
        with self.assertRaises(ValueError):
            depth_service._compute_output_dimensions(1080, 0)


if __name__ == "__main__":
    unittest.main()
