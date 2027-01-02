package change

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/plugins"

	"github.com/stubbedev/phpelt/internal/git"
)

// Snapshot is what the files of a repository were at some time: those of a commit, but for some, by their
// absolute path.
type Snapshot struct {
	Commit string          `json:"commit"`
	Files  map[string]File `json:"files"`
}

// File is a file in a Snapshot. It is one with a Text unless something else is said of it.
type File struct {
	Gone bool   `json:"gone,omitzero"`
	Text []byte `json:"text,omitzero"`
	// Link is where a symbolic link leads to.
	Link string `json:"link,omitzero"`
	// Repository is another repository, of which it is not known whether it changed.
	Repository bool `json:"repository,omitzero"`
}

func (f File) same(as File) bool {
	return !f.Repository && !as.Repository && f.Gone == as.Gone && f.Link == as.Link && bytes.Equal(f.Text, as.Text)
}

func (f File) source(path string) *plugins.Source {
	if f.Gone {
		return nil
	}
	return &plugins.Source{Path: path, Src: string(f.Text)}
}

// Tree is the files of a repository as they are on disk.
type Tree struct {
	Snapshot
	disk       fs.FS
	repository git.Repository
	// committed has the Files as they are in the commit.
	committed map[string]File
}

// Take reads what the files on disk have other than the last commit of the repository that a directory is in.
func Take(ctx context.Context, disk fs.FS, dir string) (*Tree, error) {
	r, err := git.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	t := &Tree{disk: disk, repository: r}
	if t.Commit, err = r.Commit(ctx, here); err != nil {
		return nil, err
	}
	found, err := r.Changed(ctx, t.Commit, "")
	if err != nil {
		return nil, err
	}
	t.committed, t.Files, err = t.read(ctx, found)
	return t, err
}

// Parted gives the commit where the files here went apart from a revision, and the name of that. An empty one
// is where the branch most likely began.
func (t *Tree) Parted(ctx context.Context, revision string) (from, commit string, err error) {
	if revision == "" {
		if revision, err = t.repository.Beginning(ctx); err != nil {
			return "", "", err
		}
	}
	if commit, err = t.repository.Commit(ctx, revision); err != nil {
		return "", "", err
	}
	commit, err = t.repository.Parting(ctx, commit, t.Commit)
	return revision, commit, err
}

// Seen gives the paths of the files of which git tells when they change.
func (t *Tree) Seen(ctx context.Context) (map[string]struct{}, error) { return t.repository.Files(ctx) }

// Forgotten is that git does not have the commit of a Snapshot any more.
type Forgotten struct{ Commit string }

func (f *Forgotten) Error() string { return "git does not have the commit " + f.Commit + " any more" }

// Since gives what differs from a Snapshot of before. It is Forgotten where that cannot be told any more.
func (t *Tree) Since(ctx context.Context, was Snapshot) (*Change, error) {
	then, now := map[string]File{}, map[string]File{}
	if was.Commit != t.Commit {
		_, err := t.repository.Commit(ctx, was.Commit)
		if _, gone := errors.AsType[*git.NoRevision](err); gone {
			return nil, &Forgotten{was.Commit}
		}
		if err != nil {
			return nil, err
		}
		found, err := t.repository.Changed(ctx, was.Commit, t.Commit)
		if err != nil {
			return nil, err
		}
		if then, now, err = t.read(ctx, found); err != nil {
			return nil, err
		}
	}
	for path, is := range t.committed {
		if _, moved := then[path]; !moved {
			then[path] = is
		}
	}
	maps.Copy(then, was.Files)
	maps.Copy(now, t.Files)
	c := over(t.disk)
	c.Base = was.Commit
	for _, path := range slices.Sorted(maps.Keys(then)) {
		before := then[path]
		after, known := now[path]
		if !known {
			var err error
			if after, err = t.onDisk(path); err != nil {
				return nil, err
			}
		}
		switch {
		case before.same(after):
		case before.Repository || after.Repository || before.Link != "" || after.Link != "":
			c.Unread = append(c.Unread, Unread{path, noText})
		default:
			c.add(path, before.source(path), after.source(path))
		}
	}
	c.sort()
	return c, nil
}

// read gives both sides of files that differ.
func (t *Tree) read(ctx context.Context, found []git.Difference) (before, after map[string]File, err error) {
	var blobs []string
	for _, d := range found {
		for _, side := range [...]git.Side{d.Before, d.After} {
			if side.Blob != "" && (side.Text || side.Link) {
				blobs = append(blobs, side.Blob)
			}
		}
	}
	slices.Sort(blobs)
	blobs = slices.Compact(blobs)
	texts, err := t.repository.Texts(ctx, blobs)
	if err != nil {
		return nil, nil, err
	}
	of := func(path string, side git.Side) (File, error) {
		switch at, _ := slices.BinarySearch(blobs, side.Blob); {
		case !side.There:
			return File{Gone: true}, nil
		case !side.Text && !side.Link:
			return File{Repository: true}, nil
		case side.Blob == "":
			return t.onDisk(path)
		case side.Link:
			return File{Link: texts[at]}, nil
		default:
			return File{Text: []byte(texts[at])}, nil
		}
	}
	before, after = make(map[string]File, len(found)), make(map[string]File, len(found))
	for _, d := range found {
		if before[d.Path], err = of(d.Path, d.Before); err != nil {
			return nil, nil, err
		}
		if after[d.Path], err = of(d.Path, d.After); err != nil {
			return nil, nil, err
		}
	}
	return before, after, nil
}

func (t *Tree) onDisk(path string) (File, error) {
	if to, err := fs.ReadLink(t.disk, hostfs.Name(path)); err == nil {
		return File{Link: filepath.ToSlash(to)}, nil
	}
	text, err := hostfs.ReadFile(t.disk, path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || hostfs.IsDir(t.disk, path) {
		return File{Gone: true}, nil
	}
	if err != nil {
		return File{}, fmt.Errorf("reading %s: %w", path, err)
	}
	return File{Text: text}, nil
}
