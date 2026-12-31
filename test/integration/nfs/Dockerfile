# syntax=docker/dockerfile:1.7
# An NFS server for the integration suite (network_shares_test.go): NFS-Ganesha,
# which runs as a program and leaves the kernel's server alone. Versions 3 and 4.
# Test infrastructure only; never published.
FROM debian:trixie-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends netbase nfs-ganesha nfs-ganesha-vfs rpcbind \
    && rm -rf /var/lib/apt/lists/*
COPY ganesha.conf /etc/ganesha/ganesha.conf
COPY start.sh /usr/local/bin/start.sh
EXPOSE 2049
CMD ["sh", "/usr/local/bin/start.sh"]
