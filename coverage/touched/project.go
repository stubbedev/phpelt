package touched

import (
	"errors"
	"io/fs"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/workspace"
)

// OnDisk gives the digests of the files of a system.
func OnDisk(system fs.FS) Disk {
	return func(path string) (d report.Digest, there bool, err error) {
		src, err := hostfs.ReadFile(system, path)
		if errors.Is(err, fs.ErrNotExist) {
			return d, false, nil
		}
		return report.DigestOf(src), err == nil, err
	}
}

// Within is Bound for a project as it is after the change.
func (s *Set) Within(project *workspace.Opened, before Run, ignored func(path string) bool) (*Bounds, error) {
	code := Code{Templates: project.Templates(), Tests: Tests{}, Version: project.Version}
	var err error
	if code.Changes, err = changes.Of(s.Versions, code.Templates, code.Version); err != nil {
		return nil, err
	}
	if err := project.Tests(func(_ tests.Runner, found tests.Table) { code.Tests.Add(found) }); err != nil {
		return nil, err
	}
	return s.Bound(code, before, OnDisk(project.Root.Host.FS), ignored)
}
