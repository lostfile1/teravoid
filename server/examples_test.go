package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The example programs in the client's editor must at least run without an
// error. Set TERAVOID_EXAMPLES to a folder of .lua files to check them.
func TestClientExamples(t *testing.T) {
	dir := os.Getenv("TERAVOID_EXAMPLES")
	if dir == "" {
		t.Skip("TERAVOID_EXAMPLES not set")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.lua"))
	if len(files) == 0 {
		t.Fatal("no examples found")
	}
	for _, f := range files {
		src, _ := os.ReadFile(f)
		vm, _, scr := runLua(t, string(src), 300*time.Millisecond)
		if strings.Contains(scr, "! ") {
			t.Errorf("%s: %s", filepath.Base(f), flat(scr))
		}
		t.Logf("%s: %q", filepath.Base(f), flat(scr))
		mustKill(t, vm)
	}
}
