# common

Reusable workflows for the `containers` organisation's image repositories:
`build.yml` builds and publishes a repo's `apko.yaml` with `apko-publish`;
`pr.yml` builds it without pushing.

```yaml
jobs:
  ci:
    enable-openid-connect: true
    uses: containers/common/.forgejo/workflows/build.yml@master
    with:
      mirror: ghcr.io/greboid/dockerfiles  # optional
      version-from: sqlite                 # optional
    secrets: inherit
```

Also holds the template `.depbot.yaml` for the image repositories.
