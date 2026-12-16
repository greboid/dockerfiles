# apk-publish

Publishes apk files to a Forgejo Alpine registry, links the packages to this repository, and checks them by downloading them again.

With `keep`, older versions of each published package are then deleted from the target repository, leaving the published version and the newest others up to `keep` in all; versions are ordered as apk orders them. Only files in that repository are deleted, so the same version in another repository stays.

A version that already exists is replaced. The old file is only deleted once the registry has answered that it exists, so an upload that fails outright leaves it in place.

## Inputs

| Input        | Default               | Description                                                                 |
| ------------ | --------------------- | --------------------------------------------------------------------------- |
| `files`      | `dist/*/*.apk`        | Paths or globs; the architecture is the name of the directory a file is in  |
| `repository` | read from the recipe  | Registry URL, `<server>/api/packages/<owner>/alpine/<branch>/<repository>`  |
| `recipe`     | `melange.yaml`        | Recipe listing exactly one `vX.Y/main` registry of this repository's owner  |
| `publish`    | `true`                | `false` only resolves the registry URL                                      |
| `link`       | `true`                | Link the packages to this repository                                        |
| `keep`       |                       | Versions of each published package to keep, the published one included; empty or `0` keeps all |
| `token`      | `GITHUB_TOKEN`        | Access token                                                                |
| `audience`   |                       | Forgejo Authorized Integration audience to use instead of a token (needs `enable-openid-connect: true`) |
| `debug`      | `false`               | Enable debug logging                                                        |

## Outputs

| Output       | Description      |
| ------------ | ---------------- |
| `repository` | The registry URL |

## Example

```yaml
- uses: https://git.mouse-lake.ts.net/actions/toolkit/apk-publish@master
  with:
    audience: u:1:00000000-0000-0000-0000-000000000000
```

A dev channel that keeps the current build and the one before it:

```yaml
- uses: https://git.mouse-lake.ts.net/actions/toolkit/apk-publish@master
  with:
    repository: https://git.mouse-lake.ts.net/api/packages/packages/alpine/v3.25/dev
    keep: '2'
    audience: u:1:00000000-0000-0000-0000-000000000000
```
