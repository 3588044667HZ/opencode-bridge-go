package execsvc

import (
	"bytes"
	"sync"
	"unicode/utf8"
)

type streamPreview struct {
	mu        sync.Mutex
	maxBytes  int
	maxLines  int
	preview   []byte
	lines     int
	total     int64
	binary    bool
	lineLimit bool
	validator *utf8Stream
}

func newStreamPreview(maxBytes, maxLines int) *streamPreview {
	if maxBytes <= 0 {
		maxBytes = DefaultInlineBytes
	}
	if maxLines <= 0 {
		maxLines = DefaultInlineLines
	}
	return &streamPreview{
		maxBytes:  maxBytes,
		maxLines:  maxLines,
		validator: newUTF8Stream(),
	}
}

func (s *streamPreview) Add(p []byte) {
	if len(p) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total += int64(len(p))
	if s.binary {
		return
	}
	if bytes.IndexByte(p, 0) >= 0 || !s.validator.Write(p) {
		s.binary = true
		s.preview = nil
		return
	}
	if s.lineLimit {
		return
	}
	space := s.maxBytes - len(s.preview)
	if space <= 0 {
		return
	}
	chunk := p
	if len(chunk) > space {
		chunk = chunk[:space]
	}
	if s.maxLines > 0 {
		remaining := s.maxLines - s.lines
		if remaining <= 0 {
			s.lineLimit = true
			return
		}
		count := bytes.Count(chunk, []byte{'\n'})
		if count >= remaining {
			seen := 0
			for index, value := range chunk {
				if value != '\n' {
					continue
				}
				seen++
				if seen == remaining {
					chunk = chunk[:index+1]
					break
				}
			}
			s.lineLimit = true
		}
		s.lines += bytes.Count(chunk, []byte{'\n'})
	}
	s.preview = append(s.preview, chunk...)
}

func (s *streamPreview) Finish() (text string, total int64, truncated, binary bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.binary && !s.validator.Finish() {
		s.binary = true
	}
	if s.binary {
		return "", s.total, false, true
	}
	textBytes := trimUTF8Tail(s.preview)
	if cut := lineCut(textBytes, s.maxLines); cut < len(textBytes) {
		textBytes = textBytes[:cut]
		truncated = true
	}
	if s.total > int64(len(textBytes)) {
		truncated = true
	}
	return string(textBytes), s.total, truncated, false
}

func trimUTF8Tail(data []byte) []byte {
	for len(data) > 0 && !utf8.Valid(data) {
		data = data[:len(data)-1]
	}
	return data
}

type captureWriter struct {
	base    *quotaWriter
	preview *streamPreview
}

func (w *captureWriter) Write(p []byte) (int, error) {
	written, err := w.base.Write(p)
	if written > 0 {
		w.preview.Add(p[:written])
	}
	return written, err
}
