package xray

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTLSFileFollowsRenewalIntoSeparateArchive(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "live", "example.test")
	archive := filepath.Join(dir, "archive", "example.test")
	for _, path := range []string{live, archive} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XRAY_LOCATION_CERT", live)
	link := filepath.Join(live, "fullchain.pem")
	for _, version := range []string{"first", "second"} {
		target := filepath.Join(archive, version+".pem")
		if err := os.WriteFile(target, []byte(version), 0o600); err != nil {
			t.Fatal(err)
		}
		if version == "first" {
			target = filepath.Join("..", "..", "archive", "example.test", version+".pem")
		}
		next := filepath.Join(live, "next.pem")
		if err := os.Symlink(target, next); err != nil {
			t.Skipf("cannot create renewal symlink: %v", err)
		}
		if err := os.Rename(next, link); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{link, "fullchain.pem"} {
			data, err := ReadInboundTLSFile(path)
			if err != nil || string(data) != version {
				t.Fatalf("read %q after renewal: %q, %v", path, data, err)
			}
		}
	}
}

func TestTLSFileOpenedUnderResolvedDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fullchain.pem")
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, name, err := resolveTLSFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	other := filepath.Join(t.TempDir(), "other.pem")
	if err := os.WriteFile(other, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	if file, err := openInboundTLSFile(root, name); err == nil {
		file.Close()
		t.Fatal("an already resolved filename followed a replacement link outside its directory")
	}
}

func TestReadInboundTLSFileUsesCoreDirectoryAndFollowsRenewalSymlinks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XRAY_LOCATION_CERT", dir)
	path := filepath.Join(dir, "current.pem")
	if err := os.Symlink("first.pem", path); err != nil {
		t.Skipf("cannot create renewal symlink: %v", err)
	}
	for _, version := range []string{"first", "second"} {
		if err := os.WriteFile(filepath.Join(dir, version+".pem"), []byte(version), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		got, err := ReadInboundTLSFile("current.pem")
		if err != nil || string(got) != want {
			t.Fatalf("read through renewal symlink = %q, %v, want %q", got, err, want)
		}
	}
	check("first")
	if err := os.Symlink("second.pem", filepath.Join(dir, "renewed.pem")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "renewed.pem"), path); err != nil {
		t.Fatal(err)
	}
	check("second")
}

func TestReadInboundTLSFileRejectsInvalidFilesWithoutPath(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		size int64
		want string
	}{
		{"missing", -1, "missing"},
		{"empty", 0, "regular file"},
		{"oversized", maxCertFileBytes + 1, "regular file"},
		{"directory", -1, "regular file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, "private-marker-"+tc.name)
			if tc.name == "directory" {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if tc.size >= 0 {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Truncate(path, tc.size); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := ReadInboundTLSFile(path); err == nil ||
				!strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private-marker") {
				t.Fatalf("read error = %v, want safe %q diagnostic", err, tc.want)
			}
		})
	}
	if _, err := BoundedInboundTLSContent(strings.Repeat("a", maxCertFileBytes+1)); err == nil {
		t.Fatal("accepted oversized inline PEM")
	}
}
