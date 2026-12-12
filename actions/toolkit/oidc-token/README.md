# oidc-token

Fetches an OIDC ID token for a Forgejo Authorized Integration, for API and package registry calls the other actions don't cover. `docker-login`, `git-commit`, `git-try-push` and `release` take an `audience` input themselves.

The workflow needs `enable-openid-connect: true`. The token is short-lived, so fetch it just before it is used.

## Inputs

| Input      | Default | Description                                       |
| ---------- | ------- | ------------------------------------------------- |
| `audience` |         | Audience of the Authorized Integration (required) |
| `debug`    | `false` | Enable debug logging                              |

## Outputs

| Output  | Description                     |
| ------- | ------------------------------- |
| `token` | The ID token, masked in the log |

## Example

```yaml
- uses: https://git.mouse-lake.ts.net/actions/toolkit/oidc-token@master
  id: auth
  with:
    audience: u:1:00000000-0000-0000-0000-000000000000
- env:
    JWT: ${{ steps.auth.outputs.token }}
  run: |
    curl -fsS -H "Authorization: Bearer $JWT" --upload-file tool \
      "$GITHUB_SERVER_URL/api/packages/myorg/generic/tool/1.0.0/tool"
```
