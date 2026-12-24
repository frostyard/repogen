# 0020 — Give contributors their own guide

- **Status:** Accepted
- **Date:** 2026-12-24
- **Amends in part:** [ADR-0012](0012-acmm-conformance-via-canonical-aliases.md)

## Context

ADR-0012 makes `CONTRIBUTING.md` a symlink to `AGENTS.md`. A person who wants
to contribute lands in instructions written for AI tools.
[core ADR-0097](https://github.com/frostyard/core/blob/main/docs/adr/0097-give-contributors-their-own-guide.md)
lets a repository give contributors a guide of their own.

## Decision

[`CONTRIBUTING.md`](../../CONTRIBUTING.md) is a regular file written for
contributors. It is no longer an alias. In ADR-0012, the `CONTRIBUTING.md` row
and the stub contingency for that criterion no longer apply. The rest of
ADR-0012 stands.

## Consequences

- The guide is maintained separately from `AGENTS.md` and must be kept current.
- On a clean checkout, `internal/baseline` fails unless `CONTRIBUTING.md` is a
  regular file.
- A skill that still describes the alias does not override this decision.

## Alternatives considered

- **Keep the alias:** contributors still land in the agent instructions.
- **Edit ADR-0012:** accepted decisions are not rewritten.

## References

- Shapes: [design/quality-loop.md](../design/quality-loop.md)
- Builds on: [ADR-0012](0012-acmm-conformance-via-canonical-aliases.md),
  [core ADR-0097](https://github.com/frostyard/core/blob/main/docs/adr/0097-give-contributors-their-own-guide.md)
