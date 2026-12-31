# syntax=docker/dockerfile:1.7
# An NFS server for the integration suite (share_servers_test.go): NFS-Ganesha,
# which runs as a program and leaves the kernel's server alone. Versions 3 and 4.
# Test infrastructure only; never published.
FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
# netbase: without its list of services, rpcbind does not listen on its port.
RUN apt-get update \
    && apt-get install -y --no-install-recommends netbase nfs-ganesha nfs-ganesha-vfs rpcbind \
    && rm -rf /var/lib/apt/lists/*
COPY ganesha.conf /etc/ganesha/ganesha.conf
COPY start.sh /usr/local/bin/start.sh
EXPOSE 111 2049
VOLUME /films /squashed
CMD ["sh", "/usr/local/bin/start.sh"]
