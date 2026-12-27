# common

Reusable workflows for the `packages` organisation: `build-package.yml` builds,
tests and publishes a repo's `melange.yaml`; `pr.yml` builds and tests it
without publishing.

`build-package.yml` also builds and publishes recipes that list `aarch64` on the
`arm64` runner. Recipes that list only `aarch64` skip the
x86_64 build, and `pr.yml` tests them on the `arm64` runner.
