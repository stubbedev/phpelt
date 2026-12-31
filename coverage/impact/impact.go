package impact

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/plugins"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/review"
	"github.com/stubbedev/phpelt/workspace"
)

// Effect is what a changed file means for the tests.
type Effect uint8

const (
	// None is of a file that says the same to PHP as before.
	None Effect = iota
	// Ignored is of a file that the user says no test depends on.
	Ignored
	// Functions is of a file in which only the bodies of functions changed.
	Functions
	// WholeFile is of a file that is gone.
	WholeFile
	// Tests is of a file that has tests.
	Tests
	// NewFile is of a file that was not there before.
	NewFile
	// NeverLoaded is of a file that the run looked for, and that no test ran.
	NeverLoaded
	// Used is of a file that the run did not look at, whose tests are those that lead to it.
	Used
	// Every is of a file that may have any test do something else.
	Every
	effects
)

var effectTexts = [effects]string{
	None: "none", Ignored: "ignored", Functions: "functions", WholeFile: "whole file", Tests: "tests", NewFile: "new file",
	NeverLoaded: "never loaded", Used: "used", Every: "every test",
}

func (e Effect) String() string { return effectTexts[e] }

// MarshalText writes it as it is shown.
func (e Effect) MarshalText() ([]byte, error) { return []byte(e.String()), nil }

// Function is a function whose body changed, by its lines before the change, and what the tests ran of it.
type Function struct {
	review.Code
	review.Lines
	Ran      Count `json:"lines"`
	Outcomes Count `json:"outcomes"`
	// Tests are how many tests ran it, or lead to it in the code.
	Tests int `json:"tests"`
	// Outside is what ran it other than a test.
	Outside []string `json:"outside,omitzero"`
}

// File is a file that changed, what that means, and why every test has to run for it if it is so.
type File struct {
	Path string `json:"path"`
	// Change is what happened to it: it was added, removed or changed.
	Change    string     `json:"change"`
	Effect    Effect     `json:"effect"`
	Why       string     `json:"why,omitzero"`
	Functions []Function `json:"functions,omitzero"`
	// Tests are how many tests are selected for it.
	Tests int `json:"tests"`
}

// Selection is what to run for a change.
type Selection struct {
	// Every tells that all tests have to run, for the reasons in Why and in the files.
	Every bool     `json:"every"`
	Why   []string `json:"why"`
	// Tests are the names of the tests to run, without those of a class of Classes, of which all run.
	Tests   []string `json:"tests"`
	Classes []string `json:"classes"`
	Files   []File   `json:"files"`
	// Uses is what uses the members that changed, where there is no report to tell what ran them.
	Uses *review.Uses `json:"uses,omitzero"`
	// filters is what a filter matches the tests by, and the classes, by their names here.
	filters map[string]tests.ID
	// chosen has what is selected of each test of the suite, and known those that the report has.
	chosen, known []bool
	suite         *suite
}

// Question is what to select tests for.
type Question struct {
	*change.Change
	// Before and After give the project on both sides of the change.
	Before, After func() (*workspace.Opened, error)
	// Project is the directory of the project, and Ignored tells of a file that no test depends on.
	Project string
	Ignored func(path string) bool
	// WholeFiles selects also what ran any part of a file that changed.
	WholeFiles bool
}

// Select gives the tests that a change can reach by a report.
func Select(ctx context.Context, q Question, b *Baseline) (*Selection, error) {
	now, err := versionOf(q.After)
	if err != nil {
		return nil, err
	}
	suite := now.suite
	s := &selector{Question: q, version: now, base: b, tested: make([]int, len(b.tests.Names())), ran: make([]bool, len(b.tests.Names())), run: make([]bool, len(suite.tests)), classes: map[string]struct{}{}}
	for i, subject := range b.tests.Names() {
		s.tested[i] = unseen
		if id, ok := suite.id(subject.Name); ok {
			if at, there := suite.at[id]; there {
				s.tested[i] = at
			}
		}
	}
	s.cached = change.Below(q.Project, suite.cached)
	s.former = sync.OnceValues(func() (version, error) { return versionOf(q.Before) })
	if err := s.members(); err != nil {
		return nil, err
	}
	result := &Selection{Why: []string{}, Tests: []string{}, Classes: []string{}, Files: []File{}}
	if len(q.Paths()) > 0 {
		if err := s.trust(result); err != nil {
			return nil, err
		}
	}
	for _, path := range q.Paths() {
		f, err := s.file(ctx, path)
		if err != nil {
			return nil, err
		}
		result.Every = result.Every || f.Effect == Every
		s.affects = s.affects || f.Effect != None && f.Effect != Ignored
		result.Files = append(result.Files, f)
	}
	if !result.Every {
		s.name(result)
	}
	return result, nil
}

// WithoutReport selects every test, and tells what uses the members that changed.
func WithoutReport(ctx context.Context, q Question) (*Selection, error) {
	result := &Selection{Why: []string{}, Tests: []string{}, Classes: []string{}, Files: []File{}}
	q.Leave(q.Ignored)
	if len(q.Paths()) == 0 {
		return result, nil
	}
	uses, err := review.OfChange(ctx, q.Before, q.After, q.Change, 0)
	if err != nil {
		return nil, err
	}
	result.Every, result.Uses = true, uses
	result.Why = append(result.Why, "there is no report that tells what the tests ran")
	return result, nil
}

// side is one version of a file that changed, with the members that differ in it.
type side struct {
	source  *plugins.Source
	members []changes.Member
}

type changed struct {
	before, after side
	// all has the changes of members that lie in the file, on either side.
	all    []changes.Change
	unread string
}

// version is the project on one side of the change, with its tests.
type version struct {
	*workspace.Opened
	suite *suite
	graph *session.Graph
}

func versionOf(open func() (*workspace.Opened, error)) (version, error) {
	at, err := open()
	if err != nil {
		return version{}, err
	}
	suite, err := suiteOf(at.Session)
	return version{at, suite, at.Graph()}, err
}

const unseen = -1

type selector struct {
	Question
	// version is the project after the change.
	version
	base *Baseline
	// cached tells of a file that a runner writes itself.
	cached func(path string) bool
	// former gives the project before the change once it is asked for.
	former func() (version, error)
	files  map[string]*changed
	// tested has the test of the code that each test of the report is, or unseen.
	tested []int
	// run are the selected tests of the code, ran those of the report that the code does not have, and
	// classes those of which everything runs.
	run, ran []bool
	classes  map[string]struct{}
	affects  bool
}

func (s *selector) members() error {
	s.files = map[string]*changed{}
	for _, f := range s.Files {
		s.files[change.Path(f)] = &changed{before: side{source: f.Before}, after: side{source: f.After}}
	}
	for _, f := range s.Unread {
		s.files[f.Path] = &changed{unread: f.Why}
	}
	found, err := changes.Of(s.Files, s.Templates(), s.Version)
	if err != nil {
		return err
	}
	for _, c := range found {
		if !c.Added() {
			f := s.files[c.Before.Path]
			f.before.members = append(f.before.members, c.Before)
			f.all = append(f.all, c)
		}
		if !c.Removed() {
			f := s.files[c.After.Path]
			f.after.members = append(f.after.members, c.After)
			if c.Added() || c.Before.Path != c.After.Path {
				f.all = append(f.all, c)
			}
		}
	}
	return nil
}

func (s *selector) shown(path string) string {
	if below, err := filepath.Rel(s.Project, path); err == nil {
		path = below
	}
	return filepath.ToSlash(path)
}

func (c *changed) what() string {
	switch {
	case c.unread == "" && c.before.source == nil:
		return "added"
	case c.unread == "" && c.after.source == nil:
		return "removed"
	}
	return "changed"
}

// file decides what a changed file means, and selects its tests.
func (s *selector) file(ctx context.Context, path string) (File, error) {
	c := s.files[path]
	f := File{Path: s.shown(path), Change: c.what()}
	if s.Ignored(path) || s.cached(path) {
		f.Effect = Ignored
		return f, nil
	}
	before := s.selected()
	why, err := s.decide(ctx, path, c, &f)
	if err != nil {
		return f, err
	}
	if why != "" {
		f.Effect, f.Why = Every, why
	}
	if known := s.base.files[path]; s.WholeFiles && known != nil && f.Effect != Every {
		if len(known.by) == 0 {
			f.Effect, f.Why = Every, "the report has it and no test that ran a line of it, so which load it is not known"
		} else if why := s.hit(known.by); why != "" {
			f.Effect, f.Why = Every, f.Path+" "+why
		}
	}
	f.Tests = s.selected() - before
	return f, nil
}

// selected counts the tests that are selected so far.
func (s *selector) selected() (n int) {
	for i := range s.run {
		if s.runs(i) {
			n++
		}
	}
	for _, is := range s.ran {
		if is {
			n++
		}
	}
	return n
}

// decide selects the tests that a file reaches, and gives the reason where it may be any.
func (s *selector) decide(ctx context.Context, path string, c *changed, f *File) (why string, err error) {
	known := s.base.files[path]
	if c.unread == "" && c.after.source == nil && s.analysed(path, c) {
		former, err := s.former()
		if err != nil {
			return "", err
		}
		if former.suite.declares(path) {
			f.Effect = Tests
			return s.leading(ctx, path, c, f)
		}
	}
	switch {
	case c.unread != "":
		return "what changed in it is not known, as " + c.unread, nil
	case !s.analysed(path, c):
		return "it is no code of the project, and what depends on it is not known", nil
	case len(c.all) == 0:
		return "", nil
	case s.suite.declares(path):
		return s.tests(ctx, path, c, f)
	case known != nil && c.after.source == nil:
		f.Effect = WholeFile
		if why := s.hit(known.by); why != "" {
			return "it " + why, nil
		}
		return s.leading(ctx, path, c, f)
	case known != nil:
		return s.functions(ctx, known, c, f)
	case c.after.source != nil && c.before.source != nil && s.base.measures(path, s.Project) && bodies(c.all):
		f.Effect = NeverLoaded
		return "", nil
	}
	f.Effect = Used
	if c.before.source == nil {
		f.Effect = NewFile
	}
	return s.leading(ctx, path, c, f)
}

// analysed tells whether the project was asked about a file, on a side that has it.
func (s *selector) analysed(path string, c *changed) bool {
	if c.after.source != nil {
		return slices.Contains(s.version.Files(), path)
	}
	return filepath.Ext(path) == phpExtension && s.Ours(path)
}

const phpExtension = ".php"

func (s *selector) tests(ctx context.Context, path string, c *changed, f *File) (why string, err error) {
	f.Effect = Tests
	for i, test := range s.suite.tests {
		if test.File == path {
			s.whole(i)
		}
	}
	for _, m := range c.after.members {
		for _, i := range s.suite.of(m.Code) {
			s.whole(i)
		}
	}
	return s.leading(ctx, path, c, f)
}

// whole selects all tests of the class of one.
func (s *selector) whole(test int) {
	s.classes[s.suite.tests[test].Class] = struct{}{}
	s.run[test] = true
}

// bodies tells whether nothing but the bodies of functions changed.
func bodies(all []changes.Change) bool {
	return !slices.ContainsFunc(all, func(c changes.Change) bool { return !body(c) })
}

func body(c changes.Change) bool {
	return c.Parts == changes.Body && (c.After.Symbol.Kind == session.SymbolMethod || c.After.Symbol.Kind == session.SymbolFunction)
}

// functions selects what ran the functions whose bodies changed.
func (s *selector) functions(ctx context.Context, known *ran, c *changed, f *File) (why string, err error) {
	f.Effect = Functions
	for _, one := range c.all {
		if !body(one) {
			return declared(one), nil
		}
	}
	lines := ast.NewLines(c.before.source.Src)
	for _, one := range c.all {
		first, _ := lines.Position(one.Before.Span.Start)
		last, _ := lines.Position(one.Before.Span.End)
		by, ran, outcomes := known.between(uint32(first+1), uint32(last+1))
		symbol := one.Before.Symbol
		fn := Function{Kind: symbol.Kind.String(), Name: symbol.Qualified(), Path: f.Path, First: first + 1, Last: last + 1, Ran: ran, Outcomes: outcomes}
		if ran.Total == 0 {
			return "the report has no line of " + fn.Name, nil
		}
		before := s.selected()
		if why := s.hit(by); why != "" {
			return fn.Name + " " + why, nil
		}
		for _, hit := range by {
			if subject := s.base.tests.At(hit); subject.Kind != report.Test {
				fn.Outside = append(fn.Outside, subject.String())
			}
		}
		if err := s.callers(ctx, one.After.Code); err != nil {
			return "", err
		}
		fn.Tests = s.selected() - before
		f.Functions = append(f.Functions, fn)
	}
	return "", nil
}

// declared says why a change of more than a body may be seen by any test.
func declared(c changes.Change) string {
	of := c.Now().Symbol
	name := of.Kind.String() + " " + of.Qualified()
	switch {
	case of == (session.Symbol{}):
		return "its code outside of functions changed, and what that reaches is not known"
	case c.Added():
		return "the " + name + " is new, and what runs in its place or looks for it is not known"
	case c.Removed():
		return "the " + name + " is gone, and what runs in its place or looks for it is not known"
	}
	return "the " + c.Parts.String() + " of the " + name + " changed, and no report tells which tests see that"
}

// callers selects the tests that lead to a function in the code. The report has those that ran it, but for
// what it could not follow, as another process.
func (s *selector) callers(ctx context.Context, of session.Code) error {
	found, err := s.graph.To(ctx, session.Limit{}, of)
	if err != nil {
		return err
	}
	for _, step := range found.Steps {
		if step.Certainty < session.ByName {
			for _, i := range s.suite.of(step.Code) {
				s.run[i] = true
			}
		}
	}
	return nil
}

// hit selects what ran something, and tells why it may be any test.
func (s *selector) hit(by report.Hits) (why string) {
	for _, hit := range by {
		switch subject := s.base.tests.At(hit); subject.Kind {
		case report.Test:
			if at := s.tested[hit]; at != unseen {
				s.run[at] = true
			} else {
				s.ran[hit] = true
			}
		case report.Providers, report.ClassSetup:
			s.classes[subject.Name] = struct{}{}
		case report.Bootstrap:
			why = "ran before the first test, so any may depend on it"
		case report.BetweenTests:
			why = "ran between tests, and which of them had it run is not known"
		}
	}
	return why
}

// leading selects the tests that lead to a file by the code: those that name something of it, and those
// that ran code that does.
func (s *selector) leading(ctx context.Context, path string, c *changed, f *File) (why string, err error) {
	if c.after.source != nil {
		if why, err = s.leadingIn(ctx, s.version, path, c.after, f.Effect); why != "" || err != nil {
			return why, err
		}
	}
	if c.before.source == nil || bodies(c.all) {
		return "", nil
	}
	former, err := s.former()
	if err != nil {
		return "", err
	}
	return s.leadingIn(ctx, former, path, c.before, f.Effect)
}

func (s *selector) leadingIn(ctx context.Context, in version, path string, of side, effect Effect) (why string, err error) {
	template := in.Templates().Of(path) != nil
	loose := !template && slices.ContainsFunc(of.members, func(m changes.Member) bool { return m.Symbol == (session.Symbol{}) })
	if loose && effect != Tests && effect != WholeFile {
		return "its code outside of functions changed, and what that reaches is not known", nil
	}
	found, err := in.graph.Dependents(ctx, func(code session.Code) bool { return !s.told(code) }, path)
	if err != nil {
		return "", err
	}
	// seen tells of each step whether every use on the way is known to lead there.
	seen, reached := make([]bool, len(found)), false
	for i, d := range found {
		seen[i] = d.Why == 0 && (i == d.By || seen[d.By])
		where := s.shown(d.Path)
		known := s.base.files[d.Path]
		if known != nil && i > 0 {
			reached = reached || seen[i]
			if why := s.hit(known.by); why != "" {
				return where + " needs it and " + why, nil
			}
		}
		if s.told(d.Code) && i > 0 {
			continue
		}
		tests := in.suite.of(d.Code)
		for _, test := range tests {
			reached = reached || seen[i]
			if at, still := s.suite.at[in.suite.tests[test].Whole()]; still {
				s.run[at] = true
			}
		}
		switch {
		case in.suite.unnamed(d.Path):
			return "which tests there are in " + where + " is not known", nil
		case len(tests) > 0:
		case d.Outside && (known == nil || i > 0):
			return where + " runs without a call in the code, so any test may have it run", nil
		case i > 0 && known == nil && d.Symbol == (session.Symbol{}) && in.Templates().Of(d.Path) == nil:
			return where + " needs it, and which tests load that is not known", nil
		}
	}
	if !reached && effect == Used {
		return "no test is seen to lead to it", nil
	}
	if !reached && effect == NewFile {
		return "nothing is seen to use it, so it may be found by its place or by what it is", nil
	}
	return "", nil
}

// told tells whether the report has all tests that ran some code. A class may be used without a line of its
// file: a member that it inherits, or a constant.
func (s *selector) told(code session.Code) bool {
	runs := code.Symbol.Kind == session.SymbolMethod || code.Symbol.Kind == session.SymbolFunction || code.Symbol == (session.Symbol{})
	return runs && s.base.files[code.Path] != nil
}

// trust has every test run where the report has one that the code did not have before the change either: what
// is not seen as a test there would be left out.
func (s *selector) trust(result *Selection) error {
	for i, subject := range s.base.tests.Names() {
		if s.tested[i] != unseen {
			continue
		}
		before, err := s.former()
		if err != nil {
			return err
		}
		id, read := before.suite.id(subject.Name)
		if _, had := before.suite.at[id]; !read || !had {
			result.Every = true
			result.Why = append(result.Why, "the report has "+subject.Name+", which is not found to be a test: are the packages of the project installed?")
			return nil
		}
	}
	return nil
}

// name writes what was selected into a result, with the tests that the report does not tell of and those
// that a selected test needs.
func (s *selector) name(result *Selection) {
	if s.affects {
		s.unknown()
	}
	for i, is := range s.ran {
		if at := s.tested[i]; is && at != unseen {
			result.Tests = append(result.Tests, s.suite.tests[at].Member())
		}
	}
	result.suite, result.chosen, result.known = s.suite, make([]bool, len(s.suite.tests)), make([]bool, len(s.suite.tests))
	for _, at := range s.tested {
		if at != unseen {
			result.known[at] = true
		}
	}
	result.filters = make(map[string]tests.ID, len(s.suite.tests))
	for _, test := range s.suite.tests {
		result.filters[test.Member()] = test.Filter
		result.filters[test.Class] = tests.ID{Class: test.Filter.Class}
	}
	s.need()
	if path, is := s.suite.needy(s.runs); is {
		result.Every = true
		result.Why = append(result.Why, "which tests those in "+s.shown(path)+" need is not known")
	}
	for i, is := range s.run {
		if is {
			result.Tests = append(result.Tests, s.suite.tests[i].Member())
		}
		result.chosen[i] = s.runs(i)
	}
	for class := range s.classes {
		result.Classes = append(result.Classes, class)
	}
	result.Tests = slices.DeleteFunc(result.Tests, func(name string) bool {
		class, _, _ := strings.Cut(name, scope)
		_, whole := s.classes[class]
		return whole
	})
	for _, list := range []*[]string{&result.Tests, &result.Classes} {
		slices.SortFunc(*list, cmp.Compare)
		*list = slices.Compact(*list)
	}
}

const scope = "::"

// unknown selects the tests of which the report has nothing: they are new, did not end well then, or
// did not run any code that was looked at and may read it instead.
func (s *selector) unknown() {
	told := make([]bool, len(s.suite.tests))
	for _, file := range s.base.files {
		for _, hit := range file.by[:s.base.tests.Count(file.by)] {
			if at := s.tested[hit]; at != unseen {
				told[at] = true
			}
		}
	}
	for i, is := range told {
		s.run[i] = s.run[i] || !is
	}
}

// need selects what the selected tests need to have run before, and what needs these.
func (s *selector) need() {
	for again := true; again; {
		again = false
		for i, test := range s.suite.tests {
			for _, need := range test.Needs {
				for j, other := range s.suite.tests {
					if other.Class != need.Class || need.Name != "" && other.Name != need.Name {
						continue
					}
					if s.runs(i) != s.runs(j) {
						s.run[i], s.run[j], again = true, true, true
					}
				}
			}
		}
	}
}

func (s *selector) runs(test int) bool {
	_, whole := s.classes[s.suite.tests[test].Class]
	return whole || s.run[test]
}
