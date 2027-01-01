package workspace_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/workspace"
)

// renewed is how findings were known that had to be looked for in some files only.
const renewed = "renewed"

// heavy is a project in which so much code calls a function that it costs more to analyse that again than to write a state.
var heavy = func() map[string]string {
	const callersOf, comment = 300, 2 << 10
	files := callers(callersOf)
	for name, src := range files {
		if strings.HasPrefix(name, "src/caller") {
			files[name] = src + "// " + strings.Repeat("a", comment) + "\n"
		}
	}
	return files
}()

// foundIn puts what is found in each file of a project, as text, by its path.
func foundIn(tb testing.TB, project *workspace.Opened, paths []string, into map[string]string) {
	tb.Helper()
	for _, path := range paths {
		var all strings.Builder
		if err := project.Session.Issues(path, func(_ string, issues []analyzer.Issue) {
			for _, issue := range issues {
				fmt.Fprintf(&all, "%v %s\n", issue.Focus(), issue.Message())
			}
		}); err != nil {
			tb.Fatal(err)
		}
		into[strings.Clone(path)] = all.String()
	}
}

// analysed gives what is found in a project, and how that was known: as it was kept, or by another look into some or all
// files. It keeps the findings.
func analysed(tb testing.TB, keeper *workspace.Keeper, dir string) (found map[string]string, how string) {
	tb.Helper()
	project, err := keeper.Findings(composer.OSHost(), dir, workspace.Options{}, &found)
	if err != nil {
		tb.Fatal(err)
	}
	if project == nil {
		return found, kept
	}
	how = anew
	again := project.Files()
	if change, known := project.Changed(); known {
		how, again = renewed, change.Files
		for path := range found {
			if !slices.Contains(project.Files(), path) {
				delete(found, path)
			}
		}
		for _, path := range project.Files() {
			if _, before := found[path]; !before {
				again = append(again, path)
			}
		}
	} else {
		found = map[string]string{}
	}
	foundIn(tb, project.Opened, again, found)
	if err := errors.Join(project.KeepFindings(found), project.Close()); err != nil {
		tb.Fatal(err)
	}
	return found, how
}

// wantFound compares findings with those of the project read anew.
func wantFound(tb testing.TB, what, dir string, found map[string]string) {
	tb.Helper()
	project, err := workspace.ReadAnew(composer.OSHost(), dir, workspace.Options{})
	if err != nil {
		tb.Fatal(err)
	}
	want := map[string]string{}
	foundIn(tb, project.Opened, project.Files(), want)
	for path, text := range want {
		if found[path] != text {
			tb.Errorf("%s: in %s is found %q, want %q", what, filepath.Base(path), found[path], text)
		}
	}
	if len(found) != len(want) {
		tb.Errorf("%s: there are findings of %d files, want %d", what, len(found), len(want))
	}
}

// called gives a version of the function that those of callers call, which only some of them may use as they do.
func called(returns string) map[string]string {
	return map[string]string{"src/called.php": fmt.Sprintf("<?php\nfunction called(): %s { return %s; }\n", returns, map[string]string{"int": "1", "string": "'1'", "bool": "true"}[returns])}
}

// TestKindsShareAState asks for uses and findings by turns, between changes of what the findings of other files rest on. Each
// goes on from what the others kept, and what it finds is what is found anew.
func TestKindsShareAState(t *testing.T) {
	type step struct {
		change map[string]string
		// ask is what is asked, uses or findings, and how the way it is to be known.
		ask, how string
	}
	const uses, findings = "uses", "findings"
	for name, steps := range map[string][]step{
		"findings first": {
			{nil, findings, anew},
			{nil, findings, kept},
			{nil, uses, edited},
			{nil, uses, kept},
			{nil, findings, kept},
			{called("string"), findings, renewed},
			{nil, findings, renewed},
			{nil, findings, kept},
			{nil, uses, edited},
			{nil, uses, edited},
			{nil, uses, kept},
			{nil, findings, kept},
			{called("bool"), findings, renewed},
			{called("int"), findings, renewed},
		},
		"uses first": {
			{nil, uses, anew},
			{nil, findings, anew},
			{nil, findings, kept},
			{nil, uses, kept},
			{called("string"), uses, edited},
			{nil, uses, edited},
			{nil, uses, kept},
			{nil, findings, renewed},
			{nil, findings, renewed},
			{nil, findings, kept},
			{called("int"), uses, edited},
			{nil, uses, edited},
			{nil, findings, renewed},
			{nil, findings, renewed},
			{nil, findings, kept},
		},
		"two states after the findings": {
			{nil, findings, anew},
			{nil, uses, edited},
			{called("string"), uses, edited},
			{nil, uses, edited},
			{map[string]string{"src/caller2.php": callers(3)["src/caller2.php"]}, uses, edited},
			{nil, uses, edited},
			{nil, uses, kept},
			{nil, findings, renewed},
			{called("bool"), findings, renewed},
			{nil, findings, renewed},
			{nil, findings, kept},
		},
		"findings of a later version than the state": {
			{nil, uses, anew},
			{nil, findings, anew},
			{called("string"), findings, renewed},
			{nil, findings, renewed},
			{nil, findings, kept},
			{map[string]string{"src/caller0.php": "<?php\nfunction caller0(): string { return called(); }\n"}, findings, renewed},
			{called("int"), findings, renewed},
			{nil, findings, renewed},
			{nil, findings, kept},
			{called("string"), uses, edited},
			{nil, uses, edited},
			{nil, findings, renewed},
		},
		"a change that much code rests on": {
			{heavy, uses, anew},
			{nil, findings, anew},
			{called("string"), findings, renewed},
			{nil, findings, kept},
			{nil, uses, edited},
			{nil, uses, kept},
			{nil, findings, kept},
			{called("int"), uses, edited},
			{nil, uses, kept},
			{nil, findings, renewed},
			{nil, findings, kept},
		},
		"another one before the state is as new": {
			{heavy, uses, anew},
			{nil, findings, anew},
			{called("string"), findings, renewed},
			{called("bool"), uses, edited},
			{nil, uses, kept},
			{nil, findings, renewed},
			{nil, findings, kept},
			{nil, uses, kept},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, cache := place(t), t.TempDir()
			write(t, dir, callers(2))
			time.Sleep(settled)
			for i, s := range steps {
				if s.change != nil {
					write(t, dir, s.change)
					time.Sleep(settled)
				}
				what := fmt.Sprintf("step %d, %s", i, s.ask)
				var how string
				if s.ask == uses {
					var err error
					if _, how, err = asked(t, keeperIn(t, cache), dir, workspace.Options{}); err != nil {
						t.Fatal(what, err)
					}
				} else {
					var found map[string]string
					found, how = analysed(t, keeperIn(t, cache), dir)
					wantFound(t, what, dir, found)
				}
				if how != s.how {
					t.Errorf("%s: the project was %s, want %s", what, how, s.how)
				}
			}
			kinds := map[string]int{}
			for path := range keptIn(t, cache) {
				kinds[filepath.Ext(path)]++
			}
			if delete(kinds, ".asked"); len(kinds) != 2 || kinds[".state"] != 1 || kinds[".findings"] != 1 {
				t.Errorf("kept are %v, want one state and the findings", kinds)
			}
		})
	}
}

// TestFindingsLeaveWhatUsesNeed finds something anew after a change that much code rests on. The state with what uses what is
// there as it was, with another one beside it until uses were asked for.
func TestFindingsLeaveWhatUsesNeed(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, heavy)
	time.Sleep(settled)
	uses := func() {
		t.Helper()
		if _, _, err := asked(t, keeperIn(t, cache), dir, workspace.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	states := func() (all []string) {
		for path := range keptIn(t, cache) {
			if ext := filepath.Ext(path); ext == ".state" || ext == ".ahead" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				all = append(all, string(data))
			}
		}
		return all
	}
	uses()
	analysed(t, keeperIn(t, cache), dir)
	before := states()
	if len(before) != 1 {
		t.Fatal(len(before), "states are kept, want 1")
	}
	write(t, dir, called("string"))
	time.Sleep(settled)
	analysed(t, keeperIn(t, cache), dir)
	if after := states(); len(after) != 2 || !slices.Contains(after, before[0]) {
		t.Errorf("%d states are kept after the change, want the one before and another", len(after))
	}
	uses()
	if after := states(); len(after) != 1 || after[0] == before[0] {
		t.Errorf("%d states are kept after uses were asked for, want a newer one", len(after))
	}
	if _, how := analysed(t, keeperIn(t, cache), dir); how != kept {
		t.Errorf("the findings were %s after uses were asked for", how)
	}
}

// TestFindingsOfAnotherState has the state and the findings come from versions that have none in common, as when two processes
// write at once.
func TestFindingsOfAnotherState(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, callers(2))
	time.Sleep(settled)
	analysed(t, keeperIn(t, cache), dir)
	of := func(ext string) string {
		for path := range keptIn(t, cache) {
			if filepath.Ext(path) == ext {
				return path
			}
		}
		t.Fatal("nothing is kept as", ext)
		return ""
	}
	before, err := os.ReadFile(of(".findings"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, called("string"))
	time.Sleep(settled)
	if err := os.Remove(of(".state")); err != nil {
		t.Fatal(err)
	}
	analysed(t, keeperIn(t, cache), dir)
	if err := os.WriteFile(of(".findings"), before, 0o600); err != nil {
		t.Fatal(err)
	}
	found, how := analysed(t, keeperIn(t, cache), dir)
	if how != anew {
		t.Errorf("the findings of another state were %s", how)
	}
	wantFound(t, "another state", dir, found)
	if _, how := analysed(t, keeperIn(t, cache), dir); how != kept {
		t.Errorf("the findings were %s after they were found anew", how)
	}
}

// TestFindingsGoOnFromAnOpenedProject finds something in a project that was only opened before, of which nobody knows what its
// files rest on.
func TestFindingsGoOnFromAnOpenedProject(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, callers(2))
	time.Sleep(settled)
	opened, err := keeperIn(t, cache).Lasting(composer.OSHost(), dir, workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(opened.KeepOpened(), opened.End()); err != nil {
		t.Fatal(err)
	}
	for _, how := range []string{anew, kept} {
		if _, was := analysed(t, keeperIn(t, cache), dir); was != how {
			t.Errorf("the findings were %s, want %s", was, how)
		}
	}
	write(t, dir, called("string"))
	time.Sleep(settled)
	found, how := analysed(t, keeperIn(t, cache), dir)
	if how != renewed {
		t.Errorf("the findings were %s after an edit", how)
	}
	wantFound(t, "after an edit", dir, found)
}
