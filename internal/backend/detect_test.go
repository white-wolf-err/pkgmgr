package backend

import (
	"strings"
	"testing"
)

func TestParseOSRelease(t *testing.T) {
	input := `
# comment
NAME="Omarchy"
PRETTY_NAME="Omarchy Linux"
ID=omarchy
ID_LIKE="arch"
`
	rel := ParseOSRelease(strings.NewReader(input))
	if rel.ID != "omarchy" {
		t.Fatalf("expected ID omarchy, got %q", rel.ID)
	}
	if rel.PrettyName != "Omarchy Linux" {
		t.Fatalf("expected PrettyName Omarchy Linux, got %q", rel.PrettyName)
	}
	if len(rel.IDLike) != 1 || rel.IDLike[0] != "arch" {
		t.Fatalf("expected IDLike [arch], got %#v", rel.IDLike)
	}
}

func TestPkgKeyTarget(t *testing.T) {
	k := PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}
	if got := k.Target(true); got != "extra/firefox" {
		t.Fatalf("expected extra/firefox, got %q", got)
	}
	if got := k.Target(false); got != "firefox" {
		t.Fatalf("expected firefox, got %q", got)
	}
}
