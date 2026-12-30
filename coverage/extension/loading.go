package extension

import (
	"fmt"
	"slices"
	"strings"
)

const (
	threadSafe    = "ZTS (thread-safe)"
	notThreadSafe = "NTS (non-thread-safe)"
)

// notLoaded tells why PHP does not load the extension, from what PHP printed.
func notLoaded(php, version, output string) Finding {
	if strings.Contains(output, "opcov: Unable to initialize module") {
		theirs, ours := compiled(output, "Module compiled with"), compiled(output, "PHP    compiled with", "PHP compiled with")
		const api, build = "module API=", "build ID="
		if theirs, is := strings.CutPrefix(theirs, api); is {
			return finding(codeBuild,
				fmt.Sprintf("opcov was built for the PHP with module API %s, but this is PHP %s with module API %s, which refuses to load it", theirs, version, strings.TrimPrefix(ours, api)),
				"install the build of opcov for PHP "+version)
		}
		if theirs, is := strings.CutPrefix(theirs, build); is {
			ours := strings.TrimPrefix(ours, build)
			return finding(codeBuild,
				fmt.Sprintf("opcov is a %s build (build ID %s), but this PHP is %s (build ID %s), which refuses to load it", flavour(theirs), theirs, flavour(ours), ours),
				"install the "+flavour(ours)+" build of opcov for this PHP")
		}
	}
	if symbol, built, running := missing(output); symbol != "" {
		return finding(codeBuild,
			fmt.Sprintf("opcov is a %s build, but this PHP is %s and has no %s", built, running, symbol),
			"install the "+running+" build of opcov for this PHP")
	}
	return finding(codeNotLoaded, php+" does not load the extension opcov",
		"add extension=opcov, or the full path of opcov.so, to an INI file that this PHP reads: php --ini lists them")
}

func compiled(output string, prefixes ...string) string {
	for line := range strings.Lines(output) {
		for _, prefix := range prefixes {
			if with, found := strings.CutPrefix(strings.TrimSpace(line), prefix); found {
				return strings.TrimSpace(with)
			}
		}
	}
	return ""
}

func flavour(build string) string {
	parts, is := strings.Split(build, ","), notThreadSafe
	if slices.Contains(parts, "TS") {
		is = threadSafe
	}
	if slices.Contains(parts, "debug") {
		is += " debug"
	}
	return is
}

// missing gives a symbol that only the other kind of PHP has, for which the extension did not load.
func missing(output string) (symbol, built, running string) {
	for line := range strings.Lines(output) {
		if !strings.Contains(line, "Unable to load dynamic library") || !strings.Contains(line, "opcov") {
			continue
		}
		_, rest, _ := strings.Cut(line, "undefined symbol: ")
		symbol, _, _ = strings.Cut(strings.TrimSpace(rest), ")")
		switch symbol {
		case "executor_globals", "compiler_globals":
			return symbol, notThreadSafe, threadSafe
		case "tsrm_get_ls_cache", "executor_globals_offset", "compiler_globals_offset":
			return symbol, threadSafe, notThreadSafe
		}
	}
	return "", "", ""
}
