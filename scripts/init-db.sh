#!/usr/bin/env bash
# Provision the local SQLite databases from the schema files.
# Safe to re-run: schema uses CREATE TABLE IF NOT EXISTS.
#
# Usage:  ./scripts/init-db.sh
set -euo pipefail

cd "$(dirname "$0")/.."

CONV_DB="${CONV_DB:-conversations.db}"
LOGS_DB="${LOGS_DB:-logs.db}"

echo "Provisioning $CONV_DB ..."
sqlite3 "$CONV_DB" < deploy/schema/conversations.sql

echo "Provisioning $LOGS_DB ..."
sqlite3 "$LOGS_DB" < deploy/schema/logs.sql

echo "Done."
echo "  $CONV_DB -> $(sqlite3 "$CONV_DB" '.tables')"
echo "  $LOGS_DB -> $(sqlite3 "$LOGS_DB" '.tables')"
