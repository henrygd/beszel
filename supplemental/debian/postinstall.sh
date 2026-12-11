#!/bin/sh
set -e

[ "$1" = "configure" ] || exit 0

CONFIG_FILE=/etc/infrarr-agent.conf
SERVICE=infrarr-agent
SERVICE_USER=infrarr-agent

# shellcheck source=/dev/null
. /usr/share/debconf/confmodule

# Create group and user
if ! getent group "$SERVICE_USER" >/dev/null; then
	echo "Creating $SERVICE_USER group"
	addgroup --quiet --system "$SERVICE_USER"
fi

if ! getent passwd "$SERVICE_USER" >/dev/null; then
	echo "Creating $SERVICE_USER user"
	adduser --quiet --system "$SERVICE_USER" \
		--ingroup "$SERVICE_USER" \
		--no-create-home \
		--home /nonexistent \
		--gecos "System user for $SERVICE"
fi

# The docker and disk groups are root-equivalent: they are not joined here.
# Add the user yourself for container metrics (docker) or S.M.A.R.T. (disk).

# Create config file if it doesn't already exist
if [ ! -f "$CONFIG_FILE" ]; then
	touch "$CONFIG_FILE"
	chmod 0640 "$CONFIG_FILE"
	chown root:"$SERVICE_USER" "$CONFIG_FILE"
fi;

# Add the key only if no key setting is present in any form (KEY or KEY_FILE,
# plain, BESZEL_AGENT_ or INFRARR_AGENT_), and append it: other settings stay.
if ! grep -Eq '^[[:space:]]*(INFRARR_AGENT_|BESZEL_AGENT_)?KEY(_FILE)?[[:space:]]*=' "$CONFIG_FILE"; then
	db_get infrarr-agent/key
	if [ -n "$RET" ]; then
		# Start on a new line if the file does not end with one.
		if [ -s "$CONFIG_FILE" ] && [ -n "$(tail -c 1 "$CONFIG_FILE")" ]; then
			echo >>"$CONFIG_FILE"
		fi
		printf 'KEY=%s\n' "$RET" >>"$CONFIG_FILE"
	fi
fi

deb-systemd-helper enable "$SERVICE".service
# Only on a running systemd (not in a chroot or a container build).
if [ -d /run/systemd/system ]; then
	systemctl daemon-reload
	deb-systemd-invoke start "$SERVICE".service || echo "could not start $SERVICE.service!"
fi
