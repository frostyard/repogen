# End-to-end tests

Repogen's e2e suite is the integration suite in
[`test/integration_test.go`](../integration_test.go): it builds real
packages for every supported type (`test/build-test-packages.sh`, fixtures
in [`test/fixtures/`](../fixtures/)), runs the `repogen` binary end-to-end,
and asserts on the published repository output (metadata, checksums,
signatures) under `test/integration-output/`.

Run it with:

```bash
make test-integration          # builds test packages, then runs the suite
make test-integration-quick    # no package rebuild: uses the packages committed in test/fixtures/
```

`make test-integration-quick` requires a usable Docker CLI and daemon. It
checks both before the suite and exits non-zero with a clear message when the
CLI is missing or the daemon cannot answer `docker version`; it does not turn
that case into a skip. The Docker command has a 10s deadline and output
cleanup can take up to 2s after process exit or deadline. A wrapper that
exits successfully while descendants hold stdout/stderr open yields the
distinct held-output diagnostic; a nonzero exit still reports the process
error. Plain `go test ./test` still skips the suite when Docker
is unavailable, and `go test -short` skips it before probing Docker.

This directory exists as the discoverable e2e entry point
([ADR-0012](../../docs/adr/0012-acmm-conformance-via-canonical-aliases.md));
the suite itself lives one level up so `go test ./test` keeps working
unchanged.
