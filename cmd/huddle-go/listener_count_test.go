package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestProcessCreatesOneListener pins IMM-3449 and IMM-3452: every cross-replica
// subscriber (policy, listings, run pushes, events, files, blocked) shares
// d.listener, so the binary opens exactly one LISTEN connection.
func TestProcessCreatesOneListener(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\bdb\.NewListener\(`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n += len(re.FindAll(b, -1))
	}
	if n != 1 {
		t.Fatalf("cmd/huddle-go calls db.NewListener %d times, want exactly 1 (share d.listener)", n)
	}
}
