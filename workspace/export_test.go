package workspace

import "os"

// How tells what of a project was read: nothing, what changed, or all.
func (u *Uses) How() string {
	switch {
	case u.reading == nil:
		return "kept"
	case u.reading.was != nil:
		return "edited"
	}
	return "anew"
}

// Forget has the keeper remove what it does not keep any longer, once its directory is there.
func (k *Keeper) Forget() error {
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return err
	}
	return k.forget()
}

// Restarted gives the keeper as it is after the system started again.
func (k *Keeper) Restarted() *Keeper {
	after := *k
	after.boot += "again"
	return &after
}
