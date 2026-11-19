import pytest
from tests.e2e.cases.private.test_soak import verify_proof, validate_samples


def test_soak_rejects_production_daemon_and_namespace():
    proof={'outer_daemon':'host','inner_daemon':'inner','outer_netns':'hostnet','inner_netns':'innernet'}
    verify_proof(proof,'inner','innernet')
    with pytest.raises(ValueError):verify_proof(proof,'host','innernet')
    with pytest.raises(ValueError):verify_proof(proof,'inner','hostnet')


def test_cleanliness_requires_no_unreleased_ownership():
    row={'unfinished':0,'leases':0,'packages':0,'subnets':0,'blocked':0,'db_waiters':0,'max_operation_age':0}
    validate_samples([row],True)
    with pytest.raises(AssertionError):validate_samples([{**row,'leases':1}],True)
    with pytest.raises(AssertionError):validate_samples([{**row,'blocked':1}],False)
    with pytest.raises(AssertionError):validate_samples([],True)


def test_target_selection_uses_revision_identity_not_api_order():
    from tests.e2e.cases.private.test_soak import select_target, reset_target
    revisions={'first':'r1','second':'r2','slow':'rs'}
    rows=[{'assignment_id':'slow','scenario_revision_id':'rs','active':False},
          {'assignment_id':'second','scenario_revision_id':'r2','active':False},
          {'assignment_id':'first','scenario_revision_id':'r1','active':True}]
    assert select_target(rows,revisions,False)['assignment_id']=='second'
    assert select_target(rows,revisions,True)['assignment_id']=='slow'
    assert reset_target([(None,'slow'),(None,'fast')],'slow',0)=='fast'
