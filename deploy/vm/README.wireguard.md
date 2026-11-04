# Optional VM WireGuard scope

Combine `compose.cyberfield.vm.yml` with the normal sysfield-match stack only when
VM support is intended. Default Docker deployments do not enable peer scope.

`CYBERFIELD_WG_PEER_SCOPE=true` enables server-side IPv4 source/destination
authorization. `CYBERFIELD_WG_TUN_NAME` selects the Linux TUN interface for
this deployment and defaults to `cfwg0`; the process fails closed if that name
is already in use. Set a different free name in the deployment environment when
a host already owns `cfwg0`. The configured name is used by WireGuard and its
firewall rules.

`CYBERFIELD_WG_VM_CIDRS=10.224.0.0/12,10.240.0.0/12` declares the Windows AD
and Firecracker address pools; it is not a blanket firewall exception. The
Compose default can be overridden per deployment and must match the VM pools
configured in the Sysbox scenario definitions. The control
plane sends `destination_cidrs` separately from WireGuard's source
`allowed_ips`. `/v2/info` must advertise `peer_scope=true`; an old data plane
is refused rather than silently ignoring destination authorization.

The scoped service allows each peer's exact tunnel /32 only to its authorized
/24-or-narrower environment networks. Decrypted traffic to the host is denied.
Registered VM subnets receive host-initiated-connection and management-network
protection. These subnet guards remain after peer revocation until service
shutdown so revoking access does not expose a VM that is still running.
No blanket rules are installed against unrelated subnets in the VM pool.

Before deployment, reserve non-overlapping host/VM/overlay networks. Existing
host VPN addresses must not overlap contestant tunnel addresses, and existing
host VPN routes must not steal environment routes. The scoped API rejects a
tunnel address already owned by the host or another active peer. The legacy
hash-derived /24 allocator is not a production-scale collision-free allocator;
collisions fail closed and need a later allocation design, not broad firewall
exceptions. Only one scoped sysfield-match WireGuard service may run on a host: the filter-chain names, overlay, and packet mark are currently shared. A custom interface name resolves host name conflicts but does not enable multiple service instances on one host.

The VM Sysbox overlay now waits for `/v1/health` before agent registration;
the selected runtime image must provide `curl` for this health check.

Validation must use actual platform credentials: prove own-VM health access,
then deliberately widen client routes and prove cross-team and host access
denied. Revoke while the VM remains healthy, prove the old credential fails,
regrant, reset to a new runtime, and finally archive and verify empty inventory,
revoked leases and removed host resources. A successful handshake alone is not
acceptance.

Rollback: archive/destroy the optional VM assignments first and verify cleanup;
stop the scoped WireGuard service so its owned chains/rules are removed; remove
the optional VM overlays and return to the original Docker configuration.
Do not disable the scope flag while active VM assignments still rely on it.
Never flush host-wide firewall rules or stop unrelated VPNs for rollback.

This milestone verifies two L0 Firecracker teams, not phase-5 production scale,
untrusted custom artifacts, guest internet policy or reboot recovery. No
libvirt provider or Firecracker substrate implementation is duplicated here.
