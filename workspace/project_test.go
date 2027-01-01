package workspace_test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/workspace"
)

// told counts the changes of a project that brought something.
type told struct{ changes int }

func (*told) Opening(*workspace.Project) {}

func (*told) Opened(*workspace.Project, *workspace.Opened, time.Duration, error) {}

func (t *told) Changed(_ *workspace.Project, files []string, all bool) {
	if len(files) > 0 && !all {
		t.changes++
	}
}

func (*told) Failed(*workspace.Project, error) {}

// TestFilesThatChangeTogetherAreTakenInAtOnce tells of each of many files on its own.
func TestFilesThatChangeTogetherAreTakenInAtOnce(t *testing.T) {
	const files = 40
	dir, heard := place(t), &told{}
	write(t, dir, callers(files))
	w := workspace.New(t.Context(), composer.OSHost(), nil, workspace.Options{}, heard)
	w.Change([]string{dir}, nil)
	p := w.Of(filepath.Join(dir, "src", "caller0.php"))
	if _, _, err := p.At(t.Context(), p.Taken()); err != nil {
		t.Fatal(err)
	}
	others := map[string]string{}
	for i := range files {
		others[fmt.Sprintf("src/caller%d.php", i)] = fmt.Sprintf("<?php\nfunction other%d(): void {}\n", i)
	}
	write(t, dir, others)
	for name := range others {
		p.Read(filepath.Join(dir, name))
	}
	now, _, err := p.At(t.Context(), p.Taken())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range others {
		if src, err := now.Source(filepath.Join(dir, name)); err != nil || src != want {
			t.Error(name, src, err)
		}
	}
	if heard.changes != 1 {
		t.Error(heard.changes, "updates")
	}
}
