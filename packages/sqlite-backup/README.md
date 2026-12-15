# sqlite-backup

Writes a consistent copy of live SQLite databases next to them, using the
`.backup` command of `sqlite3`. It needs no shell, so it can be a bailer
pre-backup helper in the `sqlite` image:

```yaml
- 'com.greboid.bailer.helper-image=git.mouse-lake.ts.net/containers/sqlite:latest'
- 'com.greboid.bailer.helper-pre-cmd=["/usr/bin/sqlite-backup","/data/*.db"]'
```

Each argument is a database or a pattern (`*`, `?`, `[a-z]`), which
`sqlite-backup` expands itself. A pattern may match nothing; a plain path must
exist. Anything that is not a regular file is ignored.

| Option | Use |
| --- | --- |
| `-timeout` | How long to wait for a locked database; `5s` by default |
| `-suffix` | Added to a database's name for its copy; `.bak` by default |

If a database fails the others are still copied, and the exit status is 1.
