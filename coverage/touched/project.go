package touched

import (
	"errors"
	"io/fs"

	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/plugins"
	"github.com/stubbedev/phpkit/tests"
	"github.com/stubbedev/phpkit/token"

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

// Project is what the bounds of a change rest on. Its code is only read for its Tests.
type Project struct {
	Templates plugins.Templates
	Version   token.Version
	Disk      Disk
	Tests     func() (Tests, error)
}

// Opened gives a project of which the code is read.
func Opened(project *workspace.Opened) Project {
	return Project{Templates: project.Templates(), Version: project.Version, Disk: OnDisk(project.Root.Host.FS), Tests: func() (Tests, error) {
		all := Tests{}
		return all, project.Tests(func(_ tests.Runner, found tests.Table) { all.Add(found) })
	}}
}

// Unopened gives a project of which only the configuration is read, and the code by open once that is needed.
func Unopened(layout workspace.Layout, open func() (*workspace.Opened, error)) (Project, error) {
	templates, err := layout.Languages()
	if err != nil {
		return Project{}, err
	}
	return Project{Templates: templates, Version: layout.Version, Disk: OnDisk(layout.Root.Host.FS), Tests: func() (Tests, error) {
		project, err := open()
		if err != nil {
			return nil, err
		}
		return Opened(project).Tests()
	}}, nil
}
