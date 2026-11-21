def consume_frames(store, scope, frames, ended=False, final=False):
    events = []
    trailer = None
    seen = set()
    for frame in frames:
        if trailer is not None:
            raise ValueError("data after checkpoint")
        if frame.get("type") == "checkpoint":
            trailer = frame
            continue
        if frame.get("type") != "event" or not isinstance(frame.get("event"), dict):
            raise ValueError("invalid event frame")
        event_id = frame.get("event_id")
        event = frame["event"]
        if not isinstance(event_id, str) or not event_id or event_id in seen or event.get("event_id", event_id) != event_id:
            raise ValueError("conflicting event identity")
        seen.add(event_id)
        events.append({**event, "event_id": event_id})
        if len(events) > 4096:
            raise ValueError("export record budget exceeded")
    if trailer is None or type(trailer.get("count")) is not int or trailer.get("count") != len(events) or type(trailer.get("complete")) is not bool:
        raise ValueError("missing or invalid checkpoint")
    cursor = trailer.get("resume_cursor" if trailer["complete"] else "next_cursor")
    if not isinstance(cursor, str) or not cursor:
        raise ValueError("gateway must support incremental export")
    if not trailer["complete"] and cursor == store.checkpoint(scope):
        raise ValueError("export cursor did not advance")
    # Sealed only once a complete checkpoint was read after the generation ended and was released.
    state = "sealed" if final and trailer["complete"] else "draining" if ended else "active"
    store.consume(scope, events, cursor, caught_up=trailer["complete"], state=state)
    return trailer["complete"]
