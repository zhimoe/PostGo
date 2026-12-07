package engine

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

const maxEventPreview = 256 << 10

// readEventStream delivers UTF-8 previews as lines arrive and keeps consuming
// data after the preview limit so the connection can stay open.
func readEventStream(body io.Reader, emit func(string) error) (string, int, bool, error) {
	reader := bufio.NewReader(body)
	var preview, chunk strings.Builder
	total := 0
	for {
		if preview.Len() >= maxEventPreview-utf8.UTFMax {
			size, err := io.Copy(io.Discard, reader)
			return preview.String(), total + int(size), size > 0, err
		}
		r, size, err := reader.ReadRune()
		if err == nil {
			total += size
			chunk.WriteRune(r)
		}
		endOfLine := (r == '\n' || r == '\r') && reader.Buffered() == 0
		if err != nil || endOfLine || chunk.Len() >= 4096 ||
			preview.Len()+chunk.Len() >= maxEventPreview-utf8.UTFMax {
			if chunk.Len() != 0 {
				if emitErr := emit(chunk.String()); emitErr != nil {
					return preview.String(), total, false, emitErr
				}
				preview.WriteString(chunk.String())
				chunk.Reset()
			}
		}
		if errors.Is(err, io.EOF) {
			return preview.String(), total, false, nil
		}
		if err != nil {
			return preview.String(), total, false, err
		}
	}
}
