# Changelog

infrarr-agent keeps its own version numbers. The history of the Beszel agent it is
derived from (up to Beszel 0.21.2) is in the
[Beszel repository](https://github.com/henrygd/beszel/blob/main/supplemental/CHANGELOG.md).

## 0.1.0

- First version, derived from the Beszel 0.21.2 agent; see `NOTICE.md` for what was
  removed and changed.
- The agent only serves its SSH server; `HUB_URL`, `TOKEN` and `DISABLE_SSH` are
  ignored with a warning.
- Settings are read as `INFRARR_AGENT_<NAME>`, then `BESZEL_AGENT_<NAME>`, then
  `<NAME>`.
- SSH identification `infrarr-agent_<version>`; the wire protocol is Beszel 0.21.2.
- `update` installs releases of the repository the binary was built from only.
- Default data directory `/var/lib/infrarr-agent`; binary, service and user
  `infrarr-agent`.
- `version` subcommand (same output as `--version`).
- New request 100 (capabilities): the agent's name, version and protocol, the
  optional features it can report (containers, GPU, S.M.A.R.T., systemd) and,
  for each unavailable one, why.
- Releases are built by CI from a `vX.Y.Z` tag on `main`: archives for linux
  amd64 (plus a glibc build), arm64 and armv7, `.deb` packages, `checksums.txt`,
  and images `<version>`, `<version>-alpine`, `<version>-nvidia`, `<version>-intel`.
