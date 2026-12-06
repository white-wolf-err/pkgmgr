//go:build linux

package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func TestInteractiveSessionPromptInputScrollbackAndCtrlC(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	tracker := history.NewTracker(store)

	// 1. Prompt + user key input + DSR query (\x1b[6n) + scrollback lines inside PTY.
	specs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf 'installing foo...\\n'; i=1; while [ $i -le 20 ]; do printf 'scroll-line-%02d\\n' \"$i\"; i=$((i + 1)); done; printf 'Proceed? [y/n] '; IFS= read -r ans; printf 'ANSWER=%s\\n' \"$ans\""},
		Description: "Interactive prompt check",
	}}

	runID := tracker.BeginOperation("install", "interactive_pty", "sh -c prompt", []string{"install:foo"}, []string{"foo"}, nil)
	sess, err := StartInteractiveSession(context.Background(), specs, store, tracker, runID, []string{"install:foo"}, 60, 10)
	if err != nil {
		t.Fatalf("StartInteractiveSession failed: %v", err)
	}
	defer sess.Close()

	// Wait until prompt appears in viewport.
	deadline := time.Now().Add(5 * time.Second)
	sawPrompt := false
	for time.Now().Before(deadline) {
		vp := sess.Viewport(0)
		joined := strings.Join(vp.Lines, "\n")
		if strings.Contains(joined, "Proceed? [y/n]") {
			sawPrompt = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !sawPrompt {
		t.Fatalf("timed out waiting for prompt; viewport=%q", strings.Join(sess.Viewport(0).Lines, "\n"))
	}

	// Send 'y' + Enter through cvt key encoder -> PTY.
	sess.SendKey(tea.KeyPressMsg{Code: 'y', Text: "y"})
	sess.SendKey(tea.KeyPressMsg{Code: tea.KeyEnter})

	select {
	case <-sess.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for interactive session completion")
	}

	res, ok := sess.Result()
	if !ok || !res.Success {
		t.Fatalf("expected successful interactive run, ok=%v res=%+v", ok, res)
	}
	vpBottom := sess.Viewport(0)
	if !strings.Contains(strings.Join(vpBottom.Lines, "\n"), "ANSWER=y") {
		t.Fatalf("expected ANSWER=y in viewport, got:\n%s", strings.Join(vpBottom.Lines, "\n"))
	}
	if vpBottom.MaxScroll == 0 {
		t.Fatalf("expected scrollback lines captured from 20+ lines in 10-row viewport")
	}
	vpScrolled := sess.Viewport(vpBottom.MaxScroll)
	if !strings.Contains(strings.Join(vpScrolled.Lines, "\n"), "scroll-line-01") {
		t.Fatalf("expected scrollback top to show early lines, got:\n%s", strings.Join(vpScrolled.Lines, "\n"))
	}

	// Verify resize propagates cleanly.
	sess.Resize(72, 14)
	if vpResized := sess.Viewport(0); len(vpResized.Lines) != 14 {
		t.Fatalf("expected 14 rows after Resize(72, 14), got %d", len(vpResized.Lines))
	}

	// 2. Test Ctrl+C (\x03) sent into interactive PTY interrupts child cleanly and logs it.
	cancelSpecs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf 'waiting...\\n'; sleep 10"},
		Description: "Interruptible wait",
	}}
	runID2 := tracker.BeginOperation("install", "interactive_pty", "sleep 10", []string{"install:bar"}, []string{"bar"}, nil)
	sess2, err := StartInteractiveSession(context.Background(), cancelSpecs, store, tracker, runID2, []string{"install:bar"}, 60, 10)
	if err != nil {
		t.Fatalf("StartInteractiveSession 2 failed: %v", err)
	}
	defer sess2.Close()

	deadline2 := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline2) {
		if strings.Contains(strings.Join(sess2.Viewport(0).Lines, "\n"), "waiting...") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	sess2.SendKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	select {
	case <-sess2.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for Ctrl+C to interrupt child in PTY")
	}
	res2, _ := sess2.Result()
	if res2.Success || !res2.UserAborted {
		t.Fatalf("expected UserAborted=true after Ctrl+C in PTY, got %+v", res2)
	}

	recs, err := store.ReadRecent(10)
	if err != nil || len(recs) < 4 {
		t.Fatalf("expected history records for both interactive runs, got %d err=%v", len(recs), err)
	}
	if recs[0].Status != "interrupted" || recs[0].Signal != "SIGINT" {
		t.Fatalf("expected newest record interrupted SIGINT, got %+v", recs[0])
	}
}

func TestInteractiveSessionCtrlCTrapAndForceEscalation(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	// 1. Subprocess trapping INT receives SIGINT/ETX cleanly and exits promptly.
	trapSpecs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "trap 'printf \"CAUGHT_INT\\n\"; exit 130' INT; printf 'trap-ready\\n'; while :; do sleep 0.1; done"},
		Description: "Trap INT",
	}}
	sess1, err := StartInteractiveSession(context.Background(), trapSpecs, store, nil, "", []string{"install:trap"}, 60, 10)
	if err != nil {
		t.Fatalf("StartInteractiveSession trap failed: %v", err)
	}
	defer sess1.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(strings.Join(sess1.Viewport(0).Lines, "\n"), "trap-ready") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	start1 := time.Now()
	sess1.SendKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	select {
	case <-sess1.Done():
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for trapped INT process to exit")
	}
	if elapsed := time.Since(start1); elapsed > 2*time.Second {
		t.Fatalf("expected trapped INT process to stop promptly, took %v", elapsed)
	}
	res1, _ := sess1.Result()
	if res1.Success || !res1.UserAborted {
		t.Fatalf("expected UserAborted=true, got %+v", res1)
	}
	if !strings.Contains(strings.Join(sess1.Viewport(0).Lines, "\n"), "CAUGHT_INT") {
		t.Fatalf("expected CAUGHT_INT in viewport, got:\n%s", strings.Join(sess1.Viewport(0).Lines, "\n"))
	}

	// 2. Subprocess ignoring INT stops promptly via 2nd Ctrl+C force escalation (killing child group too).
	ignoreSpecs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "trap '' INT; printf 'ign-ready\\n'; sleep 20"},
		Description: "Ignore INT",
	}}
	sess2, err := StartInteractiveSession(context.Background(), ignoreSpecs, store, nil, "", []string{"install:ign"}, 60, 10)
	if err != nil {
		t.Fatalf("StartInteractiveSession ignore failed: %v", err)
	}
	defer sess2.Close()

	deadline2 := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline2) {
		if strings.Contains(strings.Join(sess2.Viewport(0).Lines, "\n"), "ign-ready") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	start2 := time.Now()
	sess2.SendKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	time.Sleep(40 * time.Millisecond)
	sess2.SendKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	select {
	case <-sess2.Done():
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for 2x Ctrl+C to force-stop SIGINT-ignoring child")
	}
	if elapsed := time.Since(start2); elapsed > 1500*time.Millisecond {
		t.Fatalf("expected 2x Ctrl+C to force-stop promptly, took %v", elapsed)
	}
	res2, _ := sess2.Result()
	if res2.Success || !res2.UserAborted {
		t.Fatalf("expected UserAborted=true on 2x Ctrl+C force-stop, got %+v", res2)
	}

	// 3. Single Ctrl+C also auto-escalates when a child ignores SIGINT.
	sess3, err := StartInteractiveSession(context.Background(), ignoreSpecs, store, nil, "", []string{"install:ign-single"}, 60, 10)
	if err != nil {
		t.Fatalf("StartInteractiveSession single ignore failed: %v", err)
	}
	defer sess3.Close()

	deadline3 := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline3) {
		if strings.Contains(strings.Join(sess3.Viewport(0).Lines, "\n"), "ign-ready") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	start3 := time.Now()
	sess3.Interrupt()
	select {
	case <-sess3.Done():
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for single Ctrl+C escalation on SIGINT-ignoring child")
	}
	if elapsed := time.Since(start3); elapsed > 2500*time.Millisecond {
		t.Fatalf("expected single Ctrl+C escalation to stop within 2.5s, took %v", elapsed)
	}
	res3, _ := sess3.Result()
	if res3.Success || !res3.UserAborted {
		t.Fatalf("expected UserAborted=true on single Ctrl+C escalation, got %+v", res3)
	}
}
