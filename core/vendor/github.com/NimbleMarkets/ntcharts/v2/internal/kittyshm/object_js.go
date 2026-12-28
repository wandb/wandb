//go:build js && wasm

package kittyshm

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"
)

// Bound unconsumed objects across models. An unavailable/full shared-memory
// store returns an error so picture can fall back to direct transmission.
const maxPendingBytes = 64 << 20

const browserRetireTimeout = 5 * time.Second

type pendingItem struct {
	size     int
	released atomic.Bool
	mu       sync.Mutex
	check    func() bool
	stop     func()
}

var pending struct {
	sync.Mutex
	bytes int
	items []*pendingItem
}

func reapConsumedPending() {
	pending.Lock()
	if len(pending.items) == 0 {
		pending.Unlock()
		return
	}
	snapshot := append([]*pendingItem(nil), pending.items...)
	pending.Unlock()

	for _, item := range snapshot {
		if item.released.Load() {
			continue
		}
		item.mu.Lock()
		check := item.check
		item.mu.Unlock()
		if check != nil {
			check()
		}
	}
}

func (item *pendingItem) bind(check func() bool) {
	if item == nil {
		return
	}
	item.mu.Lock()
	item.check = check
	item.mu.Unlock()
}

func (item *pendingItem) setStop(stop func()) {
	if item == nil || stop == nil {
		return
	}
	item.mu.Lock()
	if item.released.Load() {
		item.mu.Unlock()
		stop()
		return
	}
	prev := item.stop
	item.stop = stop
	item.mu.Unlock()
	if prev != nil {
		prev()
	}
}

func (item *pendingItem) release() {
	if item == nil || !item.released.CompareAndSwap(false, true) {
		return
	}
	item.mu.Lock()
	stop := item.stop
	item.stop = nil
	item.mu.Unlock()
	if stop != nil {
		stop()
	}
	pending.Lock()
	pending.bytes -= item.size
	for i, it := range pending.items {
		if it == item {
			last := len(pending.items) - 1
			pending.items[i] = pending.items[last]
			pending.items[last] = nil
			pending.items = pending.items[:last]
			break
		}
	}
	pending.Unlock()
}

func pendingBytes() int {
	reapConsumedPending()
	pending.Lock()
	defer pending.Unlock()
	return pending.bytes
}

func reservePending(size int, fill func([]byte) error) (*pendingItem, error) {
	if size <= 0 || size > maxPendingBytes || fill == nil {
		return nil, fmt.Errorf("invalid shared-memory buffer size or fill")
	}
	reapConsumedPending()
	pending.Lock()
	if size > maxPendingBytes-pending.bytes {
		pending.Unlock()
		return nil, fmt.Errorf("shared-memory pending-byte limit reached")
	}
	item := &pendingItem{size: size}
	pending.bytes += size
	pending.items = append(pending.items, item)
	pending.Unlock()
	return item, nil
}

func registry() js.Value {
	return js.Global().Get("ghosttyKittySharedMemory")
}

func validRegistry(r js.Value) bool {
	return r.Type() == js.TypeObject && !r.IsNull() &&
		r.Get("set").Type() == js.TypeFunction && r.Get("delete").Type() == js.TypeFunction
}

// Supported reports whether the terminal has installed its browser registry.
func Supported() bool { return validRegistry(registry()) }

// Create publishes a tightly packed buffer under a unique name. fill runs before
// publication, so a failed fill leaves no registry entry.
func Create(size int, fill func([]byte) error) (obj *Object, err error) {
	r := registry()
	if !validRegistry(r) {
		return nil, ErrUnsupported
	}
	item, err := reservePending(size, fill)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			item.release()
		}
	}()
	name := newName()
	// Treat JS allocation/registry errors as failures so the caller can fall back.
	defer func() {
		if p := recover(); p != nil {
			if e, ok := p.(js.Error); ok {
				obj, err = nil, fmt.Errorf("create shared memory: %w", e)
			} else {
				panic(p)
			}
		}
	}()
	data := make([]byte, size)
	if err := fill(data); err != nil {
		return nil, err
	}
	array := js.Global().Get("Uint8Array").New(size)
	js.CopyBytesToJS(array, data)
	r.Call("set", name, array)

	hasFn := r.Get("has").Type() == js.TypeFunction
	obj = &Object{Name: name, Size: size, unlink: func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				if e, ok := p.(js.Error); ok {
					err = fmt.Errorf("unlink shared memory: %w", e)
				} else {
					panic(p)
				}
			}
		}()
		r.Call("delete", name)
		item.release()
		return nil
	}}
	check := func() bool {
		if obj.done.Load() {
			return true
		}
		if !hasFn {
			return false
		}
		gone := false
		func() {
			defer func() {
				if recover() != nil {
					gone = false
				}
			}()
			gone = !r.Call("has", name).Bool()
		}()
		if !gone {
			return false
		}
		item.release()
		obj.done.Store(true)
		return true
	}
	obj.check = check
	item.bind(check)
	var retireOnce sync.Once
	obj.retire = func() {
		retireOnce.Do(func() {
			retireJS(obj, item, browserRetireTimeout)
		})
	}
	success = true
	return obj, nil
}

// Browser terminals poll Bubble Tea's WASM output buffer asynchronously (e.g.
// every 16 ms in BoobaWasmAdapter) and delete the Map entry when parsing the
// t=s APC. Keep retired frames in the registry until consumed, or reap them
// after timeout if the terminal never reads the frame.
func retireJS(obj *Object, item *pendingItem, timeout time.Duration) {
	if obj.Done() {
		return
	}
	timer := time.AfterFunc(timeout, func() {
		_ = obj.Unlink()
	})
	item.setStop(func() { timer.Stop() })
}
