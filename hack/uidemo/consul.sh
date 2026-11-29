#!/bin/sh
# A stand-in consul CLI for the demo's shells, with canned answers.
case "$1 $2" in
"config list") echo api; echo web ;;
"config read") cat <<'JSON'
{
    "Kind": "service-resolver",
    "Name": "api",
    "ConnectTimeout": "5s",
    "Failover": {
        "*": { "Datacenters": ["dc2"] }
    },
    "CreateIndex": 41,
    "ModifyIndex": 41
}
JSON
;;
"config write") cat >/dev/null; echo "Config entry written: service-resolver/api" ;;
"config delete") echo "Config entry deleted: service-defaults/web" ;;
"members "|"members -wan") printf '%-14s %-16s %-7s %-7s %s\n' Node Address Status Type DC \
  dc1-server-1 10.1.0.10:8301 alive server dc1 dc1-api 10.1.0.100:8301 alive client dc1 \
  dc1-db 10.1.0.101:8301 alive client dc1 dc1-web 10.1.0.103:8301 alive client dc1 ;;
"catalog services") printf '%s\n' api api-sidecar-proxy consul db db-sidecar-proxy mesh-gateway web web-sidecar-proxy ;;
*) echo "consul (demo): $*" ;;
esac
