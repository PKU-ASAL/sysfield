import json
from urllib.error import HTTPError
from urllib.parse import quote

from .consume import consume_frames


def classify(exc):
    """A bounded failure class for /v1/sources; the exception type says nothing about what to do."""
    if isinstance(exc, HTTPError):
        if exc.code == 404:
            return "not_found"
        if exc.code in (401, 403):
            return "forbidden"
        return "unavailable" if exc.code == 429 or exc.code >= 500 else "rejected"
    if isinstance(exc, OSError):
        return "unreachable"
    if isinstance(exc, ValueError):
        return "protocol"
    return "malformed"


def cursor_expired(exc):
    """True only for the gateway's ``410 {"error":"cursor_expired"}``: a cursor it cannot verify any more.

    The body is read here, where the error is caught, and nothing else counts: another status, another
    error name, a body that is not a JSON object or cannot be read is an ordinary failure. (A cursor that
    verifies but belongs to another environment is a 400 and a caller mistake, never healed.)
    """
    if exc.code != 410:
        return False
    try:
        body = json.loads(exc.read(4096))
    except Exception:  # noqa: BLE001 - an unreadable or unparseable body is not the signal
        return False
    return isinstance(body, dict) and body.get("error") == "cursor_expired"


def generation_catalog(rows, assignment, newest):
    """Trusted catalog rows by generation. Rows newer than the directory read are picked up next round."""
    catalog = {}
    for row in rows:
        generation = row["generation"]
        if row["assignment_id"] != assignment:
            raise ValueError("generation scope mismatch")
        if type(generation) is not int or generation < 0 or generation in catalog:
            raise ValueError("invalid generation directory")
        if generation <= newest:
            catalog[generation] = row
    return catalog


def sync(platform, store, campaign, stop, pages_per_source=8, business=None):
    """One discovery round.

    Only generations the trusted catalog lists are read. ``pending`` means nothing has been
    captured yet and is never an error: either the catalog does not list the generation, or
    it lists it (the platform creates generation 0 with every environment, deployed or not)
    but the gateway answers 404 because the archive holds nothing for it and no data was read
    before. A pending generation is asked again every round. A 404 after data was read is an
    error: the archive vanished. A released generation whose end (catalog ``ended_at`` or a
    retired environment) was observed before the poll is ``sealed`` after one complete
    checkpoint and is not read again: its history stays queryable.
    """
    cursor = ""
    while not stop.is_set():
        page = platform.get(f"/v1/campaigns/{quote(campaign, safe='')}/analysis/environments", after=cursor, limit=100)
        for env in page["environments"]:
            aid = env["assignment_id"]
            if env["campaign_id"] != campaign or aid <= cursor:
                raise ValueError("invalid environment directory")
            cursor = aid
            path = f"/v1/assignments/{quote(aid, safe='')}/observations"
            current = {"campaign_id": campaign, "assignment_id": aid, "generation": env["generation"]}
            try:
                catalog = generation_catalog(platform.get(path + "/generations")["generations"], aid, env["generation"])
                for generation in range(env["generation"] + 1):
                    scope = {**current, "generation": generation}
                    entry = catalog.get(generation)
                    if entry is None:
                        store.mark_pending(scope)
                        continue
                    if store.state(scope) == "sealed":
                        if business:
                            business(scope)
                        continue
                    # A retired environment (admin archive, scenario retirement) has ended even though the
                    # generation catalog only writes ended_at on reset. Release is still required to seal.
                    ended = env.get("retired") is True or entry.get("ended_at") is not None
                    final = ended and entry.get("released") is True
                    reset = False

                    def read_page(checkpoint):
                        query = {"generation": generation}
                        if checkpoint:
                            query["cursor"] = checkpoint
                        return consume_frames(store, scope, platform.frames(path + "/export", **query), ended=ended, final=final)

                    try:
                        for _ in range(pages_per_source):
                            if stop.is_set():
                                return
                            checkpoint = store.checkpoint(scope)
                            try:
                                complete = read_page(checkpoint)
                            except HTTPError as exc:
                                # A cursor the gateway can no longer verify (it restarted): read this source again from
                                # the beginning, once per round. A failure of that fresh read is an ordinary error.
                                if not (checkpoint and not reset and cursor_expired(exc)):
                                    raise
                                store.reset_cursor(scope)
                                reset = True
                                complete = read_page(None)
                            if complete:
                                break
                    except HTTPError as exc:
                        if exc.code == 404 and store.checkpoint(scope) is None and not reset:
                            store.mark_pending(scope)
                            continue
                        store.failed(scope, classify(exc))
                    except (OSError, ValueError, KeyError, TypeError) as exc:
                        store.failed(scope, classify(exc))
                    if business:
                        business(scope)
            except (OSError, ValueError, KeyError, TypeError) as exc:
                store.failed(current, classify(exc))
        following = page.get("next")
        if not following:
            return
        if not page["environments"] or following != cursor:
            raise ValueError("invalid environment pagination")
