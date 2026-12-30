package workspace

import (
	"errors"
	"fmt"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/token"
)

// Options are what the user chooses for how a project is analysed.
type Options struct {
	// PHPVersion is that of composer.json when it is empty.
	PHPVersion string `json:"phpVersion"`
	// Level is that of PHPStan, from 0 to 10.
	Level *uint8 `json:"level"`
	// Strict, Psalm and Proof add the rules of phpstan-strict-rules, those only Psalm has, and
	// those that ask for a proof that nothing fails.
	Strict bool `json:"strict"`
	Psalm  bool `json:"psalm"`
	Proof  bool `json:"proof"`
	// InferUndeclared reads the types that code does not declare from its bodies.
	InferUndeclared *bool `json:"inferUndeclared"`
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

func (o Options) config() analyzer.Config {
	level := analyzer.DefaultLevel
	if o.Level != nil {
		level = analyzer.Level(*o.Level)
	}
	cfg := analyzer.Configure(level)
	if o.Strict {
		cfg.EnableStrictRules()
	}
	if o.Psalm {
		cfg.EnablePsalmRules()
	}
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

func (o Options) version(host composer.Host, layout composer.Layout) (token.Version, error) {
	if o.PHPVersion != "" {
		return token.ParseVersion(o.PHPVersion)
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
