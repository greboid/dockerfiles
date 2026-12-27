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

## Restoring Forgejo

Needs an x86_64 host with docker or podman, a copy of `servers/stacks` and the
credentials of the restic repository.

1. Pull the images from their GHCR mirrors under the names the stacks use:

   ```sh
   ./restore-images.sh stacks/git stacks/backups
   ```

2. Fetch the latest dump:

   ```sh
   dir=/backups/staging/git-forgejo-1_git_forgejo-dumps__dumps/dumps
   restic restore "latest:$dir" --path "$dir" --target .
   ```

3. Restore it into new volumes for the `git` stack:

   ```sh
   ./restore-forgejo.sh stacks/git forgejo-dump.tar
   ```

   This leaves Forgejo running without outbound access. Check the data before
   going on: once it has access it pushes to its mirrors, and an old dump would
   overwrite newer commits on GitHub.
4. Make sure the old instance is off, run `./restore-forgejo.sh --finish` and
   start the stack.

The dump has no packages, so the registry is empty afterwards. Its signing keys
are kept.

## Starting from an empty instance

`bootstrap.sh` builds what a stack in `servers/stacks` runs, its runner's job image
included, on any machine with podman or docker, and publishes it for the release
in `release.yaml`. depbot reads the images from the stack and plans the packages
from them, so there is no list to maintain. Images from outside the `containers`
organisation are not built.

Forgejo must already be running with its repositories restored, see
[Restoring Forgejo](#restoring-forgejo).

This repository is also in https://github.com/greboid/dockerfiles, under `packages`.

1. On an arm64 machine, publish the aarch64 packages of the `armrunner` stack and
   of its host, `pi-host`. This comes first as the runner images are published for
   both architectures at once:

   ```sh
   USERNAME=... PASSWORD=<token> ./bootstrap.sh
   ```

2. On an x86_64 machine, run the same command. It publishes the x86_64 packages
   and the images of the `git` stack, Forgejo and its runner included.
3. Run `bootstrap.yml` by hand. It builds every unarchived recipe the registry
   lacks, stops before the runner's 3 hour job limit and publishes what it built.
   Run it again until nothing is listed as failed or out of time.

Packages already in the registry are skipped, so the script can be rerun. If the
instance has a new package key, the script stops and says which key to replace
in `containers/alpine-runner`.

To add an arm64 runner to a working instance, do step 1, then run the `build`
workflows of the stack's images. The x86_64 runner assembles both architectures
from the published packages, without emulation.

## Checking it

`check.yml` runs `depbot alpine-bootstrap-verify` daily and on pull requests. It
plans both architectures as if the registry were empty, and fails if something the
stacks need does not list the architecture, or if recipes need each other. It
builds nothing. It also fails if an image of the `git`, `armrunner` or `backups`
stack has no public GHCR mirror, or if that of a `containers` image is not the one
in the registry. A new image needs `mirror: ghcr.io/greboid/dockerfiles` in its
build workflow, and its package made public on GitHub after the first build.

It does not run `bootstrap.sh`, which reads the same stacks and extra packages
from its own defaults.
