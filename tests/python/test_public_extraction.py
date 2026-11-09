"""Competition builds use locally owned presentation source."""
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def test_default_web_image_builds_only_match_with_local_ui():
    image = (ROOT / 'deploy/images/web.Dockerfile').read_text()
    assert '@sysfield/website' not in image
    assert 'COPY vendor/' not in image
    dependencies = json.loads((ROOT / 'apps/match/package.json').read_text())['dependencies']
    assert '@sysfield/ui' not in dependencies
    assert '@sysfield/design-tokens' not in dependencies
    assert (ROOT / 'apps/match/src/components/ui/button.tsx').is_file()
    assert (ROOT / 'apps/match/src/styles/tokens.css').is_file()
