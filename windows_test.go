//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withHosts(t *testing.T, content string) string {
	t.Helper()
	old := hostsPath
	hostsPath = filepath.Join(t.TempDir(), "hosts")
	t.Cleanup(func() { hostsPath = old })
	if err := os.WriteFile(hostsPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return hostsPath
}

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHostsAddRemove(t *testing.T) {
	orig := "# comment\r\n127.0.0.1 localhost\r\n"
	p := withHosts(t, orig)

	if err := addHostsEntry(); err != nil {
		t.Fatal(err)
	}
	if err := addHostsEntry(); err != nil { // twice must not duplicate
		t.Fatal(err)
	}
	got := read(t, p)
	if strings.Count(got, skinHost) != 1 || !strings.HasPrefix(got, orig) || !strings.HasSuffix(got, "\r\n") {
		t.Fatalf("after add: %q", got)
	}

	removed, err := removeHostsEntry()
	if err != nil || !removed {
		t.Fatalf("remove: %v %v", removed, err)
	}
	if got := read(t, p); got != orig {
		t.Fatalf("after remove: %q, want %q", got, orig)
	}
}

func TestHostsConflict(t *testing.T) {
	withHosts(t, "1.2.3.4 skins.minecraft.net\n")
	if err := addHostsEntry(); err == nil {
		t.Fatal("expected an error for a foreign mapping")
	}
}

func TestMapsSkinHost(t *testing.T) {
	for line, want := range map[string]bool{
		"127.0.0.1 skins.minecraft.net":        true,
		"0.0.0.0 a.com SKINS.minecraft.net #x": true,
		"# 127.0.0.1 skins.minecraft.net":      false,
		"127.0.0.1 textures.minecraft.net":     false,
		"skins.minecraft.net":                  false,
	} {
		if got := mapsSkinHost(line); got != want {
			t.Errorf("%q: %v", line, got)
		}
	}
}
