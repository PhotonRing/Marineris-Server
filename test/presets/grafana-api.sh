#!/bin/sh
# grafana-api.sh METHOD PATH [JSON]: Grafana's API as its built-in admin, who has
# Grafana's default password in this throw-away container.
builtin='admin'
docker exec trial-grafana curl -s -u "$builtin:$builtin" -X "$1" -H 'Content-Type: application/json' ${3:+-d "$3"} "http://localhost:3000$2"; echo
