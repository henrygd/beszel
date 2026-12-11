#!/bin/sh
# Installs, upgrades or removes infrarr-agent on Linux with systemd or OpenRC.
#
#   install-agent.sh --repo <owner>/<repo> -k "<public key>" [options]
#
# The release archive and checksums.txt are downloaded from the GitHub releases
# of --repo, and the archive is checked against checksums.txt before install.

# Expected failures must be handled explicitly; unexpected failures abort installation.
set -eu

NAME="infrarr-agent"
AGENT_USER="$NAME"
AGENT_DIR="/opt/$NAME"
BIN_PATH="$AGENT_DIR/$NAME"
DATA_DIR="/var/lib/$NAME"
SYSTEMD_UNIT="/etc/systemd/system/$NAME.service"
SYSTEMD_UPDATE_SERVICE="/etc/systemd/system/$NAME-update.service"
SYSTEMD_UPDATE_TIMER="/etc/systemd/system/$NAME-update.timer"
OPENRC_SCRIPT="/etc/init.d/$NAME"
OPENRC_LOG="/var/log/$NAME.log"
OPENRC_ERR="/var/log/$NAME.err"

fail() {
  echo "Error: $*" >&2
  exit 1
}

warn() {
  echo "Warning: $*" >&2
}

usage() {
  cat <<EOF
infrarr-agent installer (Linux, systemd or OpenRC)

Usage: $0 --repo <owner>/<repo> [options]

Options:
  --repo OWNER/REPO   GitHub repository to download releases from
                      (or set INFRARR_AGENT_REPO)
  -k KEY              Public key(s) allowed to connect (required on first install)
  -p PORT             Address or port to listen on (default: 45876)
  -v, --version VER   Release to install (default: latest)
  --auto-update       Also install a daily job that runs '$NAME update'
  -u                  Uninstall the agent, its service, user and data
  -h, --help          Show this help
EOF
}

require_value() {
  [ "$#" -ge 2 ] && [ -n "$2" ] || fail "Option $1 requires a value."
}

has_systemd() {
  command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]
}

has_openrc() {
  command -v rc-service >/dev/null 2>&1 && command -v rc-update >/dev/null 2>&1
}

# Escape text for the replacement part of a sed s command whose delimiter is |.
escape_sed_replacement() {
  printf '%s' "$1" | sed 's/[\\&|]/\\&/g'
}

detect_architecture() {
  case "$(uname -m)" in
  x86_64) echo "amd64" ;;
  aarch64 | arm64) echo "arm64" ;;
  armv7*) echo "armv7" ;;
  *) fail "Unsupported architecture: $(uname -m)" ;;
  esac
}

is_glibc() {
  for p in \
    /lib64/ld-linux-x86-64.so.2 \
    /lib/x86_64-linux-gnu/ld-linux-x86-64.so.2 \
    /lib/ld-linux-x86-64.so.2; do
    [ -e "$p" ] && return 0
  done
  if command -v ldd >/dev/null 2>&1; then
    ldd --version 2>&1 | grep -qiE 'gnu libc|glibc' && return 0
  fi
  return 1
}

# If SELinux is enabled, label the binary so the service may execute it.
set_selinux_context() {
  command -v getenforce >/dev/null 2>&1 || return 0
  SELINUX_MODE=$(getenforce) || { warn "Could not query SELinux mode."; return 0; }
  [ "$SELINUX_MODE" != "Disabled" ] || return 0
  echo "SELinux is enabled ($SELINUX_MODE). Setting the binary context..."
  if command -v semanage >/dev/null 2>&1 && semanage fcontext -a -t bin_t "$BIN_PATH" >/dev/null 2>&1; then
    restorecon "$BIN_PATH" >/dev/null 2>&1 || warn "restorecon failed; trying chcon."
  fi
  if command -v chcon >/dev/null 2>&1; then
    chcon -t bin_t "$BIN_PATH" || warn "Failed to set the SELinux context of the binary."
  elif [ "$SELINUX_MODE" = "Enforcing" ]; then
    warn "chcon not found while SELinux is enforcing; the service may fail to start."
  fi
}

cleanup_selinux_context() {
  if command -v getenforce >/dev/null 2>&1 && [ "$(getenforce)" != "Disabled" ] && command -v semanage >/dev/null 2>&1; then
    semanage fcontext -d "$BIN_PATH" 2>/dev/null || true
  fi
}

# A missing crontab is normal.
read_root_crontab() {
  crontab -u root -l 2>/dev/null || true
}

TEMP_DIR=""
cleanup() {
  status=$?
  trap - 0 HUP INT TERM
  [ -z "$TEMP_DIR" ] || rm -rf "$TEMP_DIR"
  [ "$status" -eq 0 ] || warn "Installation failed (exit $status)."
  exit "$status"
}
trap cleanup 0
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

case "${1-}" in
-h | --help)
  usage
  exit 0
  ;;
esac

[ "$(uname -s)" = "Linux" ] || fail "This installer supports Linux only."
if has_systemd; then
  INIT=systemd
elif has_openrc; then
  INIT=openrc
else
  fail "A running systemd, or OpenRC, is required."
fi

# Re-execute as root with the same arguments (the repository from the
# environment is passed as an argument, since sudo resets the environment).
if [ "$(id -u)" != "0" ]; then
  command -v sudo >/dev/null 2>&1 || fail "Run this script as root, or install sudo."
  exec sudo sh "$0" ${INFRARR_AGENT_REPO:+--repo "$INFRARR_AGENT_REPO"} "$@"
fi

PORT=45876
KEY=""
VERSION="latest"
REPO="${INFRARR_AGENT_REPO-}"
AUTO_UPDATE=false
UNINSTALL=false
KEY_PROVIDED=false
PORT_PROVIDED=false

while [ $# -gt 0 ]; do
  case "$1" in
  -k)
    require_value "$@"
    shift
    KEY="$1"
    KEY_PROVIDED=true
    ;;
  -p)
    require_value "$@"
    shift
    PORT="$1"
    PORT_PROVIDED=true
    ;;
  -v | --version)
    require_value "$@"
    shift
    VERSION="$1"
    ;;
  --repo)
    require_value "$@"
    shift
    REPO="$1"
    ;;
  --auto-update)
    AUTO_UPDATE=true
    ;;
  -u)
    UNINSTALL=true
    ;;
  -h | --help)
    usage
    exit 0
    ;;
  *)
    fail "Invalid option: $1 (see --help)"
    ;;
  esac
  shift
done

if [ "$UNINSTALL" = true ]; then
  cleanup_selinux_context
  if [ "$INIT" = systemd ]; then
    echo "Stopping and removing the services..."
    systemctl disable --now "$NAME-update.timer" >/dev/null 2>&1 || true
    systemctl disable --now "$NAME.service" >/dev/null 2>&1 || true
    rm -f "$SYSTEMD_UNIT" "$SYSTEMD_UPDATE_SERVICE" "$SYSTEMD_UPDATE_TIMER"
    systemctl daemon-reload
  else
    echo "Stopping and removing the service..."
    rc-service "$NAME" stop >/dev/null 2>&1 || true
    rc-update del "$NAME" default >/dev/null 2>&1 || true
    rm -f "$OPENRC_SCRIPT" "$OPENRC_LOG" "$OPENRC_ERR"
    if read_root_crontab | grep -q "$BIN_PATH update"; then
      read_root_crontab | grep -v "$BIN_PATH update" | crontab -u root -
    fi
  fi
  echo "Removing $AGENT_DIR and $DATA_DIR..."
  rm -rf "$AGENT_DIR" "$DATA_DIR"
  if id -u "$AGENT_USER" >/dev/null 2>&1; then
    echo "Removing the $AGENT_USER user..."
    if command -v userdel >/dev/null 2>&1; then
      userdel "$AGENT_USER" || warn "Could not remove the $AGENT_USER user."
    else
      deluser "$AGENT_USER" || warn "Could not remove the $AGENT_USER user."
    fi
  fi
  echo "$NAME has been uninstalled."
  exit 0
fi

case "$REPO" in
*/*) ;;
*) fail "Set the repository to install from with --repo <owner>/<repo> (or INFRARR_AGENT_REPO)." ;;
esac

for required_command in tar curl; do
  command -v "$required_command" >/dev/null 2>&1 || fail "Required command is missing: $required_command"
done
command -v sha256sum >/dev/null 2>&1 || fail "Required command is missing: sha256sum"

if [ "$INIT" = systemd ]; then
  SERVICE_FILE="$SYSTEMD_UNIT"
else
  SERVICE_FILE="$OPENRC_SCRIPT"
fi

if [ -z "$KEY" ]; then
  if [ -f "$SERVICE_FILE" ]; then
    echo "Keeping the key of the existing service configuration."
  else
    printf "Enter the public key allowed to connect: "
    read -r KEY || fail "No key received. Pass -k for a noninteractive installation."
    [ -n "$KEY" ] || fail "The key must not be empty."
    KEY_PROVIDED=true
  fi
fi
KEY=$(printf '%s' "$KEY" | tr -d '\n')

echo "Configuring the $AGENT_USER user..."
if ! id -u "$AGENT_USER" >/dev/null 2>&1; then
  if command -v useradd >/dev/null 2>&1; then
    useradd --system --home-dir /nonexistent --shell /bin/false "$AGENT_USER"
  else
    addgroup -S "$AGENT_USER"
    adduser -S -D -H -s /sbin/nologin -G "$AGENT_USER" "$AGENT_USER"
  fi
fi
# docker: container metrics through the Docker socket; disk: S.M.A.R.T. data.
for group in docker disk; do
  if getent group "$group" >/dev/null 2>&1; then
    echo "Adding $AGENT_USER to the $group group"
    if command -v usermod >/dev/null 2>&1; then
      usermod -aG "$group" "$AGENT_USER"
    else
      addgroup "$AGENT_USER" "$group"
    fi
  fi
done

mkdir -p "$AGENT_DIR"
chown "$AGENT_USER:$AGENT_USER" "$AGENT_DIR"
chmod 755 "$AGENT_DIR"

ARCH=$(detect_architecture)
FILE_NAME="${NAME}_linux_${ARCH}.tar.gz"
if [ "$ARCH" = "amd64" ] && is_glibc; then
  FILE_NAME="${NAME}_linux_${ARCH}_glibc.tar.gz"
fi

if [ "$VERSION" = "latest" ]; then
  RELEASE_JSON=$(curl -fsS --connect-timeout 10 --max-time 30 "https://api.github.com/repos/$REPO/releases/latest") ||
    fail "Could not read the latest release of $REPO."
  TAG=$(printf '%s\n' "$RELEASE_JSON" | grep -o '"tag_name": *"[^"]*"' | head -n 1 | cut -d'"' -f4)
  [ -n "$TAG" ] || fail "Could not find the latest release tag of $REPO."
else
  TAG="v${VERSION#v}"
fi
DOWNLOAD_URL="https://github.com/$REPO/releases/download/$TAG"

echo "Downloading $NAME $TAG ($FILE_NAME) from $REPO..."
TEMP_DIR=$(mktemp -d)
curl -fsSL --connect-timeout 10 --max-time 60 "$DOWNLOAD_URL/checksums.txt" -o "$TEMP_DIR/checksums.txt" ||
  fail "Could not download checksums.txt of $TAG."
CHECKSUM=$(awk -v name="$FILE_NAME" '$2 == name { print $1 }' "$TEMP_DIR/checksums.txt")
printf '%s' "$CHECKSUM" | grep -qE '^[a-fA-F0-9]{64}$' || fail "No checksum for $FILE_NAME in checksums.txt."
curl -fL --retry 3 --retry-delay 2 --connect-timeout 10 "$DOWNLOAD_URL/$FILE_NAME" -o "$TEMP_DIR/$FILE_NAME" ||
  fail "Could not download $DOWNLOAD_URL/$FILE_NAME."
ACTUAL_CHECKSUM=$(sha256sum "$TEMP_DIR/$FILE_NAME")
ACTUAL_CHECKSUM=${ACTUAL_CHECKSUM%% *}
[ "$ACTUAL_CHECKSUM" = "$CHECKSUM" ] || fail "Checksum verification failed: $ACTUAL_CHECKSUM != $CHECKSUM"
tar -xzf "$TEMP_DIR/$FILE_NAME" -C "$TEMP_DIR" "$NAME" || fail "Could not extract $NAME from the archive."
[ -s "$TEMP_DIR/$NAME" ] || fail "The extracted binary is missing or empty."

# Stage on the destination filesystem so the replacement is an atomic rename.
STAGED=$(mktemp "$BIN_PATH.XXXXXX")
cp "$TEMP_DIR/$NAME" "$STAGED"
chown "$AGENT_USER:$AGENT_USER" "$STAGED"
chmod 755 "$STAGED"
mv -f "$STAGED" "$BIN_PATH"
set_selinux_context
rm -rf "$TEMP_DIR"
TEMP_DIR=""

if [ "$INIT" = systemd ]; then
  if [ ! -f "$SYSTEMD_UNIT" ]; then
    echo "Creating $SYSTEMD_UNIT..."
    cat >"$SYSTEMD_UNIT" <<EOF
[Unit]
Description=Infrarr agent
Wants=network-online.target
After=network-online.target

[Service]
Environment="LISTEN=$PORT"
Environment="KEY=$KEY"
# Environment="EXTRA_FILESYSTEMS=sdb"
ExecStart=$BIN_PATH
User=$AGENT_USER
Restart=on-failure
RestartSec=5
StateDirectory=$NAME

# Security/sandboxing settings
KeyringMode=private
LockPersonality=yes
ProtectClock=yes
ProtectHome=read-only
ProtectHostname=yes
ProtectKernelLogs=yes
ProtectSystem=strict
PrivateTmp=yes
RemoveIPC=yes
RestrictSUIDSGID=true

[Install]
WantedBy=multi-user.target
EOF
  else
    echo "Updating $SYSTEMD_UNIT..."
    if [ "$PORT_PROVIDED" = true ]; then
      sed -i "s|^Environment=\"LISTEN=.*\"|Environment=\"LISTEN=$(escape_sed_replacement "$PORT")\"|" "$SYSTEMD_UNIT"
    fi
    if [ "$KEY_PROVIDED" = true ]; then
      sed -i "s|^Environment=\"KEY=.*\"|Environment=\"KEY=$(escape_sed_replacement "$KEY")\"|" "$SYSTEMD_UNIT"
    fi
  fi

  # Let the service (not the user) read the journal for service logs.
  if getent group systemd-journal >/dev/null 2>&1 && ! grep -q '^SupplementaryGroups=' "$SYSTEMD_UNIT"; then
    sed -i "/^User=$AGENT_USER\$/a SupplementaryGroups=systemd-journal" "$SYSTEMD_UNIT"
  fi

  systemctl daemon-reload
  systemctl enable "$NAME.service" >/dev/null 2>&1
  systemctl restart "$NAME.service" || fail "Could not start the agent; see: journalctl -u $NAME.service"

  if [ "$AUTO_UPDATE" = true ]; then
    echo "Enabling the daily update timer..."
    cat >"$SYSTEMD_UPDATE_SERVICE" <<EOF
[Unit]
Description=Update $NAME if a newer release exists
Wants=$NAME.service

[Service]
Type=oneshot
ExecStart=$BIN_PATH update
EOF
    cat >"$SYSTEMD_UPDATE_TIMER" <<EOF
[Unit]
Description=Run $NAME update daily

[Timer]
OnCalendar=daily
Persistent=true
RandomizedDelaySec=4h

[Install]
WantedBy=timers.target
EOF
    systemctl daemon-reload
    systemctl enable --now "$NAME-update.timer" >/dev/null 2>&1
  fi

  sleep 2
  [ "$(systemctl is-active "$NAME.service")" = "active" ] ||
    fail "The service is not running; see: systemctl status $NAME.service"
else
  if [ ! -f "$OPENRC_SCRIPT" ]; then
    echo "Creating $OPENRC_SCRIPT..."
    cat >"$OPENRC_SCRIPT" <<EOF
#!/sbin/openrc-run

name="$NAME"
description="Infrarr agent"
command="$BIN_PATH"
command_user="$AGENT_USER"
command_background="yes"
pidfile="/run/\${RC_SVCNAME}.pid"
output_log="$OPENRC_LOG"
error_log="$OPENRC_ERR"

export LISTEN="$PORT"
export KEY="$KEY"
export DATA_DIR="$DATA_DIR"

start_pre() {
    checkpath -d -m 0755 -o $AGENT_USER:$AGENT_USER "$DATA_DIR"
    checkpath -f -m 0644 -o $AGENT_USER:$AGENT_USER "\$output_log" "\$error_log"
}

depend() {
    need net
    after firewall
}
EOF
    chmod 755 "$OPENRC_SCRIPT"
    rc-update add "$NAME" default
  else
    echo "Updating $OPENRC_SCRIPT..."
    if [ "$PORT_PROVIDED" = true ]; then
      sed -i "s|^export LISTEN=.*|export LISTEN=\"$(escape_sed_replacement "$PORT")\"|" "$OPENRC_SCRIPT"
    fi
    if [ "$KEY_PROVIDED" = true ]; then
      sed -i "s|^export KEY=.*|export KEY=\"$(escape_sed_replacement "$KEY")\"|" "$OPENRC_SCRIPT"
    fi
  fi

  rc-service "$NAME" restart || fail "Could not start the agent; see $OPENRC_ERR"

  if [ "$AUTO_UPDATE" = true ] && ! read_root_crontab | grep -q "$BIN_PATH update"; then
    echo "Enabling the daily update job in root's crontab..."
    (read_root_crontab; echo "12 0 * * * $BIN_PATH update >/dev/null 2>&1") | crontab -u root -
  fi

  sleep 2
  rc-service "$NAME" status >/dev/null 2>&1 || fail "The service is not running; see $OPENRC_ERR"
fi

printf '\n%s %s is installed and running.\n' "$NAME" "$TAG"
