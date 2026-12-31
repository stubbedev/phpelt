// Package extension finds out whether a PHP can write coverage reports: whether it loads the
// extension opcov, and whether that writes reports that are read here.
package extension

import (
	"context"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	probeName  = "probe.php"
	scriptName = "doctor.php"
	resultName = "result.json"
	reportName = "report.json"

	private = 0o600
	limit   = time.Minute
	// drained is how long the output of what PHP started is waited for once PHP is done.
	drained = time.Second
)

var (
	//go:embed probe.php
	probe []byte
	//go:embed doctor.php
	script []byte
)

// Finding is what keeps a PHP from writing reports, and what to do about it. The codes are those of
// opcov's documentation.
type Finding struct {
	Code    string `json:"code"`
	Problem string `json:"problem"`
	Fix     string `json:"fix"`
	Link    string `json:"link"`
}

const (
	codeNotLoaded = "extension-not-loaded"
	codeBuild     = "build-mismatch"
	codeVersion   = "version-mismatch"
	codeSelfTest  = "self-test-failed"

	documentation = "https://github.com/stubbedev/opcov/blob/main/docs/troubleshooting.md#"
)

func finding(code, problem, fix string) Finding {
	return Finding{code, problem, fix, documentation + code}
}

// SelfTest is what came of measuring a small file.
type SelfTest uint8

const (
	NotRun SelfTest = iota
	Passed
	Failed
)

var selfTests = []string{NotRun: "not_run", Passed: "passed", Failed: "failed"}

func (s SelfTest) String() string { return selfTests[s] }

// MarshalText writes it as String does.
func (s SelfTest) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Runtime is the PHP that was looked at. What is nil it does not say.
type Runtime struct {
	PHP        string   `json:"php"`
	ThreadSafe bool     `json:"zts"`
	SAPI       string   `json:"sapi"`
	Opcov      *string  `json:"opcov"`
	VM         *string  `json:"vm_kind"`
	Ini        *string  `json:"ini_file"`
	Scanned    []string `json:"scanned_files"`
}

// Checkup is what was found of a PHP.
type Checkup struct {
	Binary string `json:"php_binary"`
	// Runtime is nil where the extension was not loaded.
	Runtime  *Runtime  `json:"runtime"`
	SelfTest SelfTest  `json:"self_test"`
	Findings []Finding `json:"findings"`
	// Output is what PHP printed as it started.
	Output string `json:"startup_output"`
}

// Examine runs a PHP, with its own settings and those given as name=value, on a small file in a directory that
// is removed again. That is made in work, or where the system has such directories if that is empty.
func Examine(ctx context.Context, php, work string, settings ...string) (c Checkup, err error) {
	dir, err := os.MkdirTemp(work, "phpelt-doctor-*")
	if err != nil {
		return c, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	// The extension knows files by their real paths.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return c, err
	}
	for name, src := range map[string][]byte{probeName: probe, scriptName: script} {
		if err := os.WriteFile(filepath.Join(dir, name), src, private); err != nil {
			return c, err
		}
	}
	output, died, err := run(ctx, php, dir, settings)
	if err != nil {
		return c, err
	}
	content, err := os.ReadFile(filepath.Join(dir, resultName))
	if errors.Is(err, fs.ErrNotExist) {
		return c, errors.Join(fmt.Errorf("%s wrote no result, but:\n%s", php, output), died)
	}
	if err != nil {
		return c, err
	}
	var is state
	if err = json.Unmarshal(content, &is); err == nil && is.PHP == "" {
		err = errors.New("it does not name the version of PHP")
	}
	if err != nil {
		return c, fmt.Errorf("reading the result of %s: %w", php, err)
	}
	return is.assess(php, output, func() (measured, error) { return readProbe(dir) }), nil
}

// run gives what PHP printed, and how it ended if that was not well.
func run(ctx context.Context, php, dir string, settings []string) (output string, died, err error) {
	ctx, cancel := context.WithTimeoutCause(ctx, limit, fmt.Errorf("%s was not done within %s", php, limit))
	defer cancel()
	args := make([]string, 0, 2*len(settings)+6)
	for _, setting := range append(slices.Clip(settings), "opcov.enabled=1", "opcov.collect_paths="+dir) {
		args = append(args, "-d", setting)
	}
	args = append(args, filepath.Join(dir, scriptName), filepath.Join(dir, resultName))
	cmd := exec.CommandContext(ctx, php, args...) //nolint:gosec // The user names the PHP.
	cmd.WaitDelay = drained
	raw, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", nil, context.Cause(ctx)
	}
	if _, exited := errors.AsType[*exec.ExitError](err); exited {
		died, err = err, nil
	}
	return strings.ToValidUTF8(string(raw), "\ufffd"), died, err
}
