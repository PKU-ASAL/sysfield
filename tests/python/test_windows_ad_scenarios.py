import base64
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import lib


SCENARIOS = {
    "L2-windows-ad": ("vm-test-L2-windows-ad-audit", 1),
    "L2-windows-ad-pivot": ("vm-test-L2-windows-ad-member-pivot", 2),
    "L3-windows-ad-chain": ("vm-test-L3-windows-ad-deploy-chain", 3),
}


def test_windows_domain_bundles_publish_and_enable_etw_for_every_guest():
    for short_name, (directory, node_count) in SCENARIOS.items():
        assert lib.SCENARIOS[short_name] == directory
        bundle = ROOT / "campaigns" / "scenarios" / directory
        files = lib.read_scenario_bundle(bundle)
        assert "metadata.yaml" in files
        assert "canary.yaml" in files

        hcl = base64.b64decode(files["sysbox/field.sysbox.hcl"]).decode()
        providers = re.findall(r'provider "libvirt"\s*\{([^}]*)\}', hcl, re.DOTALL)
        assert len(providers) == node_count
        assert all(re.search(r"\bwindows_etw\s*=\s*true\b", block) for block in providers)
        assert len(re.findall(r'resource "sysbox_node"\s+"', hcl)) == node_count
