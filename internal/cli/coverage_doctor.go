package cli

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/project"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/extension"
	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/internal/ui"
)

const (
	flagPHP    = "php"
	flagReport = "report"
)

func (a *App) coverageDoctorCmd() *cobra.Command {
	php, path, format := "php", "", formatText
	formats := []string{formatText, formatJSON}
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Tell whether PHP can write reports, or whether a report is sound",
		Long: `Tell whether a PHP loads the extension opcov, whether that fits the PHP and this
phpelt, and whether it measures a small file as it should. PHP runs with its own
settings, and no code of the project.

With --report, tell whether a report keeps to its format, whether the sources are those
that ran, and whether the functions, branches and loops in it are found in them. For one
that is not found, "coverage gate" cannot tell that a test need not take it.`,
		Example: "  phpelt coverage doctor\n  phpelt coverage doctor --php /usr/bin/php8.5\n  phpelt coverage doctor --report build/coverage.json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != formatText && format != formatJSON {
				return fmt.Errorf("no such format: %q, only %s", format, strings.Join(formats, ", "))
			}
			if path != "" {
				found, err := a.diagnose(path)
				if err != nil {
					return err
				}
				return a.tell(format, found, len(found.Findings), func(w io.Writer) { a.tellReport(w, found) })
			}
			found, err := extension.Examine(cmd.Context(), php, "")
			if err != nil {
				return err
			}
			return a.tell(format, found, len(found.Findings), func(w io.Writer) { a.tellCheckup(w, found) })
		},
	}
	cmd.Flags().StringVar(&php, flagPHP, php, "the `binary` of PHP to look at")
	cmd.Flags().StringVar(&path, flagReport, "", "look at this `file` instead, a report")
	cmd.Flags().StringVarP(&format, flagFormat, "f", format, "how to report: "+strings.Join(formats, ", "))
	cmd.MarkFlagsMutuallyExclusive(flagPHP, flagReport)
	complete(cmd, flagFormat, formats)
	return cmd
}

// tell writes what a doctor found, and gives errFound when that is a problem.
func (a *App) tell(format string, found any, problems int, text func(w io.Writer)) error {
	err := files.Buffered(a.Stdout, func(out io.Writer) error {
		if format == formatText {
			text(out)
			return nil
		}
		if err := json.MarshalWrite(out, found); err != nil {
			return err
		}
		_, err := io.WriteString(out, "\n")
		return err
	})
	if err != nil {
		return err
	}
	if problems == 0 {
		fmt.Fprintln(a.Stderr, a.err.Paint("no problems", ui.Green))
		return nil
	}
	fmt.Fprintln(a.Stderr, a.err.Paint(counted(problems, "problem"), ui.Bold, ui.Red))
	return errFound
}

func (a *App) problem(w io.Writer, at, message, code string) {
	fmt.Fprintf(w, "%s%s %s %s\n", at, a.out.Paint("error:", ui.Bold, ui.Red), message, a.out.Paint("["+code+"]", ui.Gray))
}

func (a *App) tellCheckup(w io.Writer, c extension.Checkup) {
	known := func(text *string) string {
		if text == nil {
			return "unknown"
		}
		return *text
	}
	if r := c.Runtime; r != nil {
		threads := "NTS"
		if r.ThreadSafe {
			threads = "ZTS"
		}
		fmt.Fprintf(w, "PHP %s %s (%s), opcov %s, VM %s\n", r.PHP, threads, r.SAPI, known(r.Opcov), known(r.VM))
		if r.Ini != nil {
			fmt.Fprintf(w, "  %s\n", *r.Ini)
		}
		for _, file := range r.Scanned {
			fmt.Fprintf(w, "  %s\n", file)
		}
	}
	for _, f := range c.Findings {
		a.problem(w, "", f.Problem, f.Code)
		fmt.Fprintf(w, "  %s\n  %s\n", f.Fix, f.Link)
	}
	if c.Runtime == nil && c.Output != "" {
		fmt.Fprintln(w, "PHP printed:")
		for line := range strings.Lines(c.Output) {
			fmt.Fprintf(w, "  %s\n", strings.TrimRight(line, "\r\n"))
		}
	}
}

const (
	codeUnsound = "unsound-report"
	codeNewer   = "newer-report"
	codeChanged = "source-changed"
	codeMissing = "source-missing"
	codeUnread  = "source-unread"
	codeAbsent  = "not-in-source"
)

// reportFinding is what is wrong with a report, or with one of its files.
type reportFinding struct {
	Path    string `json:"path,omitempty"`
	Code    string `json:"code"`
	Problem string `json:"problem"`
}

// diagnosis is what was found of a report.
type diagnosis struct {
	Files int `json:"files"`
	Tests int `json:"tests"`
	// Evaluated is how many of the files are code that eval ran, which has no source to look at.
	Evaluated int             `json:"evaluated"`
	Findings  []reportFinding `json:"findings"`
}

func (a *App) diagnose(path string) (diagnosis, error) {
	found := diagnosis{Findings: []reportFinding{}}
	err := a.reading(path, func(from *report.Reader) error { return found.read(from) })
	if err == nil {
		return found, nil
	}
	if _, failed := errors.AsType[*fs.PathError](err); failed {
		return found, err
	}
	f := reportFinding{Code: codeUnsound, Problem: err.Error()}
	if refused(err) {
		f.Code = codeNewer
	}
	found.Findings = append(found.Findings, f)
	return found, nil
}

func (d *diagnosis) read(from *report.Reader) error {
	version, err := token.ParseVersion(from.Header().Generator.PHP)
	if err != nil {
		return err
	}
	type source struct {
		evaluated bool
		findings  []reportFinding
	}
	base := from.Header().Base
	d.Tests = len(from.Header().Tests.Names())
	builtins := codex.New(project.New(nil, version), version)
	return report.Each(from, func(f *report.File, into *source) error {
		*into = source{}
		if _, into.evaluated = report.EvalHost(f.Path()); into.evaluated {
			return nil
		}
		src, err := os.ReadFile(base.Disk(f.Path()))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			into.findings = []reportFinding{{f.Path(), codeMissing, "the source is gone"}}
		case err != nil:
			return err
		case report.DigestOf(src) != f.Digest():
			into.findings = []reportFinding{{f.Path(), codeChanged, "the source changed since the report was written"}}
		default:
			into.findings, err = absent(f, string(src), sourceCode(version), builtins)
			return err
		}
		return nil
	}, func(of *source) error {
		d.Files++
		if of.evaluated {
			d.Evaluated++
		}
		d.Findings = append(d.Findings, of.findings...)
		return nil
	})
}

// absent finds what of a file of a report is not in its source.
func absent(f *report.File, src string, of sourceCode, builtins gate.Declarations) ([]reportFinding, error) {
	tree, err := of.parse(f.Path(), src)
	if err != nil {
		return []reportFinding{{f.Path(), codeUnread, err.Error()}}, nil //nolint:nilerr // It is what is wrong with the file.
	}
	code := gate.Parsed(compiled.Source{Tree: tree, Text: src, Names: names.Resolve(tree, src), Branches: branches.Find(tree, src)}, builtins)
	all, err := gate.AbsentFrom(code, f)
	if err != nil {
		return nil, err
	}
	var found []reportFinding
	for _, one := range all {
		problem := "the source has no " + one.Function
		if one.Text != "" {
			problem = fmt.Sprintf("the source has no %s at line %d of %s", one.Text, one.Line, one.Function)
		}
		found = append(found, reportFinding{f.Path(), codeAbsent, problem})
	}
	return found, nil
}

func (a *App) tellReport(w io.Writer, d diagnosis) {
	fmt.Fprintf(w, "%s, %s", counted(d.Tests, "test"), counted(d.Files, "file"))
	if d.Evaluated > 0 {
		fmt.Fprintf(w, ", of which %d from eval and not looked at", d.Evaluated)
	}
	fmt.Fprintln(w)
	for _, f := range d.Findings {
		at := ""
		if f.Path != "" {
			at = a.out.Paint(f.Path, ui.Bold) + ": "
		}
		a.problem(w, at, f.Problem, f.Code)
	}
}
