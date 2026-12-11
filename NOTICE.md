# Notice

infrarr-agent is derived from the agent of [Beszel](https://github.com/henrygd/beszel)
version 0.21.2, copyright (c) 2024 henrygd, released under the MIT licence. The
original copyright notice is kept in [`LICENSE`](LICENSE), followed by the notice
of the Infrarr agent contributors.

infrarr-agent is not affiliated with or endorsed by the Beszel project.

## What changed from Beszel

Removed:

- the hub (web application, database, alerts, users, migrations, e-mail) and its
  site, Docker image, Helm charts and guides;
- the agent's outbound WebSocket client and its connection manager, fingerprint
  registration and the `fingerprint` command; the agent only serves its SSH
  server, and `HUB_URL`, `TOKEN` and `DISABLE_SSH` are ignored with a warning;
- hub-configured network monitors (the request answers an error);
- the Windows and macOS installers, the Homebrew launcher, the slim NVIDIA image
  and the update mirror.

Changed:

- binary, service, system user and image name `infrarr-agent`; default data
  directory `/var/lib/infrarr-agent`;
- settings are read as `INFRARR_AGENT_<NAME>`, then `BESZEL_AGENT_<NAME>`, then
  `<NAME>`;
- the agent has its own version (starting at 0.1.0); the wire protocol is that of
  Beszel 0.21.2 and is named separately;
- `update` installs releases of the repository the binary was built from only;
- the Linux install script is rewritten for systemd and OpenRC.

The Go module path stays `github.com/henrygd/beszel` so that upstream changes
apply without rewriting imports.

## Other components

- `internal/ghupdate` is based on the `ghupdate` plugin of
  [PocketBase](https://github.com/pocketbase/pocketbase), MIT licence.
- `supplemental/licenses` holds the licences of LibreHardwareMonitor (MPL 2.0) and
  smartmontools (GPL 2.0), which Beszel's Windows build bundles as separate
  programs. infrarr-agent's Linux builds and images do not embed them; the
  `alpine`, `intel` and `nvidia` images install smartmontools from their
  distribution or source as a separate program.
