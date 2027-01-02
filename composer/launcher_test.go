// Package composer_test installs the Composer package and runs what it starts.
package composer_test

import (
	"io"
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	packageName = "stubbedev/phpelt"
	version     = "1.2.3"
	branch      = "dev-main"
	checksums   = "SHA256SUMS"
	windows     = "windows"

	binaryVariable    = "PHPELT_BINARY"
	directoryVariable = "PHPELT_BINARY_DIR"
	releasesVariable  = "PHPELT_RELEASES"

	failed = 2
)

// ways are the functions of PHP that are taken away, for what takes their place.
var ways = map[string]string{
	"exec and curl":       "",
	"process and curl":    "pcntl_exec",
	"exec and streams":    "curl_init",
	"process and streams": "pcntl_exec,curl_init",
}

func TestArgumentsStreamsAndExitCode(t *testing.T) {
	project := install(t, version)
	args := []string{"", "a b", `T\A::one|T\B`, `it's "quoted"`, "*", "$HOME", "%PATH%", "--", "-d", `end\`, "æ"}
	for name, disabled := range ways {
		t.Run(name, func(t *testing.T) {
			directory := cached(t)
			served := serve(t, release(t, version))
			for range 2 {
				cmd := launcher(t, project, disabled, append([]string{echoes}, args...)...)
				cmd.Stdin = strings.NewReader("typed")
				out, told, exit := finish(t, cmd)
				var got []string
				if err := json.Unmarshal([]byte(out), &got); err != nil || !slices.Equal(got, args) {
					t.Errorf("%v, got %q of %q, %s", err, got, args, told)
				}
				if exit != echoExit || !strings.HasSuffix(told, "typed") {
					t.Errorf("exit %d: %s", exit, told)
				}
				served.Close()
			}
			if got, want := names(t, directory), []string{".lock", asset(version)}; !slices.Equal(got, want) {
				t.Errorf("kept %q, want %q", got, want)
			}
		})
	}
}

func TestManyStartAtOnce(t *testing.T) {
	project := install(t, version)
	directory := cached(t)
	files := http.FileServer(http.Dir(release(t, version)))
	var downloads atomic.Int32
	serveBy(t, version, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, asset(version)) {
			downloads.Add(1)
		}
		files.ServeHTTP(w, r)
	})
	const processes = 12
	var all sync.WaitGroup
	for range processes {
		cmd := launcher(t, project, "", echoes)
		all.Go(func() {
			if told, err := cmd.CombinedOutput(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != echoExit {
				t.Errorf("%v: %s", err, told)
			}
		})
	}
	all.Wait()
	if got := downloads.Load(); got != 1 {
		t.Errorf("downloaded %d times", got)
	}
	if got, want := names(t, directory), []string{".lock", asset(version)}; !slices.Equal(got, want) {
		t.Errorf("kept %q, want %q", got, want)
	}
}

func TestRefuses(t *testing.T) {
	released, onBranch := install(t, version), install(t, branch)
	for name, tc := range map[string]struct {
		project string
		change  func(t *testing.T, release string)
		want    []string
	}{
		"another checksum": {released, func(t *testing.T, release string) {
			write(t, filepath.Join(release, asset(version)), "tampered")
		}, []string{asset(version) + " has the checksum " + fmt.Sprintf("%x", sha256.Sum256([]byte("tampered"))), "It was not run"}},
		"a platform without a binary": {released, func(t *testing.T, release string) {
			write(t, filepath.Join(release, checksums), strings.Repeat("0", 64)+"  "+assetPrefix+version+"-plan9-mips\n")
		}, []string{"phpelt v1.2.3 has no binary for " + runtime.GOOS + "-" + runtime.GOARCH + ",", "only for plan9-mips. ", "go install github.com/stubbedev/phpelt@v1.2.3", binaryVariable}},
		"no such release": {released, func(t *testing.T, release string) {
			if err := os.Remove(filepath.Join(release, checksums)); err != nil {
				t.Fatal(err)
			}
		}, []string{"cannot download ", "/v1.2.3/" + checksums, "404", binaryVariable}},
		"a branch": {onBranch, func(*testing.T, string) {}, []string{packageName + " is installed as " + branch, "only releases have a binary", binaryVariable}},
	} {
		for _, disabled := range []string{"", "curl_init"} {
			t.Run(name+" without "+disabled, func(t *testing.T) {
				directory := cached(t)
				dir := release(t, version)
				tc.change(t, dir)
				serve(t, dir)
				out, told, exit := finish(t, launcher(t, tc.project, disabled, echoes))
				if exit != failed || out != "" {
					t.Errorf("exit %d: %s", exit, out)
				}
				for _, part := range tc.want {
					if !strings.Contains(told, part) {
						t.Errorf("no %q in %q", part, told)
					}
				}
				if left := names(t, directory); slices.ContainsFunc(left, func(name string) bool { return name != ".lock" }) {
					t.Errorf("left behind %q", left)
				}
			})
		}
	}
}

func TestBinaryThatIsThere(t *testing.T) {
	project := install(t, branch)
	t.Setenv(binaryVariable, filepath.Join(release(t, version), asset(version)))
	if out, told, exit := finish(t, launcher(t, project, "", echoes, "given")); exit != echoExit || out != "[\"given\"]\n" {
		t.Errorf("exit %d: %s%s", exit, out, told)
	}
	gone := filepath.Join(t.TempDir(), "gone")
	t.Setenv(binaryVariable, gone)
	for _, disabled := range ways {
		if _, told, exit := finish(t, launcher(t, project, disabled, echoes)); exit != failed || !strings.Contains(told, "cannot start "+gone) {
			t.Errorf("exit %d: %s", exit, told)
		}
	}
}

func TestDirectoryFetchedAhead(t *testing.T) {
	project := install(t, version)
	usual := cached(t)
	ahead := filepath.Join(t.TempDir(), "opt", "phpelt")
	t.Setenv(directoryVariable, ahead)
	serve(t, release(t, version))
	if _, told, exit := finish(t, launcher(t, project, "", echoes)); exit != echoExit {
		t.Errorf("exit %d: %s", exit, told)
	}
	if got := names(t, ahead); !slices.Contains(got, asset(version)) {
		t.Errorf("kept %q", got)
	}
	if got := names(t, usual); len(got) > 0 {
		t.Errorf("kept %q in the usual place", got)
	}
}

func TestProxy(t *testing.T) {
	project := install(t, version)
	const host = "releases.invalid"
	files := http.FileServer(http.Dir(release(t, version)))
	for _, disabled := range []string{"", "curl_init"} {
		t.Run("without "+disabled, func(t *testing.T) {
			cached(t)
			proxy := serveBy(t, version, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Host != host || r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwQHNz" {
					http.Error(w, "not for this proxy", http.StatusBadGateway)
					return
				}
				files.ServeHTTP(w, r)
			})
			t.Setenv(releasesVariable, "http://"+host)
			t.Setenv("http_proxy", strings.Replace(proxy.URL, "://", "://user:p%40ss@", 1))
			t.Setenv("no_proxy", "localhost,.invalid")
			if _, told, exit := finish(t, launcher(t, project, disabled, echoes)); exit != failed || !strings.Contains(told, "cannot download http://"+host) {
				t.Errorf("went to the proxy for what is in no_proxy: exit %d: %s", exit, told)
			}
			t.Setenv("no_proxy", "localhost")
			if _, told, exit := finish(t, launcher(t, project, disabled, echoes)); exit != echoExit {
				t.Errorf("exit %d: %s", exit, told)
			}
		})
	}
}

// TestArchive tells that the archive has the launcher and what building phpelt needs, and no tests.
func TestArchive(t *testing.T) {
	list := exec.Command("git", "archive", "--worktree-attributes", "--format=tar", "HEAD")
	list.Dir = ".."
	archive, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for files := tar.NewReader(bytes.NewReader(archive)); ; {
		file, err := files.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(file.Name, "testdata/") || strings.HasSuffix(file.Name, "_test.go") {
			t.Errorf("has %s", file.Name)
		}
		path := filepath.Join(dir, filepath.FromSlash(file.Name))
		switch file.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(path, 0o750)
		case tar.TypeReg:
			var text []byte
			if text, err = io.ReadAll(files); err == nil {
				err = os.WriteFile(path, text, 0o600)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"LICENSE", "composer.json", "composer/bin/phpelt", "composer/src/Launcher.php"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	build := exec.Command("go", "build", "./...")
	build.Dir = dir
	if told, err := build.CombinedOutput(); err != nil {
		t.Errorf("phpelt cannot be built from it: %v: %s", err, told)
	}
}

// install makes a project that has the package of this checkout, as a version of it.
func install(tb testing.TB, as string) string {
	tb.Helper()
	return installWith(tb, as, "", nil)
}

// installWith is install for a project that has files, and packages of Packagist if any are named.
func installWith(tb testing.TB, as, packages string, files map[string]string) string {
	tb.Helper()
	composer, err := exec.LookPath("composer")
	if err != nil {
		tb.Skip("there is no Composer: ", err)
	}
	checkout, err := filepath.Abs("..")
	if err != nil {
		tb.Fatal(err)
	}
	project, sources := tb.TempDir(), `, {"packagist.org": false}`
	if packages != "" {
		packages, sources = ", "+packages, ""
	}
	for name, src := range files {
		write(tb, filepath.Join(project, name), src)
	}
	write(tb, filepath.Join(project, "composer.json"), fmt.Sprintf(
		`{"repositories": [{"type": "path", "url": %q, "options": {"symlink": false, "versions": {%q: %q}}}%s], "require-dev": {%[2]q: %[3]q%[5]s}, "autoload": {"psr-4": {"App\\": "src/"}}}`,
		filepath.ToSlash(checkout), packageName, as, sources, packages))
	cmd := exec.Command(composer, "update", "--no-interaction", "--no-progress")
	cmd.Dir = project
	if told, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("installing the package: %v: %s", err, told)
	}
	return project
}

// launcher starts what Composer made in a project, by PHP where functions of it are disabled.
func launcher(tb testing.TB, project, disabled string, args ...string) *exec.Cmd {
	tb.Helper()
	script := filepath.Join(project, "vendor", "bin", "phpelt")
	php, err := exec.LookPath("php")
	if err != nil {
		tb.Fatal(err)
	}
	cmd := exec.Command(script, args...)
	if disabled != "" || runtime.GOOS == windows {
		cmd = exec.Command(php, append([]string{"-d", "disable_functions=" + disabled, script}, args...)...)
	}
	cmd.Dir = project
	return cmd
}

func finish(tb testing.TB, cmd *exec.Cmd) (out, told string, exit int) {
	tb.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if _, exited := errors.AsType[*exec.ExitError](err); !exited {
			tb.Fatal(err)
		}
	}
	return stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()
}

// cached gives the user a new cache directory, and the place of the binaries in it.
func cached(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, variable := range []string{"HOME", "XDG_CACHE_HOME", "LOCALAPPDATA"} {
		t.Setenv(variable, home)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(cache, "phpelt", "bin")
}

func asset(version string) string {
	name := assetPrefix + version + "-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == windows {
		name += ".exe"
	}
	return name
}

// release gives a directory as the release of a version, whose binary for this platform is this program.
func release(tb testing.TB, version string) string {
	tb.Helper()
	self, err := os.Executable()
	if err != nil {
		tb.Fatal(err)
	}
	program, err := os.ReadFile(self)
	if err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	if err := os.WriteFile(filepath.Join(dir, asset(version)), program, 0o700); err != nil {
		tb.Fatal(err)
	}
	list(tb, dir, version)
	return dir
}

func list(tb testing.TB, dir, version string) {
	tb.Helper()
	binary, err := os.ReadFile(filepath.Join(dir, asset(version)))
	if err != nil {
		tb.Fatal(err)
	}
	write(tb, filepath.Join(dir, checksums), fmt.Sprintf("%x  %s\n", sha256.Sum256(binary), asset(version)))
}

func serve(t *testing.T, release string) *httptest.Server {
	t.Helper()
	return serveBy(t, version, http.FileServer(http.Dir(release)).ServeHTTP)
}

func serveBy(t *testing.T, version string, answer http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.StripPrefix("/v"+version, answer))
	t.Cleanup(server.Close)
	t.Setenv(releasesVariable, server.URL)
	return server
}

func names(tb testing.TB, dir string) []string {
	tb.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		tb.Fatal(err)
	}
	all := make([]string, 0, len(entries))
	for _, entry := range entries {
		all = append(all, entry.Name())
	}
	return all
}

func write(tb testing.TB, path, src string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		tb.Fatal(err)
	}
}
