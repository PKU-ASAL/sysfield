# Build context is the output directory from build.py, not an upstream tree.
# Reuse the matching v1.0.0 BPF programs and runtime assets; replace only Go daemon.
FROM quay.io/cilium/tetragon@sha256:a680dca9b408434cea1cca015e6a14456f820506d2fd208a0c0588a9737d7cb5
ARG SOURCE_TREE_SHA256
LABEL org.opencontainers.image.title="CyberField filtered durable Tetragon source" \
      org.opencontainers.image.revision="90c0769a694bea9ab495a4bb4384c6128b57a858" \
      cyberfield.source.tree.sha256="${SOURCE_TREE_SHA256}"
COPY tetragon-source /usr/bin/tetragon
COPY source-build.json /etc/cyberfield-source-build.json
