package execsvc

import (
	"os"
	"sync"
)

type lockedWriter struct {
	mu   sync.Mutex
	file *os.File
	err  error
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return 0, w.err
	}
	written, err := w.file.Write(p)
	if err != nil {
		w.err = err
	}
	return written, err
}

func (w *lockedWriter) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}
