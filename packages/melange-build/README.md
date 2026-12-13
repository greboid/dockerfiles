# melange-build

Builds and tests a melange recipe for the packages organisation's workflows.
Installed in the `alpine-runner` image.

```
melange-build [-metrics-url <url>] [-n]
```

- Builds `melange.yaml` into `dist`, then runs the recipe's tests against the
  result. It exits with melange's status if the build fails, or 10 if the
  tests fail.
- Signs with `APK_SIGNING_KEY`. When that is not set it uses
  `keys/packages.rsa`, generating a throwaway key if the file is missing.
  `APK_SIGNING_KEY` is not passed on to melange.
- Sets `SOURCE_DATE_EPOCH` to the time of the last commit.
- Adds the arguments in `lint.args` next to the recipe, if there is one, to `melange build`.
- Uses `$GOMODCACHE` as melange's cache directory, or `./melange-cache/`.
- `$ORG_KEY`, when set, is passed to melange as an extra keyring file.
- `-config` builds a recipe in another directory; `-git-repo-url` then names
  its repository. `-repository-append` adds package repositories.
- Prints the build's wall time, CPU time and memory use. `-metrics-url` also
  sends them to a VictoriaMetrics server; a failure to send them does not
  fail the build.

`melange-build -help` lists every option.
