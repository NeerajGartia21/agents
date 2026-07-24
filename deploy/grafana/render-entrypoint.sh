#!/bin/sh
# Render entrypoint for Grafana: derive the datasource host[:port] from the
# Postgres connection string, then hand off to Grafana's normal startup.
#
# LOGS_DATABASE_URL looks like: postgres://user:pass@host[:port]/db?params
set -e

url="${LOGS_DATABASE_URL#*://}"   # strip scheme
url="${url#*@}"                   # strip user:pass@
GF_DS_HOST="${url%%/*}"           # keep host[:port], drop /db?params
export GF_DS_HOST

exec /run.sh
