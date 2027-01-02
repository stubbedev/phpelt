package workspace

import (
	"maps"
	"path/filepath"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/phpkit/hostfs"
)

// TestOriginKeepsPaths has the text of a path change after each call, as that of a walk does.
func TestOriginKeepsPaths(t *testing.T) {
	const path = "/project/config"
	o := origin{asked: map[string]hostfs.Accesses{}}
	for _, how := range []hostfs.Access{hostfs.Look, hostfs.List} {
		lent := []byte(path)
		o.note(memory.BorrowString(lent), how)
		clear(lent)
	}
	if want := (map[string]hostfs.Accesses{path: hostfs.Look.Alone() | hostfs.List.Alone()}); !maps.Equal(o.asked, want) {
		t.Errorf("%v was asked for, and not %v", o.asked, want)
	}
}

// TestOriginHasNamesThatFit has files come beside what was asked for by a pattern.
func TestOriginHasNamesThatFit(t *testing.T) {
	dir := t.TempDir()
	o := origin{asked: map[string]hostfs.Accesses{}}
	if _, err := hostfs.Matching(o.traced(hostfs.OS()), dir, ".env*"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{".env.local": true, "notes.txt": false, "below/.env": false} {
		if got := o.has(filepath.Join(dir, filepath.FromSlash(name))); got != want {
			t.Errorf("the project may be another with %s: %t, want %t", name, got, want)
		}
	}
}
