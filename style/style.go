// Package style formats code as the tool does that a project uses for it.
package style

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/format/mago"
	"github.com/stubbedev/phpkit/format/pint"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/workspace"
)

// Formatter is a tool that has a style.
type Formatter string

const (
	Auto Formatter = ""
	Pint Formatter = "pint"
	Mago Formatter = "mago"
	None Formatter = "none"
)

const pintPackage = "laravel/pint"

// Check tells whether there is such a formatter.
func (f Formatter) Check() error {
	switch f {
	case Auto, Pint, Mago, None:
		return nil
	}
	return fmt.Errorf("no such formatter: %q", string(f))
}

// Tool formats the files of a project.
type Tool struct {
	Formatter Formatter
	// Has tells whether the configuration of the tool has it format a file, whose path is that in
	// the project, with slashes.
	Has    func(file string) bool
	Format func(path, src string) (string, error)
}

// Load reads the configuration of a formatter, which for Auto is the one that Of gives.
func Load(l *workspace.Layout, chosen Formatter) (Tool, error) {
	if chosen == Auto {
		chosen = Of(l)
	}
	switch chosen {
	case Mago:
		return loadMago(l)
	case Pint, Auto:
		return loadPint(l)
	case None:
	}
	return Tool{Formatter: None, Has: func(string) bool { return false }, Format: func(_, src string) (string, error) { return src, nil }}, nil
}

// Of gives the tool that the project uses: that which it has a configuration for, or else Pint,
// with its rules for PER where the project does not require Pint.
func Of(l *workspace.Layout) Formatter {
	fsys, dir := l.Root.Host.FS, l.Root.Dir
	if !exists(fsys, filepath.Join(dir, pint.FileName)) {
		for _, name := range []string{mago.FileName, mago.DistFileName} {
			for _, kind := range []string{".toml", ".yaml", ".yml", ".json"} {
				if exists(fsys, filepath.Join(dir, name+kind)) {
					return Mago
				}
			}
		}
	}
	return Pint
}

func exists(fsys fs.FS, path string) bool {
	_, err := fs.Stat(fsys, hostfs.Name(path))
	return err == nil
}

func loadMago(l *workspace.Layout) (Tool, error) {
	cfg, err := mago.Load(l.Root.Host.FS, l.Root.Dir)
	if err != nil {
		return Tool{}, err
	}
	files, err := cfg.Files()
	if err != nil {
		return Tool{}, err
	}
	tool := cfg.Formatter()
	return Tool{Formatter: Mago, Has: func(file string) bool { return len(cfg.Source.Paths) == 0 || files.Has(file) }, Format: tool.Format}, nil
}

func loadPint(l *workspace.Layout) (Tool, error) {
	cfg, err := pintOf(l)
	if err != nil {
		return Tool{}, err
	}
	files, err := cfg.Files()
	if err != nil {
		return Tool{}, err
	}
	tool, err := cfg.Formatter(l.Version)
	if err != nil {
		return Tool{}, err
	}
	return Tool{Formatter: Pint, Has: files.Has, Format: func(path, src string) (string, error) {
		out, err := tool.Format(path, src)
		return out.Source, err
	}}, nil
}

func pintOf(l *workspace.Layout) (pint.Config, error) {
	fsys, dir := l.Root.Host.FS, l.Root.Dir
	cfg, err := pint.Load(fsys, dir)
	if err != nil || exists(fsys, filepath.Join(dir, pint.FileName)) {
		return cfg, err
	}
	installed, err := composer.Installed(fsys, l.Autoload.VendorDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return cfg, err
	}
	for _, p := range installed {
		if p.Name == pintPackage {
			return cfg, nil
		}
	}
	cfg.Preset = pint.PresetPER
	return cfg, nil
}
