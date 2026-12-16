package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"
)

// fixtureModule is the path the module in testdata/example declares. It is a
// github.com path on purpose: the go command knows how to fetch those from Git
// without a network round trip for discovery, so the tests can point it at a
// local repository with url.insteadOf and let it build the zip the way it does
// for a real download.
const (
	fixtureModule = "github.com/hyz-is/example-proxy-fixture"
	fixtureRepo   = "https://" + fixtureModule
)

func needTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
}

// execute runs a command and fails the test with its output when it fails.
func execute(t *testing.T, dir string, env []string, name string, args ...string) string {
	t.Helper()
	command := exec.Command(name, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, stderr.String())
	}
	return stdout.String()
}

// commitAll commits the working tree with a fixed identity and date, so the
// commit time recorded in a .info file is the same on every run.
func commitAll(t *testing.T, repo, message, date string) {
	t.Helper()
	env := []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
	execute(t, repo, env, "git", "add", "-A")
	execute(t, repo, env, "git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test",
		"-c", "commit.gpgsign=false", "commit", "-q", "-m", message)
}

func tag(t *testing.T, repo, name, date string) {
	t.Helper()
	env := []string{"GIT_COMMITTER_DATE=" + date}
	execute(t, repo, env, "git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test",
		"-c", "tag.gpgsign=false", "tag", "-a", name, "-m", name)
}

// copyTree copies a directory tree.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(from, path)
		target := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// newRepo makes a Git repository from testdata/example with one commit.
func newRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	copyTree(t, filepath.Join("testdata", "example"), repo)
	execute(t, repo, nil, "git", "init", "-q", "-b", "main")
	commitAll(t, repo, "first", "2026-12-15T10:00:00Z")
	return repo
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// goDownload is what the go command itself reports for a version it fetches
// straight from the local repository: the reference the generated folder has to
// agree with.
type goDownload struct {
	Version  string
	Info     string
	GoMod    string
	Sum      string
	GoModSum string
}

func downloadFromGit(t *testing.T, repo, path, version string) goDownload {
	t.Helper()
	env := []string{
		"GOWORK=off", "GOFLAGS=-mod=mod -modcacherw", "GOPROXY=direct", "GONOSUMDB=*", "GOSUMDB=off",
		"GOTOOLCHAIN=local", "GOMODCACHE=" + t.TempDir(),
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url.file://" + repo + ".insteadOf", "GIT_CONFIG_VALUE_0=" + fixtureRepo,
	}
	out := execute(t, t.TempDir(), env, "go", "mod", "download", "-json", path+"@"+version)
	var result goDownload
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("go mod download -json: %v\n%s", err, out)
	}
	return result
}

func downloadFromFolder(t *testing.T, folder, path, version string) goDownload {
	t.Helper()
	env := []string{
		"GOWORK=off", "GOFLAGS=-mod=mod -modcacherw", "GOPROXY=file://" + folder, "GOSUMDB=off",
		"GOTOOLCHAIN=local", "GOMODCACHE=" + t.TempDir(),
	}
	out := execute(t, t.TempDir(), env, "go", "mod", "download", "-json", path+"@"+version)
	var result goDownload
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("go mod download -json: %v\n%s", err, out)
	}
	return result
}

func versionFolder(root, path string) string {
	return filepath.Join(root, filepath.FromSlash(path), "@v")
}

// TestAddProducesTheHashesGoModDownloadProduces is the property the module
// exists for: the folder yields the same go.sum lines, the same go.mod and the
// same version metadata as the go command computes from the same tag, and the
// go command accepts the folder as a GOPROXY.
func TestAddProducesTheHashesGoModDownloadProduces(t *testing.T) {
	needTools(t)

	cases := []struct {
		name string
		// prepare changes the repository before the tag, and returns the module
		// path, the version, the tag and the directory to pass as --from.
		prepare func(t *testing.T, repo string) (path, version, revision, from string)
	}{
		{
			name: "module at the root of the repository",
			prepare: func(t *testing.T, repo string) (string, string, string, string) {
				tag(t, repo, "v1.2.3", "2026-12-15T10:05:00Z")
				return fixtureModule, "v1.2.3", "", repo
			},
		},
		{
			name: "a major version above one",
			prepare: func(t *testing.T, repo string) (string, string, string, string) {
				writeFile(t, filepath.Join(repo, "go.mod"), "module "+fixtureModule+"/v2\n\ngo 1.21\n")
				writeFile(t, filepath.Join(repo, "example.go"), strings.ReplaceAll(readFile(t, filepath.Join(repo, "example.go")), fixtureModule+"/internal", fixtureModule+"/v2/internal"))
				commitAll(t, repo, "v2", "2026-12-15T10:10:00Z")
				tag(t, repo, "v2.0.1", "2026-12-15T10:15:00Z")
				return fixtureModule + "/v2", "v2.0.1", "", repo
			},
		},
		{
			name: "module in a subdirectory, tagged with its prefix",
			prepare: func(t *testing.T, repo string) (string, string, string, string) {
				tag(t, repo, "sub/v0.1.0", "2026-12-15T10:20:00Z")
				return fixtureModule + "/sub", "v0.1.0", "", filepath.Join(repo, "sub")
			},
		},
		{
			name: "the working tree has changes the tag does not",
			prepare: func(t *testing.T, repo string) (string, string, string, string) {
				tag(t, repo, "v1.2.3", "2026-12-15T10:25:00Z")
				writeFile(t, filepath.Join(repo, "example.go"), "package example\n\n// changed after the tag\n")
				writeFile(t, filepath.Join(repo, "untracked.txt"), "never committed\n")
				return fixtureModule, "v1.2.3", "", repo
			},
		},
		{
			name: "an explicit revision stands in for the tag",
			prepare: func(t *testing.T, repo string) (string, string, string, string) {
				tag(t, repo, "v1.2.3", "2026-12-15T10:30:00Z")
				// go resolves the same commit through its tag; the revision is the
				// commit, so both paths read the same tree.
				return fixtureModule, "v1.2.3", strings.TrimSpace(execute(t, repo, nil, "git", "rev-parse", "HEAD")), repo
			},
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			repo := newRepo(t)
			path, version, revision, from := test.prepare(t, repo)
			spec := Spec{Path: path, Version: version}
			folder := filepath.Join(t.TempDir(), "deploy", "goproxy")

			sums, err := Add(AddOptions{Spec: spec, From: from, To: folder, Revision: revision})
			if err != nil {
				t.Fatal(err)
			}

			want := downloadFromGit(t, repo, path, version)
			if sums.Zip != want.Sum {
				t.Errorf("zip hash = %s, go mod download says %s", sums.Zip, want.Sum)
			}
			if sums.Mod != want.GoModSum {
				t.Errorf("go.mod hash = %s, go mod download says %s", sums.Mod, want.GoModSum)
			}

			dir := versionFolder(folder, path)
			if got := readFile(t, filepath.Join(dir, version+".mod")); got != readFile(t, want.GoMod) {
				t.Errorf(".mod differs from the go.mod go downloaded:\n%s\nvs\n%s", got, readFile(t, want.GoMod))
			}
			var ours, theirs struct{ Version, Time string }
			if err := json.Unmarshal([]byte(readFile(t, filepath.Join(dir, version+".info"))), &ours); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(readFile(t, want.Info)), &theirs); err != nil {
				t.Fatal(err)
			}
			if ours != theirs {
				t.Errorf(".info = %+v, go downloaded %+v", ours, theirs)
			}
			if got := readFile(t, filepath.Join(dir, "list")); got != version+"\n" {
				t.Errorf("list = %q, want %q", got, version+"\n")
			}
			if got := sums.Lines(path, version); !strings.Contains(got, want.Sum) || !strings.Contains(got, path+" "+version+"/go.mod "+want.GoModSum) {
				t.Errorf("go.sum lines are wrong:\n%s", got)
			}

			// The folder works as a GOPROXY, and the go command computes the same
			// hashes from it as from Git.
			served := downloadFromFolder(t, folder, path, version)
			if served.Sum != want.Sum || served.GoModSum != want.GoModSum {
				t.Errorf("through file:// the go command computes %s and %s, want %s and %s", served.Sum, served.GoModSum, want.Sum, want.GoModSum)
			}
		})
	}
}

// TestAddKeepsVersionsAndRefusesToChangeOne holds the folder's own rules: the
// list is ordered by version rather than by text, adding the same content again
// changes nothing, and a version is never silently replaced.
func TestAddKeepsVersionsAndRefusesToChangeOne(t *testing.T) {
	needTools(t)

	repo := newRepo(t)
	tag(t, repo, "v1.2.3", "2026-12-15T10:05:00Z")
	writeFile(t, filepath.Join(repo, "example.go"), "package example\n\n// second\n")
	commitAll(t, repo, "second", "2026-12-15T11:00:00Z")
	tag(t, repo, "v1.10.0", "2026-12-15T11:05:00Z")

	folder := t.TempDir()
	add := func(version, revision string) (Sums, error) {
		return Add(AddOptions{Spec: Spec{Path: fixtureModule, Version: version}, From: repo, To: folder, Revision: revision})
	}

	// Newest first, so the order of the list cannot be the order of arrival.
	tenth, err := add("v1.10.0", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := add("v1.2.3", ""); err != nil {
		t.Fatal(err)
	}
	list := readFile(t, filepath.Join(versionFolder(folder, fixtureModule), "list"))
	if list != "v1.2.3\nv1.10.0\n" {
		t.Errorf("list = %q, want v1.2.3 then v1.10.0", list)
	}

	again, err := add("v1.10.0", "")
	if err != nil {
		t.Fatalf("adding the same content again: %v", err)
	}
	if again != tenth {
		t.Errorf("second add returned %+v, first returned %+v", again, tenth)
	}
	if got := readFile(t, filepath.Join(versionFolder(folder, fixtureModule), "list")); got != list {
		t.Errorf("list changed on a repeated add: %q", got)
	}

	// v1.10.0 asked to hold the content of the first commit.
	_, err = add("v1.10.0", "v1.2.3")
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("replacing a version with other content: err = %v, want an immutability error", err)
	}
	entries, err := os.ReadDir(versionFolder(folder, fixtureModule))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".staged-") {
			t.Errorf("a staged file was left behind: %s", entry.Name())
		}
	}
}

func TestAddRefusesWhatCannotBePublished(t *testing.T) {
	needTools(t)

	repo := newRepo(t)
	tag(t, repo, "v1.2.3", "2026-12-15T10:05:00Z")

	cases := []struct {
		name    string
		options AddOptions
		want    string
	}{
		{"a tag that does not exist", AddOptions{Spec: Spec{fixtureModule, "v9.9.9"}, From: repo}, "create the tag first"},
		{"a module path that is not the one in go.mod", AddOptions{Spec: Spec{"github.com/hyz-is/other", "v1.2.3"}, From: repo}, `declares module "github.com/hyz-is/example-proxy-fixture"`},
		{"a directory that is not a checkout", AddOptions{Spec: Spec{fixtureModule, "v1.2.3"}, From: t.TempDir()}, "not inside a Git checkout"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			test.options.To = t.TempDir()
			_, err := Add(test.options)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want it to contain %q", err, test.want)
			}
		})
	}
}

func TestParseSpec(t *testing.T) {
	cases := []struct {
		text    string
		want    Spec
		wantErr bool
	}{
		{"github.com/hyz-is/arandu-ticket@v0.5.0", Spec{"github.com/hyz-is/arandu-ticket", "v0.5.0"}, false},
		{"github.com/hyz-is/arandu-ticket/v2@v2.0.0", Spec{"github.com/hyz-is/arandu-ticket/v2", "v2.0.0"}, false},
		{"github.com/hyz-is/arandu-ticket@v0.5.0-rc.1", Spec{"github.com/hyz-is/arandu-ticket", "v0.5.0-rc.1"}, false},
		{"github.com/hyz-is/arandu-ticket", Spec{}, true},
		{"github.com/hyz-is/arandu-ticket@", Spec{}, true},
		{"@v0.5.0", Spec{}, true},
		{"github.com/hyz-is/arandu-ticket@0.5.0", Spec{}, true},
		{"github.com/hyz-is/arandu-ticket@v0.5", Spec{}, true},
		{"github.com/hyz-is/arandu-ticket@latest", Spec{}, true},
		{"github.com/hyz-is/arandu-ticket@v2.0.0", Spec{}, true},
		{"not a path@v1.0.0", Spec{}, true},
	}
	for _, test := range cases {
		t.Run(test.text, func(t *testing.T) {
			got, err := ParseSpec(test.text)
			if (err != nil) != test.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, test.wantErr)
			}
			if got != test.want {
				t.Errorf("spec = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestUppercaseInAModulePathIsEscapedOnDisk(t *testing.T) {
	spec, err := ParseSpec("github.com/Azure/azure-sdk@v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := versionDir("root", spec)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("root", "github.com", "!azure", "azure-sdk", "@v"); dir != want {
		t.Errorf("folder = %s, want %s", dir, want)
	}
	name, err := versionFile(Spec{Path: spec.Path, Version: "v1.0.0-RC.1"}, ".zip")
	if err != nil {
		t.Fatal(err)
	}
	if want := "v1.0.0-!r!c.1.zip"; name != want {
		t.Errorf("file = %s, want %s", name, want)
	}
}

// TestVerify compares the folder with proxies that behave the three ways a real
// one does: serving the same version, serving another one, and not knowing it.
func TestVerify(t *testing.T) {
	needTools(t)

	repo := newRepo(t)
	tag(t, repo, "v1.2.3", "2026-12-15T10:05:00Z")
	spec := Spec{Path: fixtureModule, Version: "v1.2.3"}

	folder := t.TempDir()
	if _, err := Add(AddOptions{Spec: spec, From: repo, To: folder}); err != nil {
		t.Fatal(err)
	}

	// A second repository whose v1.2.3 holds other content: the case where the
	// tag that was finally pushed is not the one the folder was built from.
	other := newRepo(t)
	writeFile(t, filepath.Join(other, "example.go"), "package example\n\n// not the same\n")
	commitAll(t, other, "other", "2026-12-15T12:00:00Z")
	tag(t, other, "v1.2.3", "2026-12-15T12:05:00Z")
	otherFolder := t.TempDir()
	if _, err := Add(AddOptions{Spec: spec, From: other, To: otherFolder}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		handler http.Handler
		want    Verdict
		wantErr bool
	}{
		{"the proxy serves the same content", http.FileServer(http.Dir(folder)), Match, false},
		{"the proxy serves other content", http.FileServer(http.Dir(otherFolder)), Differs, false},
		{"the proxy has not seen the version", http.NotFoundHandler(), NotPublished, false},
		{"the proxy answers gone, as proxy.golang.org does for a removed version", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "gone", http.StatusGone)
		}), NotPublished, false},
		{"the proxy is failing", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}), 0, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(test.handler)
			defer server.Close()

			report, err := Verify(VerifyOptions{Spec: spec, To: folder, Proxy: server.URL + "/"})
			if (err != nil) != test.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, test.wantErr)
			}
			if err == nil && report.Verdict != test.want {
				t.Errorf("verdict = %d, want %d (local %+v, remote %+v)", report.Verdict, test.want, report.Local, report.Remote)
			}
		})
	}

	t.Run("the version is not in the folder", func(t *testing.T) {
		_, err := Verify(VerifyOptions{Spec: Spec{Path: fixtureModule, Version: "v7.0.0"}, To: folder, Proxy: "http://127.0.0.1:0"})
		if err == nil || !strings.Contains(err.Error(), "run add first") {
			t.Errorf("err = %v, want a hint to run add", err)
		}
	})
}

// TestTheCommandLine drives run the way a person types it: the version first or
// last, the go.sum lines on standard output, and the exit codes verify promises.
func TestTheCommandLine(t *testing.T) {
	needTools(t)

	repo := newRepo(t)
	tag(t, repo, "v1.2.3", "2026-12-15T10:05:00Z")
	folder := filepath.Join(t.TempDir(), "goproxy")
	want := downloadFromGit(t, repo, fixtureModule, "v1.2.3")
	wantLines := Sums{Zip: want.Sum, Mod: want.GoModSum}.Lines(fixtureModule, "v1.2.3")

	invoke := func(args ...string) (code int, stdout, stderr string) {
		var out, errOut bytes.Buffer
		code = run(args, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	for _, args := range [][]string{
		{"add", fixtureModule + "@v1.2.3", "--from", repo, "--to", folder},
		{"add", "--from", repo, "--to", folder, fixtureModule + "@v1.2.3"},
	} {
		code, stdout, stderr := invoke(args...)
		if code != 0 || stdout != wantLines {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q; want exit 0 and %q", args, code, stdout, stderr, wantLines)
		}
	}

	served := httptest.NewServer(http.FileServer(http.Dir(folder)))
	defer served.Close()
	empty := httptest.NewServer(http.NotFoundHandler())
	defer empty.Close()

	if code, stdout, _ := invoke("verify", fixtureModule+"@v1.2.3", "--to", folder, "--proxy", served.URL); code != 0 || stdout != wantLines {
		t.Errorf("verify against the same content: exit %d, stdout %q", code, stdout)
	}
	if code, _, stderr := invoke("verify", fixtureModule+"@v1.2.3", "--to", folder, "--proxy", empty.URL); code != 3 || !strings.Contains(stderr, "not yet") {
		t.Errorf("verify against an empty proxy: exit %d, stderr %q; want exit 3", code, stderr)
	}

	// Different content: another folder behind the proxy.
	altered := t.TempDir()
	copyTree(t, folder, altered)
	writeFile(t, filepath.Join(versionFolder(altered, fixtureModule), "v1.2.3.mod"), "module "+fixtureModule+"\n\ngo 1.22\n")
	different := httptest.NewServer(http.FileServer(http.Dir(altered)))
	defer different.Close()
	if code, _, stderr := invoke("verify", fixtureModule+"@v1.2.3", "--to", folder, "--proxy", different.URL); code != 2 || !strings.Contains(stderr, "different") {
		t.Errorf("verify against other content: exit %d, stderr %q; want exit 2", code, stderr)
	}

	failures := [][]string{
		{},
		{"nope"},
		{"add"},
		{"add", "not-a-spec"},
		{"add", fixtureModule + "@v1.2.3", "extra@v1.0.0"},
		{"add", fixtureModule + "@v9.9.9", "--from", repo, "--to", folder},
		{"verify", fixtureModule + "@v1.2.3", "--to", t.TempDir()},
	}
	for _, args := range failures {
		if code, _, _ := invoke(args...); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
	if code, stdout, _ := invoke("version"); code != 0 || strings.TrimSpace(stdout) == "" {
		t.Errorf("version: exit %d, stdout %q", code, stdout)
	}
}

// TestTheRealTicketVersion pins the case this module was written for. It runs
// only where the arandu-ticket checkout exists, and it fails if the hashes the
// application's go.sum already holds are not the ones add produces.
func TestTheRealTicketVersion(t *testing.T) {
	needTools(t)
	checkout := os.Getenv("ARANDU_GOPROXY_TICKET_CHECKOUT")
	if checkout == "" {
		t.Skip("set ARANDU_GOPROXY_TICKET_CHECKOUT to the arandu-ticket checkout (tag v0.5.0) to run this")
	}
	sums, err := Add(AddOptions{
		Spec: Spec{Path: "github.com/hyz-is/arandu-ticket", Version: "v0.5.0"},
		From: checkout,
		To:   t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "h1:8cl3Hm8+utmmnaDkoEjamMfQeUQ6XoX73Dy6vxuj2NA="; sums.Zip != want {
		t.Errorf("zip hash = %s, want %s", sums.Zip, want)
	}
	if want := "h1:i5xX/jKStkv9o7/vsUrKBhCzrSQ9UOpgQVvcud5tGt0="; sums.Mod != want {
		t.Errorf("go.mod hash = %s, want %s", sums.Mod, want)
	}
}

// TestTheGoModHashIsTheOneFileTreeHash pins hashGoMod against the definition,
// so a change to how it is computed shows up without needing Git or Go.
func TestTheGoModHashIsTheOneFileTreeHash(t *testing.T) {
	dir := t.TempDir()
	content := "module example.test/m\n\ngo 1.21\n"
	writeFile(t, filepath.Join(dir, "go.mod"), content)
	want, err := dirhash.HashDir(dir, "", dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	if got := hashGoMod([]byte(content)); got != want {
		t.Errorf("hashGoMod = %s, want %s", got, want)
	}
}
