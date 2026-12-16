# Security policy

## Supported versions

The latest minor release of Arandu Goproxy receives security fixes. Older minor
releases do not: a published Go module version is immutable, so a fix is a new
release rather than a moved tag.

## Reporting a vulnerability

Report it privately, through GitHub's advisory form:

<https://github.com/hyz-is/arandu-goproxy/security/advisories/new>

Do not open a public issue and do not describe the problem in a pull request.
A report that arrives in public is a report every reader of this repository can
act on before there is a release to upgrade to.

Include what you need to reproduce it: the version, the wiring, and the request
or call that triggers it.

Expect an acknowledgement within a few days. If the report is confirmed, the
fix, the release and the advisory are published together, and you are credited
unless you ask not to be.

## What is in scope

This is a command that writes a folder and compares hashes. In particular:

- a way to make `add` write outside the `--to` folder, or read outside the Git
  checkout it was pointed at;
- a way to make `add` or `verify` run a program other than `git`;
- a way for `verify` to report that a proxy serves the same content as the
  folder when it does not.

## What is not

- A vulnerability in Go, in Git or in `golang.org/x/mod`. Report that upstream.
- A module whose content is malicious: the command packs exactly what the tag
  holds, and reviewing a tag is the author's job.
