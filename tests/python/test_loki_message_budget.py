from pathlib import Path
import shlex
import yaml


def test_loki_internal_message_budget_is_explicit_and_bounded():
    root=Path(__file__).resolve().parents[2]
    command=yaml.safe_load((root/'deploy/compose.yaml').read_text())['services']['loki']['command']
    args=shlex.split(command) if isinstance(command,str) else command
    for direction in ('recv','send'):
        assert f'-server.grpc-max-{direction}-msg-size-bytes=33554432' in args
