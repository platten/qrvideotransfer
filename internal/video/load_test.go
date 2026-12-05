package video

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// loadCancelBound is how long a caller of loadEngine may take to return once its context ends, while
// another caller's compilation of the same engine is held: the wait is a select on the context, so
// the bound is far above what it needs and covers only scheduling on a loaded runner.
const loadCancelBound = time.Second

// heldCompiles replaces compileEngine until the test ends: a compilation of a held engine (a cache
// directory, guarded) waits until it is released, every other one returns at once; each returns a
// placeholder engine, or failOnce's error the first time for its directory. It counts the
// compilations by directory. Tests that use it are not parallel: it replaces a package hook.
type heldCompiles struct {
	mu       sync.Mutex
	hold     map[engineKey]chan struct{}
	started  map[engineKey]chan struct{}
	failOnce map[string]error
	n        map[string]int
	running  sync.WaitGroup
}

func holdCompiles(t *testing.T) *heldCompiles {
	t.Helper()
	h := &heldCompiles{hold: map[engineKey]chan struct{}{}, started: map[engineKey]chan struct{}{},
		failOnce: map[string]error{}, n: map[string]int{}}
	compileEngine = func(_ context.Context, dir string, guarded bool) (*engine, error) {
		h.running.Add(1)
		defer h.running.Done()
		k := engineKey{dir, guarded}
		h.mu.Lock()
		h.n[dir]++
		hold, started, fail := h.hold[k], h.started[k], h.failOnce[dir]
		delete(h.started, k)
		delete(h.failOnce, dir)
		h.mu.Unlock()
		if started != nil {
			close(started)
		}
		if hold != nil {
			<-hold
		}
		if fail != nil {
			return nil, fail
		}
		return &engine{guarded: guarded}, nil
	}
	t.Cleanup(func() {
		h.mu.Lock()
		for d, c := range h.hold {
			close(c)
			delete(h.hold, d)
		}
		h.mu.Unlock()
		h.running.Wait()
		compileEngine = newEngine
	})
	return h
}

// holdDir holds compilations of dir's guarded engine and returns a channel closed when one starts,
// and a function that releases them.
func (h *heldCompiles) holdDir(dir string) (started <-chan struct{}, release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := engineKey{dir, true}
	c, s := make(chan struct{}), make(chan struct{})
	h.hold[k], h.started[k] = c, s
	return s, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.hold[k] == c {
			close(c)
			delete(h.hold, k)
		}
	}
}

func (h *heldCompiles) count(dir string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n[dir]
}

type loaded struct {
	e   *engine
	err error
}

// loadAsync calls loadEngine in a goroutine.
func loadAsync(ctx context.Context, dir string, guarded bool) <-chan loaded {
	c := make(chan loaded, 1)
	go func() {
		e, err := loadEngine(ctx, dir, guarded)
		c <- loaded{e, err}
	}()
	return c
}

// await returns the result of c, or fails the test when it has not come within d.
func await(t *testing.T, c <-chan loaded, d time.Duration, what string) (loaded, bool) {
	t.Helper()
	select {
	case r := <-c:
		return r, true
	case <-time.After(d):
		t.Errorf("%s: no return within %v", what, d)
		return loaded{}, false
	}
}

// TestLoadEngineCancel: while one caller's first compilation of an engine is held, another caller
// of the same engine whose context ends returns its context's error within loadCancelBound, as does
// one whose context has already ended; a caller of another engine (another cache directory, or
// the other guard setting) compiles and returns without waiting for the held compilation. When the
// compilation completes, its first caller gets the engine, and later callers, the one that gave up
// included, get the same engine without compiling it again. Not parallel: it replaces a package
// hook.
func TestLoadEngineCancel(t *testing.T) {
	h := holdCompiles(t)
	dir, other := t.TempDir(), t.TempDir()
	started, release := h.holdDir(dir)
	defer release()

	first := loadAsync(context.Background(), dir, true)
	select {
	case <-started:
	case <-time.After(time.Minute):
		t.Fatal("the first compilation did not start")
	}

	ctx, cancel := context.WithCancel(context.Background())
	waiter := loadAsync(ctx, dir, true)
	time.Sleep(100 * time.Millisecond) // the waiter is now waiting for the held compilation
	at := time.Now()
	cancel()
	if r, ok := await(t, waiter, loadCancelBound, "a cancelled caller"); ok {
		if !errors.Is(r.err, context.Canceled) || r.e != nil {
			t.Errorf("a cancelled caller got %v, %v", r.e, r.err)
		}
		t.Logf("a cancelled caller returned %v after its cancellation", time.Since(at))
	}

	done, stop := context.WithCancel(context.Background())
	stop()
	if r, ok := await(t, loadAsync(done, dir, true), loadCancelBound, "a caller already cancelled"); ok {
		if !errors.Is(r.err, context.Canceled) {
			t.Errorf("a caller already cancelled got %v", r.err)
		}
	}

	for _, c := range []struct {
		what    string
		dir     string
		guarded bool
	}{{"another cache directory", other, true}, {"the other guard setting", dir, false}} {
		if r, ok := await(t, loadAsync(context.Background(), c.dir, c.guarded), loadCancelBound, c.what); ok {
			if r.err != nil || r.e == nil || r.e.guarded != c.guarded {
				t.Errorf("%s: got %v, %v", c.what, r.e, r.err)
			}
		}
	}

	select {
	case r := <-first:
		t.Fatalf("the first caller returned while its compilation was held: %v, %v", r.e, r.err)
	default:
	}
	release()
	r, ok := await(t, first, time.Minute, "the first caller")
	if !ok || r.err != nil || r.e == nil {
		t.Fatalf("the first caller got %v, %v", r.e, r.err)
	}
	again, err := loadEngine(context.Background(), dir, true)
	if err != nil || again != r.e {
		t.Errorf("a later caller got %p, %v; want the first caller's %p", again, err, r.e)
	}
	if n := h.count(dir); n != 2 { // once guarded, once not
		t.Errorf("%d compilations for the held directory, want 2", n)
	}
}

// TestLoadEngineAbandoned: a compilation whose only caller gave up still completes and is kept, so
// the next caller gets the engine without compiling it again. Not parallel: it replaces a package
// hook.
func TestLoadEngineAbandoned(t *testing.T) {
	h := holdCompiles(t)
	dir := t.TempDir()
	started, release := h.holdDir(dir)
	ctx, cancel := context.WithCancel(context.Background())
	c := loadAsync(ctx, dir, true)
	<-started
	cancel()
	if r, ok := await(t, c, loadCancelBound, "the cancelled caller"); ok && !errors.Is(r.err, context.Canceled) {
		t.Errorf("the cancelled caller got %v", r.err)
	}
	release()
	e, err := loadEngine(context.Background(), dir, true)
	if err != nil || e == nil {
		t.Fatalf("got %v, %v", e, err)
	}
	if n := h.count(dir); n != 1 {
		t.Errorf("%d compilations, want 1", n)
	}
}

// TestLoadEngineFailureNotKept: a compilation that fails is not kept: its callers get the error, and
// the next caller compiles again. Not parallel: it replaces a package hook.
func TestLoadEngineFailureNotKept(t *testing.T) {
	h := holdCompiles(t)
	dir := t.TempDir()
	broken := errors.New("broken")
	h.mu.Lock()
	h.failOnce[dir] = broken
	h.mu.Unlock()
	if _, err := loadEngine(context.Background(), dir, true); !errors.Is(err, broken) {
		t.Fatalf("got %v, want %v", err, broken)
	}
	if e, err := loadEngine(context.Background(), dir, true); err != nil || e == nil {
		t.Fatalf("after a failure: got %v, %v", e, err)
	}
	if n := h.count(dir); n != 2 {
		t.Errorf("%d compilations, want 2", n)
	}
}

// cancelledTries is how many times the cancelled-caller tests try: a select between a free slot and
// an ended context picks either, so a caller that took its slot first would start an instance about
// every other time.
const cancelledTries = 50

// TestExecCancelledStartsNoInstance: a caller of an in-process instance whose context has already
// ended gets its context's error and starts no instance: the instance never gets its turn (its
// meter is never ready) and no slot stays taken.
func TestExecCancelledStartsNoInstance(t *testing.T) {
	t.Parallel()
	e := engineFor(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for i := range cancelledTries {
		m := &meter{}
		_, err := e.exec(ctx, &job{prog: "ffmpeg", args: func(string, string) []string { return nil }}, m)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("try %d: got %v", i, err)
		}
		if m.readyAt.Load() != 0 || m.memAt.Load() != 0 {
			t.Fatalf("try %d: an instance started for a caller already cancelled", i)
		}
	}
}

// TestWorkerCancelledStartsNoProcess: a caller of a worker whose context has already ended gets its
// context's error and starts no worker process.
func TestWorkerCancelledStartsNoProcess(t *testing.T) {
	t.Parallel()
	p, ps := testWorkers(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for i := range cancelledTries {
		_, err := workerRunner{p}.exec(ctx, &job{prog: "ffmpeg", module: "spin",
			args: func(string, string) []string { return nil }}, &meter{})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("try %d: got %v", i, err)
		}
	}
	if n := len(ps.all()); n != 0 {
		t.Errorf("%d worker processes started for a caller already cancelled", n)
		gone(t, ps.all(), 10*time.Second)
	}
}
