"""Ansible connection plugin for Sysbox guest operations."""

from __future__ import annotations

import base64
import hashlib
import json
import math
import os
import stat
import time
from urllib.error import HTTPError, URLError
from urllib.parse import quote, urlencode, urlsplit
from urllib.request import Request, urlopen

from ansible.errors import AnsibleConnectionFailure, AnsibleError
from ansible.plugins.connection import ConnectionBase


DOCUMENTATION = r"""
name: cyberfield_sysbox
short_description: Execute commands in CyberField nodes through the Sysbox API
description:
  - Uses the public Sysbox guest execution and file APIs.
  - Authentication is read only from C(CYBERFIELD_SYSBOX_TOKEN).
author: CyberField
version_added: "1.0.0"
options:
  sysbox_url:
    description: Base URL of the Sysbox API.
    required: true
    vars:
      - name: cyberfield_sysbox_url
  topology:
    description: Sysbox topology name.
    required: true
    vars:
      - name: cyberfield_topology
  node:
    description: Logical node name in the topology.
    required: true
    vars:
      - name: cyberfield_node
  poll_interval:
    description: Seconds between execution status polls.
    type: float
    default: 0.1
    vars:
      - name: cyberfield_poll_interval
  timeout:
    description: Overall command and HTTP timeout in seconds.
    type: float
    default: 30
    vars:
      - name: ansible_command_timeout
"""


class Connection(ConnectionBase):
    """Address guests by topology and logical node, never provider handles."""

    transport = "cyberfield_sysbox"
    has_pipelining = False
    allow_executable = False
    supports_persistence = False
    _MAX_RESPONSE = 4 << 20
    _MAX_FILE_SIZE = 16 << 20

    def _connect(self):
        return self

    def close(self):
        self._connected = False

    def _configuration(self):
        url = self.get_option("sysbox_url")
        topology = self.get_option("topology")
        node = self.get_option("node")
        token = os.environ.get("CYBERFIELD_SYSBOX_TOKEN")
        if not url or not topology or not node:
            raise AnsibleConnectionFailure(
                "cyberfield_sysbox requires cyberfield_sysbox_url, "
                "cyberfield_topology, and cyberfield_node"
            )
        if not token:
            raise AnsibleConnectionFailure(
                "cyberfield_sysbox requires CYBERFIELD_SYSBOX_TOKEN in the environment"
            )
        parsed = urlsplit(str(url))
        if (
            parsed.scheme not in ("http", "https")
            or not parsed.hostname
            or parsed.username is not None
            or parsed.password is not None
            or parsed.query
            or parsed.fragment
        ):
            raise AnsibleConnectionFailure("invalid Sysbox URL")
        return str(url).rstrip("/"), str(topology), str(node), token

    def _timing(self):
        timeout = float(self.get_option("timeout"))
        poll_interval = float(self.get_option("poll_interval"))
        if not math.isfinite(timeout) or timeout <= 0 or not math.isfinite(poll_interval) or poll_interval <= 0:
            raise AnsibleConnectionFailure("timeout and poll interval must be positive finite values")
        return timeout, poll_interval

    @staticmethod
    def _redact(message, token):
        return str(message).replace(token, "[REDACTED]") if token else str(message)

    def _request(self, method, path, token, *, body=None, content_type="application/json", timeout=None, headers=None):
        request_headers = {
            "Authorization": f"Bearer {token}",
            "Accept": "application/json",
            "X-Sysbox-Roles": "admin",
        }
        if body is not None:
            request_headers["Content-Type"] = content_type
        request_headers.update(headers or {})
        request = Request(path, data=body, headers=request_headers, method=method)
        try:
            with urlopen(request, timeout=timeout) as response:
                raw = response.read(self._MAX_RESPONSE + 1)
                if len(raw) > self._MAX_RESPONSE:
                    raise AnsibleConnectionFailure("Sysbox response exceeds size limit")
                value = json.loads(raw or b"{}")
                if not isinstance(value, dict):
                    raise AnsibleConnectionFailure("Sysbox response must be a JSON object")
                return value
        except HTTPError as exc:
            raw = exc.read(self._MAX_RESPONSE)
            try:
                value = json.loads(raw)
                detail = value.get("error", raw.decode("utf-8", "replace")) if isinstance(value, dict) else raw.decode("utf-8", "replace")
            except (ValueError, AttributeError):
                detail = raw.decode("utf-8", "replace")
            raise AnsibleConnectionFailure(
                self._redact(f"Sysbox HTTP {exc.code}: {str(detail)[:4096]}", token)
            ) from None
        except (URLError, TimeoutError, OSError) as exc:
            raise AnsibleConnectionFailure(
                self._redact(f"Sysbox request failed: {exc}", token)
            ) from None
        except (ValueError, TypeError) as exc:
            raise AnsibleConnectionFailure("Sysbox returned invalid JSON") from exc

    def exec_command(self, cmd, in_data=None, sudoable=True):
        super().exec_command(cmd, in_data=in_data, sudoable=sudoable)
        if in_data:
            raise AnsibleError("cyberfield_sysbox does not support command stdin")
        url, topology, node, token = self._configuration()
        timeout, poll_interval = self._timing()
        payload = json.dumps(
            {
                "argv": [self._play_context.executable or "/bin/sh", "-c", cmd],
                "timeout_seconds": max(1, int(timeout)),
            },
            separators=(",", ":"),
        ).encode()
        target = (
            f"{url}/v1/topologies/{quote(topology, safe='')}/nodes/"
            f"{quote(node, safe='')}/executions"
        )
        created = self._request("POST", target, token, body=payload, timeout=timeout)
        execution_id = created.get("id")
        if not isinstance(execution_id, str) or not execution_id:
            raise AnsibleConnectionFailure("Sysbox execution response omitted valid id")
        status_url = f"{url}/v1/executions/{quote(execution_id, safe='')}"
        deadline = time.monotonic() + timeout
        needs_cancel = True
        try:
            if created.get("status") != "queued":
                raise AnsibleConnectionFailure("Sysbox execution create response must be queued")
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise AnsibleConnectionFailure("Sysbox execution timed out")
                execution = self._request("GET", status_url, token, timeout=remaining)
                polled_id = execution.get("id")
                if not isinstance(polled_id, str) or not polled_id or polled_id != execution_id:
                    raise AnsibleConnectionFailure("Sysbox execution id mismatch")
                status = execution.get("status")
                if status == "completed":
                    needs_cancel = False
                    if execution.get("result_class") != "exit":
                        raise AnsibleConnectionFailure(
                            "Sysbox completed execution without result_class exit"
                        )
                    return self._completed_result(execution)
                if status in ("failed", "cancelled"):
                    needs_cancel = False
                    detail = execution.get("error") or f"Sysbox execution {status}"
                    raise AnsibleConnectionFailure(self._redact(str(detail)[:4096], token))
                if status not in ("queued", "running"):
                    raise AnsibleConnectionFailure(
                        self._redact(f"Sysbox returned unknown execution status: {str(status)[:1024]}", token)
                    )
                time.sleep(min(poll_interval, max(0, remaining)))
        finally:
            if needs_cancel:
                self._cancel(status_url, token, timeout)

    def _cancel(self, status_url, token, timeout):
        try:
            self._request(
                "POST",
                f"{status_url}/cancel",
                token,
                body=b"{}",
                timeout=max(0.1, min(timeout, 1)),
            )
        except BaseException:
            pass

    @staticmethod
    def _completed_result(execution):
        result = execution.get("result")
        if not isinstance(result, dict):
            raise AnsibleConnectionFailure("invalid Sysbox execution result: expected object")
        encoding = result.get("encoding")
        try:
            if encoding == "base64":
                stdout = base64.b64decode(result.get("stdout", ""), validate=True)
                stderr = base64.b64decode(result.get("stderr", ""), validate=True)
            else:
                raise ValueError(f"unsupported output encoding {encoding}")
            return int(result.get("exit_code", 0)), stdout, stderr
        except (ValueError, TypeError) as exc:
            raise AnsibleConnectionFailure(f"invalid Sysbox execution result: {exc}") from None

    def put_file(self, in_path, out_path):
        super().put_file(in_path, out_path)
        url, topology, node, token = self._configuration()
        timeout, poll_interval = self._timing()
        try:
            flags = os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0)
            descriptor = os.open(in_path, flags)
            metadata = os.fstat(descriptor)
            if not stat.S_ISREG(metadata.st_mode):
                raise AnsibleError(f"local upload source is not a regular file: {in_path}")
            if stat.S_IMODE(metadata.st_mode) & ~0o777:
                raise AnsibleError("local upload source has unsupported special permission bits")
            if metadata.st_size > self._MAX_FILE_SIZE:
                raise AnsibleError("Sysbox file upload exceeds the 16 MiB limit")
            with os.fdopen(descriptor, "rb") as source:
                descriptor = -1
                content = source.read(self._MAX_FILE_SIZE + 1)
            if len(content) > self._MAX_FILE_SIZE:
                raise AnsibleError("Sysbox file upload exceeds the 16 MiB limit")
            mode = stat.S_IMODE(metadata.st_mode)
        except AnsibleError:
            raise
        except OSError as exc:
            raise AnsibleError(f"cannot read local file {in_path}: {exc}") from None
        finally:
            if "descriptor" in locals() and descriptor >= 0:
                os.close(descriptor)
        query = urlencode({"path": out_path, "mode": f"{mode:04o}"})
        target = (
            f"{url}/v1/topologies/{quote(topology, safe='')}/nodes/"
            f"{quote(node, safe='')}/files?{query}"
        )
        created = self._request(
            "PUT",
            target,
            token,
            body=content,
            content_type="application/octet-stream",
            timeout=timeout,
            headers={"X-Content-SHA256": hashlib.sha256(content).hexdigest()},
        )
        operation_id = created.get("id")
        if not isinstance(operation_id, str) or not operation_id:
            raise AnsibleConnectionFailure("Sysbox file operation response omitted valid id")
        status_url = f"{url}/v1/file-operations/{quote(operation_id, safe='')}"
        deadline = time.monotonic() + timeout
        needs_cancel = True
        try:
            if created.get("status") != "queued":
                raise AnsibleConnectionFailure("Sysbox file operation create response must be queued")
            while True:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    raise AnsibleConnectionFailure("Sysbox file operation timed out")
                operation = self._request("GET", status_url, token, timeout=remaining)
                polled_id = operation.get("id")
                if not isinstance(polled_id, str) or not polled_id or polled_id != operation_id:
                    raise AnsibleConnectionFailure("Sysbox file operation id mismatch")
                status = operation.get("status")
                if status == "completed":
                    needs_cancel = False
                    return
                if status in ("failed", "cancelled"):
                    needs_cancel = False
                    detail = operation.get("error") or f"Sysbox file operation {status}"
                    raise AnsibleConnectionFailure(self._redact(str(detail)[:4096], token))
                if status not in ("queued", "running"):
                    raise AnsibleConnectionFailure(
                        self._redact(f"Sysbox returned unknown file operation status: {str(status)[:1024]}", token)
                    )
                time.sleep(min(poll_interval, max(0, remaining)))
        finally:
            if needs_cancel:
                self._cancel(status_url, token, timeout)

    def fetch_file(self, in_path, out_path):
        raise AnsibleError("cyberfield_sysbox does not support fetch_file")
