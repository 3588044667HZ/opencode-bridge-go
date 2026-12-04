package execsvc

import (
	"io"
	"os"
	"sync"
)

type quotaWriter struct {
	mu      sync.Mutex
	file    *os.File
	store   *outputStore
	onLimit func()
	err     error
	limit   error
}

func newQuotaWriter(file *os.File, store *outputStore, onLimit func()) *quotaWriter {
	return &quotaWriter{file: file, store: store, onLimit: onLimit}
}

func (w *quotaWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return 0, w.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if err := w.store.Reserve(int64(len(p))); err != nil {
		w.err = err
		w.limit = err
		if w.onLimit != nil {
			w.onLimit()
		}
		return 0, err
	}
	written, err := w.file.Write(p)
	if err != nil {
		w.store.Release(int64(len(p)))
		w.err = err
		return written, err
	}
	if written < len(p) {
		w.store.Release(int64(len(p) - written))
		w.err = io.ErrShortWrite
		return written, io.ErrShortWrite
	}
	return written, nil
}

func (w *quotaWriter) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

func (w *quotaWriter) LimitError() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.limit
}
