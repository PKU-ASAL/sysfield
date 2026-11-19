"""Unit tests for the shared polling primitive."""

import pytest

from tests.e2e.harness.api import APIError
from tests.e2e.harness.wait import wait_until


def test_returns_the_first_truthy_result():
    answers = iter([None, "", "ready"])
    assert wait_until("x", lambda: next(answers), timeout=1, sleep=lambda _: None) == "ready"


def test_retries_transient_transport_errors():
    calls = []

    def flaky():
        calls.append(True)
        if len(calls) < 3:
            raise APIError(503, "starting")
        return "ready"

    assert wait_until("x", flaky, timeout=1, sleep=lambda _: None) == "ready"
    assert len(calls) == 3


def test_assertion_errors_are_verdicts_not_timeouts():
    def failed():
        raise AssertionError("assignment failed: boom")

    with pytest.raises(AssertionError, match="assignment failed"):
        wait_until("x", failed, timeout=1, sleep=lambda _: None)


def test_timeout_reports_the_description_and_last_error():
    def unavailable():
        raise APIError(503, "starting")

    with pytest.raises(AssertionError, match="x: timed out \\(HTTP 503: starting\\)"):
        wait_until("x", unavailable, timeout=0, sleep=lambda _: None)


def test_retry_errors_can_be_disabled():
    with pytest.raises(APIError):
        wait_until("x", lambda: (_ for _ in ()).throw(APIError(500, "no")), timeout=1, retry_errors=())
