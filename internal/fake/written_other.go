//go:build !windows

package fake

func written(path, script string) map[string]string { return map[string]string{path: script} }
