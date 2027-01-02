//go:build !windows

package fake

const prologue = ""

func startable(string) error { return nil }
