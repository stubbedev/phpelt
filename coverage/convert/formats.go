package convert

import (
	"fmt"
	"io"
	"path"
	"slices"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Format is a format that a report is written in.
type Format uint8

const (
	Clover Format = iota
	Cobertura
	HTML
	Lcov
	// Text, Crap4J, OpenClover, PHPUnitXML and JSONL are the reports of php-code-coverage 14. The last
	// two are directories.
	Text
	Crap4J
	OpenClover
	PHPUnitXML
	JSONL
	// CodeCoverage is the .cov of php-code-coverage 14.7, CodeCoverage146 that of 14.6, CodeCoverage145
	// that of 14.3.5 to 14.5, and CodeCoverage12 that of 12 and 13.
	CodeCoverage
	CodeCoverage146
	CodeCoverage145
	CodeCoverage12
)

// Setting is a part of the options that only some formats have a use for.
type Setting uint8

const (
	SettingDeprecated Setting = 1 << iota
	SettingPaths
	SettingText
	SettingThreshold
	SettingWithoutSource
)

// Directory is where a format of several files writes them.
type Directory interface {
	// Create writes a file by its path in the directory, with slashes.
	Create(path string, to func(io.Writer) error) error
}

// format is what there is to know of a format. It is written to one file or to many.
type format struct {
	name    string
	release codecoverage.Release
	takes   Setting
	serial  serialization
	// since is the first release that reads the .cov of the format, and until the first after it that does not.
	since, until number
	// sources tells that the format shows them.
	sources bool
	one     func(c *conversion, from *report.Reader, to io.Writer) error
	many    func(c *conversion, from *report.Reader, to Directory) error
	// owns tells which files a directory of the format has.
	owns func(path string) bool
}

// number is that of a release of php-code-coverage.
type number [3]int

const covSettings = SettingDeprecated | SettingPaths

var formats = [...]format{
	Clover:     {name: "clover", one: (*conversion).clover},
	Cobertura:  {name: "cobertura", one: (*conversion).cobertura},
	HTML:       {name: "html", one: (*conversion).html, sources: true},
	Lcov:       {name: "lcov", one: (*conversion).lcov},
	Text:       {name: "text", one: (*conversion).text, release: codecoverage.Release14, takes: covSettings | SettingText},
	Crap4J:     {name: "crap4j", one: (*conversion).crap4j, release: codecoverage.Release14, takes: covSettings | SettingThreshold},
	OpenClover: {name: "openclover", one: (*conversion).openClover, release: codecoverage.Release14, takes: SettingDeprecated},
	PHPUnitXML: {
		name: "phpunit-xml", many: (*conversion).phpunitXML, release: codecoverage.Release14, takes: covSettings | SettingWithoutSource,
		owns: func(name string) bool { return path.Ext(name) == xmlExtension },
	},
	JSONL: {
		name: "jsonl", many: (*conversion).jsonl, release: codecoverage.Release14, takes: SettingDeprecated,
		owns: func(name string) bool { return slices.Contains(jsonlFiles, name) },
	},
	CodeCoverage:    {name: "php", one: (*conversion).codeCoverage, release: codecoverage.Release14, takes: covSettings, serial: serial6, since: number{14, 7}, until: number{15}},
	CodeCoverage146: {name: "php-14.6", one: (*conversion).codeCoverage, release: codecoverage.Release14, takes: covSettings, serial: serial5, since: number{14, 6}, until: number{14, 7}},
	CodeCoverage145: {name: "php-14.5", one: (*conversion).codeCoverage, release: codecoverage.Release14, takes: covSettings, serial: serial4, since: number{14, 3, 5}, until: number{14, 6}},
	CodeCoverage12:  {name: "php-12", one: (*conversion).codeCoverage, release: codecoverage.Release12, takes: covSettings, since: number{12}, until: number{14}},
}

func (f Format) String() string { return formats[f].name }

// Release gives the release of php-code-coverage that a format goes by.
func (f Format) Release() codecoverage.Release { return formats[f].release }

// Takes tells whether a format has a use for a setting.
func (f Format) Takes(of Setting) bool { return formats[f].takes&of != 0 }

// Several tells whether a format is a directory.
func (f Format) Several() bool { return formats[f].many != nil }

// Owns tells whether a file, by its path in a directory of the format, may be one of the format.
func (f Format) Owns(path string) bool { return formats[f].owns(path) }

func namesOf(has func(*format) bool) (names []string) {
	for i := range formats {
		if has(&formats[i]) {
			names = append(names, formats[i].name)
		}
	}
	return names
}

// Names gives the names of all formats.
func Names() []string { return namesOf(func(*format) bool { return true }) }

// Takers gives the names of the formats that have a use for a setting.
func Takers(of Setting) []string {
	return namesOf(func(f *format) bool { return f.takes&of != 0 })
}

// ReadBy gives the format of the .cov that a release of php-code-coverage reads.
func ReadBy(release string) (Format, error) {
	var of number
	if _, err := fmt.Sscanf(release, "%d.%d.%d", &of[0], &of[1], &of[2]); err != nil {
		return 0, fmt.Errorf("%q is no release of php-code-coverage: %w", release, err)
	}
	i := slices.IndexFunc(formats[:], func(f format) bool {
		return slices.Compare(f.since[:], of[:]) <= 0 && slices.Compare(of[:], f.until[:]) < 0
	})
	if i < 0 {
		return 0, fmt.Errorf("no format is the .cov of php-code-coverage %s", release)
	}
	return Format(i), nil
}

// ParseFormat gives the format of a name.
func ParseFormat(name string) (Format, error) {
	i := slices.IndexFunc(formats[:], func(f format) bool { return f.name == name })
	if i < 0 {
		return 0, fmt.Errorf("no such format: %q", name)
	}
	return Format(i), nil
}
