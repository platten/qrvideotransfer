package video

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed" // the engine module
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"codeberg.org/gruf/go-ffmpreg/wasm"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/experimental"
)

// The engine is ffmpeg n5.1.10 with x264, compiled to WebAssembly by tools/ffmpreg from the sources
// pinned in tools/ffmpreg/pins (go-ffmpreg v0.6.22's build and library set), and compressed with
// gzip -9n. qrvt loads it itself, on first use, through go-ffmpreg/wasm (DESIGN.md section 12,
// "Loading" and "Rebuild"). A test pins both the module's SHA-256 and the .gz's.
//
//go:embed ffmpreg.wasm.gz
var engineGz string

// EngineSHA256 is the SHA-256 of the decompressed engine module, checked before it is compiled. It is
// the reproducible identity of a tools/ffmpreg build.
const EngineSHA256 = "52c58d29157b646a78542e1db56d3afcd1d80dd60a966fed64c9f72a1a6359aa"

// engine is one compiled module in one wazero runtime; any number of instances run from it.
type engine struct {
	rt wazero.Runtime
	cm wazero.CompiledModule
	// guarded engines run with close-on-cancel, in qrvt's own process, when no worker process can be
	// started. Unguarded ones run in a worker process, which the parent kills, or in qrvt's process
	// for trusted jobs (encoding qrvt's own frames). In a process, at most EngineInstances() run at
	// once, whichever kind.
	guarded bool
}

type engineKey struct {
	cacheDir string
	guarded  bool
}

// engineLoad is one compilation of an engine: e and err are set before done is closed.
type engineLoad struct {
	done chan struct{}
	e    *engine
	err  error
}

// engines holds the process's engines, compiled or being compiled. The lock guards the map only;
// no compilation runs under it.
var engines struct {
	sync.Mutex
	m map[engineKey]*engineLoad
}

// loadEngine returns the process's engine for a compilation cache directory ("" for none), compiling
// it on first use. guarded selects close-on-cancel; only a worker process runs unguarded.
//
// The first caller starts the compilation in its own goroutine, and every caller of that engine
// waits for it or for its own context, whichever ends first: a caller whose context ends returns
// its error at once (DESIGN.md section 19, M7, gap (a)), and the compilation runs on, so the next
// caller need not start it again. Engines of other keys compile alongside. A compilation that fails
// is not kept: its waiting callers get the error, and the next caller compiles again.
func loadEngine(ctx context.Context, cacheDir string, guarded bool) (*engine, error) {
	k := engineKey{cacheDir, guarded}
	engines.Lock()
	l := engines.m[k]
	if l == nil {
		l = &engineLoad{done: make(chan struct{})}
		if engines.m == nil {
			engines.m = map[engineKey]*engineLoad{}
		}
		engines.m[k] = l
		go func() {
			// No caller's cancellation ends the compilation; wazero does not check a context while
			// it compiles anyway.
			l.e, l.err = compileEngine(context.WithoutCancel(ctx), cacheDir, guarded)
			if l.err != nil {
				engines.Lock()
				if engines.m[k] == l {
					delete(engines.m, k)
				}
				engines.Unlock()
			}
			close(l.done)
		}()
	}
	engines.Unlock()
	select {
	case <-l.done: // a compiled engine is returned even to a caller whose context has ended
		return l.e, l.err
	default:
	}
	select {
	case <-l.done:
		return l.e, l.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// compileEngine is newEngine; tests replace it to hold a compilation.
var compileEngine = newEngine

// engineWasm decompresses the module and checks its hash.
func engineWasm() ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader([]byte(engineGz)))
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != EngineSHA256 {
		return nil, fmt.Errorf("video: engine module hash %x, want %s", sum, EngineSHA256)
	}
	return b, nil
}

// newEngine creates a runtime as DESIGN.md section 12 requires: close on context done (so the
// watchdog and cancellation interrupt running code), 512 MiB of linear memory per instance reserved
// up front, and a compilation cache. closeOnDone is false only to measure its cost.
func newEngine(ctx context.Context, cacheDir string, closeOnDone bool) (*engine, error) {
	b, err := engineWasm()
	if err != nil {
		return nil, err
	}
	return newEngineFrom(ctx, cacheDir, closeOnDone, b)
}

// newEngineFrom compiles module b in a new runtime. When the compilation cache cannot be written
// (read-only, or on Windows a file another process is renaming into place at the same moment), it
// compiles again without the cache.
func newEngineFrom(ctx context.Context, cacheDir string, closeOnDone bool, mod []byte) (*engine, error) {
	cfg := engineConfig(closeOnDone)
	if cacheDir != "" {
		if c, err := wazero.NewCompilationCacheWithDir(cacheDir); err == nil {
			cfg = cfg.WithCompilationCache(c)
		}
	}
	rt, err := wasm.NewRuntime(ctx, cfg)
	if err != nil {
		return nil, err
	}
	cm, err := rt.CompileModule(ctx, mod)
	if err != nil {
		_ = rt.Close(ctx)
		if cacheDir != "" {
			return newEngineFrom(ctx, "", closeOnDone, mod)
		}
		return nil, err
	}
	return &engine{rt: rt, cm: cm, guarded: closeOnDone}, nil
}

// engineConfig is the runtime configuration: 512 MiB of linear memory per instance, reserved up
// front, and close-on-cancel when guarded.
func engineConfig(closeOnDone bool) wazero.RuntimeConfig {
	return wazero.NewRuntimeConfig().
		WithCloseOnContextDone(closeOnDone).
		WithMemoryLimitPages(EngineMemoryLimit / 65536).
		WithMemoryCapacityFromMax(true)
}

// defaultCacheDir is where compiled code is kept: qrvt/wazero under the user's cache directory, or
// nowhere when there is none.
func defaultCacheDir() string {
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "qrvt", "wazero")
}

// slots holds one token per engine instance allowed to run: at most GOMAXPROCS - 1 at once. With
// WithCloseOnContextDone(true) every loop back-edge of the compiled code returns to Go for its check,
// where the scheduler can preempt it, so the watchdog stops every instance even without the cap,
// but late: uncapped, stops were up to 8 times late on a CI runner (macos-26-intel, 16.8 s against a
// 2 s limit). The cap is a real defence.
var slots = make(chan struct{}, max(1, runtime.GOMAXPROCS(0)-1))

// EngineInstances is how many engine instances may run at once: one fewer than GOMAXPROCS at
// start-up (at least one). Further instances wait for a turn; the time they wait is not a stall and
// has no limit but the context. A caller that keeps this many decoders open without reading them
// holds every slot, and its next probe or decoder waits until its context ends.
func EngineInstances() int { return cap(slots) }

// exec implements runner. The instance sees the input file read-only through inputFS at /in, the
// output directory at /out, and nothing else; it has no network.
func (e *engine) exec(ctx context.Context, j *job, m *meter) (int, error) {
	// A select picks a free slot as readily as an ended context; once started, an instance cannot be
	// stopped until its memory is reserved, so a caller already cancelled starts none.
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.waiting.Add(1)
	tokens := slots // the token goes back where it came from, even if a test swaps the channel
	select {
	case tokens <- struct{}{}:
		m.waiting.Add(-1)
	case <-ctx.Done():
		m.waiting.Add(-1)
		return 0, ctx.Err()
	}
	defer func() { <-tokens }()
	m.ready()
	// Until its memory is reserved the instance is loading: loadLimit bounds it, not the watchdog.
	m.loading.Store(true)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var overdue atomic.Bool
	loadTimer := time.AfterFunc(loadLimit, func() {
		if m.memAt.Load() == 0 {
			overdue.Store(true)
			m.cancelledAt.CompareAndSwap(0, meterStamp(time.Now()))
			cancel(loadError())
		}
	})
	defer loadTimer.Stop()
	var in string
	reads := &atomic.Int64{}
	if j.progress == progReads {
		reads = &m.reads
	}
	fsc := wazero.NewFSConfig()
	if j.input != "" {
		name := inputName(j.input)
		in = "/in/" + name
		fsc = fsc.WithFSMount(inputFS{path: j.input, name: name, reads: reads, m: m, opens: &atomic.Int64{}}, "/in")
	}
	if j.outDir != "" {
		fsc = fsc.WithDirMount(j.outDir, "/out")
	}
	// For a time-bound error's breakdown: when the memory is reserved and freed (timedAlloc), when
	// the module begins to close (after the guest reached a check, when cancelled), and when the run
	// call returns.
	ctx = experimental.WithMemoryAllocator(ctx, timedAlloc{m})
	ctx = experimental.WithCloseNotifier(ctx, experimental.CloseNotifyFunc(func(context.Context, uint32) {
		m.checkAt.CompareAndSwap(0, meterStamp(time.Now()))
	}))
	rc, err := wasm.Run(ctx, e.rt, e.cm, wasm.Args{
		Name: j.prog, Args: j.args(in, "/out"), Stdin: j.stdin, Stdout: j.stdout, Stderr: j.stderr,
		Config: func(c wazero.ModuleConfig) wazero.ModuleConfig {
			return c.WithSysWalltime().WithSysNanotime().WithFSConfig(fsc)
		},
	})
	m.runAt.CompareAndSwap(0, meterStamp(time.Now()))
	if overdue.Load() {
		return 0, loadError()
	}
	return int(rc), err
}
