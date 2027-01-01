package workspace

import (
	"maps"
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
