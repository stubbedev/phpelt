package workspace

import "syscall"

// booted gives what tells this run of the system from all others.
func booted() (string, error) { return syscall.Sysctl("kern.bootsessionuuid") }
