---
name: start-workflow
description: Start, watch and report dbtest Temporal workflows - recovery, single benchmark (pgbench or hammerdb at fixed client counts) and max throughput benchmark (peak search) - on local Docker, GCP or AWS. Use when an agent's task needs a database measured, compared or checked, or asks to run one of these workflows. The agent decides the settings from its task, shows a short plan for one confirmation, runs the workflows, and returns a structured report.
---

# Start dbtest workflows

dbtest measures managed Postgres services. Each measurement is a Temporal
workflow that creates a database, runs a load or a disruption against it,
saves the results in the state database, and deletes the database. The
console starts them through forms; this skill starts the same workflows
from the command line, for an agent, with the console running in the
background.

## Who you work for

You take a request from a person or another agent. Decide every setting
yourself from the request, show the plan (step 3), and start only after
the requester confirms it. That is the only question: settle everything
else yourself, and put anything you could not do as asked in the plan.
Answer back with the report in step 9.

## The workflows

| Request | Workflow type | Input file | Workflow ID prefix |
|---|---|---|---|
| recovery: downtime after a disruption | `RecoveryWorkflow` | `temporal/workflows/defaults/recovery.json` | `recovery` |
| single benchmark, pgbench | `PgbenchWorkflow` | `temporal/workflows/defaults/pgbench.json` | `pgbench` |
| single benchmark, hammerdb | `HammerDBWorkflow` | `temporal/workflows/defaults/hammerdb.json` | `hammerdb` |
| max throughput benchmark (peak search), pgbench or hammerdb | `PeakThroughputWorkflow` | `temporal/workflows/defaults/peakfinder.json` | `peakfinder` |

The input files hold the defaults on local Docker. The console's forms
start from the same files. Durations are nanoseconds: 30 s is `30000000000`.

Clouds and services:

| Cloud | Services | High availability |
|---|---|---|
| `local` | `docker` | no |
| `gcp` | `cloudsql`, `alloydb` | yes |
| `aws` | `rds`, `aurora`, `neon` | rds and aurora |

Disruptions for recovery: `restart` everywhere; `failover` with high
availability on rds, aurora, cloudsql and alloydb; `crash` on docker,
aurora and alloydb (alloydb's crash stops the VM).

Size: `Request` is 8 vCPU, a 200 GiB disk and Postgres 18, with
`MemoryMiB` 65536, except 53248 on cloudsql and 32768 on neon.

## 1. Choose the settings

| The task says | Use |
|---|---|
| check, test, smoke, "does it work" | local Docker and the quick settings below |
| a cloud, service, size or tool | those, with the input file's defaults for the rest |
| compare services | one workflow per service, with identical settings |
| nothing specific | the input file's defaults |

"Defaults" in a request means the default database size: the input
file's `Request`, with the `MemoryMiB` for that service. It does not
choose the disruption or the load.

A recovery request names its disruption in words: `failover` (also
switchover, standby takeover), `restart` (reboot), or `crash` (kill;
on AlloyDB it stops the VM). Set `Disruption` from those words.
Failover needs a standby, so a failover request turns high availability
on. With high availability asked "with and without", run each named
disruption on both wherever the service offers it, and say in the plan
which ones it does not.

Quick settings:

| Workflow | Change from the input file |
|---|---|
| recovery | `Repetitions` 1 |
| pgbench | `WorkloadVariables` `{"scale":10}`, `Clients` `[4,16]`, `RampUp` 10 s, `Duration` 1 min |
| hammerdb | `Warehouses` 4, `VirtualUsers` 4, `Repetitions` 1, `RampUp` 1 min, `Duration` 1 min |
| peakfinder | `Scale` 10, `Warehouses` 4, `PeakFinder.MaxClients` 32, `PeakFinder.MaxTrials` 3, `RampUp` 10 s for pgbench and 1 min for hammerdb, `Duration` 1 min |

Rules the workflows enforce, so get them right first:

- `PeakFinder.MaxTrials` is at least 3; min clients ≤ max clients;
  tolerance from 0 to 0.5; threshold between 0 and 1.
- A pgbench `Duration` is at least 1 min. `Workload` is `tpcb-like` or a
  folder name under `benchmark/pgbench/workloads` (`tpcb_wide`,
  `local/<name>`); set `WorkloadVariables` to that workload's variables.
  "Custom workload NAME" in a request means `local/NAME`.
- Max throughput with pgbench runs only `tpcb-like`, sized by `Scale`.
- hammerdb takes `RampUp` and `Duration` in whole minutes, in a single
  benchmark and in a max throughput benchmark with `BenchmarkTool`
  `hammerdb`; 10 s fails the first run.
- With `Request.HighAvailability` true, pick a service that has it.

Time per run is about warm-up + duration + 30 s. A single pgbench
benchmark makes repetitions × client counts runs; a max throughput
benchmark makes up to max trials + 1 runs; hammerdb makes repetitions
runs. Creating a cloud database adds 5 to 20 minutes.

Write the input with jq, from the repository root:

```sh
jq '.Cloud="gcp" | .Provider="cloudsql" | .Request.MemoryMiB=53248 | .Repetitions=1' \
  temporal/workflows/defaults/recovery.json > /tmp/recovery-input.json
```

## 2. Check before starting

Run these from the repository root. Never print `.env` or `STATE_DSN`.

Every `temporal` command here takes `--address 127.0.0.1:7233`: the
default `localhost` can resolve to IPv6, where Temporal does not listen,
and the command times out with `failed reaching server`. If
`docker port dbtest-temporal 7233/tcp` shows another port, use that.

1. **The console runs.** Follow the run-console skill
   (`.claude/skills/run-console/SKILL.md`) steps 1 to 3: use a running
   console, or start one detached and wait until it is ready. It runs the
   state db, Temporal, Grafana, Prometheus and exactly one worker.
2. **The machine stays awake** while the console runs, whoever started
   it: run-console step 4.
3. **Images match the code.** A bench or probe image built before the
   last change to the code it runs fails in ways that look like bugs.
   The last change to the code inside the images:
   `git log -1 --format=%cI -- cmd/bench cmd/probe benchmark probe telemetry build go.mod go.sum ':!*_test.go'`,
   or the newest file under `benchmark/pgbench/workloads/local/`, which
   git does not track. Changes elsewhere, such as the console or the
   workflows, do not need new images.

   | Cloud | When the image was built or pushed | Rebuild |
   |---|---|---|
   | local | `docker image inspect dbtest/bench:dev --format '{{.Created}}'` | `make images` |
   | gcp | `gcloud artifacts docker images list "$(terraform -chdir=terraform/gcp output -raw registry)" --include-tags --format='value(package.basename(),tags,updateTime)'` | `make gcp-push` |
   | aws | `aws ecr describe-images --repository-name dbtest/bench --image-ids imageTag=dev --query 'imageDetails[0].imagePushedAt'` | `make aws-push` |

   When an image is older than the code, list the rebuild or push in the
   plan (step 3), do it after the yes, and list it in the report.
4. **Cloud sign-in.** Load the regions with `. ./.env`. `gcloud auth
   print-access-token` and `aws sts get-caller-identity` must succeed.
   An expired AWS SSO token needs `aws sso login` in a browser: report it
   to the calling agent rather than waiting.
5. **Room to run.**
   - local Docker: one workflow at a time; Docker on this Mac has 8 GB.
   - gcp, two limits in us-west1:
     - AlloyDB: at most 5 clusters, deleting ones included
       (`gcloud alloydb clusters list --region "$GCP_REGION"`).
     - Cloud Run: 56 vCPU across running bench and probe jobs, not a
       number of workflows. A pgbench, hammerdb or max throughput
       workflow holds one bench job (8 vCPU) while it measures. A
       recovery workflow holds one probe (1 vCPU), plus one bench job
       only while it seeds, in its first minutes. Read the deployed sizes
       with `gcloud run jobs describe dbtest-bench --region "$GCP_REGION"
       --format=json | jq '.spec.template.spec.template.spec.containers[0].resources.limits'`
       (and `dbtest-probe`).

     Add up the vCPU of the jobs running now and of the workflows to
     start. Start every workflow that fits; start the rest as running
     ones finish, and say so in the plan. Running jobs:

     ```sh
     gcloud run jobs executions list --region "$GCP_REGION" --format=json |
       jq -r '.[] | select(.status.completionTime == null) | .metadata.labels["run.googleapis.com/job"]' |
       sort | uniq -c
     ```
   - aws: no limits recorded here; run several at once unless an API
     refuses.

## 3. Show the plan and wait

Before starting anything, show one short table, one row per workflow:
cloud, service, high availability, vCPU, memory, disk, Postgres
version, the workflow's own settings, and the expected time. Under it,
one line each for anything you changed or could not do (such as
"failover needs HA, so HA is on"), and for images you will push. End
with "Start these N workflows?" and wait. Start after a yes; on any
change, show the plan again.

The requester confirms, person or agent. A calling agent checks the plan
against its own task before it answers: the right services, clouds, high
availability, disruption or load, and size. It says yes only when every
row matches, and otherwise answers with what to change.

## 4. Start

```sh
ID="recovery-$(uuidgen | tr A-Z a-z)-gcp-cloudsql"
temporal workflow start --address 127.0.0.1:7233 --task-queue dbtest-tq --type RecoveryWorkflow \
  --workflow-id "$ID" --input-file /tmp/recovery-input.json
```

The ID is `<prefix>-<uuid>-<cloud>-<service>`, as the console makes it.

## 5. Watch

- `temporal workflow result --address 127.0.0.1:7233 -w "$ID"` waits until the workflow ends.
  Give it a timeout above the expected time, or poll `describe` instead.
- `temporal workflow describe --address 127.0.0.1:7233 -w "$ID"` shows the status, the pending
  activity, its attempt and its last failure.
- If `temporal` reports `failed reaching server`, check `--address`
  (step 2); if it is slow, retry with `--command-timeout 30s`.

Known failures:

| Message | Cause | Fix |
|---|---|---|
| `usage: bench init\|run\|search` | that cloud's bench image is older than the code | push the image (step 2.3), start again |
| `tls: failed to verify certificate: SecPolicyCreateSSL`, or a heartbeat timeout | the machine slept, or a stale worker ran the activity | keep the machine awake (step 2.2); check for one worker |
| `failover lease validation failed` | AlloyDB refuses a failover right after another | the workflow waits and retries itself |
| `search needs at least 3 trials` and other `search needs` errors | invalid `PeakFinder` limits | fix the input |
| recovery ends without a downtime row | the database came back in under 1 s; no downtime row is saved | expected on local Docker |

A workflow that failed has failed: do not save or report its partial
results as results. Start it again once the cause is fixed.

## 6. Read the results

Get the run ID, which keys every results table:

```sh
temporal workflow show --address 127.0.0.1:7233 -w "$ID" --output json | jq -r '
  [.events[] | select(.activityTaskScheduledEventAttributes)
   | {id: .eventId, name: .activityTaskScheduledEventAttributes.activityType.name}] as $s
  | .events[] | select(.activityTaskCompletedEventAttributes)
  | .activityTaskCompletedEventAttributes as $c
  | select(($s[] | select(.id == $c.scheduledEventId) | .name) == "StartRun")
  | $c.result.payloads[0].data | @base64d | fromjson'
```

Query with `docker exec dbtest-state psql -U postgres -X -c "<sql>"`:

| Workflow | Query |
|---|---|
| recovery | `SELECT disruption, repetition, readable_downtime_ms, writable_downtime_ms, lost_commits FROM downtime_results WHERE run_id = '<run>' ORDER BY repetition` |
| pgbench | `SELECT workload, repetition, clients, tps, failed_transactions, latency_p95_ms FROM pgbench_results WHERE run_id = '<run>' ORDER BY repetition, clients` |
| hammerdb | `SELECT repetition, warehouses, virtual_users, nopm, tpm, neword_p95_ms FROM tpcc_results WHERE run_id = '<run>' ORDER BY repetition` |
| peakfinder | `SELECT tool, peak_clients, peak_throughput, saturation_clients, decline_clients, trials, drift FROM peak_throughput_results WHERE run_id = '<run>'` and `SELECT trial, clients, repeat, throughput FROM peak_throughput_trials WHERE run_id = '<run>' ORDER BY trial` |

`runs.passed` says whether the run passed.

## 7. Logs and links

At the end of each workflow, collect:

- **Temporal UI:** `http://localhost:8233/namespaces/default/workflows/<workflow-id>`,
  every activity with its input, result, retries and errors.
- **Bench and probe logs**, from where they ran:
  - local: the containers are removed when they finish; their output is
    in the activity results in the Temporal UI.
  - gcp: `gcloud run jobs executions list --region "$GCP_REGION"
    --job dbtest-bench` (and `dbtest-probe`) for the executions in the
    workflow's time window, then `gcloud logging read
    'resource.type="cloud_run_job" AND labels."run.googleapis.com/execution_name"="<execution>"'
    --freshness=1d`.
  - aws: `aws logs tail /ecs/dbtest --since <start> --log-stream-name-prefix bench`
    (and `probe`).
- **Grafana:** find its address with `docker port dbtest-grafana 3000/tcp`.
  Each workflow has two dashboards, named by its prefix (`recovery`,
  `pgbench`, `hammerdb`, `peakfinder`):
  - live, while it runs: `http://<grafana>/d/<prefix>-live?var-workflow=<workflow-id>`;
  - summary, every passed run from the state db:
    `http://<grafana>/d/<prefix>-summary`.

## 8. Clean up

- Stop the console if you started it and no workflow is running, anyone's:
  run-console step 5.
- Check that no database is left, even after a failure. Every database
  dbtest creates is named `dbtest-<uuid>`:
  - local: `docker ps --filter name=dbtest- --format '{{.Names}}'`, apart
    from `dbtest-state` and `dbtest-temporal`;
  - gcp: `gcloud sql instances list` and
    `gcloud alloydb clusters list --region "$GCP_REGION"`;
  - aws: `aws rds describe-db-instances --query 'DBInstances[].DBInstanceIdentifier'`
    and `aws rds describe-db-clusters --query 'DBClusters[].DBClusterIdentifier'`.
- Report any leftover by name; do not delete databases the workflow did
  not create.

## 9. Report

Answer the calling agent with one JSON object per workflow, then a
summary in plain words. Each JSON object carries the workflow's whole
input in `input`, exactly as started, not only the settings that differ
from the defaults.

The summary ends with a table of every workflow's configuration, one row
per workflow: cloud, service, high availability, vCPU, memory, disk,
Postgres version, then the workflow's own settings (disruption,
repetitions and settle for recovery; workload, variables, clients,
repetitions, warm-up and duration for pgbench; warehouses, virtual users,
repetitions, warm-up and duration for hammerdb; tool, scale or
warehouses, client range, max trials, warm-up and duration for
peakfinder), with its status and main result beside it.

```json
{
  "workflow_id": "recovery-…-gcp-cloudsql",
  "workflow": "RecoveryWorkflow",
  "cloud": "gcp",
  "service": "cloudsql",
  "input": {"Cloud": "gcp", "Provider": "cloudsql",
            "Request": {"VCPU": 8, "MemoryMiB": 53248, "DiskGiB": 200, "PostgresVersion": "18", "HighAvailability": true},
            "Disruption": "failover", "Repetitions": 3, "Settle": 30000000000, "Scale": 1},
  "status": "completed",
  "started_at": "2026-12-15T09:00:00Z",
  "ended_at": "2026-12-15T09:28:00Z",
  "run_id": "…",
  "results": {"readable_downtime_ms": 16942, "writable_downtime_ms": 16942, "lost_commits": 0},
  "error": null,
  "links": {"temporal": "http://localhost:8233/namespaces/default/workflows/…",
            "grafana_live": "http://127.0.0.1:3000/d/recovery-live?var-workflow=…",
            "grafana_summary": "http://127.0.0.1:3000/d/recovery-summary"},
  "logs": ["warnings and errors from the worker, bench and probe"],
  "actions": ["pushed bench and probe images to gcp"],
  "leftovers": []
}
```
