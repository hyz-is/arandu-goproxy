package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
	"golang.org/x/mod/sumdb/dirhash"
	modzip "golang.org/x/mod/zip"
)

// Sums are the two lines a go.sum file holds for one module version.
type Sums struct {
	// Zip is the h1 hash of the module's files, as the go.sum line without the
	// "/go.mod" suffix records it.
	Zip string
	// Mod is the h1 hash of the module's go.mod file alone.
	Mod string
}

// Lines renders the two go.sum lines for path@version.
func (s Sums) Lines(path, version string) string {
	return fmt.Sprintf("%s %s %s\n%s %s/go.mod %s\n", path, version, s.Zip, path, version, s.Mod)
}

// Spec is a module path and a canonical version, as written path@version.
type Spec struct {
	Path    string
	Version string
}

// ParseSpec reads path@version and checks both halves the way the go command
// does: a valid module path, a canonical semantic version, and a major version
// that agrees with the path's suffix.
func ParseSpec(text string) (Spec, error) {
	path, version, ok := strings.Cut(text, "@")
	if !ok || path == "" || version == "" {
		return Spec{}, fmt.Errorf("%q is not path@version, for example github.com/hyz-is/arandu-ticket@v0.5.0", text)
	}
	if err := module.CheckPath(path); err != nil {
		return Spec{}, err
	}
	if !semver.IsValid(version) || semver.Canonical(version) != version {
		return Spec{}, fmt.Errorf("version %q is not a canonical semantic version such as v1.2.3", version)
	}
	if err := module.Check(path, version); err != nil {
		return Spec{}, err
	}
	return Spec{Path: path, Version: version}, nil
}

// versionDir is the folder that holds one module's files inside a proxy root:
// <root>/<escaped module path>/@v.
func versionDir(root string, spec Spec) (string, error) {
	escaped, err := module.EscapePath(spec.Path)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(escaped), "@v"), nil
}

// versionFile is the name of one file of a version, such as v0.5.0.zip.
func versionFile(spec Spec, extension string) (string, error) {
	escaped, err := module.EscapeVersion(spec.Version)
	if err != nil {
		return "", err
	}
	return escaped + extension, nil
}

// AddOptions say what Add reads and where it writes.
type AddOptions struct {
	Spec Spec
	// From is a directory inside a local Git checkout of the module: the root
	// of the repository, or the module's own folder when the module lives in a
	// subdirectory.
	From string
	// To is the root of the proxy folder, such as deploy/goproxy.
	To string
	// Revision is the Git revision to publish. Empty means the tag the go
	// command would resolve: the version itself, prefixed with the module's
	// subdirectory when it has one.
	Revision string
}

// Add writes one module version into the proxy folder, in the layout GOPROXY
// serves: @v/list, <version>.info, <version>.mod and <version>.zip. The content
// comes from the Git revision, never from the working tree, so what is written
// is what the go command would build from the same tag. Nothing touches the
// network.
//
// Adding the same version again with the same content is a no-op. A version
// already in the folder with other content is refused: a published version is
// immutable, and so is one a build has already hashed into a go.sum.
func Add(options AddOptions) (Sums, error) {
	spec := options.Spec

	from, err := filepath.Abs(options.From)
	if err != nil {
		return Sums{}, err
	}
	root, err := git(from, "rev-parse", "--show-toplevel")
	if err != nil {
		return Sums{}, fmt.Errorf("%s is not inside a Git checkout: %w", from, err)
	}
	prefix, err := git(from, "rev-parse", "--show-prefix")
	if err != nil {
		return Sums{}, err
	}
	subdir := strings.TrimSuffix(prefix, "/")

	revision := options.Revision
	if revision == "" {
		revision = spec.Version
		if subdir != "" {
			revision = subdir + "/" + spec.Version
		}
	}
	commit, err := git(root, "rev-parse", "--verify", "--quiet", revision+"^{commit}")
	if err != nil {
		return Sums{}, fmt.Errorf("revision %q does not exist in %s: create the tag first (git tag -a %s -m %s)", revision, root, spec.Version, spec.Version)
	}

	modPath := "go.mod"
	if subdir != "" {
		modPath = subdir + "/go.mod"
	}
	goMod, err := gitBytes(root, "show", commit+":"+modPath)
	if err != nil {
		return Sums{}, fmt.Errorf("revision %q has no %s: %w", revision, modPath, err)
	}
	if declared := modfile.ModulePath(goMod); declared != spec.Path {
		return Sums{}, fmt.Errorf("the go.mod at %q declares module %q, not %q", revision, declared, spec.Path)
	}

	seconds, err := git(root, "log", "-1", "--format=%ct", commit)
	if err != nil {
		return Sums{}, err
	}
	epoch, err := strconv.ParseInt(seconds, 10, 64)
	if err != nil {
		return Sums{}, fmt.Errorf("commit time %q: %w", seconds, err)
	}
	info, err := json.Marshal(struct {
		Version string
		Time    string
	}{spec.Version, time.Unix(epoch, 0).UTC().Format("2006-01-02T15:04:05Z")})
	if err != nil {
		return Sums{}, err
	}

	dir, err := versionDir(options.To, spec)
	if err != nil {
		return Sums{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Sums{}, err
	}

	// The zip is built beside its destination and renamed into place, so an
	// interrupted run never leaves a half-written archive that a later build
	// would hash.
	staged, err := os.CreateTemp(dir, ".staged-*.zip")
	if err != nil {
		return Sums{}, err
	}
	defer os.Remove(staged.Name())
	err = modzip.CreateFromVCS(staged, module.Version{Path: spec.Path, Version: spec.Version}, root, commit, subdir)
	if closeErr := staged.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Sums{}, fmt.Errorf("building the zip of %s from %s: %w", spec.Version, revision, err)
	}

	sums, err := hashZipAndMod(staged.Name(), goMod)
	if err != nil {
		return Sums{}, err
	}

	zipName, err := versionFile(spec, ".zip")
	if err != nil {
		return Sums{}, err
	}
	zipPath := filepath.Join(dir, zipName)
	if _, err := os.Stat(zipPath); err == nil {
		existing, err := dirhash.HashZip(zipPath, dirhash.Hash1)
		if err != nil {
			return Sums{}, fmt.Errorf("reading %s: %w", zipPath, err)
		}
		if existing != sums.Zip {
			return Sums{}, fmt.Errorf("%s is already in %s with hash %s, and this revision hashes to %s: a version is immutable, so delete the folder %s first if you really mean to replace it",
				spec.Version, options.To, existing, sums.Zip, dir)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Sums{}, err
	}
	if err := os.Rename(staged.Name(), zipPath); err != nil {
		return Sums{}, err
	}
	if err := os.Chmod(zipPath, 0o644); err != nil {
		return Sums{}, err
	}

	for extension, content := range map[string][]byte{".info": info, ".mod": goMod} {
		name, err := versionFile(spec, extension)
		if err != nil {
			return Sums{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			return Sums{}, err
		}
	}
	if err := addToList(filepath.Join(dir, "list"), spec.Version); err != nil {
		return Sums{}, err
	}
	return sums, nil
}

// hashZipAndMod computes the two hashes a go.sum records. The go.mod hash is the
// h1 of a one-file tree named go.mod, which is how the go command computes it.
func hashZipAndMod(zipPath string, goMod []byte) (Sums, error) {
	zipHash, err := dirhash.HashZip(zipPath, dirhash.Hash1)
	if err != nil {
		return Sums{}, err
	}
	return Sums{Zip: zipHash, Mod: hashGoMod(goMod)}, nil
}

func hashGoMod(goMod []byte) string {
	hash, _ := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(goMod)), nil
	})
	return hash
}

// addToList inserts a version into the @v/list file, which the go command reads
// to answer queries such as @latest. The file holds one version per line in
// ascending order, with no repeats.
func addToList(path, version string) error {
	var versions []string
	if data, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				versions = append(versions, line)
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	seen := false
	for _, existing := range versions {
		seen = seen || existing == version
	}
	if !seen {
		versions = append(versions, version)
	}
	sort.Slice(versions, func(i, j int) bool { return semver.Compare(versions[i], versions[j]) < 0 })
	return os.WriteFile(path, []byte(strings.Join(versions, "\n")+"\n"), 0o644)
}

// Verdict is what Verify found.
type Verdict int

const (
	// Match means the proxy serves the same bytes' hashes as the folder, so the
	// folder can go.
	Match Verdict = iota
	// Differs means the proxy serves the version with other content: the
	// published tag is not the one the folder was built from.
	Differs
	// NotPublished means the proxy does not know the version yet.
	NotPublished
)

// Report is the outcome of Verify.
type Report struct {
	Verdict Verdict
	Local   Sums
	Remote  Sums
}

// VerifyOptions say which version to compare and against whom.
type VerifyOptions struct {
	Spec Spec
	// To is the root of the proxy folder.
	To string
	// Proxy is the base URL of the module proxy to ask, such as
	// https://proxy.golang.org.
	Proxy string
	// Client is the HTTP client used for the proxy; nil means one with a
	// two-minute timeout.
	Client *http.Client
}

// Verify hashes the version held in the proxy folder and the one the module
// proxy serves, and reports whether they agree. It is the check that says the
// folder can be deleted.
func Verify(options VerifyOptions) (Report, error) {
	spec := options.Spec
	dir, err := versionDir(options.To, spec)
	if err != nil {
		return Report{}, err
	}
	zipName, err := versionFile(spec, ".zip")
	if err != nil {
		return Report{}, err
	}
	modName, err := versionFile(spec, ".mod")
	if err != nil {
		return Report{}, err
	}
	localZip := filepath.Join(dir, zipName)
	localMod, err := os.ReadFile(filepath.Join(dir, modName))
	if err != nil {
		return Report{}, fmt.Errorf("%s is not in %s (run add first): %w", spec.Version, options.To, err)
	}
	local, err := hashZipAndMod(localZip, localMod)
	if err != nil {
		return Report{}, fmt.Errorf("reading %s: %w", localZip, err)
	}

	client := options.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	escapedPath, err := module.EscapePath(spec.Path)
	if err != nil {
		return Report{}, err
	}
	base := strings.TrimRight(options.Proxy, "/") + "/" + escapedPath + "/@v/"

	remoteMod, found, err := fetch(client, base+modName, nil)
	if err != nil {
		return Report{}, err
	}
	if !found {
		return Report{Verdict: NotPublished, Local: local}, nil
	}
	stagedZip, err := os.CreateTemp("", "goproxy-verify-*.zip")
	if err != nil {
		return Report{}, err
	}
	defer os.Remove(stagedZip.Name())
	_, found, err = fetch(client, base+zipName, stagedZip)
	if closeErr := stagedZip.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Report{}, err
	}
	if !found {
		return Report{Verdict: NotPublished, Local: local}, nil
	}
	remoteZipHash, err := dirhash.HashZip(stagedZip.Name(), dirhash.Hash1)
	if err != nil {
		return Report{}, fmt.Errorf("the proxy's zip is not a module zip: %w", err)
	}
	remote := Sums{Zip: remoteZipHash, Mod: hashGoMod(remoteMod)}

	verdict := Match
	if remote != local {
		verdict = Differs
	}
	return Report{Verdict: verdict, Local: local, Remote: remote}, nil
}

// fetch GETs a URL. With a nil sink the body is returned; otherwise it is
// copied into the sink. A 404 or 410 is "not there" rather than an error,
// because that is how a proxy says it has not seen a version.
func fetch(client *http.Client, url string, sink io.Writer) (body []byte, found bool, err error) {
	response, err := client.Get(url)
	if err != nil {
		return nil, false, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound, http.StatusGone:
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("GET %s: %s", url, response.Status)
	}
	if sink != nil {
		_, err = io.Copy(sink, response.Body)
		return nil, true, err
	}
	body, err = io.ReadAll(response.Body)
	return body, true, err
}

// git runs one Git command in dir and returns its trimmed standard output.
func git(dir string, args ...string) (string, error) {
	out, err := gitBytes(dir, args...)
	return strings.TrimSpace(string(out)), err
}

func gitBytes(dir string, args ...string) ([]byte, error) {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		if message := strings.TrimSpace(stderr.String()); message != "" {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), message)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}
