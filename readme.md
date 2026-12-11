# infrarr-agent

A small, read-only monitoring agent for Linux machines. It answers requests over
SSH with system metrics (CPU, memory, disks, network, temperatures), container
statistics, GPU usage, S.M.A.R.T. disk health, systemd services and pending
package updates. It is the agent Infrarr polls, and any caller that
speaks the Beszel agent protocol can use it.

In the commands below, replace `<owner>` with the GitHub account that publishes
the releases and images you install (`<owner>/infrarr-agent`).

## What it is

infrarr-agent is derived from the agent of [Beszel](https://github.com/henrygd/beszel)
0.21.2 (MIT). It keeps Beszel's agent code, wire protocol and settings, and
removes everything else: there is no hub, no web interface, and the agent never
connects to a hub or to its caller. The agent listens on an address, accepts SSH
connections from the keys it is given, and answers requests. Its only outbound
connections are to container registries, to check for newer images
(`DOCKER_IMAGE_CHECK`, on by default), and to GitHub when `infrarr-agent update`
runs. [`NOTICE.md`](NOTICE.md) lists what was removed
and changed.

- Versions are the agent's own, starting at 0.1.0. The SSH identification is
  `infrarr-agent_<version>`.
- The wire protocol is that of Beszel 0.21.2. A caller identifying as
  `beszel_X.Y.Z` is answered in the format of that version, as Beszel does.
  Callers must identify as `beszel_<version>` (0.13.0 or later) in their SSH
  identification: any other caller, or an older version, gets the one-shot stats
  payload whatever it asks for, including request 100 (capabilities).

## Install

### Container

```yaml
services:
  infrarr-agent:
    image: ghcr.io/<owner>/infrarr-agent:latest
    container_name: infrarr-agent
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./infrarr_agent_data:/var/lib/infrarr-agent
      - /var/run/docker.sock:/var/run/docker.sock:ro
    environment:
      LISTEN: 45876
      KEY: "<public key of the caller>"
    healthcheck:
      test: ["CMD", "/infrarr-agent", "health"]
      interval: 120s
```

Image tags (each also exists with the version, for example `0.1.0` and
`0.1.0-alpine`):

| Tag       | Base                       | Adds                                         |
| --------- | -------------------------- | -------------------------------------------- |
| `latest`  | scratch (amd64, arm64, armv7) | the agent only                            |
| `alpine`  | Alpine (amd64, arm64, armv7)  | `smartctl`, ZFS tools                     |
| `nvidia`  | NVIDIA CUDA base (amd64, arm64) | `nvidia-smi` from the host runtime, `smartctl`, ZFS tools |
| `intel`   | Alpine (amd64)             | `intel_gpu_top`, `nvtop`, `smartctl`, ZFS tools |

`network_mode: host` lets the agent see the host's network interfaces; without it
it reports the container's own.

### Binary and systemd (or OpenRC)

The install script downloads the release archive for the machine
(`infrarr-agent_linux_<arch>.tar.gz`, amd64, arm64 or armv7; a glibc build on
glibc amd64 systems), chosen from the userland rather than the kernel (a 32-bit
ARM userland on a 64-bit kernel gets armv7; a 32-bit x86 userland is refused, as
there is no 32-bit x86 build), checks it against the release's `checksums.txt`, and
installs:

- the binary `/opt/infrarr-agent/infrarr-agent`, owned by root (mode 0755), run
  by the unprivileged system user `infrarr-agent`;
- the settings `/etc/infrarr-agent/env` (`NAME=value` lines) and the allowed keys
  `/etc/infrarr-agent/keys` (one per line), both `root:infrarr-agent` 0640;
- the service `infrarr-agent.service` (systemd, sandboxed, data in
  `/var/lib/infrarr-agent`) or `/etc/init.d/infrarr-agent` (OpenRC);
- with `--auto-update` only, a daily `infrarr-agent update` job run as root
  (`infrarr-agent-update.timer`, or root's crontab on OpenRC).

```sh
curl -fsSL https://raw.githubusercontent.com/<owner>/infrarr-agent/main/supplemental/scripts/install-agent.sh -o install-agent.sh
sh install-agent.sh --repo <owner>/infrarr-agent -k "<public key of the caller>"
```

Options:

| Option | Effect |
| --- | --- |
| `-k <key>` | Public key allowed to connect. Repeat `-k` (or pass several lines) for several keys. Each line must be a plain OpenSSH public key: type, base64, optional comment (no quotes, `$`, backticks, `%`, backslashes). |
| `-p <address>` | Port, `host:port` or Unix socket path (default 45876). |
| `-v <version>` | Release to install (default: the latest). |
| `--docker-group` | Add the user to the `docker` group, for container metrics. |
| `--disk-group` | Add the user to the `disk` group, for S.M.A.R.T. |
| `--auto-update` | Install the daily update job. |
| `-u` | Uninstall: service, drop-ins, binary, settings, data, user, and the crontab line the script added. |

**The `docker` and `disk` groups are root-equivalent**: a member of `docker` can
start a privileged container, a member of `disk` can read and write every disk
directly. The script therefore only adds them when asked. `systemd-journal` (added
to the unit, for service log lines) lets the agent read the whole system journal.

Running the script again upgrades the binary and keeps the settings, except the key
file and the listen address when `-k` or `-p` are given. Every line of
`/etc/infrarr-agent/env` setting `KEY`, `KEY_FILE`, `LISTEN` or `PORT` (plain,
`BESZEL_AGENT_` or `INFRARR_AGENT_` form) is replaced by the script's own
`LISTEN` and `KEY_FILE` lines, so `-k` really replaces the old keys; the script
says when it removed such a line. Without `-p` or `-k`, the address and keys the
agent currently uses are kept: the script reads them as the agent does (see
[Settings](#settings)), writes the address as `LISTEN`, and moves a key set with
`KEY`, or held in another `KEY_FILE`, into `/etc/infrarr-agent/keys` after
checking it. Other lines are kept. Under OpenRC the file is
read as data and only the agent's settings are exported (`INFRARR_AGENT_*`,
`BESZEL_AGENT_*` and the names in [Settings](#settings)). The unit is rewritten on every run: put local
changes in a drop-in (`systemctl edit infrarr-agent`). After editing the settings,
run `systemctl restart infrarr-agent` (or `rc-service infrarr-agent restart`).

The `.deb` package uses another layout: the binary is `/usr/bin/infrarr-agent` and
the settings `/etc/infrarr-agent.conf` (`root:infrarr-agent` 0640).

To install by hand, copy the binary (owned by root), write the two files above,
then create a unit like the one the script writes:

```ini
[Unit]
Description=Infrarr agent
Wants=network-online.target
After=network-online.target

[Service]
# LISTEN=45876 and KEY_FILE=/etc/infrarr-agent/keys
EnvironmentFile=/etc/infrarr-agent/env
ExecStart=/opt/infrarr-agent/infrarr-agent
User=infrarr-agent
SupplementaryGroups=systemd-journal
Restart=on-failure
RestartSec=5
StateDirectory=infrarr-agent

CapabilityBoundingSet=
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
```

The agent runs with no capabilities and cannot gain any (`NoNewPrivileges`,
empty bounding set), so a `setcap` on a helper tool such as `smartctl` or
`intel_gpu_top` has no effect under this unit. To grant a capability, use a
drop-in that sets both lists, for example for S.M.A.R.T. on NVMe and SATA
pass-through:

```ini
# systemctl edit infrarr-agent
[Service]
CapabilityBoundingSet=CAP_SYS_ADMIN CAP_SYS_RAWIO
AmbientCapabilities=CAP_SYS_ADMIN CAP_SYS_RAWIO
```

**`CAP_SYS_ADMIN` is root-equivalent** (and `CAP_SYS_RAWIO` nearly so): with it,
whoever controls the agent process controls the machine. Grant it only if you need
the feature.

## Settings

Settings are environment variables. Each is read as `INFRARR_AGENT_<NAME>`, then
`BESZEL_AGENT_<NAME>`, then `<NAME>`; the first one set wins, even if empty. On the
command line, `-k/--key` and `-l/--listen` take precedence over `KEY` and `LISTEN`.

| Setting | Default | Meaning |
| --- | --- | --- |
| `KEY` | – | Public key(s) allowed to connect, in `authorized_keys` format (one per line). `KEY` or `KEY_FILE` is required. |
| `KEY_FILE` | – | File holding the public key(s). |
| `LISTEN` | `45876` | Port, `host:port`, or the path of a Unix socket. |
| `PORT` | – | Older name for `LISTEN`, used when `LISTEN` is not set. |
| `NETWORK` | from `LISTEN` | `tcp`, `tcp4`, `tcp6` or `unix`. |
| `DATA_DIR` | `/var/lib/infrarr-agent` | Directory for the agent's own files; falls back to `~/.config/infrarr-agent`. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `FILESYSTEM` | root disk | Device or partition used for the root disk usage. |
| `EXTRA_FILESYSTEMS` | – | Comma-separated extra devices, partitions or mount points to report. In containers, folders mounted under `/extra-filesystems` are also reported. |
| `DISK_USAGE_CACHE` | – | Duration (`15m`) to cache disk usage, so sleeping disks are not woken. |
| `NICS` | all | Network interfaces to include, comma-separated, wildcards allowed; a list starting with `-` lists interfaces to exclude instead. |
| `MEM_CALC` | – | `htop` to count memory as htop does. |
| `USE_CGROUP` | auto | `true` to report the cgroup's CPU and memory instead of the host's. |
| `SENSORS` | all | Temperature sensors to include, comma-separated, wildcards allowed; a list starting with `-` excludes instead. Empty disables temperatures. |
| `PRIMARY_SENSOR` | – | Sensor shown as the machine's temperature. |
| `SYS_SENSORS` | `/sys` | Alternative path of the sensors' sysfs tree. |
| `HOST_SYS` | `/sys` | Path of the host's sysfs tree, for every reading taken from `/sys`. Read only under this plain name, without prefix (the system library reads it directly). |
| `SENSORS_TIMEOUT` | – | Duration after which reading sensors is abandoned. |
| `FAN_SENSORS` | all | Fans to include, same syntax as `SENSORS`. Empty disables fans. |
| `SKIP_GPU` | `false` | `true` disables GPU collection. |
| `GPU_COLLECTOR` | auto | Comma-separated collectors to use: `nvidia-smi`, `nvml`, `rocm-smi`, `amd_sysfs`, `intel_gpu_top`, `intel_sysfs`, `nvtop`, or the groups `nvidia`, `intel`, `amd`. |
| `NVML` | `false` | `true` reads NVIDIA GPUs through NVML (glibc builds) instead of `nvidia-smi`. |
| `AMD_SYSFS` | `false` | `true` reads AMD GPUs from sysfs instead of `rocm-smi`. |
| `INTEL_GPU_DEVICE` | – | Device passed to `intel_gpu_top -d`. |
| `DOCKER_HOST` | local socket | Docker or Podman API address. |
| `DOCKER_TIMEOUT` | `2100ms` | Timeout of Docker API requests. |
| `EXCLUDE_CONTAINERS` | – | Comma-separated container names to skip (wildcards allowed). |
| `CONTAINER_NAME_LABEL` | – | Container label whose value is used as the container's name. |
| `DOCKER_IMAGE_CHECK` | on | `false` disables checking registries for newer container images. |
| `SMART_DEVICES` | auto | Devices to query, `path[:type]`, comma-separated. Empty disables S.M.A.R.T. |
| `SMART_DEVICES_SEPARATOR` | `,` | Separator for `SMART_DEVICES`. |
| `EXCLUDE_SMART` | – | Comma-separated devices to skip. |
| `SMART_INTERVAL` | – | How often S.M.A.R.T. data is refreshed in the background (duration). |
| `SKIP_SYSTEMD` | `false` | `true` disables systemd services. |
| `SKIP_SYSTEMD_LOGS` | `false` | `true` refuses requests for service log lines. |
| `SERVICE_PATTERNS` | `*service` | Comma-separated unit patterns to report. |
| `PACKAGE_UPDATES_INTERVAL` | `1h` | How often pending package updates are checked; `0` disables. |
| `ZFS_INTERVAL` | – | Refresh interval of ZFS pool and dataset details. |
| `SKIP_WIFI` | `false` | `true` disables Wi-Fi details. |

`HUB_URL`, `TOKEN` and `DISABLE_SSH` are Beszel hub settings; they are ignored with
a warning.

## Features and what they need

| Feature | Needs |
| --- | --- |
| CPU, memory, load, disks, network, uptime | Nothing. In a container, `network_mode: host` for the host's interfaces and `/extra-filesystems` mounts for other disks. |
| Temperatures and fans | Readable `/sys/class/hwmon` (default on most systems). |
| Containers | Read access to the Docker or Podman socket: the `docker` group (root-equivalent; `--docker-group`) for a binary install, `/var/run/docker.sock:/var/run/docker.sock:ro` for a container (equally powerful). |
| NVIDIA GPU | `nvidia-smi` on the `PATH`, or the glibc build with `NVML=true`. For a container, the `nvidia` image with the NVIDIA container runtime (`runtime: nvidia` or a `gpus` device reservation). |
| AMD GPU | `rocm-smi`, or `AMD_SYSFS=true`. |
| Intel GPU | `intel_gpu_top` and `CAP_PERFMON` (binary install: a drop-in as above with `CAP_PERFMON`). For a container, the `intel` image with `cap_add: [CAP_PERFMON]` and `/dev/dri` mounted. |
| S.M.A.R.T. | `smartctl` installed and access to the devices: the `disk` group (root-equivalent; `--disk-group`); NVMe needs `CAP_SYS_ADMIN` and some SATA/SAS pass-through `CAP_SYS_RAWIO` (drop-in above). For a container, the `alpine` image and, as an opt-in, `devices: ["/dev/sda:/dev/sda", "/dev/nvme0:/dev/nvme0"]` and `cap_add: [SYS_RAWIO, SYS_ADMIN]`. |
| systemd services | The systemd D-Bus system bus. For a container, mount `/var/run/dbus/system_bus_socket:/var/run/dbus/system_bus_socket:ro`. |
| Service log lines | `journalctl` readable by the agent: the `systemd-journal` group (the install script adds it to the unit; it gives read access to the whole system journal). |
| Pending package updates | A binary install on a machine with apt, dnf, zypper, pacman, apk or xbps. |
| ZFS pools | `zpool` and `zfs` (in the `alpine`, `intel` and `nvidia` images). |

## Updating

- Containers: pull the new image and recreate the container.
- Binary installs: run `infrarr-agent update` as root. The binary and its
  directory must be owned by root and not writable by the service user (the
  install script does this), since root runs it. It reads the latest
  release of the repository the binary was **built from**, and installs it only if
  it is newer than the agent's own version. The archive is checked against the
  SHA-256 digest GitHub publishes for it and unpacked in a new private (0700)
  directory next to the binary, never in the data directory; then the binary is
  replaced, keeping root as its owner, and `infrarr-agent.service` restarted.
  Before any download, `update` resolves the binary (symlinks included) and
  refuses to continue unless the binary and its directory are owned by root (or
  the user running `update`) and writable by their owner only; re-run the install
  script to fix an older layout. Assets whose download address is not a release
  download of that same repository are refused.
  Each request gives up after 30 s without a connection, 60 s without response
  headers, or 10 minutes in all; the systemd update job is stopped after 15 minutes.
- A binary built without the repository (see [Building](#building)) refuses to
  update itself and says which build setting is missing.
- `--auto-update` in the install script runs `infrarr-agent update` once a day.
- Container images are built without self-update: `update` there says so.

## Security model

- **Read-only.** Every request only reads the machine's state. No request runs a
  command or opens a path chosen by the caller; requests that name a container or
  a service only select which data is read. The agent itself runs a few tools with
  fixed arguments (`smartctl`, `journalctl`, GPU and package tools).
- **Key-only SSH.** Only the public keys in `KEY`/`KEY_FILE` may connect. There are
  no passwords, no terminal and no shell: a session receives one request and its
  answer. The host key is generated at start-up and not stored.
- **Least privilege.** The install script runs the agent as the unprivileged
  `infrarr-agent` user in a sandboxed systemd unit with no capabilities; the
  binary and the settings belong to root. The features that need more are
  opt-in, and some of what they need is **root-equivalent**: the `docker` group
  (or a mounted Docker socket) and the `disk` group give full control of the
  machine to whoever controls the agent process, and so does `CAP_SYS_ADMIN`.
  Grant them only for the features you want (see above).
- Limit who can reach the listening port (firewall, private network, or a Unix
  socket).

## Building

Go (version in `go.mod`) is required.

```sh
go build -o infrarr-agent \
  -ldflags "-s -w \
    -X github.com/henrygd/beszel/agent.UpdateOwner=<owner> \
    -X github.com/henrygd/beszel/agent.UpdateRepo=infrarr-agent" \
  ./internal/cmd/agent
```

- `UpdateOwner`/`UpdateRepo` name the repository `update` installs releases from;
  without them `update` is refused. Release builds set them from the repository CI
  runs in, so a fork updates from itself.
- `-tags glibc` builds NVML support (linux/amd64, glibc); `-tags no_self_update`
  removes the `update` command for package managers.
- Tests: `go test -tags testing ./...`.

The Go module path stays `github.com/henrygd/beszel` so that upstream changes apply
without rewriting imports.

### Releases

Pushing a tag `vX.Y.Z` runs `.github/workflows/release.yml`. The workflow
refuses a tag that is not on `main`, does not equal `v` + `Version` in
`beszel.go`, or already has a release; it then runs the tests, and GoReleaser
publishes the GitHub release (the archives above, `.deb` packages and
`checksums.txt`). The images are pushed to `ghcr.io/<owner>/infrarr-agent` with
the version tags; `latest`, `alpine`, `nvidia` and `intel` move only for a
release that is not a prerelease. The archives are built with the repository the
workflow runs in as the update repository; the `.deb` packages and the images
are built without self-update.

These checks live in the workflow file of the tagged commit, so they only hold
if nobody can push an arbitrary commit and tag it. Maintainers (of this
repository or a fork) must also restrict who can create, move or delete `v*`
tags (a tag ruleset) and protect `main` (no force-push, changes through pull
requests). See [`SECURITY.md`](SECURITY.md).

## Licence

MIT. See [`LICENSE`](LICENSE) and [`NOTICE.md`](NOTICE.md).
