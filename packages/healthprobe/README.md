# healthprobe

Checks that HTTP and TCP endpoints respond, for container health checks in
images without a shell, `curl` or `wget`.

```yaml
healthcheck:
  test: ["CMD", "/usr/bin/healthprobe", "http://127.0.0.1:8080/healthz"]
```

Each argument is a target URL:

| Scheme | Healthy when |
| --- | --- |
| `http://`, `https://` | A `GET` returns a 2xx or 3xx status; redirects are not followed |
| `tcp://` | A connection to the host and port opens |

| Option | Use |
| --- | --- |
| `-timeout` | How long each probe may take; `5s` by default |
| `-insecure` | Do not verify TLS certificates for `https://` targets |

If any target fails the exit status is 1; usage errors exit with 2.
