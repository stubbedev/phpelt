// Package ui paints what a command writes to a terminal.
package ui

import (
	"os"
	"strings"

	"golang.org/x/term"
)

// Attr is a colour or weight of text, as the terminal numbers it.
type Attr string

const (
	Bold   Attr = "1"
	Black  Attr = "30"
	Red    Attr = "31"
	Green  Attr = "32"
	Yellow Attr = "33"
	Blue   Attr = "34"
	Cyan   Attr = "36"
	White  Attr = "37"
	Gray   Attr = "90"

	OnBlack  Attr = "40"
	OnRed    Attr = "41"
	OnGreen  Attr = "42"
	OnYellow Attr = "43"
)

const (
	csi    = "\x1b["
	sgrEnd = "m"
	reset  = csi + "0" + sgrEnd
)

const (
	envNoColor       = "NO_COLOR"
	envForceColor    = "FORCE_COLOR"
	envCliColorForce = "CLICOLOR_FORCE"
	envTerm          = "TERM"
	termDumb         = "dumb"
)

// Style paints text, or leaves it as it is where there is no colour.
type Style struct{ color bool }

// NewStyle gives a style with or without colour.
func NewStyle(color bool) Style { return Style{color} }

// Paint gives the text with attributes.
func (s Style) Paint(text string, attrs ...Attr) string {
	if !s.color || len(attrs) == 0 || text == "" {
		return text
	}
	var b strings.Builder
	b.WriteString(csi)
	for i, a := range attrs {
		if i > 0 {
			b.WriteByte(';')
		}
		b.WriteString(string(a))
	}
	b.WriteString(sgrEnd + text + reset)
	return b.String()
}

// Bar paints a text as a bar that is so many bytes wide, or leaves it as it is where there is no
// colour.
func (s Style) Bar(text string, width int, attrs ...Attr) string {
	if s.color && len(text) < width {
		text += strings.Repeat(" ", width-len(text))
	}
	return s.Paint(text, attrs...)
}

// DetectColor tells whether a stream takes colours: a terminal does, unless the environment says
// otherwise.
func DetectColor(f *os.File, getenv func(string) string) bool {
	switch {
	case getenv(envNoColor) != "":
		return false
	case getenv(envForceColor) != "" || getenv(envCliColorForce) != "":
		return true
	case getenv(envTerm) == termDumb:
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}
