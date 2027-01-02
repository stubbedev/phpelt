package document_test

import "testing"

func TestURIsOfFiles(t *testing.T) {
	bothWays(t, `C:\a\b c\d#1.php`, "file:///C:/a/b%20c/d%231.php")
	bothWays(t, `C:\a\æ.php`, "file:///C:/a/%C3%A6.php")
	bothWays(t, `\\host\share\a.php`, "file://host/share/a.php")
	leadsTo(t, "file:///c%3A/a/x/../b.php", `C:\a\b.php`)
	leadsTo(t, "file:///c:/a.php", `C:\a.php`)
}
