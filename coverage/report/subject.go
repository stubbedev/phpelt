package report

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// SubjectKind is what kind of thing ran code: a test, or one of the buckets of what ran outside every
// test.
type SubjectKind uint8

const (
	// Test is a test, named as its runner names it.
	Test SubjectKind = iota
	// Bootstrap is what ran before the first test.
	Bootstrap
	// Providers is what the data providers of a test class ran.
	Providers
	// ClassSetup is what a test class ran before its first test and after its last one.
	ClassSetup
	// BetweenTests is what ran outside every test and every other bucket.
	BetweenTests
)

// bucket is how a bucket is written and shown, and whether it is that of a class.
type bucket struct {
	name, shown string
	class       bool
}

var buckets = [...]bucket{
	Bootstrap:    {name: "bootstrap", shown: "bootstrap"},
	Providers:    {name: "providers", shown: "data providers of ", class: true},
	ClassSetup:   {name: "class_setup", shown: "class setup of ", class: true},
	BetweenTests: {name: "between_tests", shown: "between tests"},
}

// Subject is what ran code. Its name is that of the test, or the test class of a bucket that has one.
type Subject struct {
	Kind SubjectKind
	Name string
}

func (s Subject) String() string {
	if s.Kind == Test {
		return s.Name
	}
	return buckets[s.Kind].shown + s.Name
}

// Class gives the test class that a test or bucket is of, if it is of one.
func (s Subject) Class() string {
	if s.Kind != Test {
		return s.Name
	}
	class, _, method := strings.Cut(s.Name, scope)
	if !method {
		return ""
	}
	return class
}

// shared tells whether what ran was not for some of the tests only, so that all may depend on it.
func (s Subject) shared() bool { return s.Kind == Bootstrap || s.Kind == BetweenTests }

func (s Subject) compare(other Subject) int {
	return cmp.Or(cmp.Compare(s.Kind, other.Kind), strings.Compare(s.Name, other.Name))
}

func newBucket(name string, class *string) (Subject, error) {
	i := slices.IndexFunc(buckets[Bootstrap:], func(b bucket) bool { return b.name == name })
	if i < 0 {
		return Subject{}, fmt.Errorf("%q is no bucket", name)
	}
	kind := Bootstrap + SubjectKind(i)
	switch takes := buckets[kind].class; {
	case takes && (class == nil || *class == ""):
		return Subject{}, fmt.Errorf("the bucket %s names no class", name)
	case takes:
		return Subject{kind, *class}, nil
	case class != nil:
		return Subject{}, fmt.Errorf("the bucket %s has no class, but names one", name)
	}
	return Subject{Kind: kind}, nil
}

// Tests is the table of what ran: the tests, then the buckets, each sorted. Hits are positions in
// it.
type Tests struct {
	all []Subject
	// tests is how many of them are tests.
	tests int
}

// Len gives how many subjects there are.
func (t Tests) Len() int { return len(t.all) }

// At gives the subject that a hit is of.
func (t Tests) At(hit uint32) Subject { return t.all[hit] }

// Names gives the tests, without the buckets.
func (t Tests) Names() []Subject { return t.all[:t.tests:t.tests] }

// Count gives how many of the hits are of tests.
func (t Tests) Count(hits Hits) int {
	n, _ := slices.BinarySearch(hits, uint32(t.tests))
	return n
}

// Outside gives those of the hits that are of buckets.
func (t Tests) Outside(hits Hits) Hits { return hits[t.Count(hits):] }

func (t *Tests) add(s Subject) error {
	if s.Kind == Test && s.Name == "" {
		return errors.New("a test without a name")
	}
	if n := len(t.all); n > 0 && t.all[n-1].compare(s) >= 0 {
		return fmt.Errorf("%q does not come before %q", t.all[n-1], s)
	}
	t.all = append(t.all, s)
	if s.Kind == Test {
		t.tests++
	}
	return nil
}
