package extension

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/fake"
)

const (
	otherAPI     = "PHP Warning:  PHP Startup: opcov: Unable to initialize module\nModule compiled with module API=20250925\nPHP    compiled with module API=20240924\nThese options need to match\n in Unknown on line 0\n"
	otherBuild   = "Warning: PHP Startup: opcov: Unable to initialize module\nModule compiled with build ID=API20250925,NTS\nPHP    compiled with build ID=API20250925,TS\nThese options need to match\n"
	otherSymbols = "Warning: PHP Startup: Unable to load dynamic library '/x/opcov.so' (tried: /x/opcov.so (/x/opcov.so: undefined symbol: executor_globals), /lib/opcov.so.so (cannot open)) in Unknown on line 0"

	unloaded = `{"loaded":false,"php":"8.4.2","zts":false,"sapi":"cli","ini_file":null,"scanned_files":null}`
	loaded   = `{"loaded":true,"php":"8.5.12","zts":false,"sapi":"cli","ini_file":null,"scanned_files":"/etc/php/a.ini,\n/etc/php/b.ini","version":"0.7.0"`
	quiet    = `,"status":{"off_reason":null,"off_code":null,"vm_kind":"HYBRID","conflicts":[]}}`
	reported = loaded + `,"reported":true` + quiet
	refusing = loaded + `,"refusal":"Error: boom (see https://x#y)"` + quiet
	conflict = loaded + `,"refusal":"opcov\\CannotCollectException: opcov cannot collect coverage: ...","status":{"off_reason":"a (see https://x#opcache-jit); b (see https://x#opcache-optimizer)","off_code":"opcache-jit","vm_kind":"HYBRID","conflicts":[{"code":"opcache-jit","problem":"jit on","fix":"set opcache.jit=disable"},{"code":"opcache-optimizer","problem":"optimizer on","fix":"set opcache.optimization_level=0"}]}}`
	threaded = loaded + `,"refusal":"x","status":{"off_reason":"a second PHP thread started (see https://x#second-thread)","off_code":"second-thread","vm_kind":"HYBRID","conflicts":[]}}`
)

func TestWhyTheExtensionIsNotLoaded(t *testing.T) {
	for _, tc := range []struct{ output, code, problem, fix string }{
		{"", codeNotLoaded, "php does not load the extension opcov", "add extension=opcov"},
		{otherAPI, codeBuild, "opcov was built for the PHP with module API 20250925, but this is PHP 8.4.2 with module API 20240924, which refuses to load it", "install the build of opcov for PHP 8.4.2"},
		{otherBuild, codeBuild, "opcov is a NTS (non-thread-safe) build (build ID API20250925,NTS), but this PHP is ZTS (thread-safe) (build ID API20250925,TS), which refuses to load it", "install the ZTS (thread-safe) build of opcov for this PHP"},
		{strings.Replace(otherBuild, ",TS", ",NTS,debug", 1), codeBuild, "but this PHP is NTS (non-thread-safe) debug", "install the NTS (non-thread-safe) debug build"},
		{otherSymbols, codeBuild, "opcov is a NTS (non-thread-safe) build, but this PHP is ZTS (thread-safe) and has no executor_globals", "install the ZTS (thread-safe) build"},
		{strings.Replace(otherSymbols, "executor_globals)", "tsrm_get_ls_cache)", 1), codeBuild, "opcov is a ZTS (thread-safe) build, but this PHP is NTS", "install the NTS (non-thread-safe) build"},
		{strings.Replace(otherSymbols, "executor_globals)", "something_else)", 1), codeNotLoaded, "does not load", "add extension=opcov"},
	} {
		got := assessed(t, unloaded, tc.output, measured{}, nil)
		if len(got.Findings) != 1 || got.Runtime != nil || got.SelfTest != NotRun {
			t.Fatalf("%q: %+v", tc.output, got)
		}
		if f := got.Findings[0]; f.Code != tc.code || !strings.Contains(f.Problem, tc.problem) || !strings.Contains(f.Fix, tc.fix) || f.Link != documentation+tc.code {
			t.Errorf("%q: %+v", tc.output, f)
		}
	}
}

func assessed(t *testing.T, result, output string, m measured, failed error) Checkup {
	t.Helper()
	var is state
	if err := json.Unmarshal([]byte(result), &is); err != nil {
		t.Fatal(err)
	}
	return is.assess("php", output, func() (measured, error) { return m, failed })
}

func TestAssess(t *testing.T) {
	_, newer := report.Open(strings.NewReader(`{"schema":"opcov-report/3"}`))
	for _, tc := range []struct {
		name, result string
		measured     measured
		failed       error
		codes        []string
		problem      string
		selfTest     SelfTest
	}{
		{name: "all is well", result: reported, measured: probed, selfTest: Passed},
		{name: "conflicts explain a refusal", result: conflict, codes: []string{"opcache-jit", "opcache-optimizer"}, problem: "jit on"},
		{name: "off without a conflict", result: threaded, codes: []string{"second-thread"}, problem: "a second PHP thread started"},
		{name: "a refusal without a reason", result: refusing, codes: []string{codeSelfTest}, problem: "measuring a small file failed: Error: boom", selfTest: Failed},
		{name: "wrong lines", result: reported, measured: measured{ran: []uint32{4}, lines: []uint32{4, 5, 7}}, codes: []string{codeSelfTest}, problem: "lines [4] of [4 5 7] and 0 outcomes, and not lines [4 5] of [4 5 7] and 1 outcomes", selfTest: Failed},
		{name: "no report", result: reported, failed: fs.ErrNotExist, codes: []string{codeSelfTest}, problem: "file does not exist", selfTest: Failed},
		{name: "a newer report", result: reported, failed: newer, codes: []string{codeVersion}, problem: "opcov-report/3", selfTest: Failed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := assessed(t, tc.result, "", tc.measured, tc.failed)
			var codes []string
			for _, f := range got.Findings {
				codes = append(codes, f.Code)
			}
			if !slices.Equal(codes, tc.codes) || got.SelfTest != tc.selfTest || len(codes) > 0 && !strings.Contains(got.Findings[0].Problem, tc.problem) {
				t.Errorf("%+v", got)
			}
			if want := []string{"/etc/php/a.ini", "/etc/php/b.ini"}; !slices.Equal(got.Runtime.Scanned, want) || *got.Runtime.VM != "HYBRID" {
				t.Errorf("%+v", got.Runtime)
			}
		})
	}
}

func TestCheckupAsJSON(t *testing.T) {
	got, err := json.Marshal(assessed(t, threaded, "", measured{}, nil))
	want := `{"php_binary":"php","runtime":{"php":"8.5.12","zts":false,"sapi":"cli","opcov":"0.7.0","vm_kind":"HYBRID","ini_file":null,"scanned_files":["/etc/php/a.ini","/etc/php/b.ini"]},"self_test":"not_run",` +
		`"findings":[{"code":"second-thread","problem":"a second PHP thread started","fix":"follow the troubleshooting entry","link":"https://github.com/stubbedev/opcov/blob/main/docs/troubleshooting.md#second-thread"}],"startup_output":""}`
	if err != nil || string(got) != want {
		t.Errorf("%v\n%s\nwant\n%s", err, got, want)
	}
}

// fake writes a program that is run as PHP is.
func standIn(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "php")
	fake.Program(t, path, script)
	return path
}

func TestExamine(t *testing.T) {
	const entry = `{"schema":"opcov-report/2","generator":{"opcov":"0.7.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":[],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"absolute"},"tests":["probe"],"files":{"'$dir'/probe.php":{"sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","lines":{"4":[0],"5":[0],"7":[]},"functions":{"phpelt_doctor_probe":{"span":null,"outcomes":[{"id":"o0","site":1,"kind":"IfTrue","line":4,"span":null,"hits":[0]},{"id":"o1","site":1,"kind":"IfFalse","line":4,"span":null,"hits":[]}],"loops":[]}}}}}`
	php := standIn(t, `[ "$1 $2 $3" = "-d opcov.enabled=1 -d" ] || exit 9
slashed() { printf %s "$1" | tr '\\' /; }
dir="$(slashed "${4#opcov.collect_paths=}")"
[ -f "$dir/probe.php" ] && [ "$(slashed "$5")" = "$dir/doctor.php" ] || exit 8
echo '`+strings.ReplaceAll(reported, `\n`, " ")+`' > "$6"
echo '`+entry+`' > "$dir/report.json"
echo hello >&2
`)
	got, err := Examine(t.Context(), php, "")
	if err != nil || got.SelfTest != Passed || len(got.Findings) > 0 || got.Output != "hello\n" || got.Binary != php {
		t.Errorf("%v, %+v", err, got)
	}
	for script, want := range map[string]string{
		"echo broken; exit 3\n": "exit status 3",
		"echo quiet >&2\n":      "wrote no result, but:\nquiet",
		"echo '{}' > \"$6\"\n":  "does not name the version",
		"echo '{' > \"$6\"\n":   "reading the result",
	} {
		if _, err := Examine(t.Context(), standIn(t, script), ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", script, err)
		}
	}
	if _, err := Examine(t.Context(), filepath.Join(t.TempDir(), "php"), ""); !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("no such PHP: %v", err)
	}
}
