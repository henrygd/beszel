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
removes everything else: there is no hub, no web interface and no outbound
connection. The agent listens on an address, accepts SSH connections from the keys
it is given, and answers requests. [`NOTICE.md`](NOTICE.md) lists what was removed
and changed.

- Versions are the agent's own, starting at 0.1.0. The SSH identification is
  `infrarr-agent_<version>`.
- The wire protocol is that of Beszel 0.21.2. A caller identifying as
  `beszel_X.Y.Z` is answered in the format of that version, as Beszel does.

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
| `latest`  | scratch                    | the agent only                               |
| `alpine`  | Alpine                     | `smartctl`, ZFS tools                        |
| `nvidia`  | NVIDIA CUDA base (amd64, arm64) | `nvidia-smi` from the host runtime, `smartctl`, ZFS tools |
| `intel`   | Alpine (amd64)             | `intel_gpu_top`, `nvtop`, `smartctl`, ZFS tools |

`network_mode: host` lets the agent see the host's network interfaces; without it
it reports the container's own.

### Binary and systemd (or OpenRC)

The install script downloads the release archive for the machine
(`infrarr-agent_linux_<arch>.tar.gz`, amd64, arm64 or armv7; a glibc build on
glibc amd64 systems), checks it against the release's `checksums.txt`, and
installs:

- the binary `/opt/infrarr-agent/infrarr-agent`, owned by the system user
  `infrarr-agent` (added to the `docker` and `disk` groups when they exist);
- the service `infrarr-agent.service` (systemd, sandboxed, data in
  `/var/lib/infrarr-agent`) or `/etc/init.d/infrarr-agent` (OpenRC);
- with `--auto-update` only, a daily `infrarr-agent update` job
  (`infrarr-agent-update.timer`, or root's crontab on OpenRC).

```sh
curl -fsSL https://raw.githubusercontent.com/<owner>/infrarr-agent/main/supplemental/scripts/install-agent.sh -o install-agent.sh
sh install-agent.sh --repo <owner>/infrarr-agent -k "<public key of the caller>"
```

Options: `-p <port or address>` (default 45876), `-v <version>` (default: latest
release), `--auto-update`, `-u` to uninstall, `-h` for help. Running the script
again upgrades the binary and keeps the service configuration, except the key and
port when `-k` or `-p` are given. The service's settings live in
`/etc/systemd/system/infrarr-agent.service` (`Environment=` lines); after editing
it, run `systemctl daemon-reload && systemctl restart infrarr-agent`.

To install by hand, copy the binary, then create a unit like the one the script
writes:

```ini
[Unit]
Description=Infrarr agent
Wants=network-online.target
After=network-online.target

[Service]
Environment="LISTEN=45876"
Environment="KEY=<public key of the caller>"
ExecStart=/opt/infrarr-agent/infrarr-agent
User=infrarr-agent
SupplementaryGroups=systemd-journal
Restart=on-failure
RestartSec=5
StateDirectory=infrarr-agent
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
```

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
| Containers | Read access to the Docker or Podman socket: the `docker` group for a binary install, `/var/run/docker.sock:/var/run/docker.sock:ro` for a container. |
| NVIDIA GPU | `nvidia-smi` on the `PATH`, or the glibc build with `NVML=true`. For a container, the `nvidia` image with the NVIDIA container runtime (`runtime: nvidia` or a `gpus` device reservation). |
| AMD GPU | `rocm-smi`, or `AMD_SYSFS=true`. |
| Intel GPU | `intel_gpu_top` and `CAP_PERFMON`. For a container, the `intel` image with `cap_add: [CAP_PERFMON]` and `/dev/dri` mounted. |
| S.M.A.R.T. | `smartctl` installed; root or the `disk` group; NVMe also needs `CAP_SYS_ADMIN`. For a container, the `alpine` image and, as an opt-in, `devices: ["/dev/sda:/dev/sda", "/dev/nvme0:/dev/nvme0"]` and `cap_add: [SYS_RAWIO, SYS_ADMIN]`. |
| systemd services | The systemd D-Bus system bus. For a container, mount `/var/run/dbus/system_bus_socket:/var/run/dbus/system_bus_socket:ro`. |
| Service log lines | `journalctl` readable by the agent: the `systemd-journal` group (the install script adds it to the unit). |
| Pending package updates | A binary install on a machine with apt, dnf, zypper, pacman, apk or xbps. |
| ZFS pools | `zpool` and `zfs` (in the `alpine`, `intel` and `nvidia` images). |

## Updating

- Containers: pull the new image and recreate the container.
- Binary installs: run `infrarr-agent update` as root. It reads the latest
  release of the repository the binary was **built from**, and installs it only if
  it is newer than the agent's own version. The archive is checked against the
  SHA-256 digest GitHub publishes for it, then the binary is replaced and
  `infrarr-agent.service` restarted. Assets whose download address is not a release
  download of that same repository are refused.
- A binary built without the repository (see [Building](#building)) refuses to
  update itself and says which build setting is missing.
- `--auto-update` in the install script runs `infrarr-agent update` once a day.

## Security model

- **Read-only.** Every request only reads the machine's state. No request runs a
  command or opens a path chosen by the caller; requests that name a container or
  a service only select which data is read. The agent itself runs a few tools with
  fixed arguments (`smartctl`, `journalctl`, GPU and package tools).
- **Key-only SSH.** Only the public keys in `KEY`/`KEY_FILE` may connect. There are
  no passwords, no terminal and no shell: a session receives one request and its
  answer. The host key is generated at start-up and not stored.
- **Least privilege.** The install script runs the agent as the unprivileged
  `infrarr-agent` user in a sandboxed systemd unit; grant groups and capabilities
  only for the features you want (see above).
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

## Licence

MIT. See [`LICENSE`](LICENSE) and [`NOTICE.md`](NOTICE.md).
