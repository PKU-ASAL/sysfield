import pytest
from tests.e2e import test_offensive_full as offensive


def test_offensive_acceptance_drains_all_export_cursors(monkeypatch):
    calls = []
    def chunk(client, assignment, cursor='', generation=None):
        calls.append((cursor, generation))
        return ([{'sequence': 1, 'offset': 10 if cursor else 0, 'event': {'marker': 'late' if cursor else 'early'}}],
                {'snapshot': {'id': 'fixed'}, 'complete': bool(cursor),
                 'next_cursor': '' if cursor else 'continuation'})
    monkeypatch.setattr(offensive, '_export_chunk', chunk)
    events, checkpoint = offensive._export_snapshot(None, 'assignment', 7)
    assert len(events) == 2 and checkpoint['complete']
    assert any(row['event']['marker'] == 'late' for row in events)
    assert calls == [('', 7), ('continuation', 7)]


def test_offensive_acceptance_rejects_duplicate_export_positions(monkeypatch):
    def chunk(client, assignment, cursor='', generation=None):
        return ([{'sequence': 1, 'offset': 0}],
                {'snapshot': 'fixed', 'complete': bool(cursor), 'next_cursor': 'continuation'})
    monkeypatch.setattr(offensive, '_export_chunk', chunk)
    with pytest.raises(AssertionError, match='repeated an event position'):
        offensive._export_snapshot(None, 'assignment', 0)
