package execsvc

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

var outputIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

type outputFile struct {
	ID   string
	Path string
	File *os.File
}

type outputStore struct {
	dir       string
	quota     int64
	retention time.Duration
	mu        sync.Mutex
	usage     int64
}

func newOutputStore(dir string, quota int64, retention time.Duration) (*outputStore, error) {
	if dir == "" {
		return nil, NewError("invalid_config", "output directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, NewError("output_unavailable", "cannot resolve output directory: %v", err)
	}
	abs = filepath.Clean(abs)
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, NewError("output_unavailable", "cannot create output directory: %v", err)
	}
	if quota <= 0 {
		quota = DefaultQuotaBytes
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	store := &outputStore{dir: abs, quota: quota, retention: retention}
	if usage, err := store.usageLocked(); err != nil {
		return nil, err
	} else {
		store.usage = usage
	}
	return store, nil
}

func (s *outputStore) Create() (*outputFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.cleanupLocked(time.Now()); err != nil {
		return nil, err
	}
	if s.usage >= s.quota {
		return nil, NewRetryableError("output_quota_exceeded", "output quota of %d bytes is exhausted", s.quota)
	}
	id, err := newOutputID()
	if err != nil {
		return nil, NewError("output_unavailable", "cannot generate output id: %v", err)
	}
	path := filepath.Join(s.dir, id+".log")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, NewError("output_unavailable", "cannot create output file: %v", err)
	}
	return &outputFile{ID: id, Path: path, File: file}, nil
}

func (s *outputStore) Reserve(delta int64) error {
	if delta <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.usage+delta > s.quota {
		return NewRetryableError("output_quota_exceeded", "output quota of %d bytes would be exceeded", s.quota)
	}
	s.usage += delta
	return nil
}

func (s *outputStore) Release(delta int64) {
	if delta <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage -= delta
	if s.usage < 0 {
		s.usage = 0
	}
}

func (s *outputStore) Usage() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage
}

func (s *outputStore) Open(id string) (*os.File, int64, error) {
	if !outputIDPattern.MatchString(id) {
		return nil, 0, NewError("invalid_arguments", "outputId must be 32 lowercase hexadecimal characters")
	}
	path := filepath.Join(s.dir, id+".log")
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, NewError("not_found", "output not found: %s", id)
		}
		return nil, 0, NewError("output_unavailable", "cannot stat output: %v", err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, NewError("not_found", "output not found: %s", id)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, NewError("output_unavailable", "cannot open output: %v", err)
	}
	return file, info.Size(), nil
}

func (s *outputStore) Remove(entry *outputFile) {
	if entry == nil {
		return
	}
	var size int64
	if entry.File != nil {
		if info, err := entry.File.Stat(); err == nil {
			size = info.Size()
		}
		_ = entry.File.Close()
	}
	if size == 0 {
		if info, err := os.Stat(entry.Path); err == nil {
			size = info.Size()
		}
	}
	s.mu.Lock()
	_ = os.Remove(entry.Path)
	s.usage -= size
	if s.usage < 0 {
		s.usage = 0
	}
	s.mu.Unlock()
}

func (s *outputStore) Cleanup(now time.Time) (CleanupStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cleanupLocked(now)
}

func (s *outputStore) cleanupLocked(now time.Time) (CleanupStats, error) {
	var stats CleanupStats
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return stats, nil
		}
		return stats, NewError("output_unavailable", "cannot read output directory: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if filepath.Ext(name) != ".log" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) <= s.retention {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err == nil {
			stats.Files++
			stats.Bytes += info.Size()
			s.usage -= info.Size()
			if s.usage < 0 {
				s.usage = 0
			}
		}
	}
	return stats, nil
}

func (s *outputStore) usageLocked() (int64, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return 0, NewError("output_unavailable", "cannot read output directory: %v", err)
	}
	var total int64
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".log" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		total += info.Size()
	}
	return total, nil
}

func newOutputID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}
