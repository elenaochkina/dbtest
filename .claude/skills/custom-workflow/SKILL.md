---
name: custom-workflow
description: Write a custom dbtest Temporal workflow in Go from a customer's request - a sequence of the existing activities (pgbench, hammerdb, peak search, disruptions) on one provisioned database instance - register it with the worker, verify that it provisions and deprovisions that instance, and run it through the console. Use when a request needs steps no built-in workflow (recovery, pgbench, hammerdb, peak search) runs, such as pgbench before and after a failover.
---

# Write a custom dbtest workflow

dbtest's built-in workflows each run one kind of measurement on a new
database. A custom workflow runs the customer's own sequence of steps on
one database instance: for example pgbench, a failover, then pgbench again. You
write it in Go in this repository, the customer's copy, register it with
the worker, prove it deprovisions its instance, and start it through the
console.

Two databases take part, and this skill means only the first when it says
"instance":

- **the instance under test:** the database service instance the workflow
  provisions for itself (Cloud SQL, AlloyDB, RDS, Aurora, Neon or a local
  Docker container), named `dbtest-<run id>`. It lives for one run and
  costs money until it is deprovisioned;
- **the state db:** `dbtest-state`, where the results are saved. Workflows
  write to it through activities and never create or delete it.

The checks in step 4 exist so that no workflow can leave an instance
behind.

## Who you work for

You take a request from a person or another agent. Settle the steps and
settings yourself, show the plan (step 2), and write code only after the
requester confirms it. Before starting a run, follow the start-workflow
skill's plan and confirmation (its step 3).

The workflow fixes only its steps and their order. Every setting is a
config field the starter chooses: cloud, service, size, high
availability, disruption, and each step's load settings. One workflow
then runs on any service that supports its steps. A request that names
a service or settings ("on cloudsql") names a run, not the workflow:
nothing in the code depends on it.

A request may ask only to create the workflow, for the requester to run
later. Then do steps 1 to 5, including the local run, and report (step 6)
without starting a cloud run.

## What you save

Everything goes into this repository, so the worker runs it and anyone
can start it:

| File | What |
|---|---|
| `temporal/workflows/<name>_workflow.go` | the workflow and its config |
| `temporal/workflows/<name>_workflow_test.go` | the test from step 4 |
| `temporal/worker/worker.go` | one added `w.RegisterWorkflow` line |

Do not commit them; the requester decides.

## 1. Turn the request into steps

List the steps in order. Each step is one of these, built from the
activities in `temporal/activities`:

| Step | Activities | Copy from |
|---|---|---|
| build pgbench or hammerdb tables | `StartBench` + `WaitForBenchResult` with `Init` (through `runBench`) | `pgbench_workflow.go`, `hammerdb_workflow.go` |
| pgbench at fixed client counts | `runBench`, then `SavePgbenchResult` | `pgbench_workflow.go` |
| hammerdb TPC-C | `runBench`, then `SaveTPCCResult` | `hammerdb_workflow.go` |
| peak search | `runBench` with `PeakFinder`, then `SavePeakThroughput` | `peak_throughput_workflow.go` |
| disruption: restart, failover, crash | `waitForSwitchoverReadiness`, `Disrupt` with `onceOnly`, `WaitForReady` | `recovery_workflow.go` |
| downtime under a disruption | `InitializeBenchContainer`, `StartProbe`, `CheckProbeReadiness`, a settle `workflow.Sleep`, then per disruption `waitForSwitchoverReadiness`, `Disrupt`, `WaitForReady`, a settle `workflow.Sleep`, `PublishOutages`; then `StopProbe`, `SaveDowntimeResults` | `recovery_workflow.go` |
| wait | `workflow.Sleep` | |

Copy a step's whole sequence from the file named, in its order, not only
the activities listed: each one is there for a reason the table does not
repeat.

A step that needs something no activity does (a new tool, a new
disruption, load and a disruption at the same time) cannot be written as
a custom workflow: report it to the requester, do not write a new
activity.

Do not pick a service for a step. `CheckSupported` rejects a request or
disruption the chosen service does not offer, before anything is
provisioned: failover needs high availability; crash runs only on
docker, aurora and alloydb.

## 2. Show the plan and wait

The name is the one the request gives, in lowercase words joined by
underscores, such as `failover_pgbench`; when the request gives none,
choose one from the steps. `<name>` below is that name, and `<Name>` the
same words in Go style: `failover_pgbench` gives `FailoverPgbenchWorkflow`.

Show the workflow's name, its steps in order, and its config fields
with what each sets. End with "Write this workflow?" and wait.

## 3. Write it

Copy each step from the built-in workflow the table in step 1 names, and
the test setup from its `_test.go` (`databaseEnv`, `benchEnv`).

Write `temporal/workflows/<name>_workflow.go`, in package `workflows`:

- An exported `<Name>WorkflowConfig` with `Cloud`, `Provider`, `Request`
  and the steps' settings, and an exported `<Name>Workflow(ctx
  workflow.Context, cfg <Name>WorkflowConfig) error`.
- First, check the config and return
  `temporal.NewNonRetryableApplicationError(..., "InvalidConfig", nil)`
  when it is wrong, before anything is created. Check only what the
  built-in workflow you copy a step from checks. Do not check these
  fields; 0 is valid and means the default:
  - `ProbeInterval`, `ProbeTimeout`, `ProbeWriteTimeout`: 0 uses the
    probe's 250 ms, 300 ms and 200 ms;
  - `RampUp`: 0 uses bench's warm-up, 2 min for a pgbench run, and 30 s
    (pgbench) or 1 min (hammerdb) for a peak search. For a hammerdb run,
    0 means no ramp-up.
- Then `ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions)`.
- With a disruption step, run `CheckSupported` with `Disruption` set
  first, as `recovery_workflow.go` does: `withDatabase` checks the
  request only.
- Then **everything else runs inside `withDatabase`**:

  ```go
  return withDatabase(ctx, "<name>", cfg.Cloud, cfg.Provider, cfg.Request, cfg.<Step>Repetitions, func(db database) error {
      // the steps, using db.runID, db.runner and db.cluster
  })
  ```

  `withDatabase` checks the service supports the request, opens the run,
  provisions the instance, waits until it answers, runs the body, then
  deprovisions the instance and closes the run, also when a step fails. The
  scenario name is `<name>`, such as `"failover_pgbench"`. It is saved in `runs.scenario`; never use
  `recovery`, `pgbench`, `hammerdb` or a name ending in `-peak-throughput`,
  so the summary dashboards leave custom runs out.

  The sixth argument is saved in `runs.repetitions`: pass the config
  field that sets how many times a step repeats (pgbench, hammerdb or
  disruption repetitions). When several steps repeat, pass the first
  one's and say so in the report. Pass `0` only when no step repeats,
  such as a peak search alone.

Rules for the body:

- Never call `Provision`, `WaitForReady` before the body, `Deprovision`,
  `StartRun` or `EndRun` yourself: `withDatabase` does.
- Run benches through `runBench`, which stops the container when a wait
  fails.
- Before every `Disrupt`, call `waitForSwitchoverReadiness`, also before
  the first one: a new or just failed-over instance can still be running
  an operation, and the service then refuses the disruption. It reads
  only the cloud and service from its config:
  `waitForSwitchoverReadiness(ctx, prov, RecoveryWorkflowConfig{Cloud: cfg.Cloud, Provider: cfg.Provider}, cluster)`.
- Run `Disrupt` with `workflow.WithActivityOptions(ctx, onceOnly)`: a
  retry would disrupt twice. Keep the `ClusterInfo` it returns and build
  the next DSN from it: a restarted container comes back on a new port.
- While a probe runs, call `PublishOutages` after each disruption and its
  settle time, ignoring its error: it shows the outage on the live
  dashboard.
- Return the first error. Do not catch an error to carry on: a failed
  workflow has failed, and its instance is deprovisioned.
- Code in a workflow must be deterministic: `workflow.Now`, not
  `time.Now`; `workflow.Sleep`, not `time.Sleep`; `workflow.SideEffect`
  for random values; no goroutines, no ranging over maps.
- Give each container a name that includes `db.runID` and the step, as
  the built-in workflows do.

Register it in `temporal/worker/worker.go`, with the other workflows:

```go
w.RegisterWorkflow(workflows.<Name>Workflow)
```

## 4. Verify it provisions and deprovisions its instance

All four must pass before any run.

**1. It goes through `withDatabase`.** From the repository root:

```sh
F=temporal/workflows/<name>_workflow.go
grep -c 'withDatabase(' "$F"     # 1
grep -nE '\.(Provision|Deprovision|StartRun|EndRun)\b' "$F"   # nothing
```

**2. A test proves it.** Write `temporal/workflows/<name>_workflow_test.go`.
It runs the workflow with every activity mocked (start from `benchEnv`
or `databaseEnv` in `hammerdb_workflow_test.go`, and mock the rest) and
records the activities in order with these two helpers:

```go
// recordActivities returns the names of the activities env starts, in order.
func recordActivities(env *testsuite.TestWorkflowEnvironment) *[]string {
	var names []string
	env.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, _ converter.EncodedValues) {
		names = append(names, info.ActivityType.Name)
	})
	return &names
}

// checkDatabaseLifecycle fails t unless the workflow provisioned a database,
// then deprovisioned it, and ran only Deprovision retries and EndRun after.
func checkDatabaseLifecycle(t *testing.T, names []string) {
	t.Helper()
	deprovision := slices.Index(names, "Deprovision")
	if slices.Index(names, "Provision") < 0 || deprovision < 0 {
		t.Fatalf("activities = %v, want Provision then Deprovision", names)
	}
	for _, name := range names[deprovision:] {
		if name != "Deprovision" && name != "EndRun" {
			t.Fatalf("activities = %v, want only Deprovision and EndRun after Deprovision", names)
		}
	}
}
```

Write three tests:

- the workflow passes, and `checkDatabaseLifecycle` finds `Provision`,
  then `Deprovision`, with only `Deprovision` retries and `EndRun` after;
- a step in the body fails (make its mock return an error): the
  workflow fails, and `checkDatabaseLifecycle` passes the same way;
- a wrong config: the workflow fails and `Provision` is not called.

Mock every activity the body calls. `checkDatabaseLifecycle` and
`recordActivities` are defined once in the package: if another custom
workflow's test defines them already, reuse them.

**3. Build and test.**

```sh
go build ./... && go vet ./temporal/... && go test ./temporal/... -count=1
```

**4. One quick local run.** Run it on local Docker with short settings
(warm-up 10 s, duration 1 min, scale 10; for hammerdb 4 warehouses and a
1 min warm-up) through step 5, started as in step 6 with an input you write to a
temporary file. Then check:

```sh
docker exec dbtest-state psql -U postgres -X -c \
  "SELECT passed, ready_at, deleted_at FROM runs WHERE workflow_id = '$ID'"
docker ps --filter name=dbtest- --format '{{.Names}}'
```

It passes when `passed` is true, `deleted_at` is set, and only
`dbtest-state`, `dbtest-temporal`, `dbtest-grafana` and
`dbtest-prometheus` are listed. Local Docker offers restart and crash,
not failover, and has no high availability: for the local run, set the
disruption to `restart` and high availability off. A cloud run is the
first run with failover; say so in the report.

## 5. Run the console with the new code

The worker runs inside the console and is compiled when the console
starts, so a console started before the workflow was written does not
know it: the workflow waits, and Temporal shows `workflow type not
registered`.

Running workflows never block steps 1 to 4.3: write, register, build and
test while they run. Only the restart waits for them, and the local run
(step 4.4) and every start wait for the restart.

1. Check for a running console (run-console skill, step 1).
2. None: start one (run-console steps 2 to 4).
3. One runs: it must restart, and only when no workflow is running:

   ```sh
   temporal workflow list --address 127.0.0.1:7233 --query 'ExecutionStatus="Running"'
   ```

   - **Nothing listed:** stop the console (run-console step 5), then
     start it again (steps 2 to 4).
   - **Workflows listed:** do not stop it, whoever started them: a
     restart cuts off the activities in progress, and a bench or probe
     wait cut off mid-run can fail the run. Do not start new workflows on
     it either. Tell the requester which workflows are running and that
     the restart waits for them, then check again every 5 minutes until
     the list is empty.

   Run the check again right before stopping: another agent may have
   started a workflow in between.

After every later change to the workflow, restart the console the same
way. Do not change a workflow's code while a run of it is in progress:
Temporal replays the history against the new code and fails the run.

## 6. Start and report

To run it, follow the start-workflow skill from its step 2 (checks), with
these differences:

- Write the input JSON from the config struct for the run asked for:
  the field names exactly as in Go, durations in nanoseconds, the size
  from start-workflow's "The workflows".
- Start it with `--type <Name>Workflow` and the workflow ID
  `<name>-<uuid>-<cloud>-<service>`.
- Results: read them from the tables of the steps' save activities
  (`pgbench_results`, `tpcc_results`, `peak_throughput_results`,
  `downtime_results`) with the run ID. The summary dashboards do not show
  custom runs.

Report as start-workflow step 9, and add the workflow's file, its steps,
and the results of the step 4 checks. When the request asked only to
create the workflow, report those, the local run's workflow ID and its
input, a table of the config fields (name, type, meaning, which services
accept it), and the command that starts it:

```sh
temporal workflow start --address 127.0.0.1:7233 --task-queue dbtest-tq \
  --type <Name>Workflow --workflow-id "<name>-$(uuidgen | tr A-Z a-z)-<cloud>-<service>" \
  --input-file <input.json>
```
