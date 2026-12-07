package fun

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
)

// streamMsgType 提取 *Stream[T] 的消息类型 T；非 Stream 指针返回 nil。
// reflect 没有类型实参 API，但实例化类型的 Send 方法签名已替换——In(1) 即 T
func streamMsgType(t reflect.Type) reflect.Type {
	if t.Kind() != reflect.Ptr || !strings.HasPrefix(t.Elem().Name(), "Stream[") {
		return nil
	}
	sm, ok := t.MethodByName("Send")
	if !ok || sm.Type.NumIn() != 2 {
		return nil
	}
	if _, ok := t.MethodByName("Inject"); !ok {
		return nil
	}
	return sm.Type.In(1)
}

// Stream 流式响应的业务句柄。
// 业务方法返回 *Stream[T] 后，框架调用 Inject 注入推送通道；
// 未注入时 Send/Close 自动阻塞等待，避免业务 goroutine 与注入之间的竞态。
type Stream[T any] struct {
	mu      sync.Mutex
	once    sync.Once
	ready   chan struct{}
	ch      chan any
	done    chan struct{}
	closed  bool
	onClose func()
}

func (s *Stream[T]) getReady() chan struct{} {
	s.once.Do(func() {
		if s.ready == nil {
			s.ready = make(chan struct{})
		}
	})
	return s.ready
}

// Inject 注入推送通道与结束信号，由框架在方法返回后调用
func (s *Stream[T]) Inject(ch chan any, done chan struct{}) {
	s.ch = ch
	s.done = done
	close(s.getReady())
}

// Send 推送一条消息；连接断开或流已关闭时返回错误
func (s *Stream[T]) Send(message T) error {
	<-s.getReady()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fmt.Errorf("fun: stream closed")
	}
	select {
	case s.ch <- message:
		return nil
	case <-s.done:
		return fmt.Errorf("fun: stream closed")
	}
}

// Close 主动结束流，关闭消息通道后同步执行 OnClose 回调。
func (s *Stream[T]) Close() {
	if cb := s.closeStream(); cb != nil {
		cb()
	}
}

// closeStream 只完成状态转换，返回由调用方执行的回调。
// 框架异常终止时应先关闭 done，解除可能持锁阻塞的 Send。
func (s *Stream[T]) closeStream() func() {
	<-s.getReady()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	cb := s.onClose
	s.onClose = nil
	close(s.ch)
	return cb
}

// OnClose 注册关闭回调；可在业务方法 return *Stream[T] 之前同步调用。
// 不得等待 Inject：Inject 只有业务方法返回后才发生，等待会形成循环依赖死锁。
// 流已关闭时在锁外立即执行回调，避免回调重入 Stream 时自锁。
func (s *Stream[T]) OnClose(cb func()) {
	if cb == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cb()
		return
	}
	s.onClose = cb
	s.mu.Unlock()
}
