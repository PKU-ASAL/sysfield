import pytest
from tests.e2e.test_soak import verify_proof, validate_samples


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
