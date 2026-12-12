# apko-publish

Builds and publishes an apko image under the containers organisation's tag
scheme. Installed in the `alpine-runner` image.

```
apko-publish [-mirror <registry/path>] [-version-from <package>] [-build] [-n]
```

- Publishes `<host of GITHUB_SERVER_URL>/<GITHUB_REPOSITORY>` with the tags
  `<version>-alpine<release>` and `latest`. `<version>` is the UTC date as
  `YYYY.M.D`; `<release>` comes from the Alpine repository URLs in
  `apko.yaml`.
- `-version-from <package>` takes `<version>` from that package's pin
  instead (`sqlite=3.51.1-r2` gives `3.51.1`).
- `-mirror <registry/path>` also publishes `<registry/path>/<name>` when
  `GH_USERNAME` and `GH_TOKEN` are set.
- `-build` builds `<name>:pr` into `image.tar` without publishing.
- `$ORG_KEY`, when set, is passed to apko as `-k`.

`apko-publish -help` lists every option.
