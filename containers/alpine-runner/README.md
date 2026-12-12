# alpine-runner

Forgejo Actions runner image for the `alpine` label, with buildah, git, curl, gnupg, apko and melange.

The `packages` index key is installed in `/etc/apk/keys` and its path is
exported as `ORG_KEY`, for `apko -k "$ORG_KEY"` and
`melange --keyring-append "$ORG_KEY"`.

Built with apko from the `packages` Alpine repository and published to
`git.mouse-lake.ts.net/containers/alpine-runner`.
