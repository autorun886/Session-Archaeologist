package history

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectPathExpansion(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SA_PROJECT_TEST", root)
	for _, p := range []string{"$SA_PROJECT_TEST", "${SA_PROJECT_TEST}", "%SA_PROJECT_TEST%"} {
		if !withinProject(root, p) {
			t.Fatalf("did not expand %s", p)
		}
	}
	if withinProject(root+"-other", root) {
		t.Fatal("matched neighboring directory")
	}
	home, err := os.UserHomeDir()
	if err == nil && !withinProject(home, "~") {
		t.Fatal("home expansion failed")
	}
	if got := expandProjectPath("${SA_UNKNOWN_PATH_92734}"); got != "${SA_UNKNOWN_PATH_92734}" {
		t.Fatal(got)
	}
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, link); err == nil && !withinProject(root, link) {
		t.Fatal("symlink mismatch")
	}
}
