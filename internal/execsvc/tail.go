package execsvc

import (
	"bytes"
	"errors"
	"io"
	"unicode/utf8"
)

type TailResult struct {
	Text       string `json:"text"`
	TotalBytes int64  `json:"totalBytes"`
	Truncated  bool   `json:"truncated"`
	Binary     bool   `json:"binary"`
	Encoding   string `json:"encoding"`
}

func (s *Service) Tail(outputID string) (*TailResult, error) {
	maxBytes := s.cfg.InlineMaxBytes
	maxLines := s.cfg.InlineMaxLines
	if maxBytes <= 0 {
		maxBytes = DefaultInlineBytes
	}
	if maxLines <= 0 {
		maxLines = DefaultInlineLines
	}
	file, total, err := s.outputs.Open(outputID)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	result := &TailResult{
		TotalBytes: total,
		Encoding:   "utf-8",
	}
	if total == 0 {
		return result, nil
	}
	start := total - int64(maxBytes)
	if start < 0 {
		start = 0
	}
	data := make([]byte, total-start)
	read, readErr := file.ReadAt(data, start)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, NewError("output_unavailable", "cannot read output: %v", readErr)
	}
	data = data[:read]

	originalStart := start
	partialLine := originalStart > 0
	if partialLine {
		var previous [1]byte
		if n, _ := file.ReadAt(previous[:], originalStart-1); n == 1 && previous[0] == '\n' {
			partialLine = false
		}
	}
	for len(data) > 0 && (data[0]&0xc0) == 0x80 {
		data = data[1:]
		start++
	}
	cut := originalStart > 0
	if len(data) == 0 {
		if cut {
			result.Truncated = true
		}
		return result, nil
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		result.Binary = true
		result.Encoding = "binary"
		result.Truncated = cut
		return result, nil
	}
	if partialLine {
		if index := bytes.IndexByte(data, '\n'); index >= 0 {
			data = data[index+1:]
			cut = true
		}
	}
	if len(data) == 0 {
		result.Truncated = cut
		return result, nil
	}
	if maxLines > 0 {
		lines := bytes.Count(data, []byte{'\n'}) + 1
		if lines > maxLines {
			skip := lines - maxLines
			offset := 0
			for skip > 0 {
				index := bytes.IndexByte(data[offset:], '\n')
				if index < 0 {
					break
				}
				offset += index + 1
				skip--
			}
			data = data[offset:]
			cut = true
		}
	}
	result.Text = string(data)
	result.Truncated = cut
	return result, nil
}
