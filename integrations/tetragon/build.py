#!/usr/bin/env python3
"""Build sensor daemon only; image construction/deployment is a separate action."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

root = Path(__file__).resolve().parents[2]
parser = argparse.ArgumentParser()
parser.add_argument("archive", type=Path)
parser.add_argument("output", type=Path)
args = parser.parse_args()
args.output.mkdir(parents=True, exist_ok=True)
upstream_parent = args.output / "source"
if upstream_parent.exists():
    raise SystemExit("output source directory already exists; use a fresh output")
subprocess.run([sys.executable, str(root / "integrations/tetragon/prepare.py"), str(args.archive.resolve()), str(upstream_parent)], check=True)
source = upstream_parent / "tetragon-1.0.0"
inputs = sorted([*root.glob("internal/adapter/observationarchive/*.go"), *root.glob("internal/adapter/observationsource/*.go"), *root.glob("integrations/tetragon/*")])
hash_inputs = hashlib.sha256()
for file in inputs:
    if file.is_file() and not file.name.endswith("_test.go"):
        hash_inputs.update(str(file.relative_to(root)).encode() + b"\0" + file.read_bytes() + b"\0")
tree = hash_inputs.hexdigest()
env = dict(os.environ, GOMAXPROCS="2", CGO_ENABLED="0")
subprocess.run(["go", "build", "-p", "2", "-buildvcs=false", "-trimpath", "-mod=vendor", "-ldflags", "-s -w -X github.com/cilium/tetragon/pkg/version.Version=v1.0.0-cyberfield-source-" + tree[:12], "-o", str((args.output / "tetragon-source").resolve()), "./cmd/tetragon"], cwd=source, env=env, check=True)
subprocess.run(["go", "test", "-p", "2", "-buildvcs=false", "-mod=vendor", "./cmd/tetragon", "./pkg/server", "-run", "TestDurableSource|TestCyberfield|TestExternalWindowsETW", "-count=1"], cwd=source, env=env, check=True)
pin = json.loads((root / "integrations/tetragon/upstream.json").read_text())
manifest = {"protocol": "cyberfield-observation-source-v1", "upstream": pin, "source_tree_sha256": tree, "binary_sha256": hashlib.sha256((args.output / "tetragon-source").read_bytes()).hexdigest()}
(args.output / "source-build.json").write_text(json.dumps(manifest, indent=2) + "\n")
shutil.copyfile(root / "integrations/tetragon/Dockerfile", args.output / "Dockerfile")
(args.output / ".dockerignore").write_text("source\n")
print(json.dumps(manifest, indent=2))
