# Contributing

Thank you for considering a contribution.

## Before you open a pull request

Run the four gates. They are what CI runs, and a pull request that fails one of
them fails for everybody who pulls after it.

```bash
export GOWORK=off
gofmt -l $(find . -name '*.go' -not -path '*/testdata/*' -not -name '*.kyse.go')
go build ./...
go vet ./...
go test -race ./...
```

The tests need `git` and `go` on `PATH` and no network. They skip, and say so,
when either is missing.

## What a change has to keep true

1. **The hashes are the go command's.** `add` has to produce the same `h1:`
   hashes as `go mod download` does for the same tag. A change to how the zip or
   the hashes are built is proved by `TestAddProducesTheHashesGoModDownloadProduces`
   or it is not made.
2. **It packs the tag, not the working tree.** A build on another machine only
   ever sees committed content.
3. **A version in the folder is immutable.** `add` refuses to replace one with
   other content.
4. **`arandu.mod.toml` matches the code.** Another outbound call, a file outside
   the proxy folder or another program means declaring it there in the same
   commit.

## Style

Everything in the source is in English: identifiers, doc comments, internal
comments, error messages and the names and messages of tests. `pkg.go.dev`
publishes the doc comments, and its readers are users of this command.

Every exported symbol carries a doc comment saying what it does.

## Commits

One commit per logical change. Formatting is not mixed with behaviour, because
a diff that does both is a diff nobody reviews.

## Reporting a vulnerability

Do not open an issue. See [SECURITY.md](SECURITY.md).

## Licence

By contributing you agree that your contribution is licensed under the MIT
licence, the same as the rest of github.com/hyz-is/arandu-goproxy.
