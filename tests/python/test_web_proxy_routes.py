"""开发代理与生产 nginx 的 API 路由必须一致。

前端只用根相对路径，所以它在开发（Vite dev server）和生产（nginx）里访问的是
同一批 URL；两边的反代表一旦分叉，本地测出来的行为就不代表线上。这不是假想的
风险：观测实时流曾经在开发侧被前缀规则吃掉，而生产把这条路径交给能力网关。

本文件把两份配置当作数据来比对，而不是各断言一次"存在某个字符串"：它从两份配置
里各自解析出「谁服务哪条路径」，再要求同一条路径指向同一个上游角色。
"""

from __future__ import annotations

import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
NGINX = ROOT / "deploy" / "nginx.conf"
VITE = ROOT / "apps" / "match" / "vite.config.ts"

CYBERFIELDD_PORT = "39880"
GATEWAY_PORT = "39882"

# location ~ ^<pattern>$ { ... proxy_pass http://<upstream>; ... }
_NGINX_LOCATION = re.compile(
    r"location\s+~\s+(?P<pattern>\S+)\s*\{(?P<body>.*?)\n\s*\}", re.DOTALL
)
_NGINX_PREFIX_LOCATION = re.compile(
    r"location\s+(?P<pattern>/[\w/\[\]^$.*+?()|-]*)\s*\{(?P<body>.*?)\n\s*\}", re.DOTALL
)
_NGINX_PROXY_PASS = re.compile(r"proxy_pass\s+http://(?P<upstream>[^;]+);")

# "<key>": "<url>",  — keys may span lines (the auth regex does).
_VITE_PROXY_ENTRY = re.compile(r'(?P<key>"(?:[^"\\]|\\.)*")\s*:\s*(?P<value>"[^"]*")', re.DOTALL)


def _port(upstream: str) -> str:
    return upstream.rsplit(":", 1)[-1]


def nginx_routes() -> list[tuple[str, str]]:
    """(path pattern, upstream port) for every /v1 route nginx declares, in file order."""
    text = NGINX.read_text(encoding="utf-8")
    matches = sorted(
        (*_NGINX_LOCATION.finditer(text), *_NGINX_PREFIX_LOCATION.finditer(text)),
        key=lambda m: m.start(),
    )
    routes: list[tuple[str, str]] = []
    for match in matches:
        proxy = _NGINX_PROXY_PASS.search(match.group("body"))
        if proxy is None:
            continue
        pattern = match.group("pattern").strip("^$\\")
        if "/v1" not in pattern:
            continue
        routes.append((pattern, _port(proxy.group("upstream"))))
    return routes


def vite_routes() -> list[tuple[str, str]]:
    """(path pattern, upstream port) for every proxy entry Vite declares, in order."""
    text = VITE.read_text(encoding="utf-8")
    block = text.split("proxy:", 1)[1].split("},", 1)[0]
    routes: list[tuple[str, str]] = []
    for match in _VITE_PROXY_ENTRY.finditer(block):
        key = match.group("key")[1:-1]
        # The config writes regex keys with escaped slashes rather than in quotes.
        key = key.replace("\\\\", "\\")
        if "/v1" not in key:
            continue
        routes.append((key.strip("^$()"), _port(match.group("value")[1:-1])))
    return routes


def _route_for(routes: list[tuple[str, str]], needle: str) -> list[str]:
    return [port for pattern, port in routes if needle in pattern]


def test_the_observations_stream_goes_to_the_gateway_in_both_environments() -> None:
    # Production sends this path to the capability gateway, which owns the
    # ownership check and the Loki reverse proxy. Development has to match, or the
    # path is either unroutable locally (cyberfieldd has no such route) or skips
    # the gateway's authorization.
    assert _route_for(nginx_routes(), "observations/stream") == [GATEWAY_PORT]
    assert _route_for(vite_routes(), "observations/stream") == [GATEWAY_PORT]


def test_the_rest_of_the_api_still_goes_to_cyberfieldd_in_both_environments() -> None:
    assert CYBERFIELDD_PORT in _route_for(nginx_routes(), "/v1/")
    assert CYBERFIELDD_PORT in _route_for(vite_routes(), "/v1")


def test_the_specific_vite_rule_precedes_the_api_prefix() -> None:
    # Vite applies proxy entries in declaration order, so a stream rule placed
    # after "/v1" would never see a stream request.
    patterns = [pattern for pattern, _ in vite_routes()]
    stream = next(i for i, p in enumerate(patterns) if "observations/stream" in p)
    prefix = next(i for i, p in enumerate(patterns) if p == "/v1")
    assert stream < prefix, patterns


def test_both_configs_route_the_stream_through_the_same_kind_of_match() -> None:
    # An exact path (nginx anchors with $, vite allows a query string) rather than
    # a prefix: a prefix rule would also capture /observations itself.
    nginx_stream = next(p for p, _ in nginx_routes() if "observations/stream" in p)
    vite_stream = next(p for p, _ in vite_routes() if "observations/stream" in p)
    assert "[^/]+" in nginx_stream and "[^/]+" in vite_stream, (nginx_stream, vite_stream)

def test_archive_export_routes_to_gateway_before_api_prefix():
    for routes in (nginx_routes(), vite_routes()):
        assert _route_for(routes, 'observations/export') == [GATEWAY_PORT]
        exported=next(i for i,(pattern,_) in enumerate(routes) if 'observations/export' in pattern)
        prefix=next(i for i,(pattern,port) in enumerate(routes) if port==CYBERFIELDD_PORT and pattern in ('/v1/', '/v1'))
        assert exported<prefix
    text=NGINX.read_text();block=next(m.group('body') for m in _NGINX_LOCATION.finditer(text) if 'observations/export' in m.group('pattern'))
    assert 'proxy_buffering off;' in block


def test_grafana_explore_is_not_handled_by_the_spa_in_development():
    assert 'location /grafana/' in NGINX.read_text()
    assert '"/grafana/"' in VITE.read_text()


def test_local_registration_and_password_routes_are_proxied_not_spa():
    import json
    nginx_pattern = next(
        m.group('pattern') for m in _NGINX_LOCATION.finditer(NGINX.read_text())
        if m.group('pattern').startswith('^/auth/')
    )
    vite_pattern = next(
        json.loads(m.group('key')) for m in _VITE_PROXY_ENTRY.finditer(VITE.read_text())
        if '/auth/' in m.group('key')
    )
    for pattern in (nginx_pattern, vite_pattern):
        for path in ('/auth/local/login', '/auth/local/register', '/auth/local/password'):
            assert re.search(pattern, path), (pattern, path)
        assert not re.search(pattern, '/auth/continue')


def test_scenario_upload_has_dedicated_limit_and_api_headers():
    text = NGINX.read_text()
    block = re.search(r'location\s*=\s*/v1/scenarios\s*\{(.*?)\n\s*\}', text, re.S).group(1)
    assert 'client_max_body_size 64m;' in block
    assert 'proxy_pass http://$cyberfield_api:39880;' in block
    for header in ('Host', 'X-Real-IP', 'X-Forwarded-For', 'X-Forwarded-Proto'):
        assert f'proxy_set_header {header} ' in block
    general = re.search(r'location /v1/\s*\{(.*?)\n\s*\}', text, re.S).group(1)
    assert 'client_max_body_size 40m;' in general
