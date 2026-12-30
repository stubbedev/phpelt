package report

import (
	"strings"
	"unicode/utf8"
)

const (
	escapeMark = '%'
	escapeSize = 3
	hexUpper   = "0123456789ABCDEF"
)

// escape writes bytes as a string of a report: % and what is not UTF-8 become %XX.
func escape(raw string) string {
	if utf8.ValidString(raw) && strings.IndexByte(raw, escapeMark) < 0 {
		return raw
	}
	out := make([]byte, 0, len(raw)+escapeSize)
	for i := 0; i < len(raw); {
		r, size := utf8.DecodeRuneInString(raw[i:])
		if c := raw[i]; c == escapeMark || r == utf8.RuneError && size == 1 {
			out = append(out, escapeMark, hexUpper[c>>4], hexUpper[c&15])
		} else {
			out = append(out, raw[i:i+size]...)
		}
		i += size
	}
	return string(out)
}

// unescape gives the bytes that a string of a report stands for.
func unescape(text string) string {
	if strings.IndexByte(text, escapeMark) < 0 {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == escapeMark && i+2 < len(text) {
			high, low := strings.IndexByte(hexUpper, text[i+1]), strings.IndexByte(hexUpper, text[i+2])
			if high >= 0 && low >= 0 {
				out = append(out, byte(high<<4|low))
				i += escapeSize - 1
				continue
			}
		}
		out = append(out, text[i])
	}
	return string(out)
}

// canonical tells whether a string is what escape writes for the bytes that it stands for.
func canonical(text string) bool {
	return strings.IndexByte(text, escapeMark) < 0 || escape(unescape(text)) == text
}
