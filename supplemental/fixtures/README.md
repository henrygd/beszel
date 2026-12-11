# Fixtures

`main.go` prints sample answers of the agent's SSH server, one per line as
`name hex`, where `hex` is the exact CBOR of a complete `AgentResponse`. Callers
that decode the agent's answers (Infrarr, for example) can use these bytes in
their tests instead of a hand-written encoding.

Each answer is built from the agent's own Go types and encoded by the agent's
own SSH response code (`agent/fixtures.go` exposes it, only in this build). The
content is invented.

| Name | Answer |
| --- | --- |
| `cron-answer` | Request 101: system crontab, `/etc/cron.d`, a user crontab, a disabled job, an environment line with a hidden value, run-parts scripts, one unreadable source. |
| `cron-empty` | Request 101 on a machine with no cron job. |
| `timers-answer` | Request 102: three timers (one run, one never run, one whose last run failed). |
| `getdata-services` | Request 0 (`GetData`) with a service list in field 3 and the fresh-list flag in field 5. |
| `service-detail` | Request 5 (unit detail). Its map is encoded unsorted, as the agent does, so its key order changes between runs. |
| `service-logs` | Request 9 (last log lines). |
| `error-101` | Request 101 when cron is turned off (`SKIP_CRON=true`), run through the real handler. |

The program is built only with the `fixtures` build tag, so normal builds, vet
and tests ignore it. Run it from the repository root, with Go installed:

```sh
go run -tags fixtures ./supplemental/fixtures/
```

or with Docker:

```sh
docker run --rm -v "$PWD":/src -w /src golang:1.27 \
  go run -tags fixtures ./supplemental/fixtures/
```
