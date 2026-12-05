package runner

import "testing"

func TestParsePacmanLine(t *testing.T) {
	tests := []struct {
		line       string
		wantKind   EventKind
		wantPkg    string
		wantCur    int
		wantTot    int
		wantPhase  string
	}{
		{":: Synchronizing package databases...", EventPhase, "", 0, 0, "Synchronizing package databases"},
		{"resolving dependencies...", EventPhase, "", 0, 0, "resolving dependencies"},
		{"(1/3) installing jq...", EventPkgProgress, "jq", 1, 3, ""},
		{"(2/3) upgrading firefox...", EventPkgProgress, "firefox", 2, 3, ""},
		{"(1/2) Arming ConditionNeedsUpdate...", EventPkgProgress, "", 1, 2, "Arming ConditionNeedsUpdate"},
		{"warning: directory permissions differ on /boot/", EventWarning, "", 0, 0, ""},
		{"error: failed to prepare transaction (could not satisfy dependencies)", EventError, "", 0, 0, ""},
	}
	for _, tc := range tests {
		ev := ParsePacmanLine(tc.line)
		if ev.Kind != tc.wantKind {
			t.Fatalf("line %q: want kind %v, got %v", tc.line, tc.wantKind, ev.Kind)
		}
		if ev.PkgName != tc.wantPkg || ev.Current != tc.wantCur || ev.Total != tc.wantTot {
			t.Fatalf("line %q: got pkg=%q %d/%d", tc.line, ev.PkgName, ev.Current, ev.Total)
		}
		if tc.wantPhase != "" && ev.Phase != tc.wantPhase {
			t.Fatalf("line %q: want phase %q, got %q", tc.line, tc.wantPhase, ev.Phase)
		}
	}
}

func TestSuggestInteractiveRetry(t *testing.T) {
	if !SuggestInteractiveRetry([]string{":: foo and bar are in conflict. Remove bar? [y/N]"}) {
		t.Fatalf("expected conflict suggestion")
	}
	if SuggestInteractiveRetry([]string{"error: target not found: nonexistentpkg"}) {
		t.Fatalf("did not expect interactive retry suggestion for missing package")
	}
}
