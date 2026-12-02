package filelock

import "sync"

type entry struct {
	mu   sync.Mutex
	refs int
}

var (
	globalMu sync.Mutex
	locks    = make(map[string]*entry)
)

// WithLock serializes fn across callers targeting the same absolute path.
func WithLock(absPath string, fn func() error) error {
	globalMu.Lock()
	e, ok := locks[absPath]
	if !ok {
		e = &entry{}
		locks[absPath] = e
	}
	e.refs++
	globalMu.Unlock()

	e.mu.Lock()
	defer func() {
		e.mu.Unlock()
		globalMu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(locks, absPath)
		}
		globalMu.Unlock()
	}()

	return fn()
}
