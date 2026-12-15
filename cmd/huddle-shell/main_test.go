//go:build linux

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig(t *testing.T) {
	tk := strings.Repeat("t", MinTokenBytes)
	c, err := loadConfig(env(map[string]string{"HUDDLE_SHELL_TOKEN": " " + tk + "\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Token != tk || c.Addr != ":7681" || c.Idle != 10*time.Minute || c.MaxAge != 8*time.Hour || c.Dir != "" {
		t.Fatalf("defaults = %+v", c)
	}
	c, err = loadConfig(env(map[string]string{"HUDDLE_SHELL_TOKEN": tk, "HUDDLE_SHELL_ADDR": ":1", "HUDDLE_SHELL_DIR": "/repos/x", "HUDDLE_SHELL_IDLE": "2m", "HUDDLE_SHELL_MAX_AGE": "1h", "HUDDLE_SHELL_LOG_LEVEL": "debug"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":1" || c.Dir != "/repos/x" || c.Idle != 2*time.Minute || c.MaxAge != time.Hour {
		t.Fatalf("overrides = %+v", c)
	}
	for _, bad := range []map[string]string{
		{},
		{"HUDDLE_SHELL_TOKEN": tk[1:]},
		{"HUDDLE_SHELL_TOKEN": tk, "HUDDLE_SHELL_IDLE": "11m"},     // above the owner's limit
		{"HUDDLE_SHELL_TOKEN": tk, "HUDDLE_SHELL_MAX_AGE": "8h1s"}, // above the owner's limit
		{"HUDDLE_SHELL_TOKEN": tk, "HUDDLE_SHELL_IDLE": "0s"},
		{"HUDDLE_SHELL_TOKEN": tk, "HUDDLE_SHELL_IDLE": "soon"},
		{"HUDDLE_SHELL_TOKEN": tk, "HUDDLE_SHELL_LOG_LEVEL": "loud"},
	} {
		if _, err := loadConfig(env(bad)); err == nil {
			t.Errorf("loadConfig(%v) succeeded, want an error", bad)
		}
	}
}

func TestShellEnvDropsOwnVariables(t *testing.T) {
	got := shellEnv([]string{"HUDDLE_SHELL_TOKEN=secret", "HUDDLE_SHELL_IDLE=1m", "HOME=/sessions/home", "AWS_PROFILE=x", "HUDDLE_SESSION_ID=s1"})
	want := []string{"HOME=/sessions/home", "AWS_PROFILE=x", "HUDDLE_SESSION_ID=s1", "TERM=xterm-256color"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shellEnv = %v, want %v", got, want)
	}
	if got := shellEnv([]string{"TERM=screen"}); !slices.Equal(got, []string{"TERM=screen"}) {
		t.Fatalf("a TERM already set must be kept: %v", got)
	}
}

func TestLoginShell(t *testing.T) {
	if got := loginShell(func(p string) bool { return p == "/usr/bin/bash" }); !slices.Equal(got, []string{"/usr/bin/bash", "-l"}) {
		t.Fatalf("got %v", got)
	}
	if got := loginShell(func(string) bool { return false }); !slices.Equal(got, []string{"/bin/sh", "-l"}) {
		t.Fatalf("got %v", got)
	}
}

func TestInstall(t *testing.T) {
	src := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(src, []byte("binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := install(src, dir); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "huddle-shell")
	b, err := os.ReadFile(dst)
	if err != nil || string(b) != "binary" {
		t.Fatalf("installed %q %v", b, err)
	}
	st, _ := os.Stat(dst)
	if st.Mode().Perm() != 0o555 {
		t.Fatalf("mode = %v, want 0555", st.Mode().Perm())
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("left %d files behind, want only huddle-shell", len(ents))
	}
}
