# common

Reusable workflows for the `packages` organisation: `build-package.yml` builds,
tests and publishes a repo's `melange.yaml`; `pr.yml` builds and tests it
without publishing.

With `arch_package` set, both also repackage that x86_64 apk for Arch Linux: one
static executable with its systemd units, licences and any config made
live-updatable by `osimage/live`, plus any paths listed in `arch_files`. `publish_arch: true` makes `build-package.yml`
publish it to the owner's `os` Arch repository.

`build-package.yml` also builds and publishes recipes that list `aarch64` on the
`arm64` runner, Arch package included. Recipes that list only `aarch64` skip the
x86_64 build, and `pr.yml` tests them on the `arm64` runner.
