//go:build !linux && !darwin

package workspace

// booted gives nothing where this run of the system cannot be told from others.
func booted() (string, error) { return "", nil }
