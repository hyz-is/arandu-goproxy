<p align="center">
  <img src=".github/logo.svg" alt="Arandu" width="180">
</p>

# Arandu Goproxy

A command that publishes a Go module version into a folder inside your
application, so a build can find it before it is on GitHub or on
`proxy.golang.org`.

The folder is a Go module proxy on disk: `<module>/@v/list`, `<version>.info`,
`.mod` and `.zip`, which is what `GOPROXY=file://...` serves. The application
points `GOPROXY` at it first and at the public proxy second, so the new version
comes from the folder, every other module comes from the proxy, and `go.mod`
needs no `replace`.

The case it was made for: a `hyz-is/arandu-*` module has a new tag on the
author's machine, the push to GitHub is not possible, and the application's
`docker build` still has to find that tag.

## Run it

```bash
go run github.com/hyz-is/arandu-goproxy@latest add github.com/hyz-is/arandu-ticket@v0.5.0 \
    --from ~/Developer/hyz-is/modules/arandu-ticket \
    --to deploy/goproxy
```

```
github.com/hyz-is/arandu-ticket v0.5.0 h1:8cl3Hm8+utmmnaDkoEjamMfQeUQ6XoX73Dy6vxuj2NA=
github.com/hyz-is/arandu-ticket v0.5.0/go.mod h1:i5xX/jKStkv9o7/vsUrKBhCzrSQ9UOpgQVvcud5tGt0=
added github.com/hyz-is/arandu-ticket@v0.5.0 to deploy/goproxy
```

Nothing is added to your `go.mod`: `go run <module>@latest` runs a published
module without touching the dependency graph. The two `h1:` lines go to
standard output and everything else to standard error, so the lines can be piped
into `go.sum`.

### `add <module>@<version>`

Writes one version into the folder, from the **tag** of a local Git checkout,
not from the working tree. Uncommitted changes and untracked files are not
packed, so what lands in the folder is what the go command would build from the
same tag once it is pushed. It needs `git` on `PATH` and no network.

| flag | default | meaning |
| --- | --- | --- |
| `--from` | `.` | a directory inside the checkout. For a module that lives in a subdirectory, the module's own directory; the tag is then `<subdir>/<version>`, as the go command expects |
| `--to` | `deploy/goproxy` | the proxy folder |
| `--rev` | the version's tag | any Git revision to pack instead of the tag |

Create the tag first (`git tag -a v0.5.0 -m v0.5.0`). Adding the same content
twice changes nothing. Adding a version that is already in the folder with
different content is refused, because a version is immutable and a build may
already have hashed it into a `go.sum`; delete the version's folder if you
really mean to replace it.

### `verify <module>@<version>`

Hashes the version in the folder and the one a module proxy serves, and compares
them. Run it after the tag is on GitHub; it says whether the folder can go.

```bash
go run github.com/hyz-is/arandu-goproxy@latest verify github.com/hyz-is/arandu-ticket@v0.5.0 --to deploy/goproxy
```

| exit code | meaning |
| --- | --- |
| 0 | the proxy serves the same hashes as the folder: delete the folder |
| 2 | the proxy serves other content for that version: keep the folder, and settle `go.sum` before building from the published tag |
| 3 | the proxy has not seen the version yet: ask it once (`GOPROXY=https://proxy.golang.org go list -m <module>@<version>`) and run `verify` again |
| 1 | anything else: a bad argument, a version that is not in the folder, a network error |

`--proxy` changes the proxy to ask (`https://proxy.golang.org` by default). It
must speak http or https; a `file://` proxy cannot be compared this way.

## Use the folder in the application

1. Add the version and take the `go.sum` lines it prints (they are also what
   `go get` writes in the next step).

2. Ask the go command for it, with the folder first in `GOPROXY`. The checksum
   database has never heard of the version, so it is told not to ask:

   ```bash
   GOPROXY="file://$PWD/deploy/goproxy,https://proxy.golang.org,direct" \
   GONOSUMDB=github.com/hyz-is/arandu-ticket \
   go get github.com/hyz-is/arandu-ticket@v0.5.0
   ```

3. In the `Dockerfile`, before `go mod download`:

   ```dockerfile
   COPY deploy/goproxy /goproxy
   ENV GOPROXY=file:///goproxy,https://proxy.golang.org,direct \
       GONOSUMDB=github.com/hyz-is/arandu-ticket
   ```

   `go.sum` already holds the hashes, so the build verifies the folder's content
   against them. `GONOSUMDB` takes a comma-separated list of patterns when more
   than one module lives in the folder.

4. Commit `deploy/goproxy` with the change that needs it.

## Remove it afterwards

When the tag is on GitHub:

1. `git push origin v0.5.0` in the module's checkout.
2. Make `proxy.golang.org` fetch it once, and compare:

   ```bash
   GOPROXY=https://proxy.golang.org go list -m github.com/hyz-is/arandu-ticket@v0.5.0
   go run github.com/hyz-is/arandu-goproxy@latest verify github.com/hyz-is/arandu-ticket@v0.5.0 --to deploy/goproxy
   ```

3. On exit code 0, delete `deploy/goproxy` and the two `Dockerfile` lines
   (`COPY deploy/goproxy /goproxy` and the `ENV GOPROXY=... GONOSUMDB=...`).
   `go.sum` stays as it is: the hashes are the same ones the public proxy serves.

If the exit code is 2, the tag that was pushed is not the one the folder was
built from. Do not delete anything: the application's `go.sum` holds the
folder's hashes.

## What it guarantees

The hashes it prints are the ones `go mod download` computes from the same tag.
The tests build a repository, run `go mod download` against it with
`url.insteadOf`, and compare the zip hash, the `go.mod` hash, the `.mod` file and
the version metadata, for a module at the root, a module in a subdirectory, a
major version above one and a working tree that has moved past the tag. They
also run `go mod download` against the generated folder as a `file://` GOPROXY
and compare again. The real case, `arandu-ticket` v0.5.0, is
`TestTheRealTicketVersion`; it runs when
`ARANDU_GOPROXY_TICKET_CHECKOUT` points at that checkout.

## What it does not do

- It does not write the application's `go.mod`, `go.sum` or `Dockerfile`; the
  steps above are yours.
- It does not publish, tag or push anything.
- It does not follow a module's own dependencies: they come from the public
  proxy, or from the folder if you `add` them too.
- It builds `.info` with the version and the commit time only. The go command
  also records where the tag came from; nothing reads that field to resolve a
  version.

## The four gates

```bash
export GOWORK=off
gofmt -l $(find . -name '*.go' -not -path '*/testdata/*' -not -name '*.kyse.go')
go build ./...
go vet ./...
go test -race ./...
```
