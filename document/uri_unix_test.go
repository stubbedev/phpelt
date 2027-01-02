//go:build unix

package document_test

import "testing"

func TestURIsOfFiles(t *testing.T) {
	bothWays(t, "/a/b c/d#1.php", "file:///a/b%20c/d%231.php")
	bothWays(t, "/a/æ.php", "file:///a/%C3%A6.php")
	leadsTo(t, "file:///a/x%3Ay/../b.php", "/a/b.php")
}
