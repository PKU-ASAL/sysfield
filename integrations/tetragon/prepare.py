#!/usr/bin/env python3
"""Prepare a pinned Tetragon tree using canonical CyberField adapters (no fork copies)."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import tarfile


def canonical_sources(root: Path, package: str) -> list[Path]:
    if package not in ("observationarchive", "observationsource"):
        raise ValueError("unknown canonical source package")
    files = sorted(file for file in (root / "services/match/internal/adapter" / package).glob("*.go") if not file.name.endswith("_test.go"))
    if not files:
        raise ValueError(f"canonical source package missing: {package}")
    return files


def prepare(archive: Path, target: Path, root: Path) -> None:
    pin = json.loads((root / "integrations/tetragon/upstream.json").read_text())
    if hashlib.sha256(archive.read_bytes()).hexdigest() != pin["sha256"]:
        raise ValueError("upstream source archive checksum mismatch")
    if target.exists():
        raise ValueError("target must not exist")
    target.mkdir(parents=True)
    with tarfile.open(archive) as source:
        source.extractall(target, filter="data")
    upstream = target / "tetragon-1.0.0"
    for package in ("observationarchive", "observationsource"):
        destination = upstream / "pkg/cyberfield" / package
        destination.mkdir(parents=True)
        for file in canonical_sources(root, package):
            if file.name.endswith("_test.go"):
                continue
            text = file.read_text().replace(
                "github.com/pku-asal/cyberfield/internal/adapter/",
                "github.com/cilium/tetragon/pkg/cyberfield/",
            )
            (destination / file.name).write_text(text)
    shutil.copyfile(root / "integrations/tetragon/source.go.in", upstream / "cmd/tetragon/cyberfield_source.go")
    shutil.copyfile(root / "integrations/tetragon/source_test.go.in", upstream / "cmd/tetragon/cyberfield_source_test.go")
    server = upstream / "pkg/server/server.go"
    server_text = server.read_text()
    patches = [
        ("type getEventsListener struct {\n", "type getEventsListener struct {\n\tcyberfieldFilter func(*tetragon.GetEventsResponse) bool\n"),
        ("func (l *getEventsListener) Notify(res *tetragon.GetEventsResponse) {\n", "func (l *getEventsListener) Notify(res *tetragon.GetEventsResponse) {\n\tif l.cyberfieldFilter != nil && !l.cyberfieldFilter(res) { return }\n"),
        ("\tl := newListener()\n\ts.notifier.AddListener(l)", "\tl := newListener()\n\tif filter, ok := server.(interface { AllowBeforeQueue(*tetragon.GetEventsResponse) bool }); ok { l.cyberfieldFilter = filter.AllowBeforeQueue }\n\ts.notifier.AddListener(l)"),
    ]
    for old, new in patches:
        if server_text.count(old) != 1:
            raise ValueError("pinned subscription queue hook changed")
        server_text = server_text.replace(old, new)
    server.write_text(server_text)
    shutil.copyfile(root / "integrations/tetragon/queue_test.go.in", upstream / "pkg/server/cyberfield_queue_test.go")
    main = upstream / "cmd/tetragon/main.go"
    text = main.read_text()
    anchor = "\tif err = Serve(ctx, option.Config.ServerAddress, pm.Server); err != nil {"
    if text.count(anchor) != 1:
        raise ValueError("pinned startup hook changed")
    text = text.replace(anchor, "\tif option.Config.ExportFilename != \"\" { return fmt.Errorf(\"unfiltered native file export is disabled\") }\n\tif err = startCyberfieldSource(ctx, cancel2, pm.Server); err != nil { return err }\n" + anchor)
    main.write_text(text)
    observer = upstream / "pkg/observer/observer.go"
    observer_text = observer.read_text()
    function_anchor = "func (k *Observer) RunEvents(stopCtx context.Context, ready func()) error {"
    ready_anchor = "\t// Inform caller that we're about to start processing events."
    if observer_text.count(function_anchor) != 1 or observer_text.count(ready_anchor) != 1:
        raise ValueError("pinned observer readiness boundary changed")
    observer_text = observer_text.replace(function_anchor, function_anchor + "\n\tcyberfieldEventsReady.Store(false)\n\tdefer cyberfieldEventsReady.Store(false)")
    observer_text = observer_text.replace(ready_anchor, "\tcyberfieldEventsReady.Store(true)\n" + ready_anchor)
    observer.write_text(observer_text)
    (upstream / "pkg/observer/cyberfield_readiness.go").write_text("package observer\nimport \"sync/atomic\"\nvar cyberfieldEventsReady atomic.Bool\nfunc CyberfieldEventsReady()bool{return cyberfieldEventsReady.Load()}\n")

    print(upstream)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("archive", type=Path)
    parser.add_argument("target", type=Path)
    args = parser.parse_args()
    prepare(args.archive, args.target, Path(__file__).resolve().parents[2])
