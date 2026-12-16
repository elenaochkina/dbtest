# Workflow requests: examples

Requests for the start-workflow skill (`SKILL.md`). Start Claude in this
repository and type a request in plain words; the skill loads by itself.
The agent shows a plan and waits for your yes. Anything you leave out takes
the default. "Defaults" means the default database size: 8 vCPU, 200 GiB
disk, Postgres 18, 64 GiB memory (52 GiB on Cloud SQL, 32 GiB on Neon).

## Clouds and services

| Cloud | Services | HA |
|---|---|---|
| local | docker | no |
| gcp | cloudsql, alloydb | yes |
| aws | rds, aurora, neon | rds, aurora |

## Recovery

Disruptions: `restart` everywhere; `failover` needs HA (rds, aurora,
cloudsql, alloydb); `crash` on docker, aurora and alloydb (on alloydb it
stops the VM). Default: 3 repetitions, 30 s settle.

- Test crash recovery on local docker, 1 repetition.
- Test failover on gcp, cloudsql and alloydb, use defaults config.
- Restart cloudsql on gcp, with and without HA, 5 repetitions.
- Crash alloydb on gcp without HA.
- Failover rds and aurora on aws, use defaults config.
- Restart neon on aws.

## Single benchmark, pgbench

Fixed client counts. Default: tpcb-like at scale 200, clients
8,32,128,256,512, 1 repetition, 30 s warm-up, 10 min per run.

- Run pgbench on local docker, scale 10, clients 4,16, 1 minute runs.
- Run pgbench tpcb_wide on gcp alloydb, clients 32,64,128, use defaults config.
- Run pgbench on aws rds and aurora with HA, 3 repetitions.
- Run custom workload "NAME" on gcp cloudsql, clients 64,128.

A custom workload is a folder `benchmark/pgbench/workloads/local/NAME`,
made with the create-workload skill. It runs only where the bench image
was built with that folder.

## Single benchmark, hammerdb

TPROC-C at one virtual-user count. Default: 32 warehouses, 16 virtual
users, 3 repetitions, 2 min warm-up, 5 min per run.

- Run hammerdb on local docker, 4 warehouses, 4 virtual users, 1 repetition.
- Run hammerdb on gcp cloudsql and alloydb with HA, use defaults config.
- Run hammerdb on aws aurora, 64 warehouses, 32 virtual users.

## Max throughput benchmark

Finds the client count with the most throughput. Tool pgbench (tpcb-like
only, sized by scale) or hammerdb (sized by warehouses). Default: pgbench
scale 200, clients 1 to 512, up to 16 trials, 10 min per trial, about 3
hours. At least 3 trials.

- Find max throughput on local docker, scale 10, up to 32 clients, 3 trials, 1 minute runs.
- Find max throughput on gcp cloudsql, use defaults config.
- Find max throughput with hammerdb on gcp alloydb, 64 warehouses, 8 trials.
- Compare max throughput of rds and aurora on aws, same settings.

## Requests that cannot run as asked

The agent says so in its plan and offers the closest run.

- Neon on gcp: neon runs only on aws.
- Failover without HA: failover needs a standby, so the agent turns HA on.
- Crash on cloudsql or rds: they offer only restart and failover.
- Max throughput with pgbench tpcb_wide: max throughput runs only tpcb-like.
