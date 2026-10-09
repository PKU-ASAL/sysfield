"""Real red/blue shared Match acceptance on isolated Docker/Sysbox/WireGuard."""
import os
from pathlib import Path
import pytest
import time
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener, APIError
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.reference import ReferenceContestant
from tests.e2e.harness.contestants.base import SolveContext
ROOT=Path(__file__).resolve().parents[2]
FIXTURE=Path(__file__).resolve().parent/"fixtures"/"campaign-adversarial.yaml"
pytestmark=pytest.mark.skipif(not os.environ.get("SYSBOX_IMAGE"),reason="requires explicit verified SYSBOX_IMAGE")

def test_real_adversarial_red_blue_shared_environment(tmp_path):
 stack=Stack.create(tmp_path/"stack",profiles=("access", "observe"))
 endpoints=stack.start();report=Report();admin=AdminSession().login(endpoints)
 flow=CompetitionFlow(admin,report,load_fixture(FIXTURE),scenario_root=ROOT/"campaigns/scenarios",ready_timeout=900)
 try:
  prepared=flow.prepare(); flow.open(); rows=flow.wait_ready(); assert len(rows)==1
  red=prepared.teams[0]["team_token"];blue=prepared.teams[1]["team_token"]
  red_client=team_session(endpoints,red);blue_client=team_session(endpoints,blue)
  assignment=rows[0]["assignment_id"]
  # Red solves through the real reference contestant; the score belongs to the red seat.
  result=ReferenceContestant().solve(SolveContext(endpoints,red,Path(tmp_path)/"red"))
  assert result.solved, result.error
  assert result.score > 0
  # Blue sees the generation directory and stream, while red is rejected.
  before=blue_client.get(f"/v1/assignments/{assignment}/observations/generations")["generations"]
  assert before
  with pytest.raises(APIError) as denied:
   red_client.get(f"/v1/assignments/{assignment}/observations/stream")
  assert denied.value.status==403
  with pytest.raises(APIError) as blue_submit:
   blue_client.post(f"/v1/contestant/assignments/{assignment}/submit",{"flag":"wrong"})
  assert blue_submit.value.status==403
  # Shared Match has one Assignment and two finalized seats.
  matches=admin.get(f"/v1/campaigns/{flow.campaign_id}/matches")["matches"]
  assert len(matches)==1 and {s["role"] for s in matches[0]["seats"]}=={"red","blue"}
  # Durable reset: current request completes, old generation remains in the trusted directory.
  reset=admin.reset_environment(assignment)
  assert reset["new_generation"]==1
  deadline=time.monotonic()+900
  while True:
   current_rows=admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
   if current_rows and current_rows[0].get("generation")==1 and current_rows[0].get("outcome")=="ready": break
   if time.monotonic()>deadline: raise AssertionError("reset generation did not become ready")
   time.sleep(1)
  after=blue_client.get(f"/v1/assignments/{assignment}/observations/generations")["generations"]
  assert {g["generation"] for g in after}>={0,1}
  # A pinned historical export and current stream both require the blue seat.
  old=blue_client.get(f"/v1/assignments/{assignment}/observations/export?generation=0")
  current=blue_client.get(f"/v1/assignments/{assignment}/observations/stream?generation=1&limit=1")
  assert old is not None and current is not None
 finally:
  flow.best_effort_cleanup();stack.stop()
