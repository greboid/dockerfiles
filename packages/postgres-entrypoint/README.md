# postgres-entrypoint

Entrypoint of the `postgres-18` and `postgres-19` images. On first start it
creates the cluster and database, then it replaces itself with the command
(`postgres` by default, also when only options are given).

| Variable | Use |
| --- | --- |
| `PGDATA` | Data directory (required) |
| `POSTGRES_PASSWORD` | Superuser password; required on first start unless the method is `trust` |
| `POSTGRES_USER` | Superuser name; `postgres` by default |
| `POSTGRES_DB` | Database to create; the superuser name by default |
| `POSTGRES_HOST_AUTH_METHOD` | `pg_hba.conf` method for remote hosts; `password_encryption` by default |
| `POSTGRES_INITDB_ARGS` | Extra `initdb` arguments, with shell-like quoting but no expansion |
| `POSTGRES_INITDB_WALDIR` | Separate WAL directory |

Files in `/run/secrets` are loaded into the environment by `secret-env`.

It does not run as root, and needs a `/bin/sh` because `initdb` and `pg_ctl`
use one. Stop requests during the first start take effect once the cluster is
complete.
