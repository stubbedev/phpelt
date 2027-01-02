package latest_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/latest"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	was  = "<?php\nfunction one(): int\n{\n    return 1;\n}\n"
	now  = "<?php\nfunction one(): int\n{\n    return 2;\n}\n"
	file = "one.php"
)

// project has a file that is on disk as it is said.
type project struct {
	*workspace.Opened
	disk map[string]string
	read int
}

func (p *project) Disk(path string) (string, error) {
	if src, there := p.disk[path]; there {
		return src, nil
	}
	return "", fs.ErrNotExist
}

func (p *project) Code(path, src string, use func(*gate.Code) error) error {
	p.read++
	return gate.Untyped(p.Opened, path, src, use)
}

func opened(t *testing.T) (dir string, p *project) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	layout, err := workspace.Read(composer.OSHost(), dir, workspace.Options{PHPVersion: token.PHP85.String()})
	if err != nil {
		t.Fatal(err)
	}
	open, err := layout.Open()
	if err != nil {
		t.Fatal(err)
	}
	return dir, &project{Opened: open, disk: map[string]string{}}
}

func reportOf(root, src string) string {
	return fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":["."],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%q},"tests":["T::t"],"files":{%q:{"sha256":"%x","lines":{"4":[0]},"functions":{}}}}`,
		filepath.ToSlash(root), file, sha256.Sum256([]byte(src)))
}

func written(t *testing.T, dir, text string) string {
	t.Helper()
	path := filepath.Join(dir, "coverage.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWhichTextAReportIsOf(t *testing.T) {
	for _, tc := range []struct {
		name  string
		disk  string
		kept  []string
		older bool
	}{
		{name: "on disk", disk: was},
		{name: "kept", disk: now, kept: []string{"<?php\n", was}},
		{name: "not known", disk: now, older: true},
		{name: "gone from disk", older: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, p := opened(t)
			path := filepath.Join(dir, file)
			if tc.disk != "" {
				p.disk[path] = tc.disk
			}
			r, err := latest.Open(written(t, dir, reportOf(dir, was)), dir, latest.Texts{path: tc.kept})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			for range 2 {
				f, err := r.Of(path, now, p)
				if err != nil {
					t.Fatal(err)
				}
				if f.Older != tc.older {
					t.Fatalf("older is %v", f.Older)
				}
				if tc.older {
					continue
				}
				if fn, is := f.Function("one"); !is || !fn.Changed || f.Through(fn).Tests() != 1 {
					t.Errorf("the function is %+v, %v", fn, is)
				}
				if _, line := f.Line(4); line {
					t.Error("a changed line is known")
				}
			}
			if p.read > 1 {
				t.Errorf("the file was evaluated %d times", p.read)
			}
		})
	}
}

func TestReportsOfAnotherMachine(t *testing.T) {
	dir, p := opened(t)
	r, err := latest.Open(written(t, dir, reportOf("/srv/app", was)), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	f, err := r.Of(filepath.Join(dir, file), was, p)
	if err != nil {
		t.Fatal(err)
	}
	if line, is := f.Line(4); !is || f.By(line).Tests() != 1 {
		t.Errorf("the line is %+v, %v", line, is)
	}
}

func TestAReportThatIsWrittenOver(t *testing.T) {
	dir, p := opened(t)
	path := written(t, dir, reportOf(dir, was))
	r, err := latest.Open(path, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	written(t, dir, "{}")
	if _, err := r.Of(filepath.Join(dir, file), was, p); !errors.Is(err, latest.ErrReplaced) {
		t.Errorf("written over: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Of(filepath.Join(dir, file), was, p); !errors.Is(err, latest.ErrReplaced) {
		t.Errorf("closed: %v", err)
	}
	if _, err := latest.Open(path, dir, nil); err == nil {
		t.Error("what is no report")
	}
}
