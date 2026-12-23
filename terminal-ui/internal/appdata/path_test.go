package appdata

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestConventionalApplicationDataPaths(t *testing.T) {
	home := func() (string, error) { return filepath.Join(string(filepath.Separator), "home", "player"), nil }
	tests := []struct {
		name      string
		goos      string
		namespace Namespace
		env       map[string]string
		want      string
	}{
		{"windows local app data", "windows", Production, map[string]string{"LOCALAPPDATA": `C:\Users\player\AppData\Local`}, filepath.Join(`C:\Users\player\AppData\Local`, "MidnightRoyale")},
		{"mac application support", "darwin", Production, nil, filepath.Join(string(filepath.Separator), "home", "player", "Library", "Application Support", "MidnightRoyale")},
		{"linux xdg", "linux", Production, map[string]string{"XDG_DATA_HOME": filepath.Join(string(filepath.Separator), "data")}, filepath.Join(string(filepath.Separator), "data", "MidnightRoyale")},
		{"linux home fallback", "linux", Production, map[string]string{"XDG_DATA_HOME": "relative"}, filepath.Join(string(filepath.Separator), "home", "player", ".local", "share", "MidnightRoyale")},
		{"development is separate", "linux", Development, map[string]string{"XDG_DATA_HOME": filepath.Join(string(filepath.Separator), "data")}, filepath.Join(string(filepath.Separator), "data", "MidnightRoyale-Development")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := dirFor(tt.goos, tt.namespace, func(key string) string { return tt.env[key] }, home)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("path = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestApplicationDataPathFailsClosed(t *testing.T) {
	_, err := dirFor("linux", Production, func(string) string { return "" }, func() (string, error) {
		return "", errors.New("no home")
	})
	if err == nil {
		t.Fatal("missing home directory was accepted")
	}
	if _, err := dirFor("linux", Namespace("bad"), func(string) string { return "" }, func() (string, error) { return "/home/player", nil }); err == nil {
		t.Fatal("unknown namespace was accepted")
	}
}
