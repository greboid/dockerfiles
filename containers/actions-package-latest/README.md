# actions-package-latest

Image for the [`package-latest`](https://git.mouse-lake.ts.net/actions/toolkit/src/branch/master/package-latest)
Forgejo action, running `/usr/bin/action-package-latest` from the `action-package-latest` package
(built from `packages/actions`).

Built with apko from the `packages` Alpine repository and published to
`git.mouse-lake.ts.net/containers/actions-package-latest`.

Images are tagged `<action-package-latest version>-alpine3.24` (e.g. `0.1.0-alpine3.24`),
taken from the `action-package-latest` pin in `apko.yaml`, plus `latest`.
