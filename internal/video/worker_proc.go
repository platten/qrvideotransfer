package video

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// procRunner runs each job in a worker process: qrvt's own executable started with WorkerArg. The
// job travels over the worker's standard input, never through its arguments or environment; the
// results come back over its standard output, and every byte of them is treated as untrusted.
type procRunner struct {
	exe  string
	args []string
	// env is the worker's whole environment (see workerEnv).
	env []string
	// started, when set, is told each worker's process id (tests).
	started func(pid int)
	// noJob leaves the worker out of a Job Object on Windows and, on Linux, drops the parent-death
	// signal and the thread lock that goes with it, so that a test exercises only the worker's own
	// exit when its pipe closes (tests).
	noJob bool
}

// errWorkerStart marks a worker that could not be started; the job then runs in process.
var errWorkerStart = errors.New("cannot start an engine worker")

// workerEnv is the environment a worker gets: nothing but what the operating system needs to run a
// Go program, and, in tests, where coverage goes. It is never nil: exec.Cmd takes a nil Env as "inherit
// the whole environment". On Windows SYSTEMROOT is kept, and exec.Cmd adds it if it is unset.
func workerEnv() []string {
	env := []string{}
	keep := []string{"GOCOVERDIR"}
	if runtime.GOOS == "windows" {
		keep = append(keep, "SYSTEMROOT", "TEMP", "TMP")
	}
	for _, k := range keep {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// exec implements runner. The watchdog's cancellation kills the worker, then waits for it.
func (p *procRunner) exec(ctx context.Context, j *job, m *meter, cacheDir string) (int, error) {
	// Until the worker has started, loaded the engine and reserved the instance's memory (a first
	// compilation takes seconds to minutes, starting a process on a loaded machine can take seconds,
	// and so can reserving 512 MiB under memory pressure), it is not stalled; loadLimit bounds that
	// phase instead. Nor is it stalled while it waits for a worker slot. The program's input is sent
	// only once it is ready.
	var once sync.Once
	ready := make(chan struct{})
	m.waiting.Add(1)
	loaded := func() { once.Do(func() { close(ready); m.waiting.Add(-1) }) }
	defer loaded()
	in := ""
	wj := workerJob{Prog: j.prog, CacheDir: cacheDir, MaxOutput: j.maxOutput, Reads: j.progress == progReads, Module: j.module,
		Version: protocolVersion}
	var err error
	if j.input != "" {
		in = "/in/" + inputName(j.input)
		if wj.Input, err = filepath.Abs(j.input); err != nil {
			return 0, err
		}
	}
	if j.outDir != "" {
		if wj.OutDir, err = filepath.Abs(j.outDir); err != nil {
			return 0, err
		}
	}
	wj.Args = j.args(in, "/out")
	msg, err := json.Marshal(wj)
	if err != nil || len(msg) > maxJobMsg {
		return 0, fmt.Errorf("%w: job too large", ErrEngine)
	}
	tokens := workerSlots // the token goes back where it came from, even if a test swaps the channel
	// A select picks a free slot as readily as an ended context.
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	select {
	case tokens <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-tokens }()
	cmd := exec.Command(p.exe, p.args...) //nolint:gosec // qrvt's own executable
	cmd.Env, cmd.Dir, cmd.WaitDelay = p.env, os.TempDir(), waitDelay
	tail := &logTail{}
	cmd.Stderr = tail
	toWorker, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	fromWorker, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	release, err := startProc(cmd, !p.noJob)
	if err != nil {
		return 0, fmt.Errorf("%w: %w", errWorkerStart, err)
	}
	defer release()
	if p.started != nil {
		p.started(cmd.Process.Pid)
	}
	finished := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = cmd.Process.Kill()
		case <-finished:
		}
	}()
	m.loading.Store(true)
	var overdue atomic.Bool
	loadTimer := time.AfterFunc(loadLimit, func() {
		if m.memAt.Load() == 0 { // never became ready, or never reported its reservation
			overdue.Store(true)
			m.cancelledAt.CompareAndSwap(0, meterStamp(time.Now()))
			_ = cmd.Process.Kill()
		}
	})
	defer loadTimer.Stop()
	go feedWorker(toWorker, msg, j.stdin, ready, finished)
	rc, err := readWorker(bufio.NewReaderSize(fromWorker, 64<<10), j, m, loaded)
	close(finished)
	_ = toWorker.Close() // the worker's lifeline: it exits when this closes
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if overdue.Load() {
		return 0, loadError()
	}
	if err != nil {
		return 0, fmt.Errorf("%w; worker log: %s", err, tail.String())
	}
	return rc, nil
}

// feedWorker sends the job and, once the worker is ready, the program's standard input, if any; so a
// worker that refuses the job has consumed none of it. It keeps the pipe open afterwards: closing it
// tells the worker to exit.
func feedWorker(w io.Writer, job []byte, stdin io.Reader, ready, finished <-chan struct{}) {
	if writeMsg(w, msgJob, job) != nil {
		return
	}
	select {
	case <-ready:
	case <-finished:
		return
	}
	if stdin != nil {
		buf := make([]byte, maxChunk)
		for {
			n, err := stdin.Read(buf)
			if n > 0 && writeMsg(w, msgData, buf[:n]) != nil {
				return
			}
			if err != nil {
				break
			}
		}
	}
	_ = writeMsg(w, msgEnd, nil)
}

// readWorker dispatches the worker's messages until its exit message. Anything malformed ends the
// job with an error, before any allocation larger than one bounded message. Until the ready
// message, nothing but that message is accepted: anything else is a failure to start (startFailure).
func readWorker(r io.Reader, j *job, m *meter, loaded func()) (int, error) {
	var buf []byte
	var reads int64
	for ready := false; ; {
		var typ byte
		var err error
		typ, buf, err = readMsg(r, buf, parentLimit)
		if !ready && (err != nil || typ != msgReady) {
			return 0, startFailure(typ, buf, err)
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return 0, fmt.Errorf("%w: the engine worker ended without a result", ErrEngine)
			}
			return 0, fmt.Errorf("%w: %w", ErrEngine, err)
		}
		switch typ {
		case msgOut:
			if _, err := j.stdout.Write(buf); err != nil {
				return 0, err
			}
		case msgLog:
			_, _ = j.stderr.Write(buf)
		case msgProgress:
			if len(buf) != progressLen {
				return 0, fmt.Errorf("%w: worker protocol: progress of %d bytes", ErrEngine, len(buf))
			}
			if v := int64(binary.BigEndian.Uint64(buf)); v > reads { //nolint:gosec // compared, not trusted
				m.reads.Add(min(v-reads, 1<<40))
				reads = v
			}
			workerInput(m, buf)
		case msgReady:
			m.ready()
			loaded()
			ready = true
			degraded.Store(nil) // a worker reached ready: workers work again
		case msgExit:
			if len(buf) < 4 {
				return 0, fmt.Errorf("%w: worker protocol: short exit message", ErrEngine)
			}
			rc := int(int32(binary.BigEndian.Uint32(buf))) //nolint:gosec // a signed exit code
			if rc != 0 || len(buf) > 4 {
				_, _ = j.stderr.Write([]byte("\n" + sanitise(string(buf[4:]), logTailLen) + "\n"))
			}
			if rc == -1 {
				return 0, fmt.Errorf("%w: the worker refused the job: %s", ErrEngine, sanitise(string(buf[4:]), 200))
			}
			return rc, nil
		}
	}
}

// workerInput takes a progress message's input counts and phase times into m, for a time-bound error's
// breakdown and, for the reservation, the start of the stall clock. They are the worker's word, so
// they only ever grow and are clamped, and each phase time is placed at most a day after readiness
// and never later than the message's arrival.
func workerInput(m *meter, b []byte) {
	get := func(i int) int64 { return int64(min(binary.BigEndian.Uint64(b[8*i:]), 1<<62)) }
	if v := get(1); v > m.inBytes.Load() {
		m.inBytes.Store(v)
	}
	if v := get(2); v > m.inCalls.Load() {
		m.inCalls.Store(v)
	}
	now := meterStamp(time.Now())
	for i, at := range []*atomic.Int64{&m.firstIn, &m.memAt, &m.openAt} {
		if d := int64(binary.BigEndian.Uint64(b[24+8*i:])); d >= 0 && m.readyAt.Load() != 0 { //nolint:gosec // -1: not yet
			at.CompareAndSwap(0, min(m.readyAt.Load()+min(d, int64(24*time.Hour)), now))
		}
	}
}

// startFailure describes how a worker ended before its ready message, which it sends before any guest
// code runs, as a failure to start: a refusal of the protocol version (the executable on disk may be
// another release), an exit, a broken message or any other message. Nothing of the job has happened
// and nothing the worker sent is passed on, so the job can run in process instead.
func startFailure(typ byte, buf []byte, err error) error {
	switch {
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%w: the engine worker ended before it was ready", errWorkerStart)
	case err != nil:
		return fmt.Errorf("%w: the engine worker failed before it was ready: %w", errWorkerStart, err)
	case typ == msgExit && len(buf) >= 4 && int32(binary.BigEndian.Uint32(buf)) == exitVersion: //nolint:gosec // a signed exit code
		return fmt.Errorf("%w: the worker speaks another protocol version (%s); this program speaks %d",
			errWorkerStart, sanitise(string(buf[4:]), 100), protocolVersion)
	case typ == msgExit && len(buf) >= 4:
		return fmt.Errorf("%w: the engine worker failed before it was ready (exit %d): %s", errWorkerStart,
			int32(binary.BigEndian.Uint32(buf)), sanitise(string(buf[4:]), 200)) //nolint:gosec // a signed exit code
	}
	return fmt.Errorf("%w: the engine worker sent a malformed or early message (type 0x%02x) before it was ready", errWorkerStart, typ)
}

// waitDelay bounds how long a killed worker may take to be reaped.
const waitDelay = 5 * time.Second

// workerSlots holds one token per engine worker process allowed to run in this process: at most
// WorkerProcesses() at once, whoever starts them. A job waiting for a token is waiting, not stalled,
// and its wait counts against no bound but its context. The cap keeps this process's own workers
// from oversubscribing the CPUs it may use; it cannot limit other processes on the machine (DESIGN.md
// section 8).
var workerSlots = make(chan struct{}, workerCount(runtime.GOMAXPROCS(0), physicalMemory()))

// workerMemory is what each worker is counted at: the worst process memory measured for one 4K
// decoding instance, when its whole 512 MiB reservation became resident (DESIGN.md section 8).
const workerMemory = 920e6

// workerCount is the worker cap for cpus CPUs and mem bytes of physical memory (0: unknown): the CPU
// count, reduced so that the workers, each counted at workerMemory, fit in half the memory; at least
// one.
func workerCount(cpus int, mem uint64) int {
	n := max(1, cpus)
	if mem > 0 {
		n = min(n, max(1, int(mem/2/workerMemory))) //nolint:gosec // a small quotient
	}
	return n
}

// WorkerProcesses is how many engine worker processes may run at once in this process: GOMAXPROCS at
// start-up (which honours a container's CPU quota), reduced so that each, counted at 920 MB, fits in
// half the memory this process may use (on Linux, the cgroup's limit when smaller), at least one.
// Further jobs wait for a turn. As with [EngineInstances], a caller that keeps this many decoders
// open without reading them holds every turn, and its next probe or decoder waits until its context
// ends.
func WorkerProcesses() int { return cap(workerSlots) }

// EngineLoadLimit bounds an instance's load phase (docs/SECURITY.md section 5): from starting an
// engine worker process, or from an in-process instance's turn, until the instance's 512 MiB of
// linear memory is reserved, which happens before any guest code runs. The stall watchdog does not
// cover that phase, because a first compilation on a slow machine, or a reservation under memory
// pressure, takes longer than EngineStallTimeout; its clock starts when the reservation completes.
// A worker that has not reported the reservation by then is killed; an in-process instance is
// cancelled.
const EngineLoadLimit = 10 * time.Minute

// loadLimit is EngineLoadLimit; tests shorten it.
var loadLimit = EngineLoadLimit
