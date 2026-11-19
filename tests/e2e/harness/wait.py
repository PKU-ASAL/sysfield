"""One polling primitive for the real-stack suites.

Every suite waits for the platform to converge, but they previously implemented
that loop (with slightly different timeout messages) in four places. The
predicate is polled until it returns a truthy value; transient transport errors
are retried so a restarting service does not fail an otherwise valid wait.
Assertion errors raised by the predicate propagate immediately: a contradiction
(a failed assignment, a changed identity) is not a timeout.
"""

from __future__ import annotations

import time
import urllib.error

from .api import APIError

DEFAULT_RETRY_ERRORS = (APIError, urllib.error.URLError, OSError)


def wait_until(
    description: str,
    predicate,
    *,
    timeout: float = 90.0,
    interval: float = 0.5,
    retry_errors=DEFAULT_RETRY_ERRORS,
    clock=time.monotonic,
    sleep=time.sleep,
):
    """Poll ``predicate`` until truthy or ``timeout`` seconds elapse.

    ``retry_errors`` narrows the transient failures that are treated as "not
    ready yet"; pass ``()`` when a transport error must fail the wait.
    """
    deadline = clock() + timeout
    last = "no matching evidence"
    while True:
        try:
            result = predicate()
            if result:
                return result
        except retry_errors as error:
            # Server error bodies name the failing dependency (for example
            # "ingest: Loki unavailable"); never include request credentials.
            if isinstance(error, APIError):
                last = f"HTTP {error.status}: {error.body[:200]}"
            else:
                last = type(error).__name__
        remaining = deadline - clock()
        if remaining <= 0:
            raise AssertionError(f"{description}: timed out ({last})")
        sleep(min(interval, remaining))
