package xray

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestCertMirrorDestinationKeepsExistingNames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_XRAY_UNIT_FOLDER", dir)
	for _, file := range []string{"fullchain.pem", "privkey.key", "Бэкап 1.crt", "certificate"} {
		source := filepath.Join(dir, "live", file)
		sum := sha256.Sum256([]byte(source))
		want := filepath.Join(dir, "certs", fmt.Sprintf("%x-%s", sum[:6], file))
		if got := certMirrorPath(source); got != want {
			t.Errorf("certMirrorPath(%q) = %q, want %q", source, got, want)
		}
	}
}

func TestCertMirrorDestinationRequiresFileName(t *testing.T) {
	for _, source := range []string{"", ".", "..", string(filepath.Separator)} {
		if got := certMirrorPath(source); got != "" {
			t.Errorf("unexpected destination %q for %q", got, source)
		}
	}
}

func TestCertMirrorDestinationRejectsMismatchedCopy(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_XRAY_UNIT_FOLDER", dir)
	source := filepath.Join(dir, "a.key")
	if err := os.WriteFile(source, []byte("new key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(certMirrorFolder(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{
		filepath.Join(dir, "config.json"),
		certMirrorPath(filepath.Join(dir, "b.key")),
	} {
		if err := os.WriteFile(target, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		if changed, err := syncCertMirror(source, target); err == nil || changed {
			t.Errorf("unexpected copy to %q, changed=%v err=%v", target, changed, err)
		}
		if data, err := os.ReadFile(target); err != nil || string(data) != "original" {
			t.Errorf("unrelated file %q changed, err=%v", target, err)
		}
		if CertificateSource(target) != target {
			t.Errorf("rejected destination %q registered for renewal", target)
		}
	}
}

func TestCertMirrorDestinationRefreshesRelativeSource(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XUI_XRAY_UNIT_FOLDER", dir)
	t.Setenv("XUI_BIN_FOLDER", filepath.Join(dir, "bin"))
	const source = "fullchain.pem"
	mirror := certMirrorPath(source)
	t.Cleanup(func() {
		certMirrors.Lock()
		delete(certMirrors.source, mirror)
		certMirrors.Unlock()
	})
	for _, contents := range []string{"old cert", "new cert"} {
		if err := os.WriteFile(source, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if changed, err := syncCertMirror(source, mirror); err != nil || !changed {
			t.Fatalf("syncCertMirror changed=%v err=%v", changed, err)
		}
		if data, err := os.ReadFile(mirror); err != nil || string(data) != contents {
			t.Fatalf("wrong copy for relative source, err=%v", err)
		}
		if changed, err := syncCertMirror(source, mirror); err != nil || changed {
			t.Fatalf("unchanged copy rewritten, changed=%v err=%v", changed, err)
		}
	}
}
