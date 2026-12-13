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

`bootstrap.yml` needs a runner image, the action images and the packages they
are built from. `bootstrap.sh` builds those on any machine with podman or
docker and publishes them for the release in `release.yaml`:

```sh
USERNAME=... PASSWORD=<token> ./bootstrap.sh
```

Packages already in the registry are skipped, so it can be rerun. If the
instance has a new package key, the script stops and says which key to replace
in `containers/alpine-runner`.

Then run `bootstrap.yml` by hand. It builds every unarchived recipe the
registry lacks, stops before the runner's 3 hour job limit and publishes what
it built. Run it again until nothing is listed as failed or out of time.
