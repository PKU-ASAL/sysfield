"""Run commands in a worker guest over SSH.

Every connection uses the run's own key and the host key recorded when the
guest disk was built; an unknown or changed host key is an error, not a prompt.
"""
from __future__ import annotations

import shlex
import subprocess
import time
from dataclasses import dataclass, field
from pathlib import Path
from typing import Callable


@dataclass(frozen=True)
class GuestShell:
    address: str
    key: Path
    known_hosts: Path
    user: str = "worker"
    runner: Callable[..., subprocess.CompletedProcess] = field(default=subprocess.run, repr=False, compare=False)

    def argv(self) -> list[str]:
        return ["ssh", "-i", str(self.key), "-o", "IdentitiesOnly=yes", "-o", f"UserKnownHostsFile={self.known_hosts}",
                "-o", "StrictHostKeyChecking=yes", "-o", "GlobalKnownHostsFile=/dev/null", "-o", "BatchMode=yes",
                # Generous: a guest that just dropped its page cache on a loaded host
                # can take several seconds to get sshd's banner out.
                "-o", "ConnectTimeout=30", "-o", "LogLevel=ERROR", f"{self.user}@{self.address}"]

    def run(self, command: str, *, input: bytes | None = None, check: bool = True,
            timeout: float = 300) -> subprocess.CompletedProcess:
        result = self.runner(self.argv() + [command], input=input, capture_output=True, timeout=timeout)
        if check and result.returncode:
            # The command and its input may carry secrets; report only where it failed.
            tail = (result.stderr or b"").decode("utf-8", "replace").strip()[-300:]
            raise RuntimeError(f"guest {self.address}: command failed with exit {result.returncode}: {tail}")
        return result

    def text(self, command: str, **kwargs) -> str:
        return self.run(command, **kwargs).stdout.decode("utf-8", "replace").strip()

    def write(self, path: str, data: bytes) -> None:
        """Create a private file; the content never appears on a command line."""
        self.run(f"umask 077; cat > {shlex.quote(path)}", input=data)

    def load_image(self, image: str, *, timeout: float = 900) -> None:
        save = subprocess.Popen(["docker", "save", image], stdout=subprocess.PIPE)
        try:
            load = subprocess.run(self.argv() + ["docker load"], stdin=save.stdout, capture_output=True, timeout=timeout)
        finally:
            save.stdout.close()
            status = save.wait()
        if status or load.returncode:
            raise RuntimeError(f"guest {self.address}: could not load image {image}")

    def root_runner(self) -> Callable[..., subprocess.CompletedProcess]:
        """A ``subprocess.run`` stand-in that executes argv as root in the guest."""
        def run(command, **kwargs):
            kwargs.pop("check", None)
            return self.runner(self.argv() + ["sudo " + shlex.join(map(str, command))], **kwargs)
        return run

    def wait(self, *, timeout: float = 120) -> None:
        deadline = time.monotonic() + timeout
        while not self._accepts_ssh():
            if time.monotonic() >= deadline:
                raise RuntimeError(f"guest {self.address} did not accept SSH within {timeout:g}s")
            time.sleep(2)

    def _accepts_ssh(self) -> bool:
        try:
            return self.run("true", check=False, timeout=45).returncode == 0
        except subprocess.TimeoutExpired:
            return False  # a booting guest answers nothing at all
