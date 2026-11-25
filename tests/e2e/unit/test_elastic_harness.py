"""The worker observation capture keeps what a failed detection stage needs, and never raises."""
from pathlib import Path
from types import SimpleNamespace

from tests.e2e.harness.elastic import ElasticStack, observation_capture_command
from tests.e2e.harness.multihost import GUEST_DATA


def test_the_command_keeps_the_raw_log_next_to_the_filtered_excerpt():
    command = observation_capture_command(tail=1500)
    # The raw tail is taken before any filtering, so BPF-heavy start-up output cannot empty the capture.
    assert "docker logs --timestamps --tail 1500 $c 2>&1;" in command
    raw, filtered = command.index("--- raw tail"), command.index("--- without BPF/kprobe lines")
    assert raw < filtered and "grep -v -E 'BPF|kprobe'" in command[filtered:]
    assert "grep -v" not in command[raw:filtered]
    # State and archive tree: whether anything was ever written for the topologies on this host.
    assert "RestartCount" in command and "OOMKilled" in command
    assert f"{GUEST_DATA}/campaigns" in command and f"find {GUEST_DATA}/campaigns" in command
    for service in ("observation", "tetragon", "sysbox-agent"):
        assert service in command


def test_the_command_only_reads():
    command = observation_capture_command()
    for verb in (" rm ", " mv ", " docker rm", " docker stop", " docker restart", " > /", " tee "):
        assert verb not in command


class Guest:
    def __init__(self, out=b"", error=None):
        self.out, self.error, self.commands = out, error, []

    def run(self, command, **kwargs):
        self.commands.append(command)
        if self.error:
            raise self.error
        return SimpleNamespace(stdout=self.out)


def stack_with(guests):
    stack = ElasticStack.__new__(ElasticStack)
    stack.lab = SimpleNamespace(guests=guests)
    return stack


def test_capture_writes_one_file_per_worker_and_says_when_it_was_empty(tmp_path):
    stack = stack_with({"worker-a": Guest(b"##### c\nstate=running\n"), "worker-b": Guest(b"  \n")})
    stack.capture_worker_observation("worker-a", tmp_path)
    stack.capture_worker_observation("worker-b", tmp_path)
    assert "state=running" in (tmp_path / "worker-a-observation.log").read_text()
    assert (tmp_path / "worker-b-observation.log").read_text() == "[captured, but empty]"


def test_a_failing_guest_leaves_the_reason_instead_of_an_empty_file_or_an_exception(tmp_path):
    stack = stack_with({"worker-c": Guest(error=TimeoutError("ssh timed out"))})
    stack.capture_worker_observation("worker-c", tmp_path)
    assert (tmp_path / "worker-c-observation.log").read_text() == "[could not capture: TimeoutError: ssh timed out]"
    stack.capture_worker_observation("worker-x", tmp_path)  # a worker with no guest is skipped quietly
    assert not (tmp_path / "worker-x-observation.log").exists()
