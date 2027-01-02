package convert

import (
	"cmp"
	"crypto/sha1" //nolint:gosec // The format has this digest.
	"encoding/hex"
	"io"
	"path"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	xmlExtension = ".xml"

	tagPHPUnit   = "phpunit"
	tagTotals    = "totals"
	tagDirectory = "directory"

	attrHash       = "hash"
	attrPercent    = "percent"
	attrStart      = "start"
	attrExecutable = "executable"
	attrExecuted   = "executed"

	unknownResult = "unknown"
)

var phpunitNamespace = attribute{"xmlns", "https://schema.phpunit.de/coverage/1.0"}

type phpunitFile struct {
	sum  summed
	hash string
}

// phpunitXML writes what PHPUnit writes with --coverage-xml: an index of all directories and files, and
// a document for each file.
func (c *conversion) phpunitXML(from *report.Reader, to Directory) error {
	files, aside, err := accounts(c, from, func(p *sheet[account[phpunitFile]]) error {
		digest := sha1.Sum(p.src) //nolint:gosec // The format has this digest.
		p.of.kept = phpunitFile{p.of.summed, hex.EncodeToString(digest[:])}
		p.text = c.appendPHPUnit(p.text, p)
		return nil
	})
	if err != nil {
		return err
	}
	root, native := rootOf(files, func(f *filed[phpunitFile]) string { return f.disk })
	below := func(disk string) string { return filepath.ToSlash(native(disk)) }
	for i := range files {
		f := &files[i]
		name := below(f.disk)
		err := to.Create(documentOf(name), func(to io.Writer) error {
			x := &xml{buf: []byte(xmlStreamStart), as: stream}
			x.open(tagPHPUnit, phpunitNamespace)
			x.open(tagFile, attribute{attrName, path.Base(name)}, attribute{attrPath, path.Dir("/" + name)}, attribute{attrHash, f.kept.hash})
			if err := x.flush(to); err != nil {
				return err
			}
			if err := aside.copy(to, f.at); err != nil {
				return err
			}
			x.close(tagFile)
			x.close(tagPHPUnit)
			return x.flush(to)
		})
		if err != nil {
			return err
		}
	}
	return to.Create("index"+xmlExtension, func(to io.Writer) error {
		x := &xml{buf: []byte(xmlStreamStart), as: stream}
		x.open(tagPHPUnit, phpunitNamespace)
		x.open(tagProject, attribute{"source", cmp.Or(root, ".")})
		x.open("tests")
		for test, ran := range c.ran {
			if ran {
				x.empty("test", attribute{attrName, c.header.Tests.At(uint32(test)).Name}, attribute{"size", unknownResult}, attribute{"status", unknownResult}, attribute{"time", "0.000000"})
				if err := x.spill(to); err != nil {
					return err
				}
			}
		}
		x.close("tests")
		if err := (&phpunitIndex{x, to, below}).directory("/", files, 0); err != nil {
			return err
		}
		x.close(tagProject)
		x.close(tagPHPUnit)
		return x.flush(to)
	})
}

// documentOf gives the document of a file by its path below the root. A colon would be a drive.
func documentOf(name string) string {
	first, rest, in := strings.Cut(name, "/")
	first = strings.ReplaceAll(first, ":", "_")
	if in {
		first += "/" + rest
	}
	return first + xmlExtension
}

// phpunitIndex writes the directories of the index.
type phpunitIndex struct {
	*xml
	to    io.Writer
	below func(disk string) string
}

// directory writes a directory with the files in it, which are in order, by what of their paths is
// after a part of some length. First come the directories in it.
func (x *phpunitIndex) directory(name string, files []filed[phpunitFile], after int) error {
	var all summed
	for i := range files {
		all.add(&files[i].kept.sum)
	}
	x.open(tagDirectory, attribute{attrName, name})
	x.totals(&all)
	for from := 0; from < len(files); {
		in, _, deeper := strings.Cut(x.below(files[from].disk)[after:], "/")
		end := from + 1
		if !deeper {
			from = end
			continue
		}
		for end < len(files) && strings.HasPrefix(x.below(files[end].disk)[after:], in+"/") {
			end++
		}
		if err := x.directory(in, files[from:end], after+len(in)+1); err != nil {
			return err
		}
		from = end
	}
	for i := range files {
		whole := x.below(files[i].disk)
		if strings.Contains(whole[after:], "/") {
			continue
		}
		x.open(tagFile, attribute{attrName, whole[after:]}, attribute{"href", documentOf(whole)}, attribute{attrHash, files[i].kept.hash})
		x.totals(&files[i].kept.sum)
		x.close(tagFile)
	}
	x.close(tagDirectory)
	return x.spill(x.to)
}

func (x *xml) totals(all *summed) {
	x.open(tagTotals)
	x.empty(tagLines, count("total", all.loc), count("comments", all.comments), count("code", all.loc-all.comments),
		count(attrExecutable, all.lines.total), count(attrExecuted, all.lines.covered), attribute{attrPercent, all.lines.truncated("0")})
	for _, of := range [...]struct {
		name string
		tally
	}{{tagMethods, all.methods}, {"functions", all.functions}, {tagClasses, all.classes}, {"traits", all.traits}} {
		x.empty(of.name, count(attrCount, of.total), count("tested", of.covered), attribute{attrPercent, of.truncated("0")})
	}
	x.close(tagTotals)
}

var unitTags = [...]string{codecoverage.ClassUnit: tagClass, codecoverage.TraitUnit: "trait"}

// appendPHPUnit writes the document of a file but for what is around it, which has its path.
func (c *conversion) appendPHPUnit(buf []byte, p *sheet[account[phpunitFile]]) []byte {
	const depth = 2
	o := &p.of.outline
	x := &xml{buf: buf, depth: depth, as: stream}
	x.totals(&o.summed)
	for i := range o.units {
		u := &o.units[i]
		tag := unitTags[u.Kind]
		x.open(tag, attribute{attrName, u.Name}, count(attrStart, int(u.Start)), count(attrExecutable, u.lines.total),
			count(attrExecuted, u.lines.covered), attribute{attrCrap, shownFloat(numberOf(u.crap()))})
		x.empty("namespace", attribute{attrName, u.Namespace})
		for j := range u.methods {
			m := &u.methods[j]
			x.empty(tagMethod, attribute{attrName, m.Name}, attribute{attrSignature, m.Signature}, count(attrStart, int(m.Start)), count("end", int(m.End)),
				attribute{attrCrap, m.crap()}, count(attrExecutable, m.lines.total), count(attrExecuted, m.lines.covered), attribute{tagCoverage, shownFloat(m.coverage())})
		}
		x.close(tag)
	}
	for i := range o.functions {
		f := &o.functions[i]
		x.empty("function", attribute{attrName, f.Name}, attribute{attrSignature, f.Signature}, count(attrStart, int(f.Start)),
			attribute{attrCrap, f.crap()}, count(attrExecutable, f.lines.total), count(attrExecuted, f.lines.covered), attribute{tagCoverage, shownFloat(f.coverage())})
	}
	x.open(tagCoverage)
	for i := range p.counted {
		line := &p.counted[i]
		if len(line.hits) == 0 {
			continue
		}
		x.open(tagLine, count("nr", int(line.number)))
		for _, test := range line.hits {
			x.empty("covered", attribute{"by", c.header.Tests.At(test).Name}, attribute{attrCount, "1"})
		}
		x.close(tagLine)
	}
	x.close(tagCoverage)
	if !c.WithoutSource {
		x.source(p.src, p.code)
	}
	return x.buf
}

func (x *xml) source(src []byte, code Code) {
	const tag = "source"
	x.open(tag, phpunitNamespace)
	if len(src) > 0 {
		line := 1
		x.open(tagLine, count("no", line))
		for of := range code.Tokens() {
			for ; line < int(of.Line); line++ {
				x.close(tagLine)
				x.open(tagLine, count("no", line+1))
			}
			if of.Text != "" {
				x.text("token", of.Text, attribute{attrName, of.Name})
			}
		}
		x.close(tagLine)
	}
	x.close(tag)
}
