# Working on Arandu Goproxy

This is an Arandu tool, a `package main` run with
`go run github.com/hyz-is/arandu-goproxy@latest`. It writes one Go module
version into a folder shaped like a module proxy (`<module>/@v/list`, `.info`,
`.mod`, `.zip`) from a local Git tag, and checks that folder against
`proxy.golang.org` later. It is not a library and not an Arandu runtime module:
nothing registers it in `bootstrap/app.go`, and nothing imports it.

Read `.agents/skills/` before changing it.

## The gates

Nothing is finished until all four exit zero.

```sh
export GOWORK=off
gofmt -l $(find . -name '*.go' -not -path '*/testdata/*' -not -name '*.kyse.go')
go build ./...
go vet ./...
go test -race ./...
```

`GOWORK=off` matters: this checkout may sit beside a Go workspace that does not
list it, and every command above then fails before it compiles anything. On a
Mac whose cgo link fails, point `CC` and `SDKROOT` at Xcode's clang and SDK.

`go build ./...` leaves an `arandu-goproxy` binary at the root when this is the
only package; it is git-ignored. `aru doctor` is not a gate: it reads
applications.

## What this repository holds

```
main.go                    the command line: add, verify, version, exit codes
goproxy.go                 Add, Verify and the hashing, with no flag parsing
goproxy_internal_test.go   the tests; they build Git repositories on the fly
testdata/example/          the fixture module those repositories hold
```

## The properties

A change that breaks one is not merged, whatever else it improves.

1. **The hashes are the go command's.** The zip comes from
   `golang.org/x/mod/zip.CreateFromVCS` and the hashes from
   `golang.org/x/mod/sumdb/dirhash`, the same packages `go mod download` uses.
   Do not hand-roll a zip or a hash. The tests compare against `go mod download`
   itself; do not replace that comparison with a golden string.
2. **The tag, not the working tree.** `Add` never reads files from disk to pack
   them. What it reads from the checkout it reads through `git` at one commit.
3. **A version is immutable.** A version already in the folder with other
   content is an error, not an overwrite.
4. **`add` never touches the network.** Only `verify` does, and only to GET the
   `.mod` and `.zip` of one version from the proxy it was given.
5. **`arandu.mod.toml` matches the code.** It declares `network`, `filesystem`
   and `exec` as `true` because the command does all three; a fourth capability
   is declared in the same commit.

## What does not exist here, on purpose

| A model reaches for | What is here instead |
| --- | --- |
| `go mod download` with `GIT_CONFIG` tricks inside the tool | `zip.CreateFromVCS`. The tool needs no Go toolchain and no scratch module cache |
| a subcommand that edits `go.mod`, `go.sum` or the `Dockerfile` | the lines printed on standard output and the steps in the README. The application's files are the application's |
| an `@latest` file in the folder | nothing. The go command falls back to `@v/list` and the `.info` of the newest version |
| a `remove` command | deleting the folder, after `verify` exits 0 |
| a flag library | the standard `flag` package; the version argument may come before or after the flags, which `parseSpecAndFlags` handles |

## Writing code

Everything in the source is in English: identifiers, doc comments, internal
comments, error messages, log messages, and the names and messages of tests.
A new behaviour is a table row in the test that already covers its neighbours,
and a test that needs Git builds its repository in `t.TempDir()` with fixed
commit and tag dates, so the `.info` time is the same on every run.

Commits in this repository use `HYZIS <admin@hyz.is>`, with no AI attribution.
Agent instructions live in this file only.
