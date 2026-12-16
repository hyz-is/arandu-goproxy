---
name: goproxy-release
description: Get this tool green and published. Use when the request is to "run the gates", "check it builds", "the tests fail", "directory prefix does not contain modules listed in go.work", "update arandu.mod.toml", "add a dependency", "tag a release", "publish it", "go run cannot find the module" or "write the changelog".
license: MIT
---

# Getting it green and out

## The four gates

```sh
export GOWORK=off
gofmt -l $(find . -name '*.go' -not -path '*/testdata/*' -not -name '*.kyse.go')
go build ./...
go vet ./...
go test -race ./...
```

`GOWORK=off` first: a Go workspace beside this checkout that does not list it
makes every command fail with `directory prefix . does not contain modules
listed in go.work`, which says nothing about the code.

If the cgo link fails on a Mac, `export CC=$(xcrun -sdk macosx --find clang)
SDKROOT=$(xcrun -sdk macosx --show-sdk-path)`.

`aru doctor` is not a gate: it reads applications and exits 1 here.

## The manifest

`arandu.mod.toml` declares `network`, `filesystem` and `exec` as `true`, because
`verify` calls a proxy, `add` writes a folder and `add` runs `git`. A new
capability is declared in the commit that adds it.

## Dependencies

The only one is `golang.org/x/mod`, which holds the zip and hash code the go
command itself uses. Another needs an argument in the pull request; this module
runs in other people's build pipelines.

## Publishing

A published Go module version is immutable. A mistake is corrected by another
release, never by moving a tag.

Before tagging: the four gates pass, `CHANGELOG.md` has the version's entry
(the release workflow publishes that exact entry) and `UPGRADE.md` has a heading
for it. Then:

```sh
git tag -a vX.Y.Z -m vX.Y.Z
git push origin main vX.Y.Z
```

`go run github.com/hyz-is/arandu-goproxy@vX.Y.Z version` from another directory
confirms the proxy serves it.
