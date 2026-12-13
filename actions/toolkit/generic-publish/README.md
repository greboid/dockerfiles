# generic-publish

Publishes files to this Forgejo instance's generic package registry, and checks them by downloading them again.

## Inputs

| Input         | Default          | Description                                                                  |
| ------------- | ---------------- | ---------------------------------------------------------------------------- |
| `package`     |                  | Package name (required)                                                      |
| `version`     |                  | Package version (required)                                                   |
| `files`       |                  | Files to upload (required), one per line; `name=path` to rename, globs allowed. `{version}` in a name becomes the published version |
| `owner`       | repository owner | User or org that owns the package                                            |
| `on-conflict` | `error`          | What to do when a file already exists, see below                             |
| `token`       | `GITHUB_TOKEN`   | Access token                                                                 |
| `audience`    |                  | Forgejo Authorized Integration audience to use instead of a token (needs `enable-openid-connect: true`) |
| `debug`       | `false`          | Enable debug logging                                                         |

`on-conflict`:

- `error`: fail, unless the published file is identical.
- `replace`: replace that file. Other files in the version are kept.
- `revision`: publish as `<version>-r2`, `-r3` and so on instead. The first file decides the version.

## Outputs

| Output    | Description                             |
| --------- | --------------------------------------- |
| `version` | The version the files were published as |

## Example

```yaml
- uses: https://git.mouse-lake.ts.net/actions/toolkit/generic-publish@master
  with:
    package: tool
    version: 1.2.3
    audience: u:1:00000000-0000-0000-0000-000000000000
    files: |
      tool-{version}=bin/tool
      tool-{version}.sha256=bin/tool.sha256
```
