# Sysbox Guest Execution Probe

Standalone diagnostic client for the public Sysbox guest-operation HTTP API. It does not import CyberField product packages.

```bash
go run ./tools/guestexec-probe exec --api http://127.0.0.1:8080 --token "$SYSBOX_API_TOKEN" --topology lab --node web --timeout 30s -- uname -a
go run ./tools/guestexec-probe put --api http://127.0.0.1:8080 --token "$SYSBOX_API_TOKEN" --topology lab --node web --src ./tool --dst /opt/tool --mode 0700
```

`exec` polls the durable execution until it reaches a terminal state. Local cancellation requests remote cancellation. A guest non-zero exit is printed as a structured result rather than treated as an HTTP transport failure.
