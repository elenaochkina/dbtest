---
name: create-workload
description: Create a custom pgbench workload for dbtest that matches a customer's application - either explore their application's code repository (schema, seed data, queries) or interview them about their needs, write a workload folder (workload.json, schema.sql, load.sql, reset.sql, transaction scripts) under benchmark/pgbench/workloads/local/, and check it on a local Postgres. Use when someone wants to benchmark databases for their own application, workload or queries, or to add a custom or client workload.
---

# Create a custom pgbench workload

dbtest compares managed Postgres services by running a pgbench workload
against each one at increasing client counts and measuring throughput and
latency. The
built-in `tpcb-like` workload is a bank transfer, which says little about a
customer's application. A custom workload tests what the customer needs:
their kind of data, at their size, under their mix of operations. Then the
comparison answers their question: which service, and what size, runs *my*
application best.

You write the workload as a folder of SQL files. For each test, dbtest's
Temporal worker provisions a new, empty database (Cloud SQL, AlloyDB, RDS,
Aurora, ...), then:

1. `bench init` runs `schema.sql` and `load.sql` to build and fill the tables;
2. for each client count, `bench run` runs `reset.sql` to return the tables
   to their loaded state, then pgbench runs the transaction scripts for a
   fixed time. This is one **run**;
3. the worker deletes the database.

The **customer** is the person whose application you model. You may be
talking to them, or to someone running dbtest for them; ask whoever you are
talking to.

Your job: learn what the customer's application does, turn it into tables,
synthetic data and transactions, and check that they run.

**Needs:** a shell with `git` and network access to read the code, and
Docker with the Postgres 18 client tools for step 5. Without them, tell the
customer at the start what you can't do.

There are two ways to learn it. If the request already names a repository
(a local path or a URL) or says which way, take that way without asking.
Otherwise offer both and let the customer choose:

- **A. Explore their repository.** They have an application and let you read
  its code. You find the schema, read the seed data to learn sizes and value
  shapes, and read the data-access code to find the queries the product
  really runs. Most accurate: tables and queries come from the code, not
  from memory.
- **B. Interview.** They have no code yet, or prefer not to share it. You
  ask about their application and build the model from the answers.

They can also combine them: explore the repository, and ask about what code
can't tell you, such as how often each operation runs.

**Stop and wait for the customer's answer** at each of these points; never
fill in an answer yourself:

- the questions of step 1, for an interview (2B) only;
- the design plan (step 3), which for a repository also lists the
  operations you found and anything the code couldn't tell you. Give every
  open point a proposed answer, so the customer can reply "yes"; ask an
  open question only when no answer is reasonable;
- building or pushing an image, and starting any run (step 5).

Names in this skill's examples (`school_enrollment`, the shop's `browse.sql`)
are examples only, not existing workloads.

## Rules

- **No customer data in the workload.** Every row comes from
  `generate_series` and `random()`. Never copy values, names, emails or IDs
  from their systems, not even as examples in comments.
- **Their repository is read-only.** Read only the paths the customer
  allows. Don't edit, build, install dependencies, run migrations or tests,
  or run any of its code. Don't connect to databases or services named in
  its config. Clone or download code into a new temporary folder, never into
  their working copy or dbtest. Everything you write goes into dbtest's
  `benchmark/pgbench/workloads/local/`.
- **Model only code you have read.** Read the files themselves. If you can't
  clone or download them, stop and tell the customer; never model from
  search results, summaries or memory.
- **Skip secrets.** Don't open `.env` files, credential files or key stores;
  if you see a password, key or DSN, don't repeat it anywhere.
- **No credentials in files.** Don't write a DSN, password or host into the
  folder or the conversation summary.
- **The folder stays local.** Write it under `benchmark/pgbench/workloads/local/`,
  which git ignores. Don't `git add -f` it, commit it, or open a pull request
  with it. It is built into the bench image the customer pushes to their own
  registry.

## 1. Ask the customer which way

If the request gives a repository, go straight to 2A and ask nothing
yet: read the code first, and put what it can't answer into the plan of
step 3 as a proposal the customer can change. Otherwise explain the two
ways (A. explore their repository, B. interview) and ask which they prefer.
For A, ask for the repository's local path or URL and which parts you may
read. For B, ask:

- **which part of the application** matters most for this test (checkout,
  enrollment, reporting, an API's hot path);
- **the data size to test at:** their current size, or a planned one;
- **what a good result is:** a target throughput, or a latency limit such as
  "p95 under 50 ms".

## 2A. Explore their repository

Work in this order, and note the file each finding comes from.

First see what kind of repository it is:

- **an application:** follow the steps below on its code;
- **a benchmark or load generator** with several separate benchmarks: each
  benchmark that sends SQL to Postgres becomes its own workload. Model all
  of them unless the request names some, and don't mix them into one
  workload with weights;
- **code whose queries a library sends** (a workflow engine, a job queue;
  not an ORM, whose calls you translate in step 3): steps 1 to 4 read the
  library's code, at the version from step 0. Its migrations hold the schema
  and its database module holds the queries. Find the library's repository
  in its package page (PyPI, npm) or its own `pyproject.toml` or
  `package.json`.

**0. Pin the version.** Model the version the customer runs, not the latest
code: schemas and queries change between releases. Ask the customer, or
read it from their lock file (`uv.lock`, `poetry.lock`, `package-lock.json`,
`go.sum`, `Gemfile.lock`, `pom.xml`). For a library or framework the
application depends on (an ORM, a workflow engine, a job queue), pin that
dependency's version too, since its code sends the queries.

Read the code at exactly that version:

- the release tag: `git clone --depth 1 --branch <tag> <repo>`;
- if there is no tag (pre-releases often have none), the published package:
  download it from the registry (PyPI, npm, Maven Central) and unpack it.
  A lock file often gives the package's URL and hash: download that URL and
  check the hash. Never install it or run it;
- if you can't clone or download, read single files through their raw URLs
  (`https://raw.githubusercontent.com/<owner>/<repo>/<tag or commit>/<path>`).
  If the exact version has no tag or commit you can reach, use the nearest
  earlier one and say which in the plan. If you can't read the lock file,
  use the version of the code you have and say so.

Write the version into `workload.json`'s `description`, so every result
shows what was modelled.

**1. Find the schema.** Search for whichever the project uses:

| Stack | Where the schema is |
|---|---|
| Plain SQL, Flyway, golang-migrate, sqlx | `migrations/`, `db/migrate/`, `schema.sql`, `*.up.sql` |
| Rails | `db/schema.rb` or `db/structure.sql` |
| Django | `*/models.py`, `*/migrations/` |
| SQLAlchemy / Alembic | model classes, `alembic/versions/` |
| Prisma | `prisma/schema.prisma` |
| TypeORM, Sequelize, Drizzle | entity or model files, `migrations/` |
| Hibernate / JPA | `@Entity` classes, Liquibase or Flyway files |
| sqlc, jOOQ, Ecto | `schema.sql`, `query.sql`, `priv/repo/migrations/` |

Read the final state: the schema file if there is one, otherwise all
migrations in order. Write down each table's columns and types, primary
keys, foreign keys, unique constraints, indexes and triggers. Skip
migrations that only apply under an option the application doesn't use, and
note which. Translate ORM types to
Postgres types (`string` → `varchar` or `text`, `decimal` → `numeric`,
`json` → `jsonb`).

**2. Read the seed data** to learn how the data is shaped: `db/seeds.rb`,
`seed.ts`, `fixtures/`, `factories/`, `testdata/`, `*.sql` seed files. Take
the *properties*, never the values:

- how many rows each table gets, and the ratios between them ("each class
  gets 20 to 30 enrollments");
- value ranges and sets: statuses, enum values, price ranges, dates;
- how often optional columns are empty;
- typical text lengths, and the size of JSON or blob columns.

Seeds are usually small. Ask the customer for production row counts, or
scale the ratios up to the size they want to test.

**3. Find the queries.** List every query the application sends. Look for:

- SQL files: `*.sql` outside the migrations, such as sqlc's `query.sql`,
  MyBatis mappers, named queries;
- SQL in code: strings containing `SELECT`, `INSERT`, `UPDATE`, `DELETE`,
  `WITH`, `ON CONFLICT`, passed to `query`, `execute`, `exec`, `raw`, `sql`;
- ORM and query-builder calls, which you translate to the SQL they produce:
  `where`, `find_by`, `includes`, `joins` (Rails); `objects.filter`,
  `select_related` (Django); `session.query`, `select(...)` (SQLAlchemy);
  `findMany`, `findUnique`, `include` (Prisma); `createQueryBuilder`,
  `@Query`, Spring Data method names like `findByEmail` (JPA);
- views, functions and stored procedures defined in the migrations, and the
  code that calls them.

For each query, note the file and function, the tables it touches, the
columns it filters and sorts on, whether it reads or writes, and how many
rows it returns. Check that an index from step 1 covers each filter; a
query without one is slow on the real data and should stay that way in
the workload.

**4. Group the queries into operations.** Follow the code from each entry
point (a request handler, a background job, a consumer) to the queries it
calls. An operation runs until its work is done: a started job or workflow
includes the writes that record its result. For each main operation, list:

- its statements in order, one per database call. ORM code often makes
  several round trips for one request (load the object, then each
  association); reproduce that, since round trips cost time;
- where each transaction starts and ends (`transaction do`,
  `@Transactional`, `BEGIN`, SQLAlchemy's `engine.begin()`), even around a
  single statement, and which statements autocommit;
- which rows each picks: by primary key, by a foreign key, a range, a search.

Work the statements out by reading the code; don't run the application to
capture them. The list of operations and their queries goes into the plan
of step 3.

**5. How often each runs.** Judge it from the repository: a benchmark's
own mix, how the code calls each operation (every request, once per job, on
a schedule), rate limits and batch sizes in its config, and what the README
and docs say about traffic. Propose the weights in the plan of step 3 with
your reasons; the customer can correct them.

## 2B. Interview

Ask in plain language, and keep asking until you can answer each point:

1. **What the application does**, in a few sentences.
2. **The main things it stores** and roughly how many of each at the test
   size: "2 million students, 10,000 classes, about 5 enrollments per
   student".
3. **The main operations**, what each reads and writes, and how often each
   happens relative to the others: "students view their schedule 50 times
   for every enrollment".
4. **Hot spots:** do a few rows get most of the traffic (popular classes,
   today's orders, the first day of registration)?
5. **Anything heavy:** long reports, searches over text, large batch jobs.
   Leave them out of the workload unless the customer wants them tested.

Repeat the model back in a short table (things, counts, operations, how
often) and correct it until the customer agrees.

## 3. Design the workload

- **Tables from 2A:** keep the tables the chosen operations touch, with
  their real column types, keys, indexes and triggers; drop columns nothing
  reads or writes, except wide ones that make up much of the row size.
  Shape the generated rows by the seed properties.
- **Tables from 2B:** one table per thing the application stores, with
  realistic types, primary keys, foreign keys and the indexes the operations
  need.
- **Variables:** one integer variable per independent row count
  (`students`, `classes`). Derive dependent counts in `load.sql` (for
  example, 5 enrollments per student). Defaults are the size the customer
  wants to test. Every value must be at least 1.
- **Transactions:** 1 to 6 scripts, one per main operation. Weights are
  integers proportional to how often each runs: 50 views to 1 enrollment is
  weights 50 and 1. From 2A, set them by your judgement of the repository
  (2A step 5) and give the reason for each in the plan; from 2B, take them
  from the customer's answers. From 2A, each
  script runs an operation's statements in the same order and transactions
  as the code.
- **Loops and polling:** pgbench can't loop or wait. Model one pass of a
  loop or poll per script. A poll that may find nothing must still succeed
  when it does.
- **Hot rows:** where a few rows get most of the traffic, pick their IDs
  with `random_zipfian(1, :classes, 1.1)` or
  `random_exponential(1, :classes, 5)` instead of `random()`.

Write the plan out for the customer (the workload's name, tables with
their columns and indexes listed by name, variables with defaults, scripts
with weights, and which operation of theirs each script stands for). For a
repository, add the version you read and propose what the code couldn't
tell you: the data size, and the target (the highest throughput, unless the
code or request says otherwise). Get their agreement before writing files.

## 4. Write the folder

```
benchmark/pgbench/workloads/local/<name>/
  workload.json
  schema.sql
  load.sql
  reset.sql
  <one .sql file per transaction>
```

Name the workload yourself, from the application, repository or benchmark:
lowercase words joined with `_`, such as `school_enrollment`. Name the
transaction files the same way (`place_order.sql`). Give the name in the
plan; don't ask for one.

Put nothing else in the folder: every file changes the workload's hash.
File names must not start with `.` or `_`; the image leaves those out.

### workload.json

```json
{
  "description": "Order checkout and catalog browsing of the shop",
  "scripts": [
    {"file": "browse.sql", "weight": 8},
    {"file": "checkout.sql", "weight": 2}
  ],
  "variables": {"customers": 1000000, "products": 50000},
  "protocol": "prepared"
}
```

- Only these four fields; any other field is an error. `scripts` needs at
  least one entry.
- `weight` is an integer of at least 1.
- `protocol` is `prepared` (default), `extended` or `simple`. Use
  `prepared` unless the application doesn't use prepared statements.
  Drivers that prepare a statement after a few runs (psycopg 3) count as
  prepared.

### schema.sql and load.sql

dbtest runs them once, together, in one transaction:
`psql -X -q -v ON_ERROR_STOP=1 -1 -v customers=1000000 ... -f schema.sql -f load.sql`,
then `VACUUM ANALYZE`. Because of `-1`, no file may use a statement that
can't run in a transaction block, such as `VACUUM` or
`CREATE INDEX CONCURRENTLY`.

- They run on a new, empty database of a managed service, as its admin user,
  which is **not a superuser**. So:
  - no `CREATE ROLE`, `GRANT`, `ALTER ... OWNER TO`, tablespaces,
    `ALTER SYSTEM`, `CREATE DATABASE` or `\c`: remove them from a schema dump;
  - no `COPY ... FROM` a file and no `\copy`: generate the rows in SQL;
  - extensions only if every service under test supports them, with
    `CREATE EXTENSION IF NOT EXISTS` (for example `pg_trgm`, `pgcrypto`).
    `gen_random_uuid()` is built in and needs none;
  - everything in the `public` schema, or `CREATE SCHEMA` your own;
  - syntax every Postgres version under test accepts.
- `schema.sql` starts with `DROP TABLE IF EXISTS ...` (or
  `DROP SCHEMA IF EXISTS <name> CASCADE` for your own schema) and creates
  the tables.
- `load.sql` fills them with `INSERT ... SELECT ... FROM generate_series(1, :customers)`,
  then creates the primary keys, indexes and foreign keys: after the inserts
  is much faster. `tpcb_wide` does this.
- If the application creates all its own rows (a job queue, an event log, a
  workflow engine) and starts empty, create the keys and indexes in
  `schema.sql`. `load.sql` then inserts only fixed rows the application
  needs before any traffic (configuration, a registered queue), or, if there
  are none, a comment and `SELECT 1;`. `variables` is then `{}`.
- Variables appear as `:customers`. psql does not replace them inside quoted
  strings, `$$` bodies or `DO` blocks, so keep them in plain SQL. Only
  `workload.json`'s variables exist; for a derived count write its
  expression, such as `:students * 5`.
- In loaded tables, IDs must be dense, 1 to the row count, so transaction
  scripts can pick any ID with `random(1, :customers)` and find a row.
- Use identity columns (`GENERATED BY DEFAULT AS IDENTITY`) for tables the
  transactions insert into, and after the load move each sequence past the
  loaded rows: `SELECT setval(pg_get_serial_sequence('orders', 'id'), :orders);`

### reset.sql

Runs before every run, in one transaction, followed by `VACUUM ANALYZE` and
`CHECKPOINT` (skipped when the user may not checkpoint). It returns the data
to its state right after the load, so every run starts from the same point.

- Delete rows the transactions inserted: `DELETE FROM orders WHERE id > :orders;`
  or `TRUNCATE` for tables that start empty. A workload with no starting
  data truncates every table it writes, so each run starts empty.
- Reset the sequences with the same `setval` as in `load.sql`.
- Columns the transactions update (stock, balances) can stay changed if the
  values don't change the queries' cost; otherwise set them back.
- Keep it fast: no full reload.

### Transaction scripts

pgbench script syntax: `\set` lines choose values, then the SQL runs with
them. Variables from `workload.json` are available as `:name`. Write every
variable as `:name`: pgbench has no `:'name'` or `:"name"` (those are
psql). With `prepared`, a variable is sent as a parameter, so text needs no
quotes.

```sql
\set customer random(1, :customers)
\set product random_zipfian(1, :products, 1.1)
\set quantity random(1, 3)
BEGIN;
SELECT price FROM products WHERE id = :product;
INSERT INTO orders (customer_id, created_at) VALUES (:customer, now());
UPDATE products SET stock = stock - :quantity WHERE id = :product;
END;
```

- One business operation per file. It acts on rows that the load or an
  earlier operation created; don't insert a row only to have something to
  act on.
- **Keep the application's transaction boundaries.** Write `BEGIN; ... END;`
  exactly where the code opens a transaction, even around one statement:
  one block per transaction in the code, never two of the code's
  transactions in one block. Where it autocommits, write the statements
  without `BEGIN`. Each commit waits for its own WAL flush, so merging
  transactions would make the database look faster than it is for this
  application.
- **Pass generated values with `\gset`.** When a later statement needs a
  value the database generated (an ID, a timestamp), end the first
  statement with `RETURNING ... \gset` instead of `;`. Each returned
  column becomes a pgbench variable:

  ```sql
  INSERT INTO jobs (status) VALUES ('PENDING') RETURNING id AS job_id \gset
  UPDATE jobs SET status = 'DONE' WHERE id = :job_id;
  ```

  The query must return exactly one row; don't use `\gset` on a query that
  can return none.
- pgbench can't generate UUIDs; where the application generates them in the
  client, use `gen_random_uuid()` in the SQL.
- Take each written value from the code at the pinned version. A value that
  depends on the runtime (a default from an environment variable or config,
  the format of serialized data) comes from the runtime and config the
  repository pins, such as its Python version, not from yours.
- Every statement must succeed every time. Apart from serialization
  failures and deadlocks, which pgbench counts as failed transactions, an
  error aborts the client, and an aborted client fails the whole run. Avoid
  unique-key collisions (let identity columns pick IDs) and update rows in
  the same order in every script to avoid deadlocks.
- With `prepared`, variables can stand for values only, not table or column
  names.

`benchmark/pgbench/workloads/tpcb_wide/` is a complete working example.

## 5. Check it on a local Postgres

This runs the worker's steps (load, then reset before pgbench) on a
throwaway local database. It connects as a user that is not a superuser,
like a managed service's admin user, so statements a managed service would
refuse fail here too. Run the commands from the dbtest repository's root.

Needs Docker and the Postgres client tools (`psql`, `pgbench`, `pg_isready`,
version 18). If they are missing, don't install them without asking: skip
this step and say so in the report. Use small variable values so it loads
in seconds. Pass every
variable to psql with `-v name=value` and to pgbench with `-D name=value`,
written out in each command (zsh does not split a `$VARS` string into
separate flags).

```sh
docker run -d --name workload-check -e POSTGRES_PASSWORD=check -p 55432:5432 postgres:18
until pg_isready -q -h localhost -p 55432; do sleep 1; done
sleep 2
psql -X -q -d postgres://postgres:check@localhost:55432/postgres \
  -c "CREATE ROLE workload LOGIN PASSWORD 'check'" -c "CREATE DATABASE workload OWNER workload"
export DSN=postgres://workload:check@localhost:55432/workload
W=benchmark/pgbench/workloads/local/<name>

psql -X -q -v ON_ERROR_STOP=1 -1 -v customers=1000 -v products=100 \
  -f $W/schema.sql -f $W/load.sql -d "$DSN"
psql -X -q -v ON_ERROR_STOP=1 -1 -v customers=1000 -v products=100 -f $W/reset.sql -d "$DSN"
pgbench --no-vacuum -c 4 -T 20 -M prepared \
  -f $W/browse.sql@8 -f $W/checkout.sql@2 \
  -D customers=1000 -D products=100 "$DSN"
psql -X -q -v ON_ERROR_STOP=1 -1 -v customers=1000 -v products=100 -f $W/reset.sql -d "$DSN"
```

If pgbench reports `prepared statement "P_1" does not exist`, the
statement before it failed: look at the first error above it, such as a
missing table or column, or a syntax error.

If you can't run this check, read every script against each rule of
"Transaction scripts" and list in the report the rules you checked.

It passes when:

- every command exits 0;
- pgbench reports `number of failed transactions: 0` and no aborted clients;
- after the second reset, the row counts of the tables the scripts insert
  into match the counts after the load.

For a workload with no starting data, the data grows during each run:
measure bytes per transaction after the pgbench run
(`pg_total_relation_size` of each table divided by its row count) and
multiply by the throughput the customer expects, or the one the local check
reached, and the run length.

Otherwise, estimate the full size: load with variables 10 times larger, check
`SELECT pg_size_pretty(pg_database_size(current_database()));`, and scale
up to the default values. Tell the customer if it won't fit the database
they plan to test.

Clean up: `docker rm -f workload-check`.

Folders are embedded in the bench image at build time; a changed file
changes the workload's hash, which every result records. With the
customer's go-ahead, build the image (`make bench-image`) and push it to
their cloud's registry (`make gcp-push`, `make aws-push`). Starting runs on
managed databases (`PgbenchWorkflow` with `Workload: "local/<name>"`) is the
customer's decision; don't start one yourself.

## 6. Report to the customer

- The workload name: `local/<name>`, and how it was built (2A, 2B or both).
- Each script, its weight, and which operation of theirs it stands for.
- The variables, their defaults, and the estimated data size.
- What you left out or simplified, and why (rare operations, triggers, reports).
- Their target from step 1, so the results can be read against it.
- The check results: pgbench TPS on the local database and 0 failures.
  Report only checks you ran; if you skipped step 5, say so and give its
  commands.
