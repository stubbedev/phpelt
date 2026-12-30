package report

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func testdata(tb testing.TB, name string) string {
	tb.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		tb.Fatal(err)
	}
	return string(src)
}

// cases reads the lines of a file, each of so many fields that are bare or quoted as in Go.
func cases(tb testing.TB, name string, fields int) (all [][]string) {
	tb.Helper()
	for line := range strings.Lines(testdata(tb, name)) {
		var found []string
		for line = strings.TrimSpace(line); line != "" && line[0] != '#'; line = strings.TrimSpace(line) {
			var field string
			if quoted, err := strconv.QuotedPrefix(line); err == nil {
				if field, err = strconv.Unquote(quoted); err != nil {
					tb.Fatal(err)
				}
				line = line[len(quoted):]
			} else {
				field = strings.Fields(line)[0]
				line = line[len(field):]
			}
			found = append(found, field)
		}
		if len(found) == 0 {
			continue
		}
		if len(found) != fields {
			tb.Fatalf("%s: %q has %d fields, not %d", name, found, len(found), fields)
		}
		all = append(all, found)
	}
	if len(all) == 0 {
		tb.Fatalf("%s has no cases", name)
	}
	return all
}

func swap(tb testing.TB, document, from, to string) string {
	tb.Helper()
	if !strings.Contains(document, from) {
		tb.Fatalf("no %q in %s", from, document)
	}
	return strings.Replace(document, from, to, 1)
}
