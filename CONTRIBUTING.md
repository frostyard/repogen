# Contributing to repogen

repogen is a command-line tool that turns a directory of packages into a package
repository, signed if you give it a key, that any web server can host. It started as a fork of
`ralt/repogen`: open pull requests and report problems at
[frostyard/repogen](https://github.com/frostyard/repogen), not upstream.

## Build and test

You need Git, Make, GnuPG (`gpg`), curl and [mise](https://mise.jdx.dev/),
[activated in your shell](https://mise.jdx.dev/getting-started.html). From your
clone:

```sh
mise install   # Go, Node.js and the other tools, at this project's versions
make check     # everyday check: format, lint, docs checks and unit tests
```

`make build` builds the program and `make test-unit` runs just the tests.

CI runs `make ci`, which does not format but adds a vulnerability scan, race
detector tests, release builds, and tests that install from generated
repositories inside Docker containers. Run it before you push. It needs Docker
and a C compiler; if you do not have them, say in your pull request that it did
not run, and CI will run it.

## Propose a change

Open a pull request and tell us:

- what changed and why;
- how you tested it;
- anything you are unsure about.

Start the title with the kind of change and the part it touches, for example
`fix(scanner): ...` or `docs(readme): ...`. Maintainers take care of review
levels, labels and internal records.

[How we work at Frostyard](https://github.com/frostyard/core/blob/main/CONTRIBUTING.md)
explains who decides, what review a change needs, and what to expect.

## Security problems

Do not open a public issue. Report them privately to this repository, not to
upstream, as described in [SECURITY.md](SECURITY.md).
