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


def test_windows_domain_bundles_drop_removed_observer_options_and_document_collector():
    for short_name, (directory, node_count) in SCENARIOS.items():
        assert lib.SCENARIOS[short_name] == directory
        bundle = ROOT / "campaigns" / "scenarios" / directory
        files = lib.read_scenario_bundle(bundle)
        assert "metadata.yaml" in files
        assert "canary.yaml" in files

        hcl = base64.b64decode(files["sysbox/field.sysbox.hcl"]).decode()
        providers = re.findall(r'provider "libvirt"\s*\{([^}]*)\}', hcl, re.DOTALL)
        assert len(providers) == node_count
        # Collector installation is scenario content now; the removed provider
        # options must not reappear or decoding rejects the HCL.
        assert not re.search(r"\bwindows_etw\b|\bsysarmor\b|observation_source", hcl)
        readme = (bundle / "README.md").read_text(encoding="utf-8")
        assert "采集器" in readme and "provisioner" in readme
        assert len(re.findall(r'resource "sysbox_node"\s+"', hcl)) == node_count


def test_deploy_chain_readiness_runs_from_non_rebooting_dc():
    bundle = ROOT / 'campaigns/scenarios/vm-test-L3-windows-ad-deploy-chain'
    hcl = (bundle / 'sysbox/field.sysbox.hcl').read_text()
    checks = hcl[hcl.index('check "dc_s3_objects"'):]
    assert 'node    = sysbox_node.app.id' not in checks
    assert 'node    = sysbox_node.ops.id' not in checks
    assert 'verify-deploy-chain.ps1' in checks
    assert 'timeout = 1200' in checks
