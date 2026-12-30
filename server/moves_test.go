package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

func TestRenamingFilesAndFolders(t *testing.T) {
	files := shopFiles()
	files["src/Models/User.php"] = "<?php\nnamespace App\\Models;\nclass User { public Role $role; }\n"
	files["src/Models/Role.php"] = "<?php\nnamespace App\\Models;\nclass Role {}\n"
	files["src/uses.php"] = "<?php\nnamespace App;\nuse App\\Models\\User;\nnew User();\n"
	for _, c := range []struct {
		from, to string
		want     map[string]string
	}{
		{"src/Models/User.php", "src/Models/Person.php", map[string]string{"src/Models/User.php": "class Person {", "src/uses.php": "new Person()"}},
		{"src/Models", "src/Domain", map[string]string{"src/Models/User.php": "namespace App\\Domain;\nclass User { public Role $role; }", "src/Models/Role.php": "namespace App\\Domain;", "src/uses.php": "use App\\Domain\\User;"}},
		{"src/Models", "elsewhere", nil},
	} {
		e := edit(t, changing(), files)
		var got map[string]string
		if edit := request(e, protocol.WillRenameFilesRequest, protocol.RenameFilesParams{Files: []protocol.FileRename{{OldURI: e.uri(c.from), NewURI: e.uri(c.to)}}}); edit != nil {
			got = e.after(edit)
		}
		if len(got) != len(c.want) {
			t.Errorf("%s to %s: %q", c.from, c.to, got)
		}
		for path, text := range c.want {
			if !strings.Contains(got[path], text) {
				t.Errorf("%s to %s: %s: %s", c.from, c.to, path, got[path])
			}
		}
	}
}
