# vector-bin

Alpine's [Vector](https://vector.dev/) binary, repackaged unchanged. Alpine's
own package has an install script that creates a user, so it depends on
`/bin/sh`; without it the `vector` image needs no shell.

The version follows Alpine's `vector` package.
