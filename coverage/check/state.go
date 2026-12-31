// Package check keeps what is known of a project from the last time that a change of it was checked.
//
// It is in a directory of its own. The state names the report that it is of, and takes the place of the one
// before at once, so a check that is ended midway leaves that as it was.
package check

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/run"
	"github.com/stubbedev/phpelt/internal/files"
)

// State is what is known since the last check whose tests passed.
type State struct {
	// Means is how the tests ran.
	Means run.Means `json:"means"`
	// Unseen are the files that the project is set up by and git does not tell of.
	Unseen Marks `json:"unseen"`
	// Installed is the digest of the list of installed packages, which git mostly ignores.
	Installed string `json:"installed"`
	// Ignored are the files and directories that were said to reach no test.
	Ignored []string `json:"ignored"`
	// Caches are what the runners of the project write themselves, which is no change.
	Caches []string `json:"caches"`
	// Passed is the code that the tests passed with.
	Passed change.Snapshot `json:"passed"`
	// Measured is what the report is of, or nil where there is none.
	Measured *Measured `json:"measured,omitzero"`
	// Uncovered tells that Passed was not measured, so that the report is of code before it.
	Uncovered bool `json:"uncovered,omitzero"`
	// Answer is what was told of Passed, or nil where that was not finished.
	Answer *Answer `json:"answer,omitzero"`
}

// Measured is a report with the code that its tests ran.
type Measured struct {
	Report string          `json:"report"`
	Of     change.Snapshot `json:"of"`
}

// Answer is what a check told.
type Answer struct {
	// To is what it answered besides the files: against what they were held, and how it was to be told.
	To   string `json:"to"`
	Out  []byte `json:"out"`
	Err  []byte `json:"err"`
	Exit int    `json:"exit"`
}

const (
	stateFile = "state.json"
	lockFile  = "lock"
	workDir   = "work"
	// ignoreFile has git leave the directory out, wherever it is.
	ignoreFile   = ".gitignore"
	reportPrefix = "report-"
	reportSuffix = ".json"

	private = 0o600
	own     = 0o700
)

// Store is the directory of a state, which is held against other checks until it is closed.
type Store struct {
	dir  string
	lock *os.File
}

// Open waits until no other check uses a directory, and makes it where it is not there. Waiting is called once if
// there is another.
func Open(done <-chan struct{}, dir string, waiting func()) (*Store, error) {
	if err := os.MkdirAll(dir, own); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR, private) //nolint:gosec // The user names the directory.
	if err != nil {
		return nil, err
	}
	s := &Store{dir, lock}
	if err := hold(done, lock, waiting); err != nil {
		return nil, errors.Join(fmt.Errorf("waiting for %s: %w", lock.Name(), err), lock.Close())
	}
	if err := os.WriteFile(filepath.Join(dir, ignoreFile), []byte("*\n"), private); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	// What is there is of a check that was killed, as each one clears up after itself.
	if err := errors.Join(os.RemoveAll(s.Work()), os.Mkdir(s.Work(), own)); err != nil {
		return nil, errors.Join(err, s.Close())
	}
	return s, nil
}

// Work is a directory for what is only there during a check.
func (s *Store) Work() string { return filepath.Join(s.dir, workDir) }

// Close lets go of the directory.
func (s *Store) Close() error { return s.lock.Close() }

// Load gives the state, or nil where there is none.
func (s *Store) Load() (*State, error) {
	src, err := os.ReadFile(filepath.Join(s.dir, stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	state := new(State)
	if err := json.Unmarshal(src, state, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("reading what the last check left: %w", err)
	}
	return state, nil
}

// Path is where a report is.
func (s *Store) Path(report string) string { return filepath.Join(s.dir, report) }

// Report writes a report next to the others. It is only kept once a State that names it is saved.
func (s *Store) Report(to func(io.Writer) error) (name string, err error) {
	file, err := os.CreateTemp(s.dir, reportPrefix+"*"+reportSuffix)
	if err != nil {
		return "", err
	}
	return filepath.Base(file.Name()), errors.Join(files.Buffered(file, to), file.Close())
}

// Save puts a state in place of the one before, and takes away the reports that it does not name.
func (s *Store) Save(state *State) error {
	err := files.Write(filepath.Join(s.dir, stateFile), func(out io.Writer) error {
		return json.MarshalWrite(out, state, json.Deterministic(true))
	})
	if err != nil {
		return err
	}
	return s.clean(state)
}

// clean takes away what checks left that were ended midway, and the reports of before.
func (s *Store) clean(state *State) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		stale := strings.HasPrefix(name, reportPrefix) && (state.Measured == nil || name != state.Measured.Report) || strings.HasPrefix(name, "."+stateFile)
		if stale {
			err = errors.Join(err, os.Remove(filepath.Join(s.dir, name)))
		}
	}
	return err
}
