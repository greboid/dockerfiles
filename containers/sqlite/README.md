# sqlite

SQLite command line client (https://www.sqlite.org).

It also contains `sqlite-backup`, which copies every database matching a
pattern, for use as a bailer pre-backup helper. There is no shell.

Built with apko from the `packages` Alpine repository and published to
`git.mouse-lake.ts.net/containers/sqlite`.

Images are tagged `<sqlite version>-alpine3.24` (e.g. `3.53.4-alpine3.24`),
taken from the `sqlite` pin in `apko.yaml`, plus `latest`.
