# apko-publish

Builds and publishes an apko image under the containers organisation's tag
scheme. Installed in the `alpine-runner` image.

```
apko-publish [-mirror <registry/path>] [-version-from <package>] [-tag <tag>]...
             [-override <package>=<version>]... [-repository-append <url>]...
             [-build] [-n]
```

- Publishes `<host of GITHUB_SERVER_URL>/<GITHUB_REPOSITORY>` with the tags
  `<version>-alpine<release>` and `latest`. `<version>` is the UTC date as
  `YYYY.M.D`; `<release>` comes from the Alpine repository URLs in
  `apko.yaml`.
- `-version-from <package>` takes `<version>` from that package's pin
  instead (`sqlite=3.51.1-r2` gives `3.51.1`).
- `-mirror <registry/path>` also publishes `<registry/path>/<name>` when
  `GH_USERNAME` and `GH_TOKEN` are set.
- `-tag <tag>` publishes that tag instead of `<version>-alpine<release>` and
  `latest`; repeat it for several. It also applies to the mirror. Not
  allowed with `-build`.
- `-override <package>=<version>` replaces that package's entry in
  `contents.packages`, dropping any `@tag`. The result is written to
  `.apko-publish.yaml` next to the config, which apko builds instead; the
  config itself is unchanged. `-version-from` reads the overridden pin.
- `-repository-append <url>` passes an extra repository to apko (`-r`).

  A dev image from a dev package repository:

  ```
  apko-publish -tag dev -override irc-bot=5.1.2_git7-r0 \
    -repository-append https://git.mouse-lake.ts.net/api/packages/packages/alpine/v3.25/dev
  ```
- `-build` builds `<name>:pr` into `image.tar` without publishing, for the
  machine's own architecture only. Publishing covers every one in `archs`.
- `$ORG_KEY`, when set, is passed to apko as `-k`.

`apko-publish -help` lists every option.
