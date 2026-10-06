#!/bin/sh
# Keep the original challenge's /flag path visible from its exported OCI root.
set -eu
test -n "${FLAG:-}"
printf '%s\n' "$FLAG" > /opt/cyberfield/oci-root/flag
chmod 0644 /opt/cyberfield/oci-root/flag
