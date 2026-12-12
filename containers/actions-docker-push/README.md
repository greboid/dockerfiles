# actions-docker-push

Image for the [`docker-push`](https://git.mouse-lake.ts.net/actions/toolkit/src/branch/master/docker-push)
Forgejo action, running `/usr/bin/action-docker-push` from the `action-docker-push` package
(built from `packages/actions`).

Built with apko from the `packages` Alpine repository and published to
`git.mouse-lake.ts.net/containers/actions-docker-push`.

Images are tagged `<action-docker-push version>-alpine3.24` (e.g. `0.1.0-alpine3.24`),
taken from the `action-docker-push` pin in `apko.yaml`, plus `latest`.
