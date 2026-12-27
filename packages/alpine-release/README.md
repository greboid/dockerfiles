# alpine-release

`release.yaml` names the Alpine release the `packages` registry is seeded for.

1. When Alpine ships a new release, depbot opens a PR bumping `release.yaml`.
   Its CI plans the seed with `depbot alpine-bootstrap-prepare` (instance
   packages that pipelines need, and what those recipes pin), then migrates,
   builds and tests it against the new release without publishing.
2. Merging publishes them to `api/packages/packages/alpine/vX.Y/main`.
3. depbot then opens release migration PRs (`deps(melange|apko): bump alpine
   release X.Y → X.Z`) in every package and container repo once all of a
   file's pins resolve in the new release, so repos migrate in dependency
   order as their packages are published.

## Starting from an empty instance

See [private/restore](https://git.mouse-lake.ts.net/private/restore), also at
https://github.com/greboid/restore. Its last steps run `bootstrap.yml` here, which
builds every recipe the registry lacks.

## Checking it

`check.yml` runs `depbot alpine-bootstrap-verify` daily and on pull requests. It
plans both architectures as if the registry were empty, and fails if something the
stacks need does not list the architecture, or if recipes need each other. It
builds nothing. It also fails if an image of the `git`, `armrunner` or `backups`
stack has no public GHCR mirror, or if that of a `containers` image is not the one
in the registry. A new image needs `mirror: ghcr.io/greboid/dockerfiles` in its
build workflow, and its package made public on GitHub after the first build.

It does not run `bootstrap.sh` of `private/restore`, which reads the same stacks and
extra packages from its own defaults.
