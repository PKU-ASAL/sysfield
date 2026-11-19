import io
import json
from urllib import error, request
from urllib.parse import parse_qs, urlsplit

import pytest

from scripts.blue_team import flag_submission_snapshot as snapshot
from scripts.blue_team.platform_publisher import HttpError


CAMPAIGN = "campaign+1"
TEAM = "red team"
OPENED = "2026-11-19T20:00:00+08:00"
TOKEN = "synthetic-admin-token"


def row(number, second, **fields):
    return {
        "id": f"00000000-0000-0000-0000-{number:012d}",
        "occurred_at": f"2026-11-19T12:00:{second}Z",
        "campaign_id": CAMPAIGN,
        "team_id": TEAM,
        "assignment_id": "assignment",
        "generation": 2,
        "objective_key": "one",
        "result": "correct",
        "score_delta": 0,
        "subject_id": "private-subject",
        "credential_id": "private-credential",
        "input_digest": "private-digest",
        **fields,
    }


class Pages:
    def __init__(self, *pages):
        self.pages = iter(pages)
        self.queries = []

    def get_authorized(self, url, token):
        assert token == TOKEN
        parts = urlsplit(url)
        assert parts.path == "/v1/campaigns/campaign%2B1/submissions"
        self.queries.append(parse_qs(parts.query))
        page = next(self.pages)
        if isinstance(page, Exception):
            raise page
        return 200, page


def export(output, pages, **kwargs):
    return snapshot.export_snapshot(
        transport=pages,
        platform_url="https://platform.example/",
        token=TOKEN,
        output=output,
        campaign_id=CAMPAIGN,
        team_id=TEAM,
        assignment_id="assignment",
        generation=2,
        opened_at=kwargs.pop("opened_at", OPENED),
        **kwargs,
    )


def test_first_success_per_objective_across_pages(tmp_path):
    latest = row(10, "09", result="already_solved")
    previous_assignment = row(9, "08", assignment_id="old", objective_key="irrelevant")
    repeated_only = row(8, "07", objective_key="two", result="already_solved")
    old_generation = row(7, "06", generation=1, objective_key="irrelevant")
    tie_later = row(6, "05", result="already_solved")
    tie_earlier = row(5, "05")
    failure = row(4, "03", result="incorrect", objective_key="failure")
    at_open = row(3, "00", objective_key="three", occurred_at=OPENED)
    before_open = row(2, "00", objective_key="too-early", occurred_at="2026-11-19T11:59:59Z")
    pages = Pages(
        {"items": [latest, previous_assignment, repeated_only], "next": repeated_only["id"]},
        {"items": [old_generation, tie_later, tie_earlier], "next": tie_earlier["id"]},
        {"items": [failure, at_open, before_open]},
    )
    output = tmp_path / "snapshot.json"
    assert export(output, pages, page_size=3) == 1
    base_query = {"team_id": [TEAM], "limit": ["3"]}
    assert pages.queries == [base_query, {**base_query, "before": [repeated_only["id"]]},
                             {**base_query, "before": [tie_earlier["id"]]}]
    fields = {"id", "occurred_at", "campaign_id", "team_id", "assignment_id", "generation", "objective_key", "result"}
    assert json.loads(output.read_text()) == {
        "campaign_id": CAMPAIGN,
        "team_id": TEAM,
        "assignment_id": "assignment",
        "generation": 2,
        "opened_at": OPENED,
        "items": [{key: item[key] for key in fields} for item in (tie_earlier,)],
    }


def test_refresh_replaces_snapshot_atomically_including_empty(tmp_path, monkeypatch):
    output = tmp_path / "snapshot.json"
    assert export(output, Pages({"items": [row(1, "01")]})) == 1
    original = output.read_bytes()
    replace = snapshot.os.replace

    def assert_then_replace(source, destination):
        assert destination == output
        assert output.read_bytes() == original
        with open(source, encoding="utf-8") as stream:
            assert json.load(stream)["items"] == []
        replace(source, destination)

    monkeypatch.setattr(snapshot.os, "replace", assert_then_replace)
    assert export(output, Pages({"items": []})) == 0
    assert json.loads(output.read_text())["items"] == []
    assert list(tmp_path.iterdir()) == [output]


def test_failed_replace_preserves_previous_file_and_removes_temp_file(tmp_path, monkeypatch):
    output = tmp_path / "snapshot.json"
    output.write_text("previous snapshot")

    def fail(source, destination):
        raise OSError("private-output-path")

    monkeypatch.setattr(snapshot.os, "replace", fail)
    with pytest.raises(snapshot.SnapshotError, match="could not replace snapshot output") as exc:
        export(output, Pages({"items": []}))
    assert "private-output-path" not in str(exc.value)
    assert output.read_text() == "previous snapshot"
    assert list(tmp_path.iterdir()) == [output]


@pytest.mark.parametrize("bad_page", [
    {"items": [row(2, "02")], "next": row(2, "02")["id"]},  # repeated cursor and row
    {"items": [row(2, "01")]},  # repeated ID with a changed timestamp
    {"items": [row(3, "03")]},  # out of order across page boundary
    {"items": [row(1, "01")], "next": row(2, "02")["id"]},  # cursor points backward
    {"items": [row(1, "01")], "next": None},
    {"items": []},
    {"items": [row(1, "01", team_id="other")]},
    {"items": [row(1, "01", objective_key=None)]},
    {"items": {}},
    HttpError(503, "private-payload"),
])
def test_bad_continuation_preserves_last_snapshot(tmp_path, bad_page):
    output = tmp_path / "snapshot.json"
    output.write_text("previous snapshot")
    first = row(2, "02")
    with pytest.raises(snapshot.SnapshotError) as exc:
        export(output, Pages({"items": [first], "next": first["id"]}, bad_page))
    assert "private-payload" not in str(exc.value)
    assert output.read_text() == "previous snapshot"
    assert list(tmp_path.iterdir()) == [output]


@pytest.mark.parametrize("opened_at", ["2026-11-19T12:00:00", "2026-11-19 12:00:00Z", "2026-11-19T12:00:00+00:60"])
def test_requires_timezone_rfc3339(tmp_path, opened_at):
    with pytest.raises(snapshot.SnapshotError, match="opened_at"):
        export(tmp_path / "snapshot.json", Pages(), opened_at=opened_at)


def test_ordering_checks_full_timestamp_precision(tmp_path):
    newer = row(1, "00.000000009")
    older = row(2, "00.000000001")
    output = tmp_path / "snapshot.json"
    assert export(output, Pages({"items": [newer, older]})) == 1
    assert json.loads(output.read_text())["items"][0]["id"] == older["id"]


@pytest.mark.parametrize("session_cookie", [False, True])
def test_cli_uses_existing_transport_and_redacts_http_errors(tmp_path, monkeypatch, capsys, session_cookie):
    output = tmp_path / "snapshot.json"
    monkeypatch.setenv("SYSFIELD_ADMIN_TOKEN", TOKEN)

    def fail(req, *, timeout):
        if session_cookie:
            assert req.get_header("Cookie") == f"sysfield_session={TOKEN}"
            assert req.get_header("Authorization") is None
        else:
            assert req.get_header("Authorization") == f"Bearer {TOKEN}"
        assert req.get_method() == "GET"
        redirected = request.HTTPRedirectHandler().redirect_request(
            req, None, 302, "Found", {}, "https://other.example/"
        )
        assert redirected.get_header("Authorization") is None
        assert redirected.get_header("Cookie") is None
        body = io.BytesIO(json.dumps({"error": f"private-payload {TOKEN}"}).encode())
        raise error.HTTPError(req.full_url, 403, "Forbidden", {}, body)

    monkeypatch.setattr(request, "urlopen", fail)
    assert snapshot.main([
        "--platform-url", "https://platform.example", "--campaign-id", CAMPAIGN,
        "--team-id", TEAM, "--assignment-id", "assignment", "--generation", "2",
        "--opened-at", OPENED, "--output", str(output),
        *(["--session-cookie"] if session_cookie else []),
    ]) == 1
    stdout, stderr = capsys.readouterr()
    assert stdout == ""
    assert "HTTP 403" in stderr
    assert TOKEN not in stderr and "private-payload" not in stderr
    assert not output.exists()
