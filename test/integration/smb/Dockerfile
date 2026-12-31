# syntax=docker/dockerfile:1.7
# An SMB server for the integration suite (share_servers_test.go): Samba, which
# runs as a program. The tests add its users.
# Test infrastructure only; never published.
FROM debian:trixie-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
RUN apt-get update \
    && apt-get install -y --no-install-recommends samba \
    && rm -rf /var/lib/apt/lists/*
COPY smb.conf /etc/samba/smb.conf
EXPOSE 445
VOLUME /films
CMD ["smbd", "--foreground", "--no-process-group", "--debug-stdout"]
