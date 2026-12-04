package execsvc

import (
	"bytes"
	"io"
	"os"
	"unicode/utf8"
)

const truncationMarker = "\n[output truncated; full output available via read_output(outputId)]\n"

type utf8Stream struct {
	carry []byte
	valid bool
}

func newUTF8Stream() *utf8Stream {
	return &utf8Stream{valid: true}
}

func (v *utf8Stream) Write(p []byte) bool {
	if !v.valid || len(p) == 0 {
		return v.valid
	}
	data := make([]byte, 0, len(v.carry)+len(p))
	data = append(data, v.carry...)
	data = append(data, p...)
	cut := len(data)
	for cut > 0 && !utf8.RuneStart(data[cut-1]) {
		cut--
	}
	if !utf8.Valid(data[:cut]) {
		v.valid = false
		return false
	}
	v.carry = append(v.carry[:0], data[cut:]...)
	return true
}

func (v *utf8Stream) Finish() bool {
	if !v.valid {
		return false
	}
	if len(v.carry) > 0 && !utf8.Valid(v.carry) {
		v.valid = false
	}
	v.carry = nil
	return v.valid
}

func buildPreview(path string, maxBytes, maxLines int) (text string, total int64, truncated, binary bool, err error) {
	if maxBytes <= 0 {
		maxBytes = DefaultInlineBytes
	}
	if maxLines <= 0 {
		maxLines = DefaultInlineLines
	}
	file, err := os.Open(path)
	if err != nil {
		return "", 0, false, false, NewError("output_unavailable", "cannot open output file: %v", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, false, false, NewError("output_unavailable", "cannot stat output file: %v", err)
	}
	total = info.Size()
	preview := make([]byte, 0, minInt64(int64(maxBytes), total))
	buffer := make([]byte, 64*1024)
	validator := newUTF8Stream()
	for {
		read, readErr := file.Read(buffer)
		if read > 0 {
			chunk := buffer[:read]
			if bytes.IndexByte(chunk, 0) >= 0 {
				binary = true
			}
			if !validator.Write(chunk) {
				binary = true
			}
			if !binary && len(preview) < maxBytes {
				remaining := maxBytes - len(preview)
				if read < remaining {
					remaining = read
				}
				preview = append(preview, chunk[:remaining]...)
			}
			if binary {
				break
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, false, false, NewError("output_unavailable", "cannot read output file: %v", readErr)
		}
	}
	if !binary && !validator.Finish() {
		binary = true
	}
	if binary {
		return "", total, false, true, nil
	}
	textBytes := preview
	if !utf8.Valid(textBytes) {
		for len(textBytes) > 0 && !utf8.Valid(textBytes) {
			textBytes = textBytes[:len(textBytes)-1]
		}
	}
	if maxLines > 0 {
		if cut := lineCut(textBytes, maxLines); cut < len(textBytes) {
			textBytes = textBytes[:cut]
			truncated = true
		}
	}
	if total > int64(len(textBytes)) {
		truncated = true
	}
	text = string(textBytes)
	if truncated {
		text += truncationMarker
	}
	return text, total, truncated, false, nil
}

func lineCut(data []byte, maxLines int) int {
	if maxLines <= 0 {
		return len(data)
	}
	lines := 0
	for index, value := range data {
		if value != '\n' {
			continue
		}
		lines++
		if lines >= maxLines {
			return index + 1
		}
	}
	return len(data)
}

func minInt64(left, right int64) int {
	if left < right {
		return int(left)
	}
	return int(right)
}
