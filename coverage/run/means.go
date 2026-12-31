package run

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Means is what decides how tests run besides the files of the project, each part under a name for people.
type Means map[string]string

// Means tells how the tests run, without starting PHP. It has every field of Tests, and the programs that run. There
// may be no command, for what the runners of a project have in common.
func (t Tests) Means() (Means, error) {
	src, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(src, &fields); err != nil {
		return nil, err
	}
	m := Means{scanVariable: os.Getenv(scanVariable), iniVariable: os.Getenv(iniVariable)}
	for name, value := range fields {
		m[name] = string(value)
	}
	var first command
	if len(t.Commands) > 0 {
		if first, err = t.parse(t.Commands[0]); err != nil {
			return nil, err
		}
		program := first.args[0]
		if strings.ContainsRune(program, filepath.Separator) {
			program = t.absolute(program)
		}
		if m["program"], err = identity(program); err != nil {
			return nil, err
		}
	}
	m["PHP"], err = identity(t.binary(first))
	return m, err
}

// Differs gives the names of what is not as in other means, sorted.
func (m Means) Differs(from Means) (names []string) {
	all := maps.Clone(m)
	maps.Copy(all, from)
	for _, name := range slices.Sorted(maps.Keys(all)) {
		one, has := m[name]
		other, had := from[name]
		if one != other || has != had {
			names = append(names, name)
		}
	}
	return names
}

// identity tells a program from another one, and from itself after an update.
func identity(program string) (string, error) {
	path, err := exec.LookPath(program)
	if err != nil {
		return "", err
	}
	if path, err = filepath.EvalSymlinks(path); err != nil {
		return "", err
	}
	is, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s, %d bytes of %d", path, is.Size(), is.ModTime().UnixNano()), nil
}
