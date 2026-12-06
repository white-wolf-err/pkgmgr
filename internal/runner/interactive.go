package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/history"
)

// InteractiveViewport holds a thread-safe snapshot of the embedded terminal screen.
type InteractiveViewport struct {
	Lines         []string
	CursorX       int
	CursorY       int
	CursorVisible bool
	CursorShape   tea.CursorShape
	CursorBlink   bool
	MaxScroll     int
	AltScreen     bool
}

// InteractiveSession runs one or more interactive commands inside an embedded
// Linux PTY + cvt virtual terminal emulator so prompts, passwords, and curses/ANSI
// output render directly inside the TUI without leaving the alternate screen.
type InteractiveSession struct {
	emu     *cvt.SafeEmulator
	store   *history.Store
	tracker *history.RunTracker
	runID   string
	targets []string

	ctx    context.Context
	cancel context.CancelFunc

	mu              sync.Mutex
	master          *os.File
	activeCmd       *exec.Cmd
	activeStepDone  chan struct{}
	ctrlCCount      int
	userInterrupted bool
	escalating      bool
	cols            int
	rows            int
	running         bool
	closed          bool
	result          TxResult
	hasResult       bool

	notifyCh  chan struct{}
	doneCh    chan struct{}
	closeOnce sync.Once
}

// StartInteractiveSession allocates a PTY, initializes a concurrency-safe cvt
// emulator, and begins executing specs sequentially in the background.
func StartInteractiveSession(
	parentCtx context.Context,
	specs []backend.CommandSpec,
	store *history.Store,
	tracker *history.RunTracker,
	runID string,
	targets []string,
	cols, rows int,
) (*InteractiveSession, error) {
	if len(specs) == 0 {
		return nil, errors.New("no commands to execute")
	}
	cols = max(24, cols)
	rows = max(6, rows)

	// Probe PTY allocation up front so platforms without /dev/ptmx can fall back cleanly.
	firstMaster, firstSlave, err := openPTYWithSize(cols, rows)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(parentCtx)
	emu := cvt.NewSafeEmulator(cols, rows)
	emu.SetScrollbackSize(5000)

	s := &InteractiveSession{
		emu:      emu,
		store:    store,
		tracker:  tracker,
		runID:    runID,
		targets:  append([]string(nil), targets...),
		ctx:      ctx,
		cancel:   cancel,
		cols:     cols,
		rows:     rows,
		running:  true,
		notifyCh: make(chan struct{}, 1),
		doneCh:   make(chan struct{}),
	}

	go s.pumpInput()
	go s.runSteps(specs, firstMaster, firstSlave)
	return s, nil
}

func (s *InteractiveSession) signalUpdate() {
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

// Updates returns a coalesced wakeup channel fired whenever screen content changes.
func (s *InteractiveSession) Updates() <-chan struct{} {
	return s.notifyCh
}

// Done is closed when all commands complete, fail, or are cancelled.
func (s *InteractiveSession) Done() <-chan struct{} {
	return s.doneCh
}

// IsRunning reports whether a child step is still executing.
func (s *InteractiveSession) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Result returns the completed transaction result once execution finishes.
func (s *InteractiveSession) Result() (TxResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result, s.hasResult
}

// Resize updates both the virtual terminal emulator and the active PTY window size.
func (s *InteractiveSession) Resize(cols, rows int) {
	cols = max(24, cols)
	rows = max(6, rows)

	s.mu.Lock()
	if s.closed || (s.cols == cols && s.rows == rows) {
		s.mu.Unlock()
		return
	}
	s.cols = cols
	s.rows = rows
	if s.master != nil {
		resizePTY(s.master, cols, rows)
	}
	s.mu.Unlock()

	s.emu.Resize(cols, rows)
	s.signalUpdate()
}

// SendKey encodes a Bubble Tea key press according to active VT terminal modes
// and delivers it into the PTY input stream. Ctrl+C is routed through Interrupt
// so both ETX (\x03) and foreground process-group SIGINT/escalation are delivered.
func (s *InteractiveSession) SendKey(msg tea.KeyPressMsg) {
	if (msg.Code == 'c' && msg.Mod == tea.ModCtrl) || msg.String() == "ctrl+c" {
		s.Interrupt()
		return
	}
	s.mu.Lock()
	canWrite := s.running && !s.closed
	s.mu.Unlock()
	if !canWrite {
		return
	}
	k := uv.Key(msg.Key())
	s.emu.SendKey(uv.KeyPressEvent(k))
}

// Interrupt delivers ETX (\x03) through the PTY master and signals the active
// child process group (-pgid SIGINT), escalating to SIGTERM/SIGKILL if the
// child ignores SIGINT or the user presses Ctrl+C a second time to force-stop.
func (s *InteractiveSession) Interrupt() {
	s.mu.Lock()
	if !s.running || s.closed {
		s.mu.Unlock()
		return
	}
	s.ctrlCCount++
	count := s.ctrlCCount
	s.userInterrupted = true
	m := s.master
	cmd := s.activeCmd
	stepDone := s.activeStepDone
	alreadyEsc := s.escalating
	if !alreadyEsc && cmd != nil && stepDone != nil {
		s.escalating = true
	}
	s.mu.Unlock()

	sendPTYByte(m, 0x03)

	if count == 1 {
		_ = interruptCmdGroup(m, cmd)
		if !alreadyEsc && cmd != nil && stepDone != nil {
			go escalateStop(m, cmd, stepDone, nil, 900*time.Millisecond, 350*time.Millisecond, s.cancel)
		}
		return
	}

	// Second or subsequent Ctrl+C force-stops the child group immediately.
	s.cancel()
	if cmd != nil {
		_ = terminateCmdGroup(m, cmd)
		if stepDone != nil {
			go escalateStop(m, cmd, stepDone, nil, 0, 200*time.Millisecond, nil)
		}
	}
}

// Paste sends pasted text into the PTY input stream, honoring bracketed paste mode.
func (s *InteractiveSession) Paste(text string) {
	if text == "" {
		return
	}
	s.mu.Lock()
	canWrite := s.running && !s.closed
	s.mu.Unlock()
	if !canWrite {
		return
	}
	s.emu.Paste(text)
}

// Cancel interrupts the active command group with SIGINT and escalates if needed.
func (s *InteractiveSession) Cancel() {
	s.mu.Lock()
	s.userInterrupted = true
	m := s.master
	cmd := s.activeCmd
	stepDone := s.activeStepDone
	alreadyEsc := s.escalating
	if !alreadyEsc && cmd != nil && stepDone != nil {
		s.escalating = true
	}
	s.mu.Unlock()

	s.cancel()
	if cmd != nil {
		sendPTYByte(m, 0x03)
		_ = interruptCmdGroup(m, cmd)
		if !alreadyEsc && stepDone != nil {
			go escalateStop(m, cmd, stepDone, nil, 350*time.Millisecond, 250*time.Millisecond, nil)
		}
	}
}

// Close stops any active command, waits briefly for clean teardown, and releases resources.
func (s *InteractiveSession) Close() {
	s.closeOnce.Do(func() {
		s.Cancel()
		select {
		case <-s.doneCh:
		case <-time.After(2600 * time.Millisecond):
		}
		s.mu.Lock()
		s.closed = true
		m := s.master
		s.master = nil
		s.mu.Unlock()
		if m != nil {
			_ = m.Close()
		}
		_ = s.emu.Close()
	})
}

// Viewport returns rendered terminal lines for the given scroll offset (0 = live bottom),
// along with cursor position/style relative to the viewport.
func (s *InteractiveSession) Viewport(scrollOffset int) InteractiveViewport {
	s.mu.Lock()
	cols := s.cols
	rows := s.rows
	closed := s.closed
	s.mu.Unlock()

	if closed {
		return InteractiveViewport{}
	}

	alt := s.emu.IsAltScreen()
	sbLen := 0
	if !alt {
		sbLen = s.emu.ScrollbackLen()
	}
	if scrollOffset < 0 {
		scrollOffset = 0
	}
	if scrollOffset > sbLen {
		scrollOffset = sbLen
	}

	screenLines := strings.Split(s.emu.Render(), "\n")
	for len(screenLines) < rows {
		screenLines = append(screenLines, "")
	}
	if len(screenLines) > rows {
		screenLines = screenLines[:rows]
	}

	if scrollOffset == 0 {
		pos := s.emu.CursorPosition()
		style, blink := s.emu.CursorStyle()
		var shape tea.CursorShape
		switch style {
		case cvt.CursorUnderline:
			shape = tea.CursorUnderline
		case cvt.CursorBar:
			shape = tea.CursorBar
		default:
			shape = tea.CursorBlock
		}
		cx := max(0, min(cols-1, pos.X))
		cy := max(0, min(rows-1, pos.Y))
		return InteractiveViewport{
			Lines:         screenLines,
			CursorX:       cx,
			CursorY:       cy,
			CursorVisible: !s.emu.CursorHidden(),
			CursorShape:   shape,
			CursorBlink:   blink,
			MaxScroll:     sbLen,
			AltScreen:     alt,
		}
	}

	// Render window across [sbLen - scrollOffset, sbLen - scrollOffset + rows).
	start := sbLen - scrollOffset
	out := make([]string, 0, rows)
	for i := 0; i < rows; i++ {
		idx := start + i
		if idx < sbLen {
			out = append(out, s.renderScrollbackLine(idx, cols))
		} else {
			scrIdx := idx - sbLen
			if scrIdx >= 0 && scrIdx < len(screenLines) {
				out = append(out, screenLines[scrIdx])
			} else {
				out = append(out, "")
			}
		}
	}

	return InteractiveViewport{
		Lines:         out,
		CursorVisible: false,
		MaxScroll:     sbLen,
		AltScreen:     alt,
	}
}

func (s *InteractiveSession) renderScrollbackLine(y, cols int) string {
	var ln uv.Line
	for x := 0; x < cols; x++ {
		cell := s.emu.ScrollbackCellAt(x, y)
		if cell == nil {
			break
		}
		ln = append(ln, *cell)
	}
	return ln.Render()
}

func (s *InteractiveSession) pumpInput() {
	buf := make([]byte, 4096)
	for {
		n, err := s.emu.Read(buf)
		if n > 0 {
			s.mu.Lock()
			m := s.master
			s.mu.Unlock()
			if m != nil {
				_, _ = m.Write(buf[:n])
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *InteractiveSession) runSteps(specs []backend.CommandSpec, firstMaster, firstSlave *os.File) {
	start := time.Now()
	var res TxResult
	seenApplied := make(map[string]struct{})
	defer close(s.doneCh)

	var bypassDir, bypassWrap string
	for _, sp := range specs {
		if sp.BypassOmarchyGuard && sp.NeedsSudoAuth && os.Geteuid() != 0 {
			if d, wp, err := CreateOmarchyBypassWrapper(); err == nil {
				bypassDir = d
				bypassWrap = wp
				defer os.RemoveAll(bypassDir)
			}
			break
		}
	}

	for i, spec := range specs {
		if s.isUserInterrupted() || errors.Is(s.ctx.Err(), context.Canceled) {
			if i == 0 {
				_ = firstSlave.Close()
				s.clearMaster(firstMaster)
			}
			res.ExitCode = 130
			res.UserAborted = true
			res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
			res.Elapsed = time.Since(start)
			FinalizeTxStats(&res, s.targets)
			s.finish(res, "interrupted", "SIGINT")
			return
		}

		cmdLine := strings.ReplaceAll(spec.CommandLine(), "\r\n", " ")
		cmdLine = strings.ReplaceAll(cmdLine, "\n", " ")
		res.CommandsExecuted = append(res.CommandsExecuted, cmdLine)
		_, _ = s.emu.Write([]byte(fmt.Sprintf("\x1b[1;34m==> [%d/%d] %s\x1b[0m\r\n", i+1, len(specs), cmdLine)))
		s.signalUpdate()

		var master, slave *os.File
		var ptyErr error
		if i == 0 {
			master, slave = firstMaster, firstSlave
		} else {
			s.mu.Lock()
			cols, rows := s.cols, s.rows
			s.mu.Unlock()
			master, slave, ptyErr = openPTYWithSize(cols, rows)
		}
		if ptyErr != nil {
			res.ExitCode = -1
			res.ErrorSummary = ptyErr.Error()
			res.Elapsed = time.Since(start)
			FinalizeTxStats(&res, s.targets)
			s.finish(res, "failed", "")
			return
		}

		stepDone := make(chan struct{})
		cmd := BuildExecCmdWithWrapper(s.ctx, spec, false, bypassWrap)
		cmd.Env = replaceOrAppendEnv(cmd.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
		cmd.Cancel = func() error {
			sendPTYByte(master, 0x03)
			_ = interruptCmdGroup(master, cmd)
			go escalateStop(master, cmd, stepDone, nil, 400*time.Millisecond, 300*time.Millisecond, nil)
			return nil
		}
		cmd.WaitDelay = 1500 * time.Millisecond
		attachPTY(cmd, slave)

		s.mu.Lock()
		s.master = master
		s.mu.Unlock()

		if err := cmd.Start(); err != nil {
			close(stepDone)
			_ = slave.Close()
			s.clearMaster(master)
			res.ExitCode = -1
			res.UserAborted = s.isUserInterrupted() || errors.Is(s.ctx.Err(), context.Canceled)
			status := "failed"
			sig := ""
			if res.UserAborted {
				res.ExitCode = 130
				res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
				status = "interrupted"
				sig = "SIGINT"
			} else {
				res.ErrorSummary = err.Error()
			}
			res.Elapsed = time.Since(start)
			_, _ = s.emu.Write([]byte(fmt.Sprintf("\r\n\x1b[1;31mError starting command: %v\x1b[0m\r\n", err)))
			FinalizeTxStats(&res, s.targets)
			s.finish(res, status, sig)
			return
		}
		_ = slave.Close()

		s.mu.Lock()
		s.activeCmd = cmd
		s.activeStepDone = stepDone
		s.escalating = false
		interruptedDuringStart := s.userInterrupted
		if interruptedDuringStart {
			s.escalating = true
		}
		s.mu.Unlock()

		if interruptedDuringStart {
			sendPTYByte(master, 0x03)
			_ = interruptCmdGroup(master, cmd)
			go escalateStop(master, cmd, stepDone, nil, 250*time.Millisecond, 200*time.Millisecond, s.cancel)
		}

		readDone := make(chan struct{})
		go func(m *os.File) {
			defer close(readDone)
			buf := make([]byte, 4096)
			var lineAcc bytes.Buffer
			for {
				n, rErr := m.Read(buf)
				if n > 0 {
					chunk := buf[:n]
					_, _ = s.emu.Write(chunk)
					s.captureLines(&lineAcc, chunk, &res, seenApplied)
					s.signalUpdate()
				}
				if rErr != nil {
					if lineAcc.Len() > 0 {
						s.recordLine(lineAcc.String(), &res, seenApplied)
						lineAcc.Reset()
					}
					return
				}
			}
		}(master)

		waitErr := cmd.Wait()
		s.clearActiveCmd(cmd, stepDone)

		// Allow buffered PTY bytes to flush, then ensure reader unblocks even if a grandchild held slave.
		select {
		case <-readDone:
			s.clearMaster(master)
		case <-time.After(350 * time.Millisecond):
			s.clearMaster(master)
			<-readDone
		}

		userAborted := s.isUserInterrupted() || errors.Is(s.ctx.Err(), context.Canceled)
		if waitErr != nil {
			exitCode, signaledInt := extractExitStatus(waitErr)
			res.ExitCode = exitCode
			res.UserAborted = userAborted || signaledInt
			if res.UserAborted {
				res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
				_, _ = s.emu.Write([]byte("\r\n\x1b[1;33m[Interrupted — press Enter or Esc to return]\x1b[0m\r\n"))
				res.Elapsed = time.Since(start)
				FinalizeTxStats(&res, s.targets)
				s.finish(res, "interrupted", "SIGINT")
				return
			}
			res.ErrorSummary = extractLastError(res.Lines, waitErr.Error())
			_, _ = s.emu.Write([]byte(fmt.Sprintf("\r\n\x1b[1;31m[Exited with code %d — press Enter or Esc to return]\x1b[0m\r\n", exitCode)))
			res.Elapsed = time.Since(start)
			FinalizeTxStats(&res, s.targets)
			s.finish(res, "failed", "")
			return
		}
		if userAborted {
			res.ExitCode = 130
			res.UserAborted = true
			res.ErrorSummary = "Transaction interrupted by user (SIGINT)"
			_, _ = s.emu.Write([]byte("\r\n\x1b[1;33m[Interrupted — press Enter or Esc to return]\x1b[0m\r\n"))
			res.Elapsed = time.Since(start)
			FinalizeTxStats(&res, s.targets)
			s.finish(res, "interrupted", "SIGINT")
			return
		}
	}

	res.Success = true
	res.Elapsed = time.Since(start)
	FinalizeTxStats(&res, s.targets)
	_, _ = s.emu.Write([]byte("\r\n\x1b[1;32m[Transaction complete — press Enter or Esc to return]\x1b[0m\r\n"))
	s.finish(res, "success", "")
}

func (s *InteractiveSession) isUserInterrupted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userInterrupted
}

func (s *InteractiveSession) clearActiveCmd(cmd *exec.Cmd, stepDone chan struct{}) {
	s.mu.Lock()
	if s.activeCmd == cmd {
		s.activeCmd = nil
	}
	if s.activeStepDone == stepDone {
		s.activeStepDone = nil
	}
	s.mu.Unlock()
	if stepDone != nil {
		close(stepDone)
	}
}

func (s *InteractiveSession) clearMaster(m *os.File) {
	if m == nil {
		return
	}
	shouldClose := false
	s.mu.Lock()
	if s.master == m {
		s.master = nil
		shouldClose = true
	}
	s.mu.Unlock()
	if shouldClose {
		_ = m.Close()
	}
}

func (s *InteractiveSession) finish(res TxResult, status, sig string) {
	if s.tracker != nil && s.runID != "" {
		s.tracker.FinishOperation(s.runID, status, res.Success, res.ExitCode, res.ErrorSummary, sig, res.AppliedPackages)
	} else {
		RecordHistory(s.store, "interactive_pty", strings.Join(res.CommandsExecuted, " && "), s.targets, res)
	}
	s.mu.Lock()
	s.running = false
	s.result = res
	s.hasResult = true
	s.mu.Unlock()
	s.signalUpdate()
}

func (s *InteractiveSession) captureLines(acc *bytes.Buffer, chunk []byte, res *TxResult, seen map[string]struct{}) {
	for _, b := range chunk {
		if b == '\n' || b == '\r' {
			if acc.Len() > 0 {
				s.recordLine(acc.String(), res, seen)
				acc.Reset()
			}
			continue
		}
		if acc.Len() < 8192 {
			_ = acc.WriteByte(b)
		}
	}
}

func (s *InteractiveSession) recordLine(raw string, res *TxResult, seen map[string]struct{}) {
	clean := strings.TrimSpace(ansi.Strip(raw))
	if clean == "" {
		return
	}
	res.Lines = append(res.Lines, clean)
	if len(res.Lines) > 1000 {
		res.Lines = res.Lines[len(res.Lines)-1000:]
	}
	ev := ParsePacmanLine(clean)
	if ev.Kind == EventPkgProgress && ev.PkgAction != "" && ev.PkgName != "" {
		entry := ev.PkgAction + ":" + ev.PkgName
		if _, ok := seen[entry]; !ok {
			seen[entry] = struct{}{}
			res.AppliedPackages = append(res.AppliedPackages, entry)
		}
		if s.tracker != nil {
			s.tracker.RecordPackageChange(ev.PkgAction, ev.PkgName)
		}
	}
}

func replaceOrAppendEnv(env []string, overrides ...string) []string {
	out := make([]string, 0, len(env)+len(overrides))
	keys := make(map[string]string, len(overrides))
	for _, ov := range overrides {
		if k, v, ok := strings.Cut(ov, "="); ok {
			keys[k] = v
		}
	}
	seen := make(map[string]bool, len(keys))
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok {
			if val, replace := keys[k]; replace {
				if !seen[k] {
					out = append(out, k+"="+val)
					seen[k] = true
				}
				continue
			}
		}
		out = append(out, kv)
	}
	for k, v := range keys {
		if !seen[k] {
			out = append(out, k+"="+v)
		}
	}
	return out
}
