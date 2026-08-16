# WireGuard Ingress Operations

CyberField's production ingress uses two processes:

```text
cyberfieldd -> Unix socket -> cyberfield-ingress (CAP_NET_ADMIN)
```

The helper owns the WireGuard interface, forwarding, routes, and nftables. The
API daemon should not receive `CAP_NET_ADMIN` in production.

Required host prerequisites:

- WireGuard kernel support and `wireguard-tools` (`wg`, `wg-quick`);
- `/dev/net/tun`;
- a helper service with `CAP_NET_ADMIN`;
- an explicit gateway endpoint and gateway public key;
- a dedicated interface name, normally `wg-cyberfield`.

Example environment:

```sh
export CYBERFIELD_INGRESS_ENDPOINT='vpn.example.org:51820'
export CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY='<gateway-public-key>'
export CYBERFIELD_INGRESS_INTERFACE='wg-cyberfield'
export CYBERFIELD_INGRESS_HELPER_SOCKET='/run/cyberfield/ingress.sock'
```

Start the helper with the least privileged service account that has only
`CAP_NET_ADMIN`:

```sh
setcap cap_net_admin+ep /usr/local/bin/cyberfield-ingress
/usr/local/bin/cyberfield-ingress \
  -socket /run/cyberfield/ingress.sock \
  -interface wg-cyberfield
```

Then start CyberField. It uses the Unix socket client and does not execute host
network commands itself. A missing helper socket, WireGuard capability, or
gateway configuration is a hard configuration/runtime error.

The single-host gate is intentionally strict:

```sh
CYBERFIELD_INGRESS_SANDBOX=<ready-sandbox-id> make single-host-ingress
```

It requires `wg` and `wg-quick`, consumes the profile once, verifies revoke,
and must be extended with a real client namespace test before production signoff.
