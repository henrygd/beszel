#!/bin/sh
# Installs, upgrades or removes infrarr-agent on Linux with systemd or OpenRC.
#
#   install-agent.sh --repo <owner>/<repo> -k "<public key>" [options]
#
# The release archive and checksums.txt are downloaded from the GitHub releases
# of --repo, and the archive is checked against checksums.txt before install.
#
# Nothing given on the command line is written into a file that root executes:
# the listen address goes into an environment file read as data, the keys into
# a key file, and both are validated first.

# Expected failures must be handled explicitly; unexpected failures abort installation.
set -eu

NAME="infrarr-agent"
AGENT_USER="$NAME"
AGENT_DIR="/opt/$NAME"
BIN_PATH="$AGENT_DIR/$NAME"
DATA_DIR="/var/lib/$NAME"
CONF_DIR="/etc/$NAME"
ENV_FILE="$CONF_DIR/env"
KEY_FILE="$CONF_DIR/keys"
SYSTEMD_UNIT="/etc/systemd/system/$NAME.service"
SYSTEMD_UPDATE_SERVICE="/etc/systemd/system/$NAME-update.service"
SYSTEMD_UPDATE_TIMER="/etc/systemd/system/$NAME-update.timer"
OPENRC_SCRIPT="/etc/init.d/$NAME"
OPENRC_LOG="/var/log/$NAME.log"
OPENRC_ERR="/var/log/$NAME.err"

NL='
'
# Plain setting names the OpenRC script exports from the settings file (README).
PLAIN_SETTINGS="KEY|KEY_FILE|LISTEN|PORT|NETWORK|DATA_DIR|LOG_LEVEL|FILESYSTEM|EXTRA_FILESYSTEMS|DISK_USAGE_CACHE|NICS|MEM_CALC|USE_CGROUP|SENSORS|PRIMARY_SENSOR|SYS_SENSORS|SENSORS_TIMEOUT|FAN_SENSORS|SKIP_GPU|GPU_COLLECTOR|NVML|AMD_SYSFS|INTEL_GPU_DEVICE|DOCKER_HOST|DOCKER_TIMEOUT|EXCLUDE_CONTAINERS|CONTAINER_NAME_LABEL|DOCKER_IMAGE_CHECK|SMART_DEVICES|SMART_DEVICES_SEPARATOR|EXCLUDE_SMART|SMART_INTERVAL|SKIP_SYSTEMD|SKIP_SYSTEMD_LOGS|SERVICE_PATTERNS|PACKAGE_UPDATES_INTERVAL|ZFS_INTERVAL|SKIP_WIFI|HOST_SYS|SKIP_CRON|HOST_ROOT"
CRON_TAG="# $NAME-auto-update"
CR=$(printf '\r')
LISTEN_RE='^[][A-Za-z0-9.:_/-]+$'
REPO_RE='^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'
KEY_TYPES='(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|ecdsa-sha2-nistp521|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com)'
# type, base64 blob, optional comment without quotes, $, backticks, %, backslashes or control characters
KEY_RE="^$KEY_TYPES [A-Za-z0-9+/]+={0,3}( [^\"'\$\`%\\\\[:cntrl:]]*)?\$"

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
  -k KEY              Public key allowed to connect; repeat -k, or pass several
                      lines, for several keys (required on first install)
  -p PORT             Port, host:port or Unix socket path (default: 45876)
  -v, --version VER   Release to install (default: latest)
  --docker-group      Add the service user to the docker group (container
                      metrics). The docker group is root-equivalent.
  --disk-group        Add the service user to the disk group (S.M.A.R.T.).
                      The disk group is root-equivalent.
  --read-user-crontabs
                      Let the agent read users' crontabs (systemd only): the
                      unit gets CAP_DAC_READ_SEARCH, which lets the agent read
                      any file on the machine. Kept on a re-run only if given
                      again.
  --auto-update       Also install a daily job that runs '$NAME update' as root
  -u                  Uninstall the agent, its service, settings, user and data
  -h, --help          Show this help
EOF
}

require_value() {
  [ "$#" -ge 2 ] && [ -n "$2" ] || fail "Option $1 requires a value."
}

single_line() {
  case "$1" in
  *"$NL"* | *"$CR"*) return 1 ;;
  esac
  return 0
}

valid_listen() {
  single_line "$1" && printf '%s\n' "$1" | grep -Eq "$LISTEN_RE"
}

valid_repo() {
  case "$1" in
  . | .. | ./* | ../* | */. | */..) return 1 ;;
  esac
  single_line "$1" && printf '%s\n' "$1" | grep -Eq "$REPO_RE"
}

valid_key_line() {
  single_line "$1" && printf '%s\n' "$1" | grep -Eq "$KEY_RE"
}

# add_keys VALUE: validates every non-blank line of VALUE and appends it to KEYS.
add_keys() {
  cleaned=$(printf '%s\n' "$1" | tr -d '\r' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e '/^$/d')
  [ -n "$cleaned" ] || fail "The key must not be empty."
  while IFS= read -r key_line; do
    valid_key_line "$key_line" || fail "Not an OpenSSH public key line (type, base64, optional plain comment): $key_line"
  done <<EOF
$cleaned
EOF
  KEYS="${KEYS:+$KEYS$NL}$cleaned"
}

# env_setting NAME prints the value the agent would read for NAME from the
# settings file, with the agent's own precedence: INFRARR_AGENT_NAME, then
# BESZEL_AGENT_NAME, then NAME; the first one set wins, even if empty, and the
# last line wins for one variable. Returns 1 when none of them is set.
env_setting() {
  [ -f "$ENV_FILE" ] || return 1
  for env_prefix in INFRARR_AGENT_ BESZEL_AGENT_ ""; do
    env_line=$(grep -E "^[[:space:]]*$env_prefix$1[[:space:]]*=" "$ENV_FILE" | tail -n 1)
    [ -n "$env_line" ] || continue
    printf '%s\n' "${env_line#*=}" | tr -d '\r' |
      sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' -e 's/^"\(.*\)"$/\1/' -e "s/^'\\(.*\\)'\$/\\1/"
    return 0
  done
  return 1
}

has_systemd() {
  command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]
}

has_openrc() {
  command -v rc-service >/dev/null 2>&1 && command -v rc-update >/dev/null 2>&1
}

# userland_bits prints 32 or 64 for the userland (not the kernel), or nothing
# when it cannot tell: getconf LONG_BIT, else the ELF class of /bin/sh.
userland_bits() {
  bits=$(getconf LONG_BIT 2>/dev/null || true)
  case "$bits" in
  32 | 64)
    echo "$bits"
    return 0
    ;;
  esac
  # Byte 5 of an ELF header: 1 = 32-bit, 2 = 64-bit.
  elf_class=$(od -An -t u1 -j 4 -N 1 /bin/sh 2>/dev/null | tr -d ' \n' || true)
  case "$elf_class" in
  1) echo 32 ;;
  2) echo 64 ;;
  esac
}

# The release to install must match the userland: a 64-bit kernel can run a
# 32-bit userland, and the unit's SystemCallArchitectures=native then only
# allows that userland's architecture.
detect_architecture() {
  machine=$(uname -m)
  bits=$(userland_bits)
  case "$machine" in
  x86_64 | amd64)
    [ "$bits" != 32 ] || fail "This machine runs a 32-bit userland on a 64-bit kernel; no 32-bit x86 build of $NAME is published."
    echo "amd64"
    ;;
  aarch64 | arm64)
    if [ "$bits" = 32 ]; then echo "armv7"; else echo "arm64"; fi
    ;;
  armv7* | armv8l) echo "armv7" ;;
  *) fail "Unsupported architecture: $machine" ;;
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

add_to_group() {
  getent group "$1" >/dev/null 2>&1 || fail "The $1 group does not exist on this machine."
  echo "Adding $AGENT_USER to the $1 group"
  if command -v usermod >/dev/null 2>&1; then
    usermod -aG "$1" "$AGENT_USER"
  else
    addgroup "$AGENT_USER" "$1"
  fi
}

# write_root_file PATH MODE GROUP: writes stdin to PATH (owned by root:GROUP)
# through a temporary file in the same directory, so PATH is replaced atomically.
write_root_file() {
  tmp=$(mktemp "$1.XXXXXX")
  cat >"$tmp"
  chown "root:$3" "$tmp"
  chmod "$2" "$tmp"
  mv -f "$tmp" "$1"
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
KEYS=""
VERSION="latest"
REPO="${INFRARR_AGENT_REPO-}"
AUTO_UPDATE=false
UNINSTALL=false
PORT_PROVIDED=false
DOCKER_GROUP=false
DISK_GROUP=false
READ_USER_CRONTABS=false

while [ $# -gt 0 ]; do
  case "$1" in
  -k)
    require_value "$@"
    shift
    add_keys "$1"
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
  --docker-group) DOCKER_GROUP=true ;;
  --disk-group) DISK_GROUP=true ;;
  --read-user-crontabs) READ_USER_CRONTABS=true ;;
  --auto-update) AUTO_UPDATE=true ;;
  -u) UNINSTALL=true ;;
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
    rm -rf "$SYSTEMD_UNIT.d"
    systemctl daemon-reload
  else
    echo "Stopping and removing the service..."
    rc-service "$NAME" stop >/dev/null 2>&1 || true
    rc-update del "$NAME" default >/dev/null 2>&1 || true
    rm -f "$OPENRC_SCRIPT" "$OPENRC_LOG" "$OPENRC_ERR"
    # Only the line the installer added (marked with its tag).
    if read_root_crontab | grep -qF "$CRON_TAG"; then
      read_root_crontab | grep -vF "$CRON_TAG" | crontab -u root -
    fi
  fi
  echo "Removing $AGENT_DIR, $CONF_DIR and $DATA_DIR..."
  rm -rf "$AGENT_DIR" "$CONF_DIR" "$DATA_DIR"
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

# OpenRC starts the agent as its user with no way to hand it one capability.
[ "$READ_USER_CRONTABS" = false ] || [ "$INIT" = systemd ] ||
  fail "--read-user-crontabs needs systemd; it is not supported under OpenRC."

valid_repo "$REPO" || fail "Set the repository to install from with --repo <owner>/<repo> (letters, digits, '.', '_', '-')."
case "$VERSION" in
latest) ;;
*) printf '%s\n' "$VERSION" | grep -Eq '^v?[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.-]+)?$' || fail "Invalid version: $VERSION" ;;
esac

# The listen address: the one given, else the one already configured, else the default.
# The configured one is read like the agent reads it (LISTEN, then PORT).
if [ "$PORT_PROVIDED" = false ]; then
  CURRENT_LISTEN=$(env_setting LISTEN || true)
  [ -n "$CURRENT_LISTEN" ] || CURRENT_LISTEN=$(env_setting PORT || true)
  [ -z "$CURRENT_LISTEN" ] || PORT="$CURRENT_LISTEN"
fi
valid_listen "$PORT" || fail "Invalid listen address: $PORT (letters, digits and . : _ / [ ] - only). Pass -p to set it."

# The keys: the ones given, else the ones already configured, read like the
# agent reads them (KEY, then KEY_FILE). Configured keys are validated and moved
# into the installer's key file, since the key lines are rewritten below.
if [ -z "$KEYS" ]; then
  CURRENT_KEY=$(env_setting KEY || true)
  if [ -n "$CURRENT_KEY" ]; then
    echo "Keeping the key set in $ENV_FILE; it moves to $KEY_FILE."
    add_keys "$CURRENT_KEY"
  elif CURRENT_KEY_FILE=$(env_setting KEY_FILE) && [ "$CURRENT_KEY_FILE" != "$KEY_FILE" ]; then
    [ -n "$CURRENT_KEY_FILE" ] && [ -r "$CURRENT_KEY_FILE" ] ||
      fail "$ENV_FILE sets KEY_FILE to '$CURRENT_KEY_FILE', which cannot be read. Pass -k with the key(s) to keep."
    echo "Keeping the keys from $CURRENT_KEY_FILE; they are copied to $KEY_FILE."
    add_keys "$(cat "$CURRENT_KEY_FILE")"
  fi
fi

for required_command in tar curl sha256sum; do
  command -v "$required_command" >/dev/null 2>&1 || fail "Required command is missing: $required_command"
done

if [ -z "$KEYS" ] && [ ! -s "$KEY_FILE" ]; then
  printf "Enter the public key allowed to connect: "
  read -r ENTERED_KEY || fail "No key received. Pass -k for a noninteractive installation."
  add_keys "$ENTERED_KEY"
fi

echo "Configuring the $AGENT_USER user..."
if ! id -u "$AGENT_USER" >/dev/null 2>&1; then
  if command -v useradd >/dev/null 2>&1; then
    useradd --system --user-group --home-dir /nonexistent --shell /bin/false "$AGENT_USER"
  else
    addgroup -S "$AGENT_USER"
    adduser -S -D -H -s /sbin/nologin -G "$AGENT_USER" "$AGENT_USER"
  fi
fi
# Both groups are root-equivalent, so they are only joined when asked.
[ "$DOCKER_GROUP" = false ] || add_to_group docker
[ "$DISK_GROUP" = false ] || add_to_group disk

# The binary and its directory belong to root: root runs the binary for updates.
mkdir -p "$AGENT_DIR"
chown root:root "$AGENT_DIR"
chmod 755 "$AGENT_DIR"

# Settings: root-owned, readable by the service group, never executed.
mkdir -p "$CONF_DIR"
chown root:root "$CONF_DIR"
chmod 755 "$CONF_DIR"
if [ -n "$KEYS" ]; then
  echo "Writing $KEY_FILE..."
  printf '%s\n' "$KEYS" | write_root_file "$KEY_FILE" 640 "$AGENT_USER"
fi
# Keep the other settings already in the file. Every line setting the key or
# the address (plain, BESZEL_AGENT_ or INFRARR_AGENT_ form) is replaced by the
# installer's own two lines, so a key given with -k really replaces the old one.
OWN_SETTINGS_RE='^[[:space:]]*(INFRARR_AGENT_|BESZEL_AGENT_)?(KEY|KEY_FILE|LISTEN|PORT)[[:space:]]*='
if [ -f "$ENV_FILE" ]; then
  REPLACED=$(grep -E "$OWN_SETTINGS_RE" "$ENV_FILE" | grep -vxF -e "LISTEN=$PORT" -e "KEY_FILE=$KEY_FILE" || true)
  if [ -n "$REPLACED" ]; then
    echo "Removed from $ENV_FILE (replaced by LISTEN and KEY_FILE): $(printf '%s\n' "$REPLACED" | sed 's/[[:space:]]*=.*//' | tr -d ' \t' | sort -u | tr '\n' ' ')"
  fi
fi
{
  if [ -f "$ENV_FILE" ]; then
    grep -vE "$OWN_SETTINGS_RE" "$ENV_FILE" || true
  else
    echo "# infrarr-agent settings, one NAME=value per line (no quotes)."
  fi
  printf 'LISTEN=%s\n' "$PORT"
  printf 'KEY_FILE=%s\n' "$KEY_FILE"
} | write_root_file "$ENV_FILE" 640 "$AGENT_USER"

ARCH=$(detect_architecture)
FILE_NAME="${NAME}_linux_${ARCH}.tar.gz"
if [ "$ARCH" = "amd64" ] && is_glibc; then
  FILE_NAME="${NAME}_linux_${ARCH}_glibc.tar.gz"
fi

if [ "$VERSION" = "latest" ]; then
  RELEASE_JSON=$(curl -fsS --connect-timeout 10 --max-time 30 "https://api.github.com/repos/$REPO/releases/latest") ||
    fail "Could not read the latest release of $REPO."
  TAG=$(printf '%s\n' "$RELEASE_JSON" | grep -o '"tag_name": *"[^"]*"' | head -n 1 | cut -d'"' -f4)
  printf '%s\n' "$TAG" | grep -Eq '^v?[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.-]+)?$' ||
    fail "Could not find a valid latest release tag of $REPO."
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
[ -f "$TEMP_DIR/$NAME" ] && [ ! -L "$TEMP_DIR/$NAME" ] && [ -s "$TEMP_DIR/$NAME" ] ||
  fail "The extracted binary is missing, empty or not a regular file."

# Stage on the destination filesystem so the replacement is an atomic rename.
STAGED=$(mktemp "$BIN_PATH.XXXXXX")
cp "$TEMP_DIR/$NAME" "$STAGED"
chown root:root "$STAGED"
chmod 755 "$STAGED"
mv -f "$STAGED" "$BIN_PATH"
set_selinux_context
rm -rf "$TEMP_DIR"
TEMP_DIR=""

if [ "$INIT" = systemd ]; then
  # Let the service (not the user) read the journal for service log lines.
  SUPPLEMENTARY_GROUPS=""
  if getent group systemd-journal >/dev/null 2>&1; then
    SUPPLEMENTARY_GROUPS="SupplementaryGroups=systemd-journal"
  fi

  # Capabilities: none, unless --read-user-crontabs was given on this run.
  # CAP_DAC_READ_SEARCH bypasses read permission checks on every file, so
  # the agent can read users' crontabs in /var/spool/cron. The ambient set
  # needs the same capability in the bounding set.
  CAPABILITIES="CapabilityBoundingSet="
  if [ "$READ_USER_CRONTABS" = true ]; then
    CAPABILITIES="CapabilityBoundingSet=CAP_DAC_READ_SEARCH
AmbientCapabilities=CAP_DAC_READ_SEARCH"
  elif [ -f "$SYSTEMD_UNIT" ] && grep -q '^AmbientCapabilities=.*CAP_DAC_READ_SEARCH' "$SYSTEMD_UNIT"; then
    echo "Notice: --read-user-crontabs was not given; the agent's CAP_DAC_READ_SEARCH capability is removed (users' crontabs will be unreadable)."
  fi

  # The unit holds no setting given on the command line, so it is rewritten on
  # every run. Local changes belong in a drop-in (systemctl edit $NAME).
  echo "Writing $SYSTEMD_UNIT..."
  write_root_file "$SYSTEMD_UNIT" 644 root <<EOF
[Unit]
Description=Infrarr agent
Wants=network-online.target
After=network-online.target

[Service]
EnvironmentFile=$ENV_FILE
ExecStart=$BIN_PATH
User=$AGENT_USER
$SUPPLEMENTARY_GROUPS
Restart=on-failure
RestartSec=5
StateDirectory=$NAME

# Security/sandboxing settings. The agent runs without capabilities unless
# the installer was run with --read-user-crontabs; see the README for the
# drop-in that grants the ones S.M.A.R.T. on NVMe needs.
$CAPABILITIES
KeyringMode=private
LockPersonality=yes
NoNewPrivileges=yes
PrivateTmp=yes
ProtectControlGroups=yes
ProtectHome=read-only
ProtectHostname=yes
ProtectKernelLogs=yes
ProtectKernelModules=yes
ProtectKernelTunables=yes
ProtectSystem=strict
RemoveIPC=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
  systemctl enable "$NAME.service" >/dev/null 2>&1
  systemctl restart "$NAME.service" || fail "Could not start the agent; see: journalctl -u $NAME.service"

  if [ "$AUTO_UPDATE" = true ]; then
    echo "Enabling the daily update timer..."
    write_root_file "$SYSTEMD_UPDATE_SERVICE" 644 root <<EOF
[Unit]
Description=Update $NAME if a newer release exists

[Service]
Type=oneshot
TimeoutStartSec=15min
ExecStart=$BIN_PATH update
EOF
    write_root_file "$SYSTEMD_UPDATE_TIMER" 644 root <<EOF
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
  # The init script holds no setting given on the command line: it reads
  # $ENV_FILE as data (NAME=value lines) when the service starts.
  echo "Writing $OPENRC_SCRIPT..."
  write_root_file "$OPENRC_SCRIPT" 755 root <<EOF
#!/sbin/openrc-run

name="$NAME"
description="Infrarr agent"
command="$BIN_PATH"
command_user="$AGENT_USER"
command_background="yes"
pidfile="/run/\${RC_SVCNAME}.pid"
output_log="$OPENRC_LOG"
error_log="$OPENRC_ERR"

depend() {
    need net
    after firewall
}

start_pre() {
    checkpath -d -m 0750 -o $AGENT_USER:$AGENT_USER "$DATA_DIR"
    checkpath -f -m 0644 -o $AGENT_USER:$AGENT_USER "\$output_log" "\$error_log"
    export DATA_DIR="$DATA_DIR"
    # Settings are read as data, never sourced. Only the agent's settings
    # are exported: INFRARR_AGENT_*, BESZEL_AGENT_* and the documented names.
    cr=\$(printf '\\r')
    while IFS= read -r line || [ -n "\$line" ]; do
        line=\${line%"\$cr"}
        setting_name=\${line%%=*}
        [ "\$setting_name" != "\$line" ] || continue
        case "\$setting_name" in
        ""|*[!A-Z0-9_]*) continue ;;
        INFRARR_AGENT_?*|BESZEL_AGENT_?*) ;;
        $PLAIN_SETTINGS) ;;
        *) continue ;;
        esac
        export "\$setting_name=\${line#*=}"
    done < "$ENV_FILE"
}
EOF
  rc-update add "$NAME" default >/dev/null 2>&1 || true

  rc-service "$NAME" restart || fail "Could not start the agent; see $OPENRC_ERR"

  if [ "$AUTO_UPDATE" = true ] && ! read_root_crontab | grep -qF "$CRON_TAG"; then
    echo "Enabling the daily update job in root's crontab..."
    (read_root_crontab; echo "12 0 * * * $BIN_PATH update >/dev/null 2>&1 $CRON_TAG") | crontab -u root -
  fi

  sleep 2
  rc-service "$NAME" status >/dev/null 2>&1 || fail "The service is not running; see $OPENRC_ERR"
fi

printf '\n%s %s is installed and running.\n' "$NAME" "$TAG"
