# Security policy

## Supported versions

Only the latest release receives fixes. Update with `infrarr-agent update`
(binary installs) or by pulling the latest image.

## Reporting a vulnerability

Report vulnerabilities privately through this repository's **Security** tab
(**Report a vulnerability**, GitHub private vulnerability reporting). Do not open
a public issue.

Include the agent version, how it is installed (binary or image), what an
attacker needs (network access to the agent's port, an allowed SSH key, a local
account, control of the release repository…) and what they gain. Remove keys,
host names and addresses from what you send.

Problems in code inherited from [Beszel](https://github.com/henrygd/beszel) that
also affect Beszel should be reported to Beszel as well.

## Scope

The agent is designed to be read-only: no request runs a command or opens a path
chosen by the caller, and only the configured SSH keys may connect. Anything that
breaks one of these is in scope, as is anything that lets the self-update or the
install script install a binary that was not published by the repository the
agent was built from.
