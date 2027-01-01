package gate

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/workspace"
)

// Unresolved are places that may use a changed member, of which nothing but the name says that they
// do. They are not checked.
type Unresolved struct {
	Of     string `json:"of"`
	Places int    `json:"places"`
}

// Follow asks for the functions that use what changed as well: what calls or reads a member, what
// takes one from a class above it, and what a framework runs by a file that is no PHP. Only files
// of the project itself are taken in.
func (r *Request) Follow(ctx context.Context, project *workspace.Opened, files []changes.File, limit session.Limit) error {
	s, templates := project.Session, project.Templates()
	changed, err := changes.Of(files, templates, project.Version)
	if err != nil {
		return fmt.Errorf("comparing the versions of the files: %w", err)
	}
	add := func(code session.Code, of string, certainty session.Certainty) {
		if code.Path != "" && project.Ours(code.Path) {
			r.use(User{code, of, certainty}, templates.Of(code.Path) != nil)
		}
	}
	configured, err := changes.Configured(s, files, templates)
	if err != nil {
		return fmt.Errorf("reading what the changed files have frameworks run: %w", err)
	}
	for _, c := range configured {
		for _, call := range slices.Concat(c.Added, c.Kept) {
			add(call.Runs, filepath.Base(c.Path), call.Certainty)
		}
	}
	var roots []session.Code
	for _, c := range changed {
		for _, code := range [...]session.Code{c.Before.Code, c.After.Code} {
			if code != (session.Code{}) && !slices.Contains(roots, code) {
				roots = append(roots, code)
			}
		}
	}
	effects, err := changes.Affected(ctx, s, changed)
	if err != nil {
		return err
	}
	for _, e := range effects {
		certainty := session.Certain
		if e.Taking == changes.MayRead {
			certainty = session.ByName
		}
		add(e.Code, nameOf(changed[e.Of].Now().Code), certainty)
	}
	if len(roots) == 0 {
		return nil
	}
	callers, err := project.Graph().To(ctx, limit, roots...)
	if err != nil {
		return err
	}
	unresolved := map[string]int{}
	for a := range callers.Arrivals() {
		of := nameOf(callers.Steps[a.To].Code)
		switch {
		case a.From == session.Outside:
		case a.Certainty == session.ByName:
			unresolved[of]++
		case callers.Steps[a.From].Depth > callers.Steps[a.To].Depth:
			add(callers.Steps[a.From].Code, of, a.Certainty)
		}
	}
	for open := range callers.Open() {
		unresolved[nameOf(callers.Steps[open.To].Code)]++
	}
	for _, step := range callers.Steps {
		of := nameOf(step.Code)
		if n := unresolved[of]; n > 0 {
			r.Unresolved = append(r.Unresolved, Unresolved{of, n})
			delete(unresolved, of)
		}
	}
	return nil
}

// use asks for the code of a user, in the file that is there already or in another.
func (r *Request) use(user User, template bool) {
	i := slices.IndexFunc(r.Files, func(w Wanted) bool { return w.Path == user.Path })
	if i < 0 {
		i = len(r.Files)
		r.Files = append(r.Files, Wanted{Path: user.Path, Was: user.Path, Template: template})
	}
	if !slices.Contains(r.Files[i].Users, user) {
		r.Files[i].Users = append(r.Files[i].Users, user)
	}
}

// nameOf names a member, and the code of a file by the file.
func nameOf(code session.Code) string {
	if name := code.Symbol.Qualified(); name != "" {
		return name
	}
	return filepath.Base(code.Path)
}
