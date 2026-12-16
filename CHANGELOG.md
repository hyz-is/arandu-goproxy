# Changelog

Everything worth knowing about a release of Arandu Goproxy is recorded here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
the versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

A published module version is immutable: Go serves it from the proxy forever, so
a release is corrected by another release and never by moving a tag.

## [Unreleased]

## [0.1.0] - 2026-12-16

### Added

- `goproxy add <module>@<version> --from <checkout> --to <folder>`: writes one
  module version into a folder in the layout GOPROXY serves (`@v/list`,
  `<version>.info`, `.mod` and `.zip`), from the tagged revision of a local Git
  checkout and without the network, and prints the two `go.sum` lines of the
  version. The hashes are the ones `go mod download` computes from the same tag.
  It handles modules in a subdirectory (`sub/v0.1.0` tags), major versions above
  one, and an explicit `--rev`, and it refuses to replace a version that is
  already in the folder with other content.
- `goproxy verify <module>@<version> --to <folder>`: compares the hashes of the
  folder with what a module proxy (`proxy.golang.org` by default, or `--proxy`)
  serves, and exits 0 when they are the same, 2 when they differ and 3 when the
  proxy does not know the version yet.
- `goproxy version`.
