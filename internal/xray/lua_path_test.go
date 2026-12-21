package xray

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChildLuaScriptPathConfinesBinFallback(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	t.Setenv("XUI_BIN_FOLDER", bin)
	t.Setenv("xray.location.confdir", "")
	t.Setenv("xray.location.config", "")
	t.Chdir(t.TempDir())

	nested := filepath.Join("masks", "noise.LUA")
	outside := filepath.Join(dir, "outside.lua")
	if err := os.MkdirAll(filepath.Join(bin, "masks"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		outside, filepath.Join(bin, nested), "shared.lua",
		filepath.Join(bin, "shared.lua"), filepath.Join(bin, "other.txt"),
	} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ script, want string }{
		{nested, filepath.Join(bin, nested)},
		{outside, outside},
		{"shared.lua", "shared.lua"},
		{"other.txt", "other.txt"},
		{"missing.lua", "missing.lua"},
		{"../outside.lua", "../outside.lua"},
	} {
		if got := childLuaScriptPath(tc.script); got != tc.want {
			t.Errorf("childLuaScriptPath(%q) = %q, want %q", tc.script, got, tc.want)
		}
	}

	t.Run("symlink outside bin", func(t *testing.T) {
		if err := os.Symlink(filepath.Join("..", "outside.lua"), filepath.Join(bin, "link.lua")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if got := childLuaScriptPath("link.lua"); got != "link.lua" {
			t.Errorf("localized symlink outside bin to %q", got)
		}
	})
}
