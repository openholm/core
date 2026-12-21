# Contributing

Issues and pull requests are welcome. For a larger change, open an issue first, so we can agree on the shape before
you write it.

## Build and test

The toolchain runs in Docker: the host needs only Docker, git and make.

```sh
make test         # go vet and the Go tests (and, in the core, the admin's tests)
make test-pg      # the Go tests on PostgreSQL, where the repository has them
```

`make test ARGS="-run TestX ./pkg/"` narrows a run. To work on several Openholm repositories at once, put them side
by side with a `go.work` in their parent folder and a `../local.mk` there that sets `GO_MOUNTS`, `GO_DIR` and
`GO_WORK` for the Docker runs (see the top of the `Makefile`).

## Sign your commits (DCO)

Every commit carries a `Signed-off-by` line: with it you certify the
[Developer Certificate of Origin](https://developercertificate.org/): you wrote the change or have the right to
submit it under this repository's licence (MIT).

```sh
git commit -s -m "Short summary of the change"
```

## Style

- Go: `gofmt`, doc comments on exported names, comments that say why. Lines up to 120 characters.
- A change of behaviour comes with a test that fails without it.
- Docs, comments and interface texts are in English.
