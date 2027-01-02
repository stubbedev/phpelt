// Package change reads what differs between two versions of a project: from a diff, or from git.
package change

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/plugins"

	"github.com/stubbedev/phpelt/internal/git"
)

// Unread is a file that differs and of which nothing more is known.
type Unread struct{ Path, Why string }

// Change is what differs between two versions of the files of a project. Paths are absolute, and
// a file that got another path is one that went and one that came.
type Change struct {
	Files  []changes.File
	Unread []Unread
	// Base and Head are the commits that git compared. Without a Head the version after the change is
	// that of the disk.
	Base, Head string

	disk fs.FS
	// before and after are what the versions have in place of the files on disk.
	before, after overlay
}

// Before gives the files as they were before the change.
func (c *Change) Before() fs.FS { return lay(c.disk, c.before) }

// Kept tells whether a file before the change is the one on disk.
func (c *Change) Kept(path string) bool {
	_, other := c.before[path]
	return !other
}

// After gives the files as they are after the change.
func (c *Change) After() fs.FS {
	if c.OnDisk() {
		return c.disk
	}
	return lay(c.disk, c.after)
}

// OnDisk tells whether the files after the change are those on disk.
func (c *Change) OnDisk() bool { return len(c.after) == 0 }

// Paths gives every file that differs, sorted.
func (c *Change) Paths() []string {
	paths := make([]string, 0, len(c.Files)+len(c.Unread))
	for _, f := range c.Files {
		paths = append(paths, Path(f))
	}
	for _, f := range c.Unread {
		paths = append(paths, f.Path)
	}
	slices.Sort(paths)
	return paths
}

// Path gives the path of a file in a Change.
func Path(f changes.File) string {
	if f.After != nil {
		return f.After.Path
	}
	return f.Before.Path
}

// Leave takes files out of what differs, though the versions keep them.
func (c *Change) Leave(out func(path string) bool) {
	c.Files = slices.DeleteFunc(c.Files, func(f changes.File) bool { return out(Path(f)) })
	c.Unread = slices.DeleteFunc(c.Unread, func(f Unread) bool { return out(f.Path) })
}

// From has a file differ from another text than that which it had in the version before the change. Where it still has
// that text, it does not differ.
func (c *Change) From(path, text string) {
	c.before[path] = &text
	c.Files = slices.DeleteFunc(c.Files, func(f changes.File) bool { return Path(f) == path && f.After != nil && f.After.Src == text })
	for i := range c.Files {
		if Path(c.Files[i]) == path {
			c.Files[i].Before = &plugins.Source{Path: path, Src: text}
		}
	}
}

func (c *Change) add(path string, before, after *plugins.Source) {
	if before != nil && after != nil && before.Src == after.Src {
		return
	}
	c.Files = append(c.Files, changes.File{Before: before, After: after})
	if before == nil {
		c.before[path] = nil
	} else {
		c.before[path] = &before.Src
	}
}

func (c *Change) sort() {
	slices.SortFunc(c.Files, func(x, y changes.File) int { return cmp.Compare(Path(x), Path(y)) })
	slices.SortFunc(c.Unread, func(x, y Unread) int { return cmp.Compare(x.Path, y.Path) })
}

func over(disk fs.FS) *Change { return &Change{disk: disk, before: overlay{}, after: overlay{}} }

// FromDiff reads a unified diff that leads to the files on disk, whose paths are relative to a directory
// once strip directories are taken off.
func FromDiff(disk fs.FS, text string, strip int, dir string) (*Change, error) {
	patches, err := changes.ParseDiff(text, strip)
	if err != nil {
		return nil, err
	}
	c := over(disk)
	absolute := func(path string) string { return filepath.Join(dir, filepath.FromSlash(path)) }
	for _, p := range patches {
		if p.Binary {
			c.Unread = append(c.Unread, Unread{absolute(cmp.Or(p.After, p.Before)), "the diff has no text for it"})
		}
	}
	files, err := changes.Files(patches, func(path string) (string, error) { return hostfs.ReadString(disk, absolute(path)) })
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		for _, side := range []*plugins.Source{f.Before, f.After} {
			if side != nil {
				side.Path = absolute(side.Path)
			}
		}
		if f.Before != nil && f.After != nil && f.Before.Path != f.After.Path {
			c.add(f.Before.Path, f.Before, nil)
			c.add(f.After.Path, nil, f.After)
			continue
		}
		c.add(Path(f), f.Before, f.After)
	}
	c.sort()
	return c, nil
}

const noText = "it is a link or another repository"

// Revisions are what git is to compare: the files on disk, or those of Head, with those of the commit
// where that went apart from Base.
type Revisions struct{ Base, Head string }

// here is the commit that the files on disk are made from.
const here = "HEAD"

// FromGit has git compare two versions of the repository that a directory is in. The texts of files that
// are not saved yet, by their path, stand for those on disk.
func FromGit(ctx context.Context, disk fs.FS, dir string, of Revisions, unsaved map[string]string) (*Change, error) {
	r, err := git.Open(ctx, dir)
	if err != nil {
		return nil, err
	}
	if len(unsaved) > 0 {
		texts := overlay{}
		for path, text := range unsaved {
			texts[path] = &text
		}
		disk = lay(disk, texts)
	}
	c := over(disk)
	head, err := r.Commit(ctx, cmp.Or(of.Head, here))
	if err != nil {
		return nil, err
	}
	base := head
	if cmp.Or(of.Base, here) != cmp.Or(of.Head, here) {
		if base, err = r.Commit(ctx, of.Base); err != nil {
			return nil, err
		}
	}
	if c.Base, err = r.Parting(ctx, base, head); err != nil {
		return nil, err
	}
	if of.Head != "" {
		c.Head = head
		if err := c.checkout(ctx, r, head); err != nil {
			return nil, err
		}
	}
	found, err := r.Changed(ctx, c.Base, c.Head)
	if err != nil {
		return nil, err
	}
	err = c.read(ctx, r, found, func(d git.Difference, before, after *plugins.Source) { c.add(d.Path, before, after) })
	if err != nil {
		return nil, err
	}
	if err := c.edited(found, unsaved); err != nil {
		return nil, err
	}
	c.sort()
	return c, nil
}

// edited adds the texts that are not saved of files that are on disk as they were.
func (c *Change) edited(found []git.Difference, unsaved map[string]string) error {
	saved, layers := c.disk.(layered)
	if !layers {
		return nil
	}
	for path, text := range unsaved {
		if slices.ContainsFunc(found, func(d git.Difference) bool { return d.Path == path }) {
			continue
		}
		src, err := hostfs.ReadString(saved.disk, path)
		if errors.Is(err, fs.ErrNotExist) {
			c.add(path, nil, &plugins.Source{Path: path, Src: text})
			continue
		}
		if err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		c.add(path, &plugins.Source{Path: path, Src: src}, &plugins.Source{Path: path, Src: text})
	}
	return nil
}

// checkout lays a commit over the files on disk.
func (c *Change) checkout(ctx context.Context, r git.Repository, head string) error {
	found, err := r.Changed(ctx, head, "")
	if err != nil {
		return err
	}
	for i := range found {
		found[i].After = git.Side{}
	}
	unread := c.Unread
	err = c.read(ctx, r, found, func(d git.Difference, is, _ *plugins.Source) {
		var text *string
		if is != nil {
			text = &is.Src
		}
		c.before[d.Path], c.after[d.Path] = text, text
	})
	c.Unread = unread
	return err
}

// read gives the texts of files that differ. What has none is Unread.
func (c *Change) read(ctx context.Context, r git.Repository, found []git.Difference, take func(d git.Difference, before, after *plugins.Source)) error {
	var blobs []string
	texts := map[string]string{}
	for _, d := range found {
		for _, side := range []git.Side{d.Before, d.After} {
			if side.Text && side.Blob != "" {
				blobs = append(blobs, side.Blob)
			}
		}
	}
	slices.Sort(blobs)
	blobs = slices.Compact(blobs)
	read, err := r.Texts(ctx, blobs)
	if err != nil {
		return err
	}
	for i, blob := range blobs {
		texts[blob] = read[i]
	}
	source := func(path string, side git.Side) (*plugins.Source, error) {
		if !side.There {
			return nil, nil
		}
		if side.Blob != "" {
			return &plugins.Source{Path: path, Src: texts[side.Blob]}, nil
		}
		src, err := hostfs.ReadString(c.disk, path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", path, err)
		}
		return &plugins.Source{Path: path, Src: src}, nil
	}
	for _, d := range found {
		if d.Before.There && !d.Before.Text || d.After.There && !d.After.Text {
			c.Unread = append(c.Unread, Unread{d.Path, noText})
			continue
		}
		before, err := source(d.Path, d.Before)
		if err != nil {
			return err
		}
		after, err := source(d.Path, d.After)
		if err != nil {
			return err
		}
		take(d, before, after)
	}
	return nil
}

// Below tells which paths are, or are below, some files and directories, which are relative to a directory.
func Below(dir string, given []string) func(path string) bool {
	in := make([]string, len(given))
	for i, path := range given {
		if in[i] = filepath.Clean(path); !filepath.IsAbs(path) {
			in[i] = filepath.Join(dir, path)
		}
	}
	return func(path string) bool {
		return slices.ContainsFunc(in, func(given string) bool {
			_, below := hostfs.Within(given, path)
			return below || given == path
		})
	}
}
