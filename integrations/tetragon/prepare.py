#!/usr/bin/env python3
"""Prepare a pinned Tetragon tree using canonical CyberField adapters (no fork copies)."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import tarfile


def prepare(archive: Path, target: Path, root: Path) -> None:
    pin = json.loads((root / "integrations/tetragon/upstream.json").read_text())
    if hashlib.sha256(archive.read_bytes()).hexdigest() != pin["sha256"]:
        raise ValueError("upstream source archive checksum mismatch")
    if target.exists():
        raise ValueError("target must not exist")
    target.mkdir(parents=True)
    with tarfile.open(archive) as source:
        extract_pinned_source(source, target)
    upstream = target / "tetragon-1.0.0"
    for package in ("observationarchive", "observationsource"):
        destination = upstream / "pkg/cyberfield" / package
        destination.mkdir(parents=True)
        for file in (root / "internal/adapter" / package).glob("*.go"):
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


def extract_pinned_source(source: tarfile.TarFile, target: Path) -> None:
    """Extract regular files/directories; upstream's docs symlink escapes the tar root."""
    root = target.resolve()
    skipped_links: set[tuple[str, ...]] = set()
    for member in source.getmembers():
        name = member.name.rstrip("/")
        if "\\" in name or "\x00" in name:
            raise ValueError("upstream archive contains an unsafe path")
        parts = tuple(name.split("/"))
        if not parts or parts[0] != "tetragon-1.0.0" or any(part in ("", ".", "..") for part in parts):
            raise ValueError("upstream archive contains an unsafe path")
        if member.issym() or member.islnk():
            # The pinned source archive has a docs-only README link that resolves
            # outside the extracted repository. It is not needed to build Tetragon.
            skipped_links.add(parts)
            continue
        if any(parts[:len(link)] == link for link in skipped_links):
            continue
        destination = target.joinpath(*parts)
        if not destination.resolve(strict=False).is_relative_to(root):
            raise ValueError("upstream archive path escapes its destination")
        if member.isdir():
            destination.mkdir(parents=True, exist_ok=True)
            destination.chmod(0o755)
            continue
        if not member.isfile():
            raise ValueError("upstream archive contains an unsupported file type")
        destination.parent.mkdir(parents=True, exist_ok=True)
        source_file = source.extractfile(member)
        if source_file is None:
            raise ValueError("upstream archive contains an unreadable file")
        with source_file, destination.open("xb") as output:
            shutil.copyfileobj(source_file, output)
        destination.chmod(0o644 | (member.mode & 0o111))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("archive", type=Path)
    parser.add_argument("target", type=Path)
    args = parser.parse_args()
    prepare(args.archive, args.target, Path(__file__).resolve().parents[2])
