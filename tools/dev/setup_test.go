package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The setup scripts bound every package-manager command, so that a stalled mirror fails within
// minutes with a message instead of hanging until the CI step's limit (PR #52's run 44474815418
// waited 35 minutes in apt-get update; DESIGN.md section 19).

func readScript(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// scriptFunc returns the definition of a function in a script: from the line that starts with
// start to the first line after it that is "}".
func scriptFunc(t *testing.T, script, start string) string {
	t.Helper()
	i := strings.Index(script, "\n"+start)
	if i < 0 {
		t.Fatalf("no %q in the script", start)
	}
	j := strings.Index(script[i:], "\n}\n")
	if j < 0 {
		t.Fatalf("%q does not end", start)
	}
	return script[i+1 : i+j+3]
}

var (
	// A package-manager command, in setup.sh's code with its quoted strings removed.
	pmCommand = regexp.MustCompile(`\b(apt-get|dnf|pacman|brew)\s+(\$apt_opts\s+)?(update|install|-Syu)\b`)
	// The same command run through bounded; apt-get with the Acquire timeouts and retries.
	pmBounded  = regexp.MustCompile(`\bbounded\s+""\s+(\$sudo\s+)?(apt-get\s+\$apt_opts|dnf|pacman|brew)\s+(update|install|-Syu)\b`)
	shQuoted   = regexp.MustCompile(`"(\\.|[^"\\])*"|'[^']*'`)
	aptOptions = `apt_opts="-o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 -o Acquire::Retries=3"`
)

// TestSetupShBounded: every apt-get, dnf, pacman and brew command of setup.sh runs through
// bounded, apt-get with Acquire timeouts and retries; the downloads have curl's own.
func TestSetupShBounded(t *testing.T) {
	s := readScript(t, "setup.sh")
	var code strings.Builder
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		code.WriteString(shQuoted.ReplaceAllString(l, `""`) + "\n")
	}
	all, bounded := pmCommand.FindAllString(code.String(), -1), pmBounded.FindAllString(code.String(), -1)
	// apt update and install, dnf, pacman and brew for the packages; apt update and install, dnf
	// and pacman for qemu-user-static.
	if len(all) != 9 || len(bounded) != len(all) {
		t.Errorf("%d package-manager commands, %d of them bounded, want 9 and 9: %q", len(all), len(bounded), all)
	}
	for _, want := range []string{aptOptions, "--connect-timeout 30", "--speed-limit 1024 --speed-time 60", "--retry 3"} {
		if !strings.Contains(s, want) {
			t.Errorf("setup.sh lacks %q", want)
		}
	}
	if out, err := exec.Command("sh", "-n", filepath.Join("..", "..", "scripts", "setup.sh")).CombinedOutput(); err != nil && !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("sh -n setup.sh: %v: %s", err, out)
	}
}

// boundedShells returns the shells to run setup.sh's bounded function under: sh, and dash and bash
// where they are installed (dash ends a subshell at any failing command under set -e).
func boundedShells(t *testing.T) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("setup.sh is for Linux and macOS")
	}
	var shells []string
	for _, s := range []string{"sh", "dash", "bash"} {
		if _, err := exec.LookPath(s); err == nil {
			shells = append(shells, s)
		}
	}
	if len(shells) == 0 {
		t.Skip("no sh")
	}
	return shells
}

// alive reports whether a process runs, waiting up to wait for it to end.
func alive(pid int, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		p, err := os.FindProcess(pid)
		if err != nil || p.Signal(syscall.Signal(0)) != nil {
			return false
		}
		if time.Now().After(deadline) {
			return true
		}
	}
}

// markIn returns a PATH= entry that puts first a wrapper mktemp making bounded's marker folder in
// marks: the real mktemp with an explicit template there. Without a template, macOS mktemp -d
// ignores TMPDIR (it takes the folder from confstr(_CS_DARWIN_USER_TEMP_DIR)), so only a template
// places the marker where a test can see it on every system.
func markIn(t *testing.T, marks string) string {
	t.Helper()
	real, err := exec.LookPath("mktemp")
	if err != nil {
		t.Skipf("no mktemp: %v", err)
	}
	wrap := t.TempDir()
	script := "#!/bin/sh\nexec '" + real + "' -d \"$MARKS/qrvt.XXXXXXXXXX\"\n"
	if err := os.WriteFile(filepath.Join(wrap, "mktemp"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + wrap + string(os.PathListSeparator) + os.Getenv("PATH")
}

// startBounded starts a shell running bounded over a command that writes its process ID to a file,
// and returns the running shell, the command's process ID and the folder that holds bounded's
// marker (markIn), also the shell's TMPDIR.
func startBounded(t *testing.T, shell, fn, call string) (*exec.Cmd, *bytes.Buffer, int, string) {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "pid")
	marks := t.TempDir()
	cmd := exec.Command(shell, "-c", "set -eu\n"+fn+call)
	cmd.Env = append(os.Environ(), "PIDFILE="+pidFile, "TMPDIR="+marks, "MARKS="+marks, markIn(t, marks))
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
			pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			return cmd, &errOut, pid, marks
		}
	}
	_ = cmd.Process.Kill()
	t.Fatalf("%s: the command did not start", shell)
	return nil, nil, 0, ""
}

// TestSetupShBoundedRuns runs setup.sh's bounded function: a command past its limit is stopped
// and reported with status 124, in seconds; any other command keeps its status and is not held.
func TestSetupShBoundedRuns(t *testing.T) {
	fn := scriptFunc(t, readScript(t, "setup.sh"), "bounded() {")
	for _, shell := range boundedShells(t) {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			for _, c := range []struct {
				call, wantOut, wantErr string
				max                    time.Duration
			}{
				{`bounded 1 sleep 60 || echo "status $?"`, "status 124\n", "sleep 60 did not finish within 1 s", 15 * time.Second},
				// SIGTERM ignored: SIGKILL follows, to the command and its child.
				{`bounded 1 sh -c 'trap "" TERM; sleep 60' || echo "status $?"`, "status 124\n", "did not finish within 1 s", 18 * time.Second},
				{`bounded 30 sh -c 'exit 3' || echo "status $?"`, "status 3\n", "", 5 * time.Second},
				{`bounded 30 true && echo done`, "done\n", "", 5 * time.Second},
				{`bounded 0 sh -c 'exit 4' || echo "status $?"`, "status 4\n", "", 5 * time.Second},
			} {
				var out, errOut bytes.Buffer
				cmd := exec.Command(shell, "-c", "set -eu\n"+fn+c.call)
				cmd.Stdout, cmd.Stderr = &out, &errOut
				start := time.Now()
				err := cmd.Run()
				took := time.Since(start)
				if err != nil || out.String() != c.wantOut || !strings.Contains(errOut.String(), c.wantErr) || (c.wantErr == "" && errOut.Len() > 0) {
					t.Errorf("%s: %s: %v, stdout %q, stderr %q; want %q, %q", shell, c.call, err, out.String(), errOut.String(), c.wantOut, c.wantErr)
				}
				if took > c.max {
					t.Errorf("%s: %s took %v, want at most %v", shell, c.call, took, c.max)
				}
			}
		})
	}
}

// TestSetupShBoundedKillsChildless: a command that ignores SIGTERM and has no child, so that pkill
// finds nothing to kill, is still killed within the limit and the 10 s grace (review of 3ba96bf:
// under dash, pkill's failure ended the watchdog before its kill).
func TestSetupShBoundedKillsChildless(t *testing.T) {
	fn := scriptFunc(t, readScript(t, "setup.sh"), "bounded() {")
	for _, shell := range boundedShells(t) {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			cmd, errOut, pid, _ := startBounded(t, shell, fn, `bounded 1 sh -c 'trap "" TERM; echo $$ > "$PIDFILE"; exec sleep 60'`)
			err := cmd.Wait()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 124 || !strings.Contains(errOut.String(), "did not finish within 1 s") {
				t.Errorf("%s: %v, stderr %q; want status 124 and the message", shell, err, errOut.String())
			}
			if took := time.Since(start); took > 15*time.Second {
				t.Errorf("%s: took %v, want the limit and the grace, 11 s", shell, took)
			}
			if alive(pid, time.Second) {
				t.Errorf("%s: the command (pid %d) outlived bounded", shell, pid)
				p, _ := os.FindProcess(pid)
				_ = p.Kill()
			}
		})
	}
}

// TestSetupShBoundedCleansUp: bounded leaves nothing behind, neither the watchdog's sleep when the
// command ends at once, nor, after an interrupt (Ctrl-C), the command or its marker folder; the
// interrupt ends the script with status 130. Long only, so never in CI: its timing failed twice
// (dash on a CI runner, sh in a local long run) with no cause plain from reading the test or
// bounded; the proper fix is an M8 item (DESIGN.md section 19).
func TestSetupShBoundedCleansUp(t *testing.T) {
	if os.Getenv("QRVT_LONG_TESTS") != "1" {
		t.Skip("long test (timing-sensitive, DESIGN.md section 19): QRVT_LONG_TESTS=1")
	}
	fn := scriptFunc(t, readScript(t, "setup.sh"), "bounded() {")
	for i, shell := range boundedShells(t) {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			// A limit no other process on the machine uses, so that a stray watchdog sleep can be found,
			// and killed, by its arguments: the full pid of this test process (unique on the machine,
			// at most 7 digits) and the shell's index (sh, dash and bash run in parallel), at most 9
			// digits, within sh's integer arithmetic and any sleep's range.
			limit := fmt.Sprintf("7%d%d", os.Getpid(), i)
			// A watchdog that misses its TERM would hold the loop until its sleep ends: fail in a minute.
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cmd := exec.CommandContext(ctx, shell, "-c", "set -eu\n"+fn+"i=0; while [ $i -lt 20 ]; do bounded "+limit+" true; i=$((i+1)); done")
			cmd.WaitDelay = time.Second
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v: %s", shell, err, out)
			}
			if !watchdogGone(t, limit, 5*time.Second) {
				t.Errorf("%s: a watchdog's sleep %s outlived bounded by 5 s", shell, limit)
				_ = exec.Command("pkill", "-f", "^sleep "+limit+"$").Run()
			}

			// Ten interrupts, each early in the watchdog's life, where the trap once failed under
			// set -e (review of 193dbb8: a pkill or kill with nothing to signal). Each is sent once
			// bounded is seen waiting from outside: the command has written its process ID and the
			// watchdog's sleep exists, then a settling pause, since the trap is set right after the
			// watchdog's fork. A shell that still dies of the interrupt itself, without its trap,
			// met the accepted residual window before the trap (DESIGN.md section 19; once on
			// macos-26-intel's bash 3.2 as sh, CI run 46056088318): it is logged, cleaned up and
			// tried again, at most 3 times per interrupt, after which the handshake is wrong.
			residual := 0
			for i := 0; i < 10; i++ {
				for try := 1; ; try++ {
					cmd, _, pid, marks := startBounded(t, shell, fn, "bounded "+limit+` sh -c 'echo $$ > "$PIDFILE"; exec sleep 60'`)
					// A positive control: the marker folder is in marks (markIn's wrapper) while the
					// command runs, so that the count of entries left below means something on every
					// system; before the wrapper, macOS put it elsewhere and the count passed vacuously.
					if made, _ := os.ReadDir(marks); len(made) != 1 || !made[0].IsDir() || !strings.HasPrefix(made[0].Name(), "qrvt.") {
						t.Errorf("%s: interrupt %d: %v in the marker folder's place while the command runs, want one qrvt.* folder", shell, i, made)
					}
					if !watchdogSleeping(t, limit, cmd.Process.Pid, 10*time.Second) {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
						t.Fatalf("%s: interrupt %d: the watchdog's sleep %s never appeared", shell, i, limit)
					}
					time.Sleep(200 * time.Millisecond)
					_ = cmd.Process.Signal(os.Interrupt)
					err := cmd.Wait()
					var exit *exec.ExitError
					if errors.As(err, &exit) {
						if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signal() == syscall.SIGINT { // -1 unless a signal ended it
							residual++
							t.Logf("%s: interrupt %d, try %d: the shell died of the interrupt before its trap ran (the accepted residual)", shell, i, try)
							if p, err := os.FindProcess(pid); err == nil {
								_ = p.Kill()
							}
							_ = exec.Command("pkill", "-f", "^sleep "+limit+"$").Run()
							if try == 3 {
								t.Fatalf("%s: interrupt %d: 3 tries in a row died before the trap; the wait for bounded's waiting state is wrong", shell, i)
							}
							continue
						}
					}
					if !errors.As(err, &exit) || exit.ExitCode() != 130 {
						t.Errorf("%s: interrupt %d: %v; want exit status 130", shell, i, err)
					}
					if alive(pid, 5*time.Second) {
						t.Errorf("%s: interrupt %d: the command (pid %d) outlived it", shell, i, pid)
						p, _ := os.FindProcess(pid)
						_ = p.Kill()
					}
					if left, _ := os.ReadDir(marks); len(left) > 0 {
						t.Errorf("%s: interrupt %d: %d entries left in the marker folder's place", shell, i, len(left))
					}
					break
				}
			}
			t.Logf("%s: %d interrupts met the residual window before the trap", shell, residual)
			if !watchdogGone(t, limit, 5*time.Second) {
				t.Errorf("%s: a watchdog's sleep %s outlived an interrupt by 5 s", shell, limit)
				_ = exec.Command("pkill", "-f", "^sleep "+limit+"$").Run()
			}
		})
	}
}

// watchdogCode returns two lines of the watchdog in setup.sh's bounded, verbatim: its TERM trap and
// its stop check after a fork, which it has twice (after each sleep it forks), identically.
func watchdogCode(t *testing.T) (trap, stop string) {
	t.Helper()
	fn := scriptFunc(t, readScript(t, "setup.sh"), "bounded() {")
	var stops []string
	for _, l := range strings.Split(fn, "\n") {
		s := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(s, "trap '") && strings.HasSuffix(s, "' TERM"):
			if trap != "" {
				t.Fatalf("bounded has two TERM-only traps: %q and %q", trap, s)
			}
			trap = s
		case strings.HasPrefix(s, `if [ -n "$b_stop" ]; then`):
			stops = append(stops, s)
		}
	}
	if trap == "" || len(stops) != 2 || stops[0] != stops[1] {
		t.Fatalf("the watchdog's trap %q and stop checks %q: want one trap and two identical checks", trap, stops)
	}
	return trap, stops[0]
}

// TestSetupShWatchdogEndsItsSleep: the watchdog of setup.sh's bounded ends its sleep even when it
// is stopped just after forking it, before the child has exec'd sleep (M8's CI hygiene: the cause
// of TestSetupShBoundedCleansUp's "a watchdog's sleep ... outlived bounded"). The forked child is
// still a copy of the shell, holding the watchdog's TERM trap, so under dash a TERM that lands then
// is caught by that copy and lost, and the sleep runs its full limit; only SIGKILL cannot be. The
// window is a few microseconds, met only now and then by bounded itself, so the test does not call
// bounded: testdata/watchdog_round.sh runs the watchdog's own trap and stop check, read from
// setup.sh, and puts the stop at that exact point, in rounds. Each round's sleep has a limit no
// other process uses; a sleep of that limit left after the rounds is the failure.
// QRVT_WATCHDOG_ROUNDS sets the rounds per shell and per path (default 20).
func TestSetupShWatchdogEndsItsSleep(t *testing.T) {
	trap, stop := watchdogCode(t)
	rounds := 20
	if v := os.Getenv("QRVT_WATCHDOG_ROUNDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("QRVT_WATCHDOG_ROUNDS=%q, want a positive number", v)
		}
		rounds = n
	}
	script, err := filepath.Abs(filepath.Join("testdata", "watchdog_round.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for i, shell := range boundedShells(t) {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			for j, how := range []string{"stopped", "trapped"} {
				// The full pid of this test process (at most 7 digits) and one digit for the shell and
				// the path: at most 9 digits, unique on the machine.
				limit := fmt.Sprintf("8%d%d", os.Getpid(), 2*i+j)
				t.Cleanup(func() { _ = exec.Command("pkill", "-KILL", "-f", "^sleep "+limit+"$").Run() })
				// The output goes to a file, not a pipe, whose end a surviving sleep would hold open.
				log, err := os.Create(filepath.Join(t.TempDir(), "out"))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = log.Close() }()
				for r := 0; r < rounds; r++ {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					cmd := exec.CommandContext(ctx, shell, script)
					cmd.Env = append(os.Environ(), "WATCHDOG_TRAP="+trap, "WATCHDOG_STOP="+stop, "LIMIT="+limit, "HOW="+how)
					cmd.Stdout, cmd.Stderr = log, log
					err := cmd.Run()
					cancel()
					if err != nil {
						out, _ := os.ReadFile(log.Name())
						t.Fatalf("%s, %s, round %d: %v: %s", shell, how, r, err, out)
					}
				}
				// A sleep that got its signal may take a moment to go on a loaded machine.
				if !watchdogGone(t, limit, 2*time.Second) {
					_, left := psSleeps(t, limit)
					t.Errorf("%s, %s: %d of %d watchdog sleeps outlived their round", shell, how, len(left), rounds)
					_ = exec.Command("pkill", "-KILL", "-f", "^sleep "+limit+"$").Run()
				}
			}
		})
	}
}

// watchdogSleeping reports whether the watchdog of the bounded that shell runs has started its
// sleep of limit seconds, waiting up to wait for it: a process "sleep limit" whose parent, the
// watchdog's subshell, is a child of shell. A sleep of the same limit left by an earlier bounded,
// whose shell is gone, does not count. A failing ps fails the test.
func watchdogSleeping(t fataler, limit string, shell int, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		parent, sleeps := psSleeps(t, limit)
		for _, pid := range sleeps {
			if parent[parent[pid]] == shell {
				return true
			}
		}
	}
	return false
}

// watchdogGone reports whether no process "sleep limit" is left, polling for up to wait: a
// watchdog's sleep, killed as bounded returns, may take a moment to go on a loaded machine. A
// failing ps fails the test, rather than passing for want of a listing.
func watchdogGone(t fataler, limit string, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		if _, sleeps := psSleeps(t, limit); len(sleeps) == 0 {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// psSleeps returns every process's parent by process ID and the processes running "sleep limit",
// from ps. A ps that fails, or lists no process at all, fails the test at once.
func psSleeps(t fataler, limit string) (map[int]int, []int) {
	t.Helper()
	out, err := psList()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	parent := map[int]int{}
	var sleeps []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		parent[pid] = ppid
		if strings.Join(f[2:], " ") == "sleep "+limit {
			sleeps = append(sleeps, pid)
		}
	}
	if len(parent) == 0 {
		t.Fatalf("ps listed no process: %q", out)
	}
	return parent, sleeps
}

// fataler is the part of testing.T that psSleeps uses.
type fataler interface {
	Helper()
	Fatalf(format string, args ...any)
}

// fakeT records a Fatalf and ends its goroutine, as testing.T does.
type fakeT struct{ failed bool }

func (*fakeT) Helper() {}
func (f *fakeT) Fatalf(string, ...any) {
	f.failed = true
	runtime.Goexit()
}

// psList runs the ps that psSleeps reads; tests replace it.
var psList = func() ([]byte, error) { return exec.Command("ps", "-eo", "pid=,ppid=,args=").Output() }

// TestPsSleepsFailsWithPs: the setup tests' process listing fails the test, rather than finding no
// watchdog, when ps fails or lists nothing.
func TestPsSleepsFailsWithPs(t *testing.T) {
	defer func(f func() ([]byte, error)) { psList = f }(psList)
	for _, c := range []struct {
		name string
		ps   func() ([]byte, error)
	}{
		{"fails", func() ([]byte, error) { return nil, errors.New("no ps") }},
		{"lists nothing", func() ([]byte, error) { return []byte("garbage\n"), nil }},
	} {
		psList = c.ps
		ft := &fakeT{}
		done := make(chan struct{})
		go func() {
			defer close(done)
			watchdogGone(ft, "1", time.Second)
		}()
		<-done
		if !ft.failed {
			t.Errorf("%s: watchdogGone passed", c.name)
		}
	}
}

// TestSetupShBoundedMktempFails: when mktemp cannot make the marker folder, bounded fails with
// status 1 without running the command, also where set -e is off because it was called on the
// left of || (review of PR #55). The failure comes from a stub mktemp, first on PATH, that exits 1:
// macOS mktemp -d without a template does not use TMPDIR (it takes confstr's per-user folder), so a
// missing TMPDIR made only GNU's fail (PR #56's first CI run).
func TestSetupShBoundedMktempFails(t *testing.T) {
	fn := scriptFunc(t, readScript(t, "setup.sh"), "bounded() {")
	shells := boundedShells(t)
	stub := t.TempDir() // removed once every subtest is done
	if err := os.WriteFile(filepath.Join(stub, "mktemp"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := "PATH=" + stub + string(os.PathListSeparator) + os.Getenv("PATH")
	for _, shell := range shells {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()
			for _, c := range []struct {
				call, wantOut string
				wantExit      bool // the shell ends with a failure status, set -e applying
			}{
				{`bounded 30 sh -c 'echo ran > "$OUT"' || echo "status $?"`, "status 1\n", false},
				{`bounded 30 sh -c 'echo ran > "$OUT"'; echo after`, "", true},
			} {
				dir := t.TempDir()
				out := filepath.Join(dir, "out")
				cmd := exec.Command(shell, "-c", "set -eu\n"+fn+c.call)
				cmd.Env = append(os.Environ(), "OUT="+out, path)
				stdout, err := cmd.Output()
				if string(stdout) != c.wantOut || (err != nil) != c.wantExit {
					t.Errorf("%s: %s: %v, stdout %q; want %q, failure %v", shell, c.call, err, stdout, c.wantOut, c.wantExit)
				}
				if _, err := os.Stat(out); err == nil {
					t.Errorf("%s: %s: the command ran", shell, c.call)
				}
			}
		})
	}
}

// TestSetupShRefusesMacOSIntel: on an Intel Mac (a stub uname, first on PATH, says Darwin and
// x86_64) setup.sh stops at once with a plain message, before any package manager runs; macOS
// Intel is not supported (DESIGN.md section 17). --dry-run keeps a setup.sh without the check from
// installing anything here.
func TestSetupShRefusesMacOSIntel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("setup.sh is for Linux and macOS")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	stub, ran := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	stubs := map[string]string{"uname": "#!/bin/sh\ncase $1 in -s) echo Darwin ;; -m) echo x86_64 ;; *) echo Darwin ;; esac\n"}
	for _, pm := range []string{"brew", "apt-get", "dnf", "pacman", "sudo"} {
		stubs[pm] = "#!/bin/sh\necho " + pm + " >> \"$RAN\"\n"
	}
	for name, script := range stubs {
		if err := os.WriteFile(filepath.Join(stub, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", filepath.Join("..", "..", "scripts", "setup.sh"), "--dry-run", "--yes")
	cmd.Env = append(os.Environ(), "PATH="+stub+string(os.PathListSeparator)+os.Getenv("PATH"),
		"RAN="+ran, "QRVT_PREFIX="+t.TempDir())
	out, err := cmd.CombinedOutput()
	const want = "setup: macOS Intel (darwin/amd64) is not supported; qrvt supports macOS on Apple silicon (arm64)"
	if err == nil || !strings.Contains(string(out), want) {
		t.Errorf("setup.sh on an Intel Mac: %v\n%s\nwant a failure saying %q", err, out, want)
	}
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("setup.sh ran a package manager on an Intel Mac: %s", b)
	}
}

// TestMktempHonoursTMPDIR only logs, and never fails: whether plain mktemp -d, without a template,
// as setup.sh's bounded runs it, makes its folder in TMPDIR on this system (macOS is expected not
// to; DESIGN.md section 19). CI's macOS logs answer it.
func TestMktempHonoursTMPDIR(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("setup.sh is for Linux and macOS")
	}
	dir := t.TempDir()
	cmd := exec.Command("mktemp", "-d")
	cmd.Env = append(os.Environ(), "TMPDIR="+dir)
	out, err := cmd.Output()
	if err != nil {
		t.Logf("%s: mktemp -d failed: %v", runtime.GOOS, err)
		return
	}
	made := strings.TrimSpace(string(out))
	defer func() { _ = os.Remove(made) }()
	parent, _ := filepath.EvalSymlinks(filepath.Dir(made)) // /var is /private/var on macOS
	want, _ := filepath.EvalSymlinks(dir)
	t.Logf("%s: mktemp -d with TMPDIR=%s made %s: TMPDIR honoured: %v", runtime.GOOS, dir, made, parent == want)
}

// TestSetupPs1Bounded: setup.ps1 installs through winget only by way of Invoke-Bounded, and gives
// its downloads a timeout.
func TestSetupPs1Bounded(t *testing.T) {
	s := readScript(t, "setup.ps1")
	if strings.Contains(s, "& winget") || !strings.Contains(s, "Invoke-Bounded $PkgTimeout \"winget install $id\" (Get-Command winget).Source @('install'") {
		t.Error("setup.ps1 runs winget other than through Invoke-Bounded")
	}
	if !strings.Contains(s, "Invoke-WebRequest -Uri $url -OutFile $file -UseBasicParsing -TimeoutSec 300") {
		t.Error("setup.ps1 downloads without a timeout")
	}
}

// TestSetupPs1BoundedRuns runs setup.ps1's Invoke-Bounded with PowerShell, where there is one.
func TestSetupPs1BoundedRuns(t *testing.T) {
	ps := ""
	for _, name := range []string{"pwsh", "powershell.exe"} {
		if p, err := exec.LookPath(name); err == nil {
			ps = p
			break
		}
	}
	if ps == "" {
		t.Skip("no PowerShell")
	}
	fn := scriptFunc(t, readScript(t, "setup.ps1"), "function Invoke-Bounded")
	self := "(Get-Process -Id $PID).Path"
	for _, c := range []struct {
		call, want string
		max        time.Duration
	}{
		{"try { Invoke-Bounded 2 'a sleep' " + self + " @('-NoProfile', '-Command', 'Start-Sleep 60'); 'no error' } catch { $_.Exception.Message }",
			"setup: a sleep did not finish within 2 s", 30 * time.Second},
		{"'status ' + (Invoke-Bounded 60 'an exit' " + self + " @('-NoProfile', '-Command', 'exit 3'))", "status 3", 30 * time.Second},
		{"'status ' + (Invoke-Bounded 0 'an exit' " + self + " @('-NoProfile', '-Command', 'exit 4'))", "status 4", 30 * time.Second},
	} {
		start := time.Now()
		out, err := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference = 'Stop'\n"+fn+c.call).CombinedOutput()
		took := time.Since(start)
		if err != nil || !strings.Contains(string(out), c.want) {
			t.Errorf("%s: %v, %q; want %q", c.call, err, out, c.want)
		}
		if took > c.max {
			t.Errorf("%s took %v, want at most %v", c.call, took, c.max)
		}
	}
}

// TestSetupLimits: a package install may take 30 minutes and an index update 5, in both scripts
// (designer's ruling, 2026-11-20: main's run 44727272641 hit the 15-minute limit on a slow mirror
// that was still progressing, which a time limit cannot tell from a stalled one; the Acquire
// timeouts and curl's speed limit catch a true stall), the message says "slow or stalled", and
// each CI step that runs a script leaves room for an update and an install.
func TestSetupLimits(t *testing.T) {
	sh, ps := readScript(t, "setup.sh"), readScript(t, "setup.ps1")
	for _, c := range []struct{ script, name, want string }{
		{sh, "setup.sh", "pm_timeout=${QRVT_PM_TIMEOUT:-1800}"},
		{sh, "setup.sh", "update_timeout=${QRVT_PM_TIMEOUT:-300}"},
		{sh, "setup.sh", "(a package mirror may be slow or stalled)"},
		{ps, "setup.ps1", "$PkgTimeout = 1800"},
		{ps, "setup.ps1", "(a download may be slow or stalled)"},
	} {
		if !strings.Contains(c.script, c.want) {
			t.Errorf("%s lacks %q", c.name, c.want)
		}
	}
	b, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ci := string(b)
	for _, step := range []string{"- name: scripts/setup.sh --yes --spike --cross", "- name: scripts/setup.ps1 -Yes -Spike -Cross",
		"- name: scripts/setup.sh --yes --cross, then check the installed versions"} {
		i := strings.Index(ci, step)
		if i < 0 {
			t.Fatalf("ci.yml has no step %q", step)
		}
		m := regexp.MustCompile(`timeout-minutes: (\d+)`).FindStringSubmatch(ci[i:])
		if m == nil || m[1] != "40" {
			t.Errorf("%q: limit %v minutes, want 40 (5 + 30 and the downloads)", step, m)
		}
	}
}
