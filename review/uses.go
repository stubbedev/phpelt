package review

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/plugins/calling"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/workspace"
)

// Asked is what the uses are of. How is what the change did to it, and Unchanged where there
// is none.
type Asked struct {
	Code
	Lines
	How How `json:"change"`
	// Takes is what does something else as well, as it takes from this: it inherits, overrides or reads it.
	Takes []Taker `json:"takes,omitzero"`

	is session.Code
}

// Taker is a member that takes from one that changed, and how.
type Taker struct {
	Code
	How string `json:"how"`
}

// mostNamed is of how many a use is shown that may be of any of many, as a call on an interface is.
const mostNamed = 8

// Way is one use: what is used, on which line, how sure that is, and what makes it.
type Way struct {
	Of        string `json:"of"`
	Line      int    `json:"line"`
	Certainty string `json:"certainty"`
	// By is written, implied by PHP, or what a framework runs it as, and On what has the framework do so.
	By string `json:"by"`
	On string `json:"on,omitzero"`
	// More counts the others that the same use may be of, which are as far from what was asked about or further.
	More int `json:"more,omitzero"`
}

// User is code that uses what was asked about, by so many uses one after the other as Depth tells. Certainty
// is that of the surest way there. Further tells that what uses it in turn was not looked for.
type User struct {
	Code
	Lines
	Depth     int    `json:"depth"`
	Certainty string `json:"certainty"`
	Further   bool   `json:"further"`
	Uses      []Way  `json:"uses"`
}

// Outer is a place that has a framework run something without any code of the project.
type Outer struct {
	Path string `json:"path"`
	Way
}

// Open is a use of which it is not known what it is of, and which may be of something here.
type Open struct {
	Place
	In  Code   `json:"in"`
	Of  Code   `json:"of"`
	Why string `json:"why"`
}

// Uses are what uses some code, nearest first.
type Uses struct {
	Asked []Asked `json:"asked"`
	Users []User  `json:"users"`
	// Former are what used the members that are gone, as it was before the change.
	Former []User `json:"former"`
	// Outside is what a framework runs without the project asking for it.
	Outside []Outer `json:"outside"`
	Open    []Open  `json:"open"`
	// Unknown are the files that changed and of which nothing tells what they do.
	Unknown []Unknown `json:"unknown"`
	Files   int       `json:"files"`
}

// Unknown is a file that changed and of which nothing tells what that does.
type Unknown struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// Find gives what the user names: a member, a function, a constant or a class as code does, a
// file, or the code at file:line. Paths are relative to a directory.
func Find(at *workspace.Known, dir string, names []string) ([]session.Code, error) {
	var all []session.Code
	for _, name := range names {
		found, err := find(at, dir, name)
		if err != nil {
			return nil, err
		}
		for _, code := range found {
			if !slices.Contains(all, code) {
				all = append(all, code)
			}
		}
	}
	return all, nil
}

func find(at *workspace.Known, dir, name string) ([]session.Code, error) {
	file, line := name, 0
	if before, after, cut := strings.CutLast(name, ":"); cut && !strings.HasSuffix(before, ":") {
		if n, err := strconv.Atoi(after); err == nil {
			file, line = before, n
		}
	}
	path := at.Autoload.Physical(absolute(dir, file))
	if slices.Contains(at.Files(), path) {
		if line == 0 {
			return at.In(path), nil
		}
		return onLine(at, path, name, line)
	}
	if hostfs.IsDir(at.Root.Host.FS, path) {
		return nil, fmt.Errorf("%s is a directory, and not a member or a file", name)
	}
	if _, err := fs.Stat(at.Root.Host.FS, hostfs.Name(path)); err == nil {
		return nil, fmt.Errorf("%s is no code of the project itself", name)
	}
	var found []session.Code
	at.Read(func(in session.Declarations) {
		for _, symbol := range session.Named(in, name) {
			found = append(found, session.Code{Symbol: symbol})
		}
	})
	for i := range found {
		declared, ok := at.Declaration(found[i].Symbol)
		if ok {
			found[i].Path = declared.Path
		}
	}
	if len(found) == 0 {
		return nil, fmt.Errorf("the project has no %s: name a Class::method, Class::$property, Class::CONSTANT, class, function, constant, file or file:line", name)
	}
	return found, nil
}

func onLine(at *workspace.Known, path, name string, line int) ([]session.Code, error) {
	src, err := at.Source(path)
	if err != nil {
		return nil, err
	}
	lines := ast.NewLines(src)
	if line < 1 || line > len(lines) {
		return nil, fmt.Errorf("%s: the file has no such line", name)
	}
	start := lines[line-1]
	text, _, _ := strings.Cut(src[start:], "\n")
	code, err := at.CodeAt(path, start+uint32(len(text)-len(strings.TrimLeft(text, " \t"))))
	return []session.Code{code}, err
}

// OfChange finds what uses the members that a change is of, up to a depth, or at any where that is 0. The project before
// the change is only asked for what used the members that are gone.
func OfChange(ctx context.Context, before, after func() (*workspace.Opened, error), of *change.Change, depth int) (*Uses, error) {
	now, err := after()
	if err != nil {
		return nil, err
	}
	asked, unknown, err := changed(ctx, now, of)
	if err != nil {
		return nil, err
	}
	found, err := Of(ctx, now.Known(), asked, depth)
	if err != nil {
		return nil, err
	}
	found.Unknown = unknown
	gone := slices.DeleteFunc(slices.Clone(asked), func(a Asked) bool { return a.How != Removed })
	if len(gone) == 0 {
		return found, nil
	}
	was, err := before()
	if err != nil {
		return nil, err
	}
	former, err := Of(ctx, was.Known(), gone, depth)
	if err != nil {
		return nil, err
	}
	found.Former = former.Users
	return found, nil
}

// changed gives the members that a change is of, as they are after it or were where they are gone,
// and the files of which nothing tells what the change does.
func changed(ctx context.Context, after *workspace.Opened, of *change.Change) ([]Asked, []Unknown, error) {
	p := looked(after.Known())
	found, err := changes.Of(of.Files, after.Templates(), after.Version)
	if err != nil {
		return nil, nil, err
	}
	effects, err := changes.Affected(ctx, after.Session, found)
	if err != nil {
		return nil, nil, err
	}
	asked, was := make([]Asked, len(found)), formerOf(of)
	known := make(map[session.Code]struct{}, len(found))
	for i, c := range found {
		now := c.Now()
		known[now.Code] = struct{}{}
		at, err := was.lined(p, now, c.Removed())
		if err != nil {
			return nil, nil, err
		}
		asked[i] = Asked{Code: p.code(now.Code), Lines: at, How: howOf(c), is: now.Code}
	}
	for _, e := range effects {
		asked[e.Of].Takes = append(asked[e.Of].Takes, Taker{p.code(e.Code), e.Taking.String()})
	}
	configured, err := changes.Configured(after.Session, of.Files, after.Templates())
	if err != nil {
		return nil, nil, err
	}
	for _, c := range configured {
		if !c.Known {
			continue
		}
		for _, call := range slices.Concat(c.Added, c.Removed) {
			if _, twice := known[call.Runs]; twice {
				continue
			}
			known[call.Runs] = struct{}{}
			at, err := p.whole(call.Runs)
			if err != nil {
				return nil, nil, err
			}
			asked = append(asked, Asked{Code: p.code(call.Runs), Lines: at, is: call.Runs})
		}
	}
	return asked, unknownOf(p, of, configured), nil
}

// unknownOf gives the files of which nothing tells what a change does, by what was read of the configuration in it.
func unknownOf(p *project, of *change.Change, configured []changes.Configuration) []Unknown {
	unknown := []Unknown{}
	for _, f := range of.Unread {
		unknown = append(unknown, Unknown{p.shown(f.Path), f.Why})
	}
	for _, c := range configured {
		if !c.Known {
			unknown = append(unknown, Unknown{p.shown(c.Path), "it is no PHP, and nothing here reads it"})
		}
	}
	return unknown
}

// former has the lines of the files as they were before a change, each found once.
type former struct {
	files map[string]string
	lines map[string]ast.Lines
}

func formerOf(of *change.Change) former {
	f := former{make(map[string]string, len(of.Files)), map[string]ast.Lines{}}
	for _, file := range of.Files {
		if file.Before != nil {
			f.files[file.Before.Path] = file.Before.Src
		}
	}
	return f
}

// lined gives the lines of a member in the version that has it.
func (f former) lined(p *project, m changes.Member, gone bool) (Lines, error) {
	if !gone {
		return p.span(m.Path, m.Span)
	}
	lines, known := f.lines[m.Path]
	if !known {
		src, changed := f.files[m.Path]
		if !changed {
			return Lines{}, fmt.Errorf("%s is of no file that changed", m.Path)
		}
		lines = ast.NewLines(src)
		f.lines[m.Path] = lines
	}
	first, _ := lines.Position(m.Span.Start)
	last, _ := lines.Position(m.Span.End)
	return Lines{p.shown(m.Path), first + 1, last + 1}, nil
}

// Named makes code that is there what the uses are of.
func Named(at *workspace.Known, codes []session.Code) ([]Asked, error) {
	p := looked(at)
	asked := make([]Asked, len(codes))
	for i, code := range codes {
		lines, err := p.whole(code)
		if err != nil {
			return nil, err
		}
		asked[i] = Asked{Code: p.code(code), Lines: lines, is: code}
	}
	return asked, nil
}

// Of finds what uses what was asked about, up to a depth, or at any where that is 0.
func Of(ctx context.Context, at *workspace.Known, asked []Asked, depth int) (*Uses, error) {
	u := &Uses{Asked: asked, Users: []User{}, Former: []User{}, Outside: []Outer{}, Open: []Open{}, Unknown: []Unknown{}, Files: len(at.Files())}
	if len(asked) == 0 {
		return u, nil
	}
	p := looked(at)
	codes := make([]session.Code, len(asked))
	for i, a := range asked {
		codes[i] = a.is
	}
	found, err := p.To(ctx, session.Limit{Depth: depth}, codes...)
	if err != nil {
		return nil, err
	}
	names := make([]Code, len(found.Steps))
	ways := make([][]Way, len(found.Steps))
	for i, step := range found.Steps {
		names[i] = p.code(step.Code)
	}
	for a, more := range found.Nearest(mostNamed) {
		place, err := p.place(a.Location)
		if err != nil {
			return nil, err
		}
		way := wayOf(a, names[a.To].Name, place.Line)
		way.More = more
		if a.From == session.Outside {
			u.Outside = append(u.Outside, Outer{place.Path, way})
			continue
		}
		if (a.From != a.To || more > 0) && !slices.Contains(ways[a.From], way) {
			ways[a.From] = append(ways[a.From], way)
		}
	}
	for i, step := range found.Steps {
		if step.Depth == 0 {
			continue
		}
		lines, err := p.whole(step.Code)
		if err != nil {
			return nil, err
		}
		slices.SortStableFunc(ways[i], func(x, y Way) int { return cmp.Or(cmp.Compare(x.Line, y.Line), cmp.Compare(x.Of, y.Of)) })
		u.Users = append(u.Users, User{names[i], lines, step.Depth, step.Certainty.String(), step.Beyond, ways[i]})
	}
	slices.SortStableFunc(u.Users, func(x, y User) int {
		return cmp.Or(cmp.Compare(x.Depth, y.Depth), cmp.Compare(x.Path, y.Path), cmp.Compare(x.First, y.First), x.compare(y.Code))
	})
	return u, p.unresolved(u, found, names)
}

func wayOf(a session.Arrival, of string, line int) Way {
	way := Way{Of: of, Line: line, Certainty: a.Certainty.String(), By: a.By.String()}
	if a.By == session.Framework {
		way.By, way.On = run(a.Kind, a.On)
	}
	return way
}

// run writes what a framework runs something as, and what has it do so.
func run(kind calling.Kind, on calling.Subject) (by, of string) {
	if on != (calling.Subject{}) {
		of = on.String()
	}
	return kind.String(), of
}

// unresolved adds each use that may be of one of the steps once, for the nearest of them.
func (p *project) unresolved(u *Uses, found session.Callers, names []Code) error {
	type use struct {
		session.Location
		node ast.NodeID
	}
	seen := map[use]struct{}{}
	for open := range found.NearestOpen() {
		key := use{open.Location, open.Node}
		if _, twice := seen[key]; twice {
			continue
		}
		seen[key] = struct{}{}
		place, err := p.place(open.Location)
		if err != nil {
			return err
		}
		u.Open = append(u.Open, Open{place, p.code(open.From), names[open.To], open.Use.Why.String()})
	}
	slices.SortStableFunc(u.Open, func(x, y Open) int { return cmp.Or(cmp.Compare(x.Path, y.Path), cmp.Compare(x.Line, y.Line)) })
	return nil
}

// Within leaves only the users whose files are among some.
func (u *Uses) Within(has func(path string) bool) {
	u.Users = slices.DeleteFunc(u.Users, func(user User) bool { return !has(user.Path) })
	u.Former = slices.DeleteFunc(u.Former, func(user User) bool { return !has(user.Path) })
	u.Outside = slices.DeleteFunc(u.Outside, func(o Outer) bool { return !has(o.Path) })
	u.Open = slices.DeleteFunc(u.Open, func(o Open) bool { return !has(o.Path) })
}
