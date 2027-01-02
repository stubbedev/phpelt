// Package report has the report that the opcov extension writes of a test run: which tests ran
// each line, took each outcome of a branch and ran each loop. It reads the versions of the format
// into values that hold only what is sound, writes the newest one, and lays reports together.
//
// A report is read one file at a time, so memory does not grow with the number of files.
package report

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/phpkit/hostfs"
)

const (
	family = "opcov-report/"

	memberSchema    = "schema"
	memberGenerator = "generator"
	memberSettings  = "settings"
	memberPaths     = "paths"
	memberTests     = "tests"
	memberFiles     = "files"

	fieldOpcov          = "opcov"
	fieldPHP            = "php"
	fieldZTS            = "zts"
	fieldVM             = "vm"
	fieldCollectPaths   = "collect_paths"
	fieldExcludePaths   = "exclude_paths"
	fieldExcludePattern = "exclude_pattern"
	fieldMode           = "mode"
	fieldRoot           = "root"
	fieldBucket         = "bucket"
	fieldClass          = "class"

	modeRelative = "relative"
	modeAbsolute = "absolute"
)

// Version is a version of the format.
type Version uint32

const (
	// V1 has only tests in its table.
	V1 Version = 1
	// V2 has the buckets of what ran outside every test as well, and the paths through functions.
	V2 Version = 2

	// Newest is the version that is written.
	Newest = V2
)

func (v Version) String() string { return family + strconv.FormatUint(uint64(v), 10) }

func parseVersion(schema string) (Version, error) {
	number, ours := strings.CutPrefix(schema, family)
	n, sound := parseNumber([]byte(number))
	switch v := Version(n); {
	case !ours || !sound || v < V1:
		return 0, fmt.Errorf("%q is no version of %s<number>", schema, family)
	case v > Newest:
		return 0, Refuse("the report is %s, and the newest version that is known here is %s", v, Newest)
	default:
		return v, nil
	}
}

// Refusal is why sound reports are not laid together, or why a report is too new to be read.
type Refusal struct{ why string }

// Refuse gives a refusal with its reason.
func Refuse(format string, args ...any) *Refusal { return &Refusal{fmt.Sprintf(format, args...)} }

func (r *Refusal) Error() string { return r.why }

// VM is the kind of virtual machine that PHP was built with.
type VM uint8

const (
	VMCall VM = iota
	VMSwitch
	VMGoto
	VMHybrid
	VMTailCall
)

var vmNames = []string{VMCall: "CALL", VMSwitch: "SWITCH", VMGoto: "GOTO", VMHybrid: "HYBRID", VMTailCall: "TAILCALL"}

func (v VM) String() string { return vmNames[v] }

// Generator is what wrote a report.
type Generator struct {
	Opcov, PHP string
	ThreadSafe bool
	VM         VM
}

// Settings decide which files a run measures.
type Settings struct {
	// CollectPaths and ExcludePaths are sorted sets.
	CollectPaths, ExcludePaths []string
	// ExcludePattern is nil where there is none.
	ExcludePattern *string
}

// Header is what a report says before its files.
type Header struct {
	Generator Generator
	Settings  Settings
	Base      Base
	Tests     Tests
}

// Base is what the paths of a report are relative to. The zero value is that of a report with
// absolute paths.
type Base struct{ root string }

// Root gives the directory that paths are relative to, unless they are absolute.
func (b Base) Root() (string, bool) { return b.root, b.root != "" }

// Directory is Root as the file system has it.
func (b Base) Directory() (string, bool) {
	root, relative := b.Root()
	return filepath.FromSlash(Bytes(root)), relative
}

// Measured gives the absolute path of one that the settings of the run have, as the file system has it.
func (b Base) Measured(path string) string {
	if _, absolute := fromTop(path); absolute {
		return filepath.Clean(Bytes(path))
	}
	return filepath.Clean(b.Disk(path))
}

// Location gives the absolute path of a file of the report, with bytes that are not UTF-8 escaped
// as the report has them.
func (b Base) Location(path string) string {
	if b.root == "" {
		return path
	}
	return strings.TrimSuffix(b.root, separator) + separator + path
}

// Disk gives the absolute path of a file of the report as the file system has it.
func (b Base) Disk(path string) string { return filepath.FromSlash(Bytes(b.Location(path))) }

// Name gives the path that a report has for an absolute path of the file system. A file that is not
// below the root has none.
func (b Base) Name(disk string) (string, bool) {
	name := escape(filepath.ToSlash(disk))
	if b.root != "" {
		var below bool
		if name, below = strings.CutPrefix(name, strings.TrimSuffix(b.root, separator)+separator); !below {
			return "", false
		}
	}
	return name, b.check(name) == nil
}

// Elsewhere tells whether the report was made of the files of a project below another directory, as on another machine:
// neither is within the other.
func (b Base) Elsewhere(project string) bool {
	root, relative := b.Root()
	within := func(dir, path string) bool {
		_, is := hostfs.Within(dir, path)
		return is || dir == path
	}
	return relative && !within(root, project) && !within(project, root)
}

func (b Base) check(path string) error {
	switch below, absolute := fromTop(path); {
	case !canonical(path):
		return fmt.Errorf("the path %q is not escaped as it should be", path)
	case !normal(below):
		return fmt.Errorf("the path %q has a segment that is empty or dots", path)
	case absolute && b.root != "":
		return fmt.Errorf("the path %q is absolute in a report of relative paths", path)
	case !absolute && b.root == "":
		return fmt.Errorf("the path %q is relative in a report of absolute paths", path)
	}
	return nil
}

func newBase(root string) (Base, error) {
	below, absolute := fromTop(root)
	switch {
	case !canonical(root):
		return Base{}, fmt.Errorf("the root %q is not escaped as it should be", root)
	case !absolute || below != "" && !normal(below):
		return Base{}, fmt.Errorf("the root %q is no normal absolute path", root)
	}
	return Base{root}, nil
}

const separator = "/"

// fromTop gives what comes after the topmost directory of an absolute path, which on Windows may be that of a drive.
func fromTop(path string) (below string, absolute bool) {
	return strings.CutPrefix(path[len(filepath.VolumeName(path)):], separator)
}

func normal(path string) bool {
	for segment := range strings.SplitSeq(path, separator) {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// Digest is the SHA-256 of a source.
type Digest [sha256.Size]byte

// DigestOf gives the digest of a source.
func DigestOf(src []byte) Digest { return sha256.Sum256(src) }

// DigestOfText is DigestOf for a source that is text, which it does not copy.
func DigestOfText(src string) Digest { return DigestOf(memory.BorrowStringBytes(src)) }

func (d Digest) String() string { return hex.EncodeToString(d[:]) }

func parseDigest(raw []byte) (d Digest, err error) {
	if len(raw) != hex.EncodedLen(len(d)) || slices.ContainsFunc(raw, func(c byte) bool { return c >= 'A' && c <= 'F' }) {
		return d, fmt.Errorf("%q is no SHA-256 in lowercase", raw)
	}
	_, err = hex.Decode(d[:], raw)
	return d, err
}

// parseNumber reads a number without a sign, a fraction or leading zeros.
func parseNumber(raw []byte) (uint32, bool) {
	if len(raw) == 0 || len(raw) > 10 || len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	n := uint64(0)
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	return uint32(n), n <= 1<<32-1
}
