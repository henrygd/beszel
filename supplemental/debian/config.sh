#!/bin/sh
set -e

. /usr/share/debconf/confmodule
db_version 2.0

db_input high infrarr-agent/key || true
db_go
