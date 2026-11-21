import fcntl
import logging
import os
from pathlib import Path
import signal
import threading

from .adapter.http import server
from .adapter.business_logs import consume_directory
from .adapter.observation import Platform
from .adapter.sqlite import Store
from .app.discovery import sync


def secret(name):
    return Path(os.environ[name + "_FILE"]).read_text().strip()


def main():
    os.umask(0o077)
    logging.basicConfig(level=logging.INFO)
    campaign = os.environ["DETECTION_CAMPAIGN"]
    directory = Path(os.getenv("DETECTION_DATA", "/data"))
    directory.mkdir(parents=True, exist_ok=True)
    interval = float(os.getenv("DETECTION_INTERVAL", "5"))
    if interval <= 0:
        raise ValueError("poll interval must be positive")
    stop = threading.Event()
    for name in (signal.SIGTERM, signal.SIGINT):
        signal.signal(name, lambda *_: stop.set())
    with (directory / "service.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        store = Store(directory / "state.db", secret("DETECTION_CURSOR_KEY"))
        api = server(store, secret("DETECTION_API_TOKEN"), campaign, "0.0.0.0", int(os.getenv("DETECTION_PORT", "8080")))
        platform = Platform(os.environ["DETECTION_PLATFORM_URL"], secret("DETECTION_ANALYSIS_TOKEN"), os.getenv("DETECTION_GATEWAY_URL"))
        business_root = os.getenv("DETECTION_BUSINESS_ROOT")
        business = (lambda scope: consume_directory(store, scope, business_root)) if business_root else None
        http_thread = threading.Thread(target=api.serve_forever, name="detection-http")
        http_thread.start()
        try:
            while not stop.is_set():
                try:
                    sync(platform, store, campaign, stop, business=business)
                except (OSError, ValueError, KeyError, TypeError) as exc:
                    logging.error("discovery failed (%s)", type(exc).__name__)
                stop.wait(interval)
        finally:
            api.shutdown()
            http_thread.join()
            api.server_close()
            store.close()


if __name__ == "__main__":
    main()
