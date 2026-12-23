"""Focused verification for make_faces_all.py external-source support and
preflight validation."""
import hashlib
import json
import tempfile
import unittest
from pathlib import Path

from PIL import Image

import make_faces_all


def _save_face(path, color=(11, 22, 33)):
    path.parent.mkdir(parents=True, exist_ok=True)
    Image.new("RGB", (456, 456), color).save(path, format="PNG")


class ExternalSourceTests(unittest.TestCase):
    def test_ascii_machine_id_folds_accents(self):
        self.assertEqual(make_faces_all.ascii_machine_id("lucía"), "lucia")
        self.assertEqual(make_faces_all.ascii_machine_id("Lucía"), "lucia")
        self.assertEqual(make_faces_all.ascii_machine_id("amara"), "amara")
        self.assertEqual(make_faces_all.ascii_machine_id("yasmin"), "yasmin")

    def test_external_collection_generates_artifacts_and_logical_source(self):
        with tempfile.TemporaryDirectory() as tmp:
            src_dir = Path(tmp) / "faces"
            _save_face(src_dir / "amara_face.png", color=(1, 2, 3))
            _save_face(src_dir / "lucía_face.png", color=(4, 5, 6))
            out = Path(tmp) / "out"

            manifest = make_faces_all.build_faces([("starlight-lodge", src_dir, True)], out)

            self.assertEqual({e["name"] for e in manifest}, {"amara", "lucia"})
            for machine_id in ("amara", "lucia"):
                self.assertTrue((out / f"{machine_id}.ans").is_file(), machine_id)
                self.assertTrue((out / f"{machine_id}.png").is_file(), machine_id)
                self.assertTrue((out / f"{machine_id}.crop.png").is_file(), machine_id)

            amara = next(e for e in manifest if e["name"] == "amara")
            lucia = next(e for e in manifest if e["name"] == "lucia")
            self.assertEqual(amara["collection"], "starlight-lodge")
            self.assertEqual(lucia["collection"], "starlight-lodge")
            self.assertEqual(amara["source"], "starlight-lodge/amara_face.png")
            self.assertEqual(lucia["source"], "starlight-lodge/lucía_face.png")
            self.assertFalse(Path(amara["source"]).is_absolute())
            self.assertFalse(Path(lucia["source"]).is_absolute())
            self.assertEqual(
                amara["source_sha256"],
                hashlib.sha256((src_dir / "amara_face.png").read_bytes()).hexdigest(),
            )
            self.assertEqual(amara["source_dimensions"], {"width": 456, "height": 456})
            self.assertEqual(amara["samples"], [28, 28])
            self.assertEqual(amara["terminal_cells"], [28, 14])

            for machine_id, filename in (("amara", "amara_face.png"), ("lucia", "lucía_face.png")):
                crop_pixels = Image.open(out / f"{machine_id}.crop.png").convert("RGB").tobytes()
                src_pixels = Image.open(src_dir / filename).convert("RGB").tobytes()
                self.assertEqual(crop_pixels, src_pixels, machine_id)

    def test_manifest_is_written(self):
        with tempfile.TemporaryDirectory() as tmp:
            src_dir = Path(tmp) / "faces"
            _save_face(src_dir / "sora_face.png")
            out = Path(tmp) / "out"
            make_faces_all.build_faces([("starlight-lodge", src_dir, True)], out)
            written = json.loads((out / "manifest.json").read_text("utf-8"))
            self.assertEqual(len(written), 1)
            self.assertEqual(written[0]["name"], "sora")
            self.assertEqual(written[0]["source"], "starlight-lodge/sora_face.png")

    # ---- preflight failure cases (nothing written on failure) ----

    def test_nonexistent_external_source_dir_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("starlight-lodge", Path(tmp) / "missing", True)], out)
            self.assertIn("starlight-lodge", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_empty_external_source_dir_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            src.mkdir()
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("starlight-lodge", src, True)], out)
            self.assertIn("no *_face.png", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_invalid_collection_id_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            _save_face(src / "amara_face.png")
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("Not A Valid ID!", src, True)], out)
            self.assertIn("Invalid collection ID", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_duplicate_unicode_fold_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            _save_face(src / "lucía_face.png")
            _save_face(src / "lucia_face.png")
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("starlight-lodge", src, True)], out)
            self.assertIn("lucia", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_duplicate_machine_id_across_collections_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src1 = Path(tmp) / "builtin"
            src2 = Path(tmp) / "external"
            _save_face(src1 / "amy_face.png", color=(1, 2, 3))
            _save_face(src2 / "amy_face.png", color=(4, 5, 6))
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces(
                    [("grand-riviera-hotel", src1, False), ("starlight-lodge", src2, True)],
                    out,
                )
            self.assertIn("amy", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_invalid_image_dimensions_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            src.mkdir(parents=True, exist_ok=True)
            Image.new("RGB", (100, 200), (1, 2, 3)).save(src / "bad_face.png", format="PNG")
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("starlight-lodge", src, True)], out)
            self.assertIn("456x456", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_non_rgb_input_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            src.mkdir(parents=True, exist_ok=True)
            Image.new("RGBA", (456, 456), (1, 2, 3, 128)).save(src / "alpha_face.png", format="PNG")
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("starlight-lodge", src, True)], out)
            self.assertIn("RGB", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_non_png_disguised_raises(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            src.mkdir(parents=True, exist_ok=True)
            Image.new("RGB", (456, 456), (1, 2, 3)).save(src / "fake_face.png", format="JPEG")
            out = Path(tmp) / "out"
            with self.assertRaises(ValueError) as ctx:
                make_faces_all.build_faces([("starlight-lodge", src, True)], out)
            self.assertIn("PNG", str(ctx.exception))
            self.assertFalse(out.exists())

    def test_validation_failure_leaves_existing_output_untouched(self):
        with tempfile.TemporaryDirectory() as tmp:
            src = Path(tmp) / "faces"
            _save_face(src / "amara_face.png")
            Image.new("RGB", (100, 100), (1, 2, 3)).save(src / "bad_face.png", format="PNG")
            out = Path(tmp) / "out"
            out.mkdir()
            marker = out / "marker.txt"
            marker.write_text("keep me")

            with self.assertRaises(ValueError):
                make_faces_all.build_faces([("starlight-lodge", src, True)], out)

            self.assertEqual(marker.read_text("utf-8"), "keep me")
            self.assertFalse((out / "amara.ans").exists())
            self.assertFalse((out / "manifest.json").exists())


if __name__ == "__main__":
    unittest.main()
