package huddle_test

import (
	"os/exec"
	"strings"
	"testing"
)

// The dev soak script (IMM-3470, plan row P20) is plain sh and must refuse a
// target that looks like prod before it calls anything.
func TestSoakReplicasScriptIsPOSIXShell(t *testing.T) {
	t.Parallel()
	if out, err := exec.Command("sh", "-n", "scripts/soak-replicas.sh").CombinedOutput(); err != nil {
		t.Fatalf("sh -n: %v\n%s", err, out)
	}
}

func TestSoakReplicasScriptRefusesProd(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"prod namespace", []string{"--url", "https://dev.example", "--namespace", "huddle-go-prod", "--project", "p"}},
		{"prod url", []string{"--url", "https://huddle.prod.example", "--namespace", "huddle-go-dev", "--project", "p"}},
		{"production project", []string{"--url", "https://dev.example", "--namespace", "huddle-go-dev", "--project", "production"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("sh", append([]string{"scripts/soak-replicas.sh", "--token-env", "SOAK_TEST_TOKEN"}, tc.args...)...)
			cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "SOAK_TEST_TOKEN=secret-value-123"}
			out, err := cmd.CombinedOutput()
			ee, ok := err.(*exec.ExitError)
			if !ok || ee.ExitCode() != 2 {
				t.Fatalf("want exit 2, got %v\n%s", err, out)
			}
			if !strings.Contains(string(out), "looks like prod") {
				t.Fatalf("want a prod refusal, got:\n%s", out)
			}
			if strings.Contains(string(out), "secret-value-123") {
				t.Fatalf("the token was printed:\n%s", out)
			}
		})
	}
}
