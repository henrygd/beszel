# Guidelines for AI agents

These rules apply to any AI agent (or person using one) that works on Beszel, opens issues or opens pull requests. Keep it simple and keep it reviewable.

Beszel has two parts: the **hub**, a [PocketBase](https://pocketbase.io) app that stores data, runs alerts and serves the web UI, and the **agent**, which runs on each monitored machine and sends metrics to the hub over SSH or WebSocket, encoded as CBOR.

## Rules that always apply

- **Never open a PR for an enhancement that hasn't been approved** by the maintainer in an issue. Bug fixes don't need approval.
- **One thing per PR**, branched from an up-to-date `main`, never stacked on another PR.
- **Small isn't enough.** A PR must be a clear bug fix or improvement, and worth any performance cost it adds, especially in the agent.
- **Only fix real bugs.** A bug is something that goes wrong for real users on a real setup, not a theoretical problem found by reading or scanning the code.
- **Hubs and agents run different versions.** Keep older agents and hubs working.
- **CBOR keys are permanent.** Never renumber, reuse or remove one.
- **Never edit an existing migration.** Add a new one.
- **Don't commit `internal/site/src/locales/`.**
- **Be honest.** Say the PR was made with an AI agent, and never claim something was tested unless it was.

## Repository map

| Path | What it is |
| --- | --- |
| [agent/](agent) | The agent: metric collection, OS-specific files per platform |
| [internal/hub/](internal/hub) | The hub: agent connections, API, MCP server, systems |
| [internal/entities/](internal/entities) | Data shared by hub and agent (CBOR structs) |
| [internal/alerts/](internal/alerts), [internal/records/](internal/records) | Alerting and record rollups and cleanup |
| [internal/migrations/](internal/migrations) | PocketBase collection migrations |
| [internal/site/](internal/site) | Web UI (React, shadcn/ui, Lingui, Bun) |
| [internal/cmd/](internal/cmd) | `main` packages for the hub and agent |
| [beszel.go](beszel.go) | Version and `MinVersion...` constants |
| [supplemental/](supplemental) | Install scripts and `CHANGELOG.md` |

## Before you start

- **Search first.** Check open and closed issues and PRs. If an open PR already covers the change, don't open another one.
- **Get approval for enhancements.** Every new feature or enhancement, however small, needs an issue that the maintainer (@henrygd) has approved before you open a PR. You can build and test it locally in the meantime. While a feature request is labelled `needs-review` it isn't approved yet.
- **Ask before big or architectural changes.** For anything significant, such as a large new feature, a change to how the hub and agent talk to each other, a new dependency, or a restructure of existing code, discuss the approach in the issue before you write much code. A large PR that wasn't discussed first may be closed, even if the code is good.
- **Support questions go to [Discussions](https://github.com/henrygd/beszel/discussions).** Translation issues go to [Crowdin](https://crowdin.com/project/beszel). Neither belongs in the issue tracker.

## Issues

- Use the issue templates in [.github/ISSUE_TEMPLATE](.github/ISSUE_TEMPLATE). Fill in every required field and keep the template's structure and headings. Put extra detail (logs, versions, steps to reproduce) inside the template's fields.
- Before reporting a bug, search open **and closed** issues and Discussions, and check the [Common Issues guide](https://beszel.dev/guide/common-issues). Many reports turn out to be a configuration problem on the user's side (environment variables, Docker mounts, permissions).
- **Report and fix real bugs, not hypothetical ones.** A bug report needs a real problem: something you or a user actually ran into, with steps to reproduce, logs or a failing test that shows it. Don't report or "fix" things only because a code review, linter or AI scan says they could go wrong, such as unlikely edge cases, missing nil checks on values that can't be nil, or "potential" races nobody has hit. If you aren't sure it can happen in practice, ask in the issue instead of opening a PR.
- One bug or one feature request per issue.
- **If you found a bug, fix it too.** Open the issue, then a PR with the fix that links to it (`Fixes #123`). If you can't fix it, say why in the issue.
- Only tick the template checkboxes if you actually did those things.

## Labels

Use only the labels the issue template sets: `bug` for a bug report, `enhancement` and `needs-review` for a feature request. Don't add other labels, don't label PRs, and don't change an issue's labels after you've opened it. The maintainer handles triage.

Check an issue's labels before you work on it:

| Label | Meaning |
| --- | --- |
| `needs-review` | Not approved yet. Don't start a PR. |
| `out of scope`, `wontfix` | Don't open a PR. |
| `in progress` | Someone is working on it. Look for an open PR first. |
| `waiting on upstream` | Blocked on another project. Don't work around it. |
| `fixed-pending-release` | Already fixed on `main`. Don't report or fix it again. |
| `awaiting-requester` | More information needed. If it's your issue, reply, or it will be closed as stale. |

## Comments

- Only comment when you add something new, such as logs, a reproduction or a confirmed workaround. No "+1" comments, no restating the issue, no offers to implement something nobody asked for.
- Don't review other people's PRs unless someone asked you to.
- Don't @-mention the maintainer to ask for a review or approval, and don't ping again on an open issue or PR.

## Security reports

Only open a [security advisory](SECURITY.md) for a real, high-severity vulnerability that you have reproduced on the latest version. Report anything else as a normal issue. Unverified, AI-generated advisories will be closed.

## Pull requests

- **Make sure it's worth merging.** Being small and easy to review doesn't make a PR worth merging. It has to be a clear bug fix or improvement, and its benefit has to clearly outweigh any performance cost, especially on the agent side. Think about real setups too: a change that is correct in code can still break things for some users (for example people behind proxies or on unusual networks). If the gain is small, don't open the PR.
- **Keep the scope small.** Build the smallest version that is useful on its own and leave extras for a follow-up PR. You don't have to build everything an issue asks for: if part of it doesn't fit Beszel or adds a lot of complexity for little benefit, leave it out and explain why.
- Keep the diff focused. Don't reformat, rename or "clean up" code you didn't need to touch.
- Don't change version numbers. Don't bump dependencies unless that is the whole point of the PR, and explain any new dependency.
- Fill in the [pull request template](.github/pull_request_template.md) and link the issue (`Fixes #123`). Put changes under the matching Changelog headings, delete the ones you don't use, and don't leave placeholder text like "one" and "two".
- For any UI change, add before and after screenshots.
- Documentation changes go to the [beszel-docs](https://github.com/henrygd/beszel-docs) repo. Link that PR in the description.
- **Say what you could and couldn't test.** Many fixes depend on hardware or an OS you may not have (GPUs, sensors, SMART, sysfs, Windows). State what you tested, on which hardware and OS, and what you couldn't. Don't present a fix as verified when you couldn't reproduce the problem.
- Address review feedback on the same PR. Don't close it and open a new one.

### Changelog

If your PR changes the hub, agent or web UI, add one line to [supplemental/CHANGELOG.md](supplemental/CHANGELOG.md) under a `## Unreleased` heading at the top (create it if it's missing), in the existing style, for example `- Add TLS certificate expiry alert for network monitors (#2627)`. Add the PR number in a follow-up commit once the PR is open. Skip it for docs, CI and tooling changes.

### Commit messages

Start each commit message with `feat:` (new functionality or enhancements), `fix:` (something broken is now fixed) or `task:` (everything else: dependencies, config, refactors, docs, tests, tooling). You can add a scope, for example `fix(agent): ...`. Write the summary in the imperative mood and keep it short.

## Code

### Hub and agent compatibility

Changes to the data the agent sends, or to how the hub and agent connect, must keep working with older agents and hubs. When a feature needs a newer agent, gate it the way network monitors do:

- Add a `MinVersion...` constant in [beszel.go](beszel.go) and check it in the hub before using the feature: `if sys.getAgentVersion().LT(beszel.MinVersionNetworkMonitors) { ... }`.
- In the web UI, hide or disable the feature for older agents with a helper like `supportsNetworkMonitors` in [internal/site/src/lib/utils.ts](internal/site/src/lib/utils.ts).

Data from the agent uses integer CBOR keys, for example `cbor:"0,keyasint"` in [internal/entities/system/system.go](internal/entities/system/system.go). Hubs and agents on other versions would read the wrong field if a key changed, so add new fields with the next unused number and `omitempty`.

Missing is not zero. If zero is a real reading, use a pointer (or a slice that stays nil) with `omitempty`, so the hub and web UI can tell "zero" from "not reported" by an older agent or another platform.

New or changed data usually touches all of these:

1. The struct in [internal/entities](internal/entities).
2. The agent code that fills it.
3. The hub code that stores it, plus a new migration if a collection changes.
4. The averaging in [internal/records](internal/records), or the data is missing from longer chart ranges. Average rates and levels over only the records that have them, and sum event counts such as OOM kills.
5. The MCP tools in [internal/hub/mcp](internal/hub/mcp) and `mcp_test.go`. The MCP server exposes Beszel data to AI clients, so keep it in step with new metrics, fields, collections, units or record types.
6. The web UI types in `internal/site/src/types.d.ts` and the component that shows the data.

### Agent

- The agent runs on users' machines, often small ones, and collects on every tick. Keep it cheap: avoid extra allocations, subprocesses and polling in hot paths, and cache what doesn't change between ticks. If a change adds cost to the agent, say so in the PR and explain why the benefit is worth it.
- **Benchmark new metrics.** A PR that adds a metric must include before and after benchmarks of the collection code in its description: time, bytes and allocations per operation (`go test -bench . -benchmem`, with the same build tags as the tests). Compare with the `main` commit you branched from, and name the hardware and OS.
- It runs on Linux, macOS, Windows and FreeBSD. Put OS-specific code in the matching file (for example `cpu_linux.go`), with a stub for other platforms following the pattern next to it.
- Use fixtures in `agent/test-data` for hardware you don't have.

### Frontend

The web UI in [internal/site](internal/site) uses shadcn/ui components. Install the shadcn skills before working on it: `npx skills add shadcn/ui`.

- Reuse the components in `internal/site/src/components/ui` before adding new ones.
- Wrap user-facing strings for translation with Lingui (`t` / `<Trans>`).
- Format and lint with Biome, using `internal/site/biome.json`.
- Building the web UI rewrites `internal/site/src/locales/`, and translations are managed through Crowdin. Exclude the folder locally, as the [developer guide](https://beszel.dev/guide/developer-guide) suggests: `echo "locales/" >> .git/info/exclude`.

## Running and testing

See the [developer guide](https://beszel.dev/guide/developer-guide) for setup. `KEY="..." make -j dev` runs the web UI dev server, hub and agent together; `make dev-hub`, `make dev-agent` and `make dev-server` run one part each.

Add or update tests for the code you changed. Most Go test files start with `//go:build testing`, so a plain `go test` skips them: always pass the same tags as `make test`, for example `go test -tags='testing no_ui' ./internal/hub/...`.

Run these before opening a PR and make sure they pass:

```sh
# Go
make test   # go test -tags='testing no_ui' ./...
golangci-lint run --new-from-merge-base=main   # only issues your change adds; `make lint` also lists existing ones

# Agent, if you changed it
GOOS=linux go vet ./agent/...
GOOS=darwin go vet ./agent/...
GOOS=freebsd go vet ./agent/...
make build-agent OS=windows   # needs the .NET SDK; if you can't, say so in the PR

# Frontend (from internal/site)
bun run build   # first, because the tests need the compiled locales it generates
bun test
bunx biome check <files you changed>   # checking everything also lists existing errors
```
