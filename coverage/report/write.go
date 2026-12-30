package report

import (
	"io"
	"strconv"
)

// writer writes a report file by file, always in the newest version and in its canonical form. The
// files come in order.
type writer struct {
	out   io.Writer
	buf   []byte
	files bool
}

func appendText(buf []byte, text string) []byte {
	const hexLower = "0123456789abcdef"
	buf = append(buf, '"')
	from := 0
	for i := range len(text) {
		c := text[i]
		if c >= ' ' && c != '"' && c != '\\' {
			continue
		}
		buf = append(buf, text[from:i]...)
		from = i + 1
		switch c {
		case '"', '\\':
			buf = append(buf, '\\', c)
		case '\b':
			buf = append(buf, `\b`...)
		case '\t':
			buf = append(buf, `\t`...)
		case '\n':
			buf = append(buf, `\n`...)
		case '\f':
			buf = append(buf, `\f`...)
		case '\r':
			buf = append(buf, `\r`...)
		default:
			buf = append(buf, '\\', 'u', '0', '0', hexLower[c>>4], hexLower[c&15])
		}
	}
	return append(append(buf, text[from:]...), '"')
}

// appendName begins a member. The first one of an object has no comma before it.
func appendName(buf []byte, name string) []byte {
	if buf[len(buf)-1] != '{' {
		buf = append(buf, ',')
	}
	return append(appendText(buf, name), ':')
}

func appendNumber(buf []byte, name string, n uint32) []byte {
	return strconv.AppendUint(appendName(buf, name), uint64(n), 10)
}

func appendArray[T any](buf []byte, all []T, one func([]byte, *T) []byte) []byte {
	buf = append(buf, '[')
	for i := range all {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = one(buf, &all[i])
	}
	return append(buf, ']')
}

func appendOf[T any](to func([]byte, T) []byte) func([]byte, *T) []byte {
	return func(buf []byte, v *T) []byte { return to(buf, *v) }
}

func appendTexts(buf []byte, all []string) []byte { return appendArray(buf, all, appendOf(appendText)) }

func appendOptional(buf []byte, text *string) []byte {
	if text == nil {
		return append(buf, "null"...)
	}
	return appendText(buf, *text)
}

func appendHits(buf []byte, hits Hits) []byte {
	buf = append(buf, '[')
	for i, hit := range hits {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendUint(buf, uint64(hit), 10)
	}
	return append(buf, ']')
}

func appendID(buf []byte, mark string, id uint32) []byte {
	buf = append(append(buf, '"'), mark...)
	return append(strconv.AppendUint(buf, uint64(id), 10), '"')
}

func appendSpan(buf []byte, s Span) []byte {
	if !s.Known() {
		return append(buf, "null"...)
	}
	return appendHits(buf, Hits{s.StartLine, s.StartColumn, s.EndLine, s.EndColumn})
}

func appendBase(buf []byte, b Base) []byte {
	buf = append(buf, '{')
	if root, relative := b.Root(); relative {
		buf = appendText(appendName(buf, fieldMode), modeRelative)
		buf = appendText(appendName(buf, fieldRoot), root)
	} else {
		buf = appendText(appendName(buf, fieldMode), modeAbsolute)
	}
	return append(buf, '}')
}

func appendSubject(buf []byte, s *Subject) []byte {
	if s.Kind == Test {
		return appendText(buf, s.Name)
	}
	buf = appendText(appendName(append(buf, '{'), fieldBucket), buckets[s.Kind].name)
	if buckets[s.Kind].class {
		buf = appendText(appendName(buf, fieldClass), s.Name)
	}
	return append(buf, '}')
}

func appendHeader(buf []byte, h *Header) []byte {
	buf = appendText(appendName(append(buf, '{'), memberSchema), Newest.String())
	buf = append(appendName(buf, memberGenerator), '{')
	buf = appendText(appendName(buf, fieldOpcov), h.Generator.Opcov)
	buf = appendText(appendName(buf, fieldPHP), h.Generator.PHP)
	buf = strconv.AppendBool(appendName(buf, fieldZTS), h.Generator.ThreadSafe)
	buf = append(appendText(appendName(buf, fieldVM), h.Generator.VM.String()), '}')
	buf = append(appendName(buf, memberSettings), '{')
	buf = appendTexts(appendName(buf, fieldCollectPaths), h.Settings.CollectPaths)
	buf = appendTexts(appendName(buf, fieldExcludePaths), h.Settings.ExcludePaths)
	buf = append(appendOptional(appendName(buf, fieldExcludePattern), h.Settings.ExcludePattern), '}')
	buf = appendBase(appendName(buf, memberPaths), h.Base)
	buf = appendArray(appendName(buf, memberTests), h.Tests.all, appendSubject)
	return append(appendName(buf, memberFiles), '{')
}

func appendFile(buf []byte, f *File) []byte {
	buf = append(append(appendName(append(buf, '{'), fieldSHA256), '"'), f.digest.String()...)
	buf = append(appendName(append(buf, '"'), fieldLines), '{')
	for i := range f.lines {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(appendID(buf, "", f.lines[i].Number), ':')
		buf = appendHits(buf, f.lines[i].Hits)
	}
	buf = append(appendName(append(buf, '}'), fieldFunctions), '{')
	for i := range f.functions {
		fn := &f.functions[i]
		buf = appendSpan(appendName(append(appendName(buf, fn.Key.text), '{'), fieldSpan), fn.Span)
		buf = appendArray(appendName(buf, fieldOutcomes), fn.Outcomes, appendOutcome)
		buf = appendArray(appendName(buf, fieldLoops), fn.Loops, appendLoop)
		if fn.Paths != nil {
			buf = appendPaths(appendName(buf, memberPaths), fn.Paths)
		}
		buf = append(buf, '}')
	}
	return append(buf, '}', '}')
}

func appendKind(buf []byte, o *Outcome) []byte {
	if !o.Kind.numbered() {
		return appendText(buf, o.Kind.String())
	}
	return append(appendNumber(append(buf, '{'), o.Kind.String(), o.Arm), '}')
}

func appendOutcome(buf []byte, o *Outcome) []byte {
	buf = appendID(appendName(append(buf, '{'), fieldID), outcomeMark, o.ID)
	buf = appendNumber(buf, fieldSite, o.Site)
	buf = appendKind(appendName(buf, fieldKind), o)
	buf = appendNumber(buf, fieldLine, o.Line)
	buf = appendSpan(appendName(buf, fieldSpan), o.Span)
	return append(appendHits(appendName(buf, fieldHits), o.Hits), '}')
}

func appendLoop(buf []byte, l *Loop) []byte {
	buf = appendID(appendName(append(buf, '{'), fieldID), loopMark, l.ID)
	buf = appendNumber(buf, fieldSite, l.Site)
	buf = appendText(appendName(buf, fieldKind), l.Kind.String())
	buf = appendName(appendNumber(buf, fieldLine, l.Line), fieldZero)
	if l.MaySkip {
		buf = appendHits(buf, l.Zero)
	} else {
		buf = append(buf, "null"...)
	}
	return append(appendHits(appendName(buf, fieldSecond), l.Second), '}')
}

func appendPaths(buf []byte, p *Paths) []byte {
	buf = appendGraph(appendName(append(buf, '{'), fieldGraph), p.Graph)
	buf = appendArray(appendName(buf, fieldTaken), p.Taken, func(buf []byte, t *TakenPath) []byte {
		buf = appendNumber(append(buf, '{'), fieldEntry, t.Entry)
		buf = appendArray(appendName(buf, fieldOutcomes), t.Outcomes, func(buf []byte, id *uint32) []byte { return appendID(buf, outcomeMark, *id) })
		return append(appendHits(appendName(buf, fieldHits), t.Hits), '}')
	})
	return append(appendTexts(appendName(buf, fieldGaps), p.Gaps.Names()), '}')
}

func appendGraph(buf []byte, g *PathGraph) []byte {
	if g == nil {
		return append(buf, "null"...)
	}
	buf = appendArray(appendName(append(buf, '{'), fieldNodes), g.Nodes, func(buf []byte, n *PathNode) []byte {
		buf = strconv.AppendBool(appendName(append(buf, '{'), fieldEnds), n.Ends)
		buf = append(appendName(buf, fieldNext), '{')
		for i, step := range n.Next {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = append(appendID(buf, outcomeMark, step.Outcome), ':')
			buf = strconv.AppendUint(buf, uint64(step.Node), 10)
		}
		return append(buf, '}', '}')
	})
	return append(appendHits(appendName(buf, fieldEntries), g.Entries), '}')
}

func (w *writer) flush() error {
	_, err := w.out.Write(w.buf)
	w.buf = w.buf[:0]
	return err
}

func (w *writer) begin(h *Header) error {
	w.buf = appendHeader(w.buf, h)
	return w.flush()
}

func (w *writer) file(f *File) error {
	if w.files {
		w.buf = append(w.buf, ',')
	}
	w.files = true
	w.buf = appendFile(append(appendText(w.buf, f.path), ':'), f)
	return w.flush()
}

func (w *writer) end() error {
	w.buf = append(w.buf, "}}\n"...)
	return w.flush()
}
