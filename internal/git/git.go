// Package git asks the git of the machine for the versions of files.
package git

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stubbedev/phpkit/hostfs"
)

// patience is how long one command of git may take.
const patience = 2 * time.Minute

// Repository is a working tree by its topmost directory.
type Repository struct {
	Dir string
	// asked is the directory that it was opened by, and real the same without symbolic links, which is how
	// git names it.
	asked, real string
}

// Open gives the repository that a directory is in. The paths of files in that directory begin with it.
func Open(ctx context.Context, dir string) (Repository, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Repository{}, err
	}
	out, err := Repository{Dir: dir}.run(ctx, nil, "rev-parse", "--show-toplevel")
	return Repository{filepath.FromSlash(strings.TrimSuffix(string(out), "\n")), dir, real}, err
}

func (r Repository) run(ctx context.Context, in io.Reader, args ...string) ([]byte, error) {
	ctx, stop := context.WithTimeoutCause(ctx, patience, fmt.Errorf("git took longer than %s", patience))
	defer stop()
	args = append([]string{"-C", r.Dir, "--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // Revisions are checked before, and never read as options.
	cmd.Stdin = in
	var told bytes.Buffer
	cmd.Stderr = &told
	out, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return nil, context.Cause(ctx)
	case err != nil:
		return nil, fmt.Errorf("git %s: %w: %s", args[5], err, bytes.TrimSpace(told.Bytes()))
	}
	return out, nil
}

// Commit gives the commit that a revision names.
func (r Repository) Commit(ctx context.Context, revision string) (string, error) {
	out, err := r.run(ctx, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", revision+"^{commit}")
	if exit, is := errors.AsType[*exec.ExitError](err); is && exit.ExitCode() == 1 {
		return "", &NoRevision{revision, r.Dir}
	}
	return strings.TrimSpace(string(out)), err
}

// NoRevision is that a repository does not have a revision.
type NoRevision struct{ Revision, Dir string }

func (n *NoRevision) Error() string { return fmt.Sprintf("%q is no revision of %s", n.Revision, n.Dir) }

const (
	headRef   = "HEAD"
	branches  = "refs/heads/"
	remotes   = "refs/remotes/"
	noBranch  = "[gone]"
	refFields = 4
)

// defaults are the refs that are most likely what branches begin from.
var defaults = [...]string{remotes + "origin/HEAD", remotes + "origin/main", remotes + "origin/master", branches + "main", branches + "master"}

// Beginning gives the ref that the branch here most likely began from: its upstream where that is another branch,
// else the default branch, else its own upstream. It is HEAD where there is none of these.
func (r Repository) Beginning(ctx context.Context) (string, error) {
	out, err := r.run(ctx, nil, "for-each-ref", "--format=%(HEAD)%00%(refname)%00%(upstream)%00%(upstream:track)", branches, defaults[0], defaults[1], defaults[2])
	if err != nil {
		return "", err
	}
	known := map[string]bool{}
	branch, upstream := "", ""
	for line := range strings.Lines(string(out)) {
		is := strings.Split(strings.TrimSuffix(line, "\n"), "\x00")
		if len(is) != refFields {
			return "", fmt.Errorf("git tells %q of a branch", line)
		}
		known[is[1]] = true
		if is[0] == "*" && is[3] != noBranch {
			branch, upstream = strings.TrimPrefix(is[1], branches), is[2]
		}
	}
	if upstream != "" && named(upstream) != branch {
		return upstream, nil
	}
	for _, ref := range defaults {
		if known[ref] {
			return ref, nil
		}
	}
	return cmp.Or(upstream, headRef), nil
}

// named gives the name that a ref has for its branch, which begins with that of the remote for one from there.
func named(ref string) string {
	if name, is := strings.CutPrefix(ref, branches); is {
		return name
	}
	_, name, _ := strings.Cut(strings.TrimPrefix(ref, remotes), "/")
	return name
}

// Parting gives the commit that two others have in common, where the one went apart from the other.
func (r Repository) Parting(ctx context.Context, one, other string) (string, error) {
	if one == other {
		return one, nil
	}
	out, err := r.run(ctx, nil, "merge-base", one, other)
	if exit, is := errors.AsType[*exec.ExitError](err); is && exit.ExitCode() == 1 {
		return "", fmt.Errorf("%s and %s have no commit in common, which a clone that is not whole does not have either", one, other)
	}
	return strings.TrimSpace(string(out)), err
}

// Side is a file in one version: the blob with its text, or none where the text is only on disk.
// There is False where the version has no such file. Text is where it is a file with a text, and Link
// where it is a symbolic link, whose text is where that leads to. Else it is another repository.
type Side struct {
	There, Text, Link bool
	Blob              string
}

// Difference is a file that differs, by its absolute path.
type Difference struct {
	Path          string
	Before, After Side
}

const (
	noBlob     = "0"
	modeNone   = "000000"
	modeFile   = "100"
	modeLink   = "120"
	fieldsRead = 5
)

// Changed gives the files that differ between a commit and another one, or the files on disk where
// that is empty. New files on disk are among them unless git ignores them.
func (r Repository) Changed(ctx context.Context, from, to string) ([]Difference, error) {
	args := []string{"diff-index", "--raw", "-z", "--no-renames", "--no-abbrev", "--ignore-submodules=none", from, "--"}
	if to != "" {
		args = []string{"diff-tree", "-r", "--raw", "-z", "--no-renames", "--no-abbrev", from, to, "--"}
	}
	var unknown []string
	var failed error
	var listing sync.WaitGroup
	if to == "" {
		listing.Go(func() { unknown, failed = r.unknown(ctx) })
	}
	out, err := r.run(ctx, nil, args...)
	listing.Wait()
	if err := cmp.Or(err, failed); err != nil {
		return nil, err
	}
	var all []Difference
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		is := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(is) != fieldsRead {
			return nil, fmt.Errorf("git tells %q of a file that differs", fields[i])
		}
		all = append(all, Difference{r.path(fields[i+1]), side(is[0], is[2]), side(is[1], is[3])})
	}
	for _, name := range unknown {
		path := r.path(name)
		is := Side{There: true}
		if !isRepository(name) {
			found, err := os.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			is.Link = found.Mode()&fs.ModeSymlink != 0
			is.Text = !is.Link
		}
		all = append(all, Difference{Path: path, After: is})
	}
	return all, nil
}

// unknown gives the names of the files on disk that git does not have and does not ignore. One that ends
// in a slash is another repository.
func (r Repository) unknown(ctx context.Context) ([]string, error) {
	return r.listed(ctx, "--others")
}

func (r Repository) listed(ctx context.Context, which ...string) ([]string, error) {
	out, err := r.run(ctx, nil, slices.Concat([]string{"ls-files"}, which, []string{"--exclude-standard", "-z", "--full-name", "--", ":/"})...)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

func isRepository(name string) bool { return strings.HasSuffix(name, "/") }

// Files gives the paths of all files that git has or does not ignore.
func (r Repository) Files(ctx context.Context) (map[string]struct{}, error) {
	names, err := r.listed(ctx, "--cached", "--others")
	paths := make(map[string]struct{}, len(names))
	for _, name := range names {
		paths[r.path(name)] = struct{}{}
	}
	return paths, err
}

// Unknown gives the paths of the files on disk that git does not have and does not ignore.
func (r Repository) Unknown(ctx context.Context) ([]string, error) {
	names, err := r.unknown(ctx)
	names = slices.DeleteFunc(names, isRepository)
	for i, name := range names {
		names[i] = r.path(name)
	}
	return names, err
}

// Patch gives a unified diff without context from where the first revision parted from the second, or
// from the files on disk where that is not given. Its paths are below Dir.
func (r Repository) Patch(ctx context.Context, revisions ...string) (string, error) {
	args := []string{"diff", "--merge-base", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "--find-renames"}
	for _, revision := range revisions {
		commit, err := r.Commit(ctx, revision)
		if err != nil {
			return "", err
		}
		args = append(args, commit)
	}
	out, err := r.run(ctx, nil, append(args, "--")...)
	return string(out), err
}

func (r Repository) path(name string) string {
	path := filepath.Join(r.Dir, filepath.FromSlash(name))
	if below, is := hostfs.Within(r.real, path); is {
		return filepath.Join(r.asked, below)
	}
	return path
}

func side(mode, blob string) Side {
	s := Side{There: mode != modeNone, Text: strings.HasPrefix(mode, modeFile), Link: strings.HasPrefix(mode, modeLink)}
	if strings.Trim(blob, noBlob) != "" {
		s.Blob = blob
	}
	return s
}

// Texts gives the texts of blobs, in their order.
func (r Repository) Texts(ctx context.Context, blobs []string) ([]string, error) {
	if len(blobs) == 0 {
		return nil, nil
	}
	out, err := r.run(ctx, strings.NewReader(strings.Join(blobs, "\n")+"\n"), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	from := bufio.NewReader(bytes.NewReader(out))
	texts := make([]string, len(blobs))
	for i, blob := range blobs {
		head, err := from.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("reading the blob %s: %w", blob, err)
		}
		is := strings.Fields(head)
		size := -1
		if len(is) == 3 {
			if size, err = strconv.Atoi(is[2]); err != nil {
				return nil, fmt.Errorf("reading the blob %s: %w", blob, err)
			}
		}
		if size < 0 {
			return nil, fmt.Errorf("git has no text for the blob %s: %s", blob, strings.TrimSpace(head))
		}
		text := make([]byte, size+1)
		if _, err := io.ReadFull(from, text); err != nil {
			return nil, fmt.Errorf("reading the blob %s: %w", blob, err)
		}
		texts[i] = string(text[:size])
	}
	return texts, nil
}
