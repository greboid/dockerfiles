# alpine-release

`release.yaml` names the Alpine release the `packages` registry is seeded for.

1. When Alpine ships a new release, depbot opens a PR bumping `release.yaml`.
   Its CI plans the seed with `depbot alpine-bootstrap-plan` (instance
   packages that pipelines need, and what those recipes pin), then migrates,
   builds and tests it against the new release without publishing.
2. Merging publishes them to `api/packages/packages/alpine/vX.Y/main`.
3. depbot then opens release migration PRs (`deps(melange|apko): bump alpine
   release X.Y → X.Z`) in every package and container repo once all of a
   file's pins resolve in the new release, so repos migrate in dependency
   order as their packages are published.
