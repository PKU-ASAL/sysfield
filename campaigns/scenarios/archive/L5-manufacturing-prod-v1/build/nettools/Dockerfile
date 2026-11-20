FROM docker.1ms.run/library/debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends nftables && rm -rf /var/lib/apt/lists/*
RUN mkdir -p /out/lib && cp /usr/sbin/nft /out/nft.bin && \
    ldd /usr/sbin/nft | awk '/=> \// { print $3 } /^\s*\// {print $1}' | xargs -r -I{} cp {} /out/lib/ && \
    cp /lib64/ld-linux-x86-64.so.2 /out/lib/
COPY nettools/nft /out/nft
RUN chmod 755 /out/nft
