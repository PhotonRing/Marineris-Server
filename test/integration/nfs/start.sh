#!/bin/sh
# rpcbind tells the clients of version 3 where the other services are.
set -eu
mkdir -p /run/rpcbind /run/ganesha /var/lib/nfs/ganesha
rpcbind -w
exec ganesha.nfsd -F -L STDOUT -f /etc/ganesha/ganesha.conf -p /run/ganesha/ganesha.pid
