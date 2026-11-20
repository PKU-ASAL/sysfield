#!/usr/bin/env python3
"""Source-only tests: temporary files and mocked image preparation, no Docker."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

BUILD = Path(__file__).resolve().parents[1]


class SourceLayoutTests(unittest.TestCase):
    def test_source_manifest_recipes_exist_inside_bundle(self):
        scenario = BUILD.parent
        manifest = json.loads((BUILD / "images.source.json").read_text())
        for row in manifest["images"]:
            for key in ("context", "dockerfile"):
                path = (scenario / row[key]).resolve()
                self.assertTrue(path.is_relative_to(scenario))
                self.assertTrue(path.exists(), row[key])
        self.assertEqual(json.loads((BUILD / "images.json").read_text())["images"], [])

    def mock_build(self, root, inputs):
        build = root / "campaigns/scenarios/example/build"
        build.mkdir(parents=True)
        shutil.copyfile(BUILD / "build-all.sh", build / "build-all.sh")
        for name in inputs:
            path = build / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("test-only input\n")
        commands = root / "commands"
        commands.mkdir()
        python = commands / "python3"
        python.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$TEST_MARKER"\n')
        python.chmod(0o755)
        marker = root / "image-preparation-args"
        env = {**os.environ, "PATH": str(commands) + ":/usr/bin:/bin", "TEST_MARKER": str(marker)}
        result = subprocess.run(["sh", str(build / "build-all.sh")], env=env, capture_output=True, text=True)
        return result, marker, build

    def test_missing_inputs_stop_before_image_preparation(self):
        with tempfile.TemporaryDirectory() as directory:
            result, marker, _ = self.mock_build(Path(directory), [])
            self.assertEqual(result.returncode, 1)
            self.assertFalse(marker.exists())
            self.assertIn("Missing local build input: common/hardened", result.stderr)
            self.assertIn("Missing local build input: netwrap/deploy_key", result.stderr)
            self.assertIn("no image preparation was started", result.stderr)

    def test_complete_inputs_preserve_explicit_source_manifest(self):
        inputs = ["common/hardened", "backup/sudo-1.9.16p2.tar.gz",
                  "netwrap/deploy_key", "netwrap/deploy_key.pub",
                  "flagd/certs/ca.crt", "flagd/certs/server.crt", "flagd/certs/server.key",
                  "tengine/gw-token"]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            result, marker, build = self.mock_build(root, inputs)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(marker.read_text().splitlines(), [str(root / "scripts/scenario_images.py"),
                             str(build) + "/..", "--manifest", "build/images.source.json"])
            for name in inputs:
                self.assertEqual((build / name).read_text(), "test-only input\n")

    def render_gate(self, directory, token):
        nginx = directory / "nginx"
        (nginx / "field-static").mkdir(parents=True)
        (nginx / "conf.d").mkdir()
        token_file = nginx / "field-static/gw-token"
        token_file.write_text(token)
        config = nginx / "conf.d/field-portal.conf"
        config.write_bytes((BUILD / "tengine-nginx/sites-enabled/IF_backend_2").read_bytes())
        recipe = (BUILD / "tengine/Dockerfile").read_text()
        command = recipe[recipe.index('RUN token="'):].removeprefix("RUN ")
        command = command.replace("\\\n", "").replace("/etc/nginx", str(nginx))
        result = subprocess.run(["sh", "-c", command], capture_output=True, text=True)
        return result, config, token_file

    def test_gateway_template_renders_without_printing_private_input(self):
        template = (BUILD / "tengine-nginx/sites-enabled/IF_backend_2").read_text()
        self.assertEqual(re.findall(r'if \(\$http_x_gw_token != "([^"]+)"\)', template), ["__GATEWAY_TOKEN__"])
        with tempfile.TemporaryDirectory() as directory:
            token = "GW-test-only_123"
            result, config, token_file = self.render_gate(Path(directory), token)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(config.read_text(), template.replace("__GATEWAY_TOKEN__", token))
            self.assertEqual(token_file.stat().st_mode & 0o777, 0o600)
            self.assertNotIn(token, result.stdout + result.stderr)

    def test_gateway_template_rejects_invalid_or_empty_input(self):
        for token in ("", "bad/token", "bad&token", 'bad"token', "bad\ntoken"):
            with self.subTest(token=token), tempfile.TemporaryDirectory() as directory:
                result, config, _ = self.render_gate(Path(directory), token)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("__GATEWAY_TOKEN__", config.read_text())
                if token:
                    self.assertNotIn(token, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
