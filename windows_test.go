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

	both := []string{skinHost, s3Host}
	if err := setHostsEntries(both); err != nil {
		t.Fatal(err)
	}
	if err := setHostsEntries(both); err != nil { // twice must not duplicate
		t.Fatal(err)
	}
	got := read(t, p)
	if strings.Count(got, skinHost) != 1 || strings.Count(got, s3Host) != 1 ||
		!strings.HasPrefix(got, orig) || !strings.HasSuffix(got, "\r\n") {
		t.Fatalf("after add: %q", got)
	}
	if h := ourHosts(); !h[skinHost] || !h[s3Host] {
		t.Fatalf("ourHosts = %v", h)
	}

	// Installing again without s3 takes the s3 line away.
	if err := setHostsEntries([]string{skinHost}); err != nil {
		t.Fatal(err)
	}
	if h := ourHosts(); !h[skinHost] || h[s3Host] {
		t.Fatalf("after reinstall without s3: %v", h)
	}

	removed, err := removeHostsEntries()
	if err != nil || !removed {
		t.Fatalf("remove: %v %v", removed, err)
	}
	if got := read(t, p); got != orig {
		t.Fatalf("after remove: %q, want %q", got, orig)
	}
}

func TestHostsConflict(t *testing.T) {
	withHosts(t, "1.2.3.4 skins.minecraft.net\n")
	if err := setHostsEntries([]string{skinHost}); err == nil {
		t.Fatal("expected an error for a foreign mapping")
	}
}

func TestMappedHost(t *testing.T) {
	hosts := []string{skinHost, s3Host}
	for line, want := range map[string]string{
		"127.0.0.1 skins.minecraft.net":        skinHost,
		"0.0.0.0 a.com SKINS.minecraft.net #x": skinHost,
		"127.0.0.1 s3.amazonaws.com":           s3Host,
		"# 127.0.0.1 skins.minecraft.net":      "",
		"127.0.0.1 textures.minecraft.net":     "",
		"127.0.0.1 bucket.s3.amazonaws.com":    "",
		"skins.minecraft.net":                  "",
	} {
		if got := mappedHost(line, hosts); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}
