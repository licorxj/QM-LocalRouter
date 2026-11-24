// Package monitorbus 是 /api/monitor/stream 的进程内日志事件总线。
package monitorbus

import "sync"

type subscriber struct {
	ch chan map[string]any
}

var (
	mu   sync.RWMutex
	subs = map[*subscriber]struct{}{}
)

// Subscribe 返回一个新事件的只读通道；调用方必须 Unsubscribe。
func Subscribe() (<-chan map[string]any, func()) {
	sub := &subscriber{ch: make(chan map[string]any, 200)}
	mu.Lock()
	subs[sub] = struct{}{}
	mu.Unlock()
	return sub.ch, func() {
		mu.Lock()
		delete(subs, sub)
		mu.Unlock()
		close(sub.ch)
	}
}

// Publish 向所有订阅者广播事件，队列满时丢弃（无订阅者时零成本）。
func Publish(event map[string]any) {
	mu.RLock()
	defer mu.RUnlock()
	for sub := range subs {
		select {
		case sub.ch <- event:
		default:
		}
	}
}
