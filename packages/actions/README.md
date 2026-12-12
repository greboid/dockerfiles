# actions

Go source for the [toolkit](https://git.mouse-lake.ts.net/actions/toolkit)
Forgejo actions. Each action builds into its own subpackage,
`action-<name>`, installing `/usr/bin/action-<name>`; the
`containers/actions-<name>` images run them.

Bump `package.version` in `melange.yaml` to release a change.
