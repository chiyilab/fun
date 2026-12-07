package fun

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// OnClose 必须允许业务方法在 return *Stream 之前同步注册；旧实现等待 Inject，
// 而 Inject 只有 invoke 在业务方法返回后才调用，形成精确死锁：
//
//	business OnClose -> wait ready -> invoke wait business return -> never Inject.
func TestStreamOnCloseBeforeInjectDoesNotBlock(t *testing.T) {
	st := &Stream[any]{}
	registered := make(chan struct{})
	var called atomic.Int32
	go func() {
		st.OnClose(func() { called.Add(1) })
		close(registered)
	}()
	select {
	case <-registered:
		// expected: registration is independent from channel injection
	case <-time.After(time.Second):
		t.Fatal("OnClose blocked before Inject (business method would deadlock)")
	}

	ch := make(chan any)
	done := make(chan struct{})
	st.Inject(ch, done)
	st.Close()
	if got := called.Load(); got != 1 {
		t.Fatalf("callback called %d times, want 1", got)
	}
}

func TestStreamCloseUnblocksBeforeCallbackReturns(t *testing.T) {
	st := &Stream[string]{}
	ch := make(chan any)
	st.Inject(ch, make(chan struct{}))
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	st.OnClose(func() {
		st.Close() // the callback may reenter Close
		close(entered)
		<-release
	})
	go func() { defer close(finished); st.Close() }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("callback did not start")
	}
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("expected closed stream")
		}
	default:
		t.Fatal("callback blocked the stream from closing")
	}
	select {
	case <-finished:
		t.Fatal("explicit Close returned before its callback")
	default:
	}
}

func TestStreamCancelAndCloseRunCallbackOnce(t *testing.T) {
	st := &Stream[string]{}
	done := make(chan struct{})
	st.Inject(make(chan any), done)
	var called atomic.Int32
	callback := make(chan struct{})
	st.OnClose(func() { called.Add(1); close(callback) })
	sent := make(chan error, 1)
	go func() { sent <- st.Send("nobody is reading") }()
	finished := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(st.Close)
	wg.Go(func() { finishStream(done, st.closeStream) })
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("concurrent close and cancellation blocked")
	}
	if err := <-sent; err == nil {
		t.Fatal("Send unexpectedly succeeded after cancellation")
	}
	select {
	case <-callback:
	case <-time.After(time.Second):
		t.Fatal("callback did not run")
	}
	if got := called.Load(); got != 1 {
		t.Fatalf("callback ran %d times, want 1", got)
	}
}

func TestStreamOnCloseAfterAlreadyClosedRunsImmediately(t *testing.T) {
	st := &Stream[any]{}
	st.Inject(make(chan any), make(chan struct{}))
	st.Close()
	var called atomic.Int32
	st.OnClose(func() { called.Add(1) })
	if got := called.Load(); got != 1 {
		t.Fatalf("callback called %d times, want 1", got)
	}
}
