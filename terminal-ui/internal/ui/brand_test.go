package ui

import (
	"strings"
	"testing"
)

func TestMidnightRoyaleIsTheOnlyActiveVisualDirection(t *testing.T) {
	m := fixture()
	before := m.theme()
	press(m, "f2")
	after := m.theme()
	if before != after || after.Name != "MIDNIGHT ROYALE" {
		t.Fatalf("F2 changed approved theme: before=%+v after=%+v", before, after)
	}
	view := m.View().Content
	if !strings.Contains(view, "MIDNIGHT ROYALE") || strings.Contains(view, "MIDNIGHT CONSOLE") {
		t.Fatal("active UI does not use final Midnight Royale branding")
	}
}

func TestDevelopmentInspectorDoesNotAdvertiseThemeSwitching(t *testing.T) {
	m := fixture()
	m.Config.Dev = true
	m.Modal = "developer"
	view := m.View().Content
	if strings.Contains(view, "F2") || strings.Contains(view, "Cycle visual concept") {
		t.Fatal("development inspector still exposes concept switching")
	}
	if !strings.Contains(view, "DEVELOPMENT") {
		t.Fatal("inspector is not labeled development-only")
	}
}
