-- The tables pgbench -i creates, without keys.
DROP TABLE IF EXISTS pgbench_accounts, pgbench_branches, pgbench_history, pgbench_tellers;

CREATE TABLE pgbench_branches (
  bid      int NOT NULL,
  bbalance int,
  filler   char(88)
);

CREATE TABLE pgbench_tellers (
  tid      int NOT NULL,
  bid      int,
  tbalance int,
  filler   char(84)
);

CREATE TABLE pgbench_accounts (
  aid      int NOT NULL,
  bid      int,
  abalance int,
  filler   char(84)
);

CREATE TABLE pgbench_history (
  tid    int,
  bid    int,
  aid    int,
  delta  int,
  mtime  timestamp,
  filler char(22)
);
