# actions-release

Image for the [`release`](https://git.mouse-lake.ts.net/actions/toolkit/src/branch/master/release)
Forgejo action, running `/usr/bin/action-release` from the `action-release` package
(built from `packages/actions`).

Built with apko from the `packages` Alpine repository and published to
`git.mouse-lake.ts.net/containers/actions-release`.

Images are tagged `<action-release version>-alpine3.24` (e.g. `0.1.0-alpine3.24`),
taken from the `action-release` pin in `apko.yaml`, plus `latest`.
