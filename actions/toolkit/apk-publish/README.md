# apk-publish

Publishes apk files to a Forgejo Alpine registry, links the packages to this repository, and checks them by downloading them again.

A version that already exists is replaced. The old file is only deleted once the registry has answered that it exists, so an upload that fails outright leaves it in place.

## Inputs

| Input        | Default               | Description                                                                 |
| ------------ | --------------------- | --------------------------------------------------------------------------- |
| `files`      | `dist/*/*.apk`        | Paths or globs; the architecture is the name of the directory a file is in  |
| `repository` | read from the recipe  | Registry URL, `<server>/api/packages/<owner>/alpine/<branch>/<repository>`  |
| `recipe`     | `melange.yaml`        | Recipe listing exactly one `vX.Y/main` registry of this repository's owner  |
| `publish`    | `true`                | `false` only resolves the registry URL                                      |
| `link`       | `true`                | Link the packages to this repository                                        |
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
