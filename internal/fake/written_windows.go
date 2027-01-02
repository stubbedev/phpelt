package fake

// batch runs the script beside it that has its name without an extension, as Windows runs no script by its first line.
const batch = "@sh \"%~dpn0\" %*\r\n"

func written(path, script string) map[string]string {
	return map[string]string{path: script, path + ".bat": batch}
}
