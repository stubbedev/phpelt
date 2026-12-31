package workspace

import "os"

// booted gives what tells this run of the system from all others.
func booted() (string, error) {
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return string(id), unlessGone(err)
}
