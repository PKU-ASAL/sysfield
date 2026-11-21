import json
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, request, *args, **kwargs):
        return None


class Platform:
    def __init__(self, url, token, gateway=None):
        self.base = self.validate(url)
        self.gateway = self.validate(gateway or url)
        self.token = token
        self.opener = build_opener(NoRedirect())

    @staticmethod
    def validate(url):
        parts = urlsplit(url)
        if parts.scheme not in ("http", "https") or not parts.hostname or parts.username or parts.query or parts.fragment:
            raise ValueError("invalid platform URL")
        return url.rstrip("/")

    def request(self, path, query, gateway=False):
        return self.opener.open(Request((self.gateway if gateway else self.base) + path + "?" + urlencode(query),
            headers={"Authorization": "Bearer " + self.token, "Prefer": "sysfield-incremental"}), timeout=30)

    def get(self, path, **query):
        with self.request(path, query) as response:
            return json.load(response)

    def frames(self, path, **query):
        with self.request(path, query, gateway=True) as response:
            total = 0
            for _ in range(4098):
                line = response.readline((64 << 20) + 1)
                if not line:
                    return
                total += len(line)
                if len(line) > 64 << 20 or total > 72 << 20 or not line.endswith(b"\n"):
                    raise ValueError("invalid export byte budget or truncated line")
                frame = json.loads(line)
                if not isinstance(frame, dict):
                    raise ValueError("invalid frame")
                yield frame
            raise ValueError("too many export frames")
