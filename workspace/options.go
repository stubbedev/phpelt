package workspace

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/settings"
	"github.com/stubbedev/phpkit/token"
)

// Options are what the user chooses for how a project is analysed. What they leave open is as the
// configuration of PHPStan or Psalm in the project has it.
type Options struct {
	// PHPVersion is that of composer.json when nothing else says it.
	PHPVersion string `json:"phpVersion"`
	// Level is that of PHPStan, from 0 to 10.
	Level *uint8 `json:"level"`
	// Strict, Psalm and Proof add the rules of phpstan-strict-rules, those only Psalm has, and
	// those that ask for a proof that nothing fails.
	Strict *bool `json:"strict"`
	Psalm  *bool `json:"psalm"`
	Proof  bool  `json:"proof"`
	// InferUndeclared reads the types that code does not declare from its bodies.
	InferUndeclared *bool `json:"inferUndeclared"`
	// OwnSettings leaves the configuration of PHPStan and Psalm in the project unread.
	OwnSettings bool `json:"ownSettings"`
}

// ErrLevel is given for a level that PHPStan does not have.
var ErrLevel = errors.New("no such level")

// Check tells what is wrong with the options.
func (o Options) Check() error {
	if o.Level != nil && *o.Level > uint8(analyzer.MaxLevel) {
		return fmt.Errorf("%w: %d is above %d", ErrLevel, *o.Level, analyzer.MaxLevel)
	}
	if o.PHPVersion == "" {
		return nil
	}
	_, err := token.ParseVersion(o.PHPVersion)
	return err
}

// settings gives those of the project with the choices of the user over them.
func (o Options) settings(host composer.Host, dir string) (settings.Settings, error) {
	var set settings.Settings
	var err error
	if !o.OwnSettings {
		if set, err = settings.Read(host, dir); errors.Is(err, fs.ErrNotExist) && set.Path == "" {
			err = nil
		}
	}
	if o.Level != nil {
		set.Level, set.HasLevel = analyzer.Level(*o.Level), true
	}
	if o.Strict != nil {
		set.Strict = *o.Strict
	}
	if o.Psalm != nil {
		set.Psalm = *o.Psalm
	}
	return set, err
}

func (o Options) config(set *settings.Settings) analyzer.Config {
	cfg := set.Config(analyzer.DefaultLevel)
	if o.Proof {
		cfg.EnableProofRules()
	}
	if o.InferUndeclared == nil || *o.InferUndeclared {
		cfg.Features |= analyzer.FeatureInferUndeclared
	} else {
		cfg.Features &^= analyzer.FeatureInferUndeclared
	}
	cfg.Pragmas = analyzer.AllPragmas
	return cfg
}

func (o Options) version(host composer.Host, layout composer.Layout, set *settings.Settings) (token.Version, error) {
	if o.PHPVersion != "" {
		return token.ParseVersion(o.PHPVersion)
	}
	if set.HasVersion {
		return set.Version, nil
	}
	manifest, err := hostfs.ReadFile(host.FS, layout.Manifest)
	if err != nil {
		return token.Latest, nil
	}
	version, err := composer.PHPVersion(manifest)
	if errors.Is(err, composer.ErrNoRelease) {
		return token.Latest, nil
	}
	return version, err
}
