package extension

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stubbedev/phpelt/coverage/report"
)

// state is what the script says of the PHP that ran it.
type state struct {
	Loaded  bool    `json:"loaded"`
	PHP     string  `json:"php"`
	ZTS     bool    `json:"zts"`
	SAPI    string  `json:"sapi"`
	Ini     *string `json:"ini_file"`
	Scanned *string `json:"scanned_files"`
	Version *string `json:"version"`
	// Reported tells that the extension wrote a report, and Refusal why it did not.
	Reported bool    `json:"reported"`
	Refusal  *string `json:"refusal"`
	Status   *struct {
		OffReason *string `json:"off_reason"`
		OffCode   *string `json:"off_code"`
		VM        string  `json:"vm_kind"`
		Conflicts []struct {
			Code    string `json:"code"`
			Problem string `json:"problem"`
			Fix     string `json:"fix"`
		} `json:"conflicts"`
	} `json:"status"`
}

func (s *state) assess(php, output string, read func() (measured, error)) Checkup {
	c := Checkup{Binary: php, Output: output, Findings: []Finding{}}
	if !s.Loaded {
		c.Findings = append(c.Findings, notLoaded(php, s.PHP, output))
		return c
	}
	c.Runtime = &Runtime{PHP: s.PHP, ThreadSafe: s.ZTS, SAPI: s.SAPI, Opcov: s.Version, Ini: s.Ini, Scanned: []string{}}
	if s.Status != nil {
		c.Runtime.VM = &s.Status.VM
	}
	if s.Scanned != nil {
		for file := range strings.SplitSeq(*s.Scanned, ",") {
			if file = strings.TrimSpace(file); file != "" {
				c.Runtime.Scanned = append(c.Runtime.Scanned, file)
			}
		}
	}
	c.Findings = append(c.Findings, s.off()...)
	switch {
	case s.Reported:
		var found *Finding
		if c.SelfTest, found = judge(read()); found != nil {
			c.Findings = append(c.Findings, *found)
		}
	case len(c.Findings) == 0:
		why := "the script ended early"
		if s.Refusal != nil {
			why = withoutLink(*s.Refusal)
		}
		c.SelfTest = Failed
		c.Findings = append(c.Findings, finding(codeSelfTest, "measuring a small file failed: "+why, "file a bug at opcov with this output"))
	}
	return c
}

// off gives why the extension is loaded and does not measure.
func (s *state) off() (found []Finding) {
	if s.Status == nil {
		return nil
	}
	for _, c := range s.Status.Conflicts {
		found = append(found, finding(c.Code, c.Problem, c.Fix))
	}
	reason, code := s.Status.OffReason, s.Status.OffCode
	if reason == nil || code == nil || slices.ContainsFunc(found, func(f Finding) bool { return f.Code == *code }) {
		return found
	}
	return append(found, finding(*code, withoutLink(*reason), "follow the troubleshooting entry"))
}

// withoutLink takes the link off a message of the extension, as a finding has its own.
func withoutLink(message string) string {
	text, _, found := strings.CutLast(message, " (see https://")
	if !found {
		return message
	}
	return text
}

// measured is what a report says of the probe.
type measured struct {
	ran, lines []uint32
	outcomes   int
}

func (m measured) String() string {
	return fmt.Sprintf("lines %v of %v and %d outcomes", m.ran, m.lines, m.outcomes)
}

// probed is what running the probe comes to.
var probed = measured{ran: []uint32{4, 5}, lines: []uint32{4, 5, 7}, outcomes: 1}

func readProbe(dir string) (m measured, err error) {
	in, err := os.Open(filepath.Join(dir, reportName)) //nolint:gosec // The directory is our own.
	if err != nil {
		return m, err
	}
	defer in.Close()
	from, err := report.Open(in)
	if err != nil {
		return m, err
	}
	probe, named := from.Header().Base.Name(filepath.Join(dir, probeName))
	found := false
	err = report.Each(from, func(f *report.File, into *measured) error {
		*into = measured{}
		if !named || f.Path() != probe {
			return nil
		}
		for _, l := range f.Lines() {
			into.lines = append(into.lines, l.Number)
			if len(l.Hits) > 0 {
				into.ran = append(into.ran, l.Number)
			}
		}
		for i := range f.Functions() {
			for _, o := range f.Functions()[i].Outcomes {
				if len(o.Hits) > 0 {
					into.outcomes++
				}
			}
		}
		return nil
	}, func(of *measured) error {
		if of.lines != nil {
			m, found = *of, true
		}
		return nil
	})
	if err == nil && !found {
		err = errors.New("the report does not have the file")
	}
	return m, err
}

func judge(m measured, err error) (SelfTest, *Finding) {
	if refusal, newer := errors.AsType[*report.Refusal](err); newer {
		f := finding(codeVersion, "the reports of this opcov cannot be read: "+refusal.Error(), "use the newest phpelt, or an older opcov")
		return Failed, &f
	}
	var problem string
	switch {
	case err != nil:
		problem = "the report of a small file cannot be read: " + err.Error()
	case !slices.Equal(m.ran, probed.ran) || !slices.Equal(m.lines, probed.lines) || m.outcomes != probed.outcomes:
		problem = fmt.Sprintf("running a small file gave %s, and not %s", m, probed)
	default:
		return Passed, nil
	}
	f := finding(codeSelfTest, problem, "file a bug at opcov with this output")
	return Failed, &f
}
