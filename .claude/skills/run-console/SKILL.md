---
name: run-console
description: Start the dbtest console in the background for an agent, without a terminal window, so the state db, Temporal, Grafana, Prometheus and the Temporal worker run; check it is ready, and stop it. Use before starting dbtest workflows (the start-workflow skill requires it), or when an agent needs Grafana, Prometheus or the worker running.
---

# Run the dbtest console for an agent

The console (`go run ./cmd/dbtest`) starts everything dbtest needs on this
machine:

| Service | Where |
|---|---|
| state db | container `dbtest-state` |
| Temporal | container `dbtest-temporal`, UI `http://localhost:8233` |
| Grafana | container `dbtest-grafana` |
| Prometheus | container `dbtest-prometheus` |
| metrics | `http://localhost:9464/metrics`, served by the console |
| worker | inside the console, on task queue `dbtest-tq` |

It is a full-screen terminal program. An agent runs it detached in
`screen` (built into macOS; on Linux install `screen`) and checks it with
commands, not by reading its screen.

Run everything from the repository root: the console reads `.env` there.

Every `temporal` command takes `--address 127.0.0.1:7233`: the default
`localhost` can resolve to IPv6, where Temporal does not listen, and the
command times out with `failed reaching server`. If
`docker port dbtest-temporal 7233/tcp` shows another port, use that.

## 1. Use a running console

```sh
temporal task-queue describe --address 127.0.0.1:7233 --task-queue dbtest-tq
```

- **Pollers listed:** a console or worker runs already, a person's or
  another agent's. Use it; do not start a second one and do not stop it.
  More than one poller identity: stop and report, since a stale worker
  takes work with old code.
- **No pollers:** start one (step 2).
- **The command fails:** Temporal is not running; start the console
  (step 2), which starts it.

## 2. Start it

```sh
screen -dmS dbtest-console go run ./cmd/dbtest
```

## 3. Wait until it is ready

Check every 5 seconds, for up to 5 minutes (the first start pulls images):

- `temporal task-queue describe --address 127.0.0.1:7233 --task-queue dbtest-tq` lists workflow and
  activity pollers;
- `docker ps --filter name=dbtest- --format '{{.Names}} {{.Status}}'`
  shows `dbtest-state`, `dbtest-temporal`, `dbtest-grafana` and
  `dbtest-prometheus` up;
- `curl -sf http://localhost:9464/metrics > /dev/null` succeeds.

Not ready after 5 minutes, or `screen -ls` no longer lists
`dbtest-console`: stop it (step 5) and report what is missing.

Find the URLs:

```sh
echo "grafana http://$(docker port dbtest-grafana 3000/tcp | head -1)"
echo "prometheus http://$(docker port dbtest-prometheus 9090/tcp | head -1)"
```

## 4. Keep the machine awake

A sleeping machine stops the worker's heartbeats and fails long runs.
Find the console's process ID with `pgrep -f 'exe/dbtest$'`, then:

| System | Keep it awake while process `<pid>` runs |
|---|---|
| macOS | `caffeinate -i -w <pid> &` |
| Linux with systemd (desktop) | `systemd-inhibit --what=sleep:idle tail --pid=<pid> -f /dev/null &` |
| Linux server, cloud VM, CI | nothing; they do not sleep |
| Windows | no built-in command; ask for the power plan to be set to never sleep (`powercfg /change standby-timeout-ac 0`) |

## 5. Stop it

Only a console you started, and only when no workflow is running, yours
or anyone's: its worker runs every workflow on this machine, also those
other agents and consoles started.

```sh
temporal workflow list --address 127.0.0.1:7233 --query 'ExecutionStatus="Running"'
```

Anything listed: leave the console running and say so in your report.
Nothing listed:

```sh
screen -S dbtest-console -p 0 -X stuff q
```

Within a few seconds `screen -ls` no longer lists `dbtest-console` and
the task queue has no pollers. The containers keep running, with their
data.
