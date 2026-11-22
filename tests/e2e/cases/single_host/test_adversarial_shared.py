"""Real red/blue shared Match acceptance on isolated Docker/Sysbox/WireGuard."""
import os
from pathlib import Path
import pytest
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener, APIError
from tests.e2e.harness.cleanup import CleanupAssertions
ROOT=Path(__file__).resolve().parents[4]
FIXTURE=Path(__file__).resolve().parents[2]/"fixtures"/"campaign-adversarial.yaml"
pytestmark=pytest.mark.skipif(not os.environ.get("SYSBOX_IMAGE"),reason="requires explicit verified SYSBOX_IMAGE")

def test_real_adversarial_red_blue_shared_environment(tmp_path):
 # Load inputs before starting the stack: a failure between start() and the
 # try block below would leak the data plane (cfwg0, dsh network) to every
 # later suite on this host.
 fixture=load_fixture(FIXTURE)
 stack=Stack.create(tmp_path/"stack",profiles=("access", "observe"))
 endpoints=stack.start();flow=None
 try:
  report=Report();admin=AdminSession().login(endpoints)
  flow=CompetitionFlow(admin,report,fixture,scenario_root=ROOT/"campaigns/scenarios",ready_timeout=900, absence_probe=CleanupAssertions.for_stack(stack).verify)
  prepared=flow.prepare(); flow.open(); rows=flow.wait_ready(); assert len(rows)==1
  red=prepared.teams[0]["team_token"];blue=prepared.teams[1]["team_token"]
  red_client=team_session(endpoints,red);blue_client=team_session(endpoints,blue)
  assignment=rows[0]["assignment_id"]
  # Blue sees the generation directory and stream, while red is rejected.
  assert blue_client.get(f"/v1/assignments/{assignment}/observations/generations")["generations"]
  with pytest.raises(APIError) as denied:
   red_client.get(f"/v1/assignments/{assignment}/observations/stream")
  assert denied.value.status==403
  with pytest.raises(APIError) as blue_submit:
   blue_client.post(f"/v1/contestant/assignments/{assignment}/submit",{"flag":"wrong"})
  assert blue_submit.value.status==403
  # One aggregate owns the fixed red-blue pairing and its environment.
  matches=admin.get(f"/v1/campaigns/{flow.campaign_id}/matches")["matches"]
  assert len(matches)==1 and matches[0]["red_team_id"]==prepared.teams[0]["team_id"]
  assert matches[0]["blue_team_id"]==prepared.teams[1]["team_id"] and len(matches[0]["environments"])==1
 finally:
  try:
   if flow: flow.best_effort_cleanup()
  finally:
   stack.stop()
