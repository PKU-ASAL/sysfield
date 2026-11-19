"""Shared prequeue A/B helpers."""
from __future__ import annotations

import re


def stats_summary(samples, elapsed):
    if len(samples) >= 2 and all("monotonic" in s for s in samples):
        elapsed = samples[-1]["monotonic"] - samples[0]["monotonic"]
    if len(samples) < 2 or elapsed <= 0 or any(b["cpu"] < a["cpu"] for a, b in zip(samples, samples[1:])):
        raise ValueError("sensor stats reset or missing")
    seconds = (samples[-1]["cpu"] - samples[0]["cpu"]) / 1e9
    return {"sensor_window_seconds": elapsed, "sensor_sample_start": samples[0].get("monotonic"),
            "sensor_sample_end": samples[-1].get("monotonic"), "cpu_seconds": seconds,
            "average_cpu_cores": seconds / elapsed,
            "sampled_memory_peak_bytes": max(s["memory"] for s in samples), "samples": len(samples)}


def treatment_confirmed(variant, mode, samples, excluded_delta):
    if variant == "before":
        return True
    counts = [s.get("excluded") for s in samples]
    counters_valid = all(value is not None for value in counts) and all(b >= a for a, b in zip(counts, counts[1:]))
    return bool(samples) and all(s.get("available") == 1 for s in samples) and counters_valid and (
        mode != "noisy" or excluded_delta is not None and excluded_delta > 0)


def noise_script(marker):
    if not re.fullmatch(r"cfnoise-[a-f0-9]+", marker):
        raise ValueError("invalid noise marker")
    return (f'i=1; while [ "$i" -le 10000 ]; do /bin/true "{marker}-$i" || exit 1; '
            'if [ $((i % 30)) -eq 0 ]; then sleep 0.1; fi; i=$((i+1)); done; printf "%s\\n" "$((i-1))"')


def unrelated_absent(root, marker):
    needle = marker.encode()
    for path in root.glob("*/events*.jsonl"):
        with path.open("rb") as stream:
            tail = b""
            while chunk := stream.read(1 << 20):
                data = tail + chunk
                if needle in data:
                    return False
                tail = data[-len(needle):]
    return True
