"""Private-daemon pytest adapter for explicit, already-built release images."""
import json
import os
from pathlib import Path
import subprocess


def pytest_configure(config):
    from tests.e2e.harness.stack import Stack
    from tests.e2e.test_soak import prepare_images, verify_proof
    proof=json.loads(Path(os.environ['E2E_SOAK_PROOF']).read_text())
    daemon=subprocess.check_output(['docker','info','--format','{{.ID}}'],text=True,timeout=10).strip()
    verify_proof(proof,daemon,os.readlink('/proc/self/ns/net'))
    original=Stack.create.__func__
    def create(cls,*args,**kwargs):
        stack=original(cls,*args,**kwargs)
        prepare_images(stack)
        return stack
    Stack.create=classmethod(create)
