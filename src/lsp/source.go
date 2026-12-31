package lsp

import (
	"bytes"
	"fireball/project"
	"io"
	"os"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"go.lsp.dev/protocol"
)

type Source struct {
	lines [][]byte
}

func NewSourceText(text string) *Source {
	return &Source{
		lines: bytes.SplitAfter([]byte(text), []byte{'\n'}),
	}
}

func (l *Source) Clone() *Source {
	// Apply replaces affected lines rather than mutating existing line buffers,
	// so unchanged lines can be shared between cloned sources.
	return &Source{lines: slices.Clone(l.lines)}
}

func NewSource(prev project.Source) *Source {
	reader := prev.Get()

	//goland:noinspection GoUnhandledErrorResult
	defer reader.Close()

	b, err := io.ReadAll(reader)
	if err != nil {
		panic(err.Error())
	}

	return &Source{
		lines: bytes.SplitAfter(b, []byte{'\n'}),
	}
}

func (l *Source) Apply(change protocol.TextDocumentContentChangeEvent) bool {
	switch change := change.(type) {
	case *protocol.TextDocumentContentChangeWholeDocument:
		l.lines = bytes.SplitAfter([]byte(change.Text), []byte{'\n'})
		return true

	case *protocol.TextDocumentContentChangePartial:
		startLine := change.Range.Start.Line
		endLine := change.Range.End.Line

		if int(startLine) >= len(l.lines) || int(endLine) >= len(l.lines) || startLine > endLine {
			return false
		}

		startByte, startOK := utf16OffsetToBytes(l.lines[startLine], change.Range.Start.Character)
		endByte, endOK := utf16OffsetToBytes(l.lines[endLine], change.Range.End.Character)

		if !startOK || !endOK || (startLine == endLine && startByte > endByte) {
			return false
		}

		prefix := l.lines[startLine][:startByte]
		suffix := l.lines[endLine][endByte:]

		newParts := bytes.SplitAfter([]byte(change.Text), []byte{'\n'})
		newParts[0] = append(append([]byte(nil), prefix...), newParts[0]...)
		newParts[len(newParts)-1] = append(newParts[len(newParts)-1], suffix...)

		l.lines = slices.Replace(l.lines, int(startLine), int(endLine+1), newParts...)
		return true

	default:
		return false
	}
}

func utf16OffsetToBytes(line []byte, utf16Offset uint32) (int, bool) {
	byteOffset := 0
	utf16Count := uint32(0)

	for byteOffset < len(line) && utf16Count < utf16Offset {
		r, size := utf8.DecodeRune(line[byteOffset:])
		units := utf16.RuneLen(r)
		if units < 0 {
			return 0, false
		}

		if utf16Count+uint32(units) > utf16Offset {
			return 0, false
		}

		utf16Count += uint32(units)
		byteOffset += size
	}

	if utf16Count != utf16Offset {
		return 0, false
	}

	return byteOffset, true
}

func (l *Source) Get() io.ReadCloser {
	return &lineReader{lines: l.lines}
}

type lineReader struct {
	lines [][]byte

	lineI int
	charI int
}

func (l *lineReader) Read(p []byte) (int, error) {
	if l.lineI >= len(l.lines) {
		return 0, io.EOF
	}

	line := l.lines[l.lineI][l.charI:]
	n := copy(p, line)

	l.charI += n

	if len(line)-n == 0 {
		l.lineI++
		l.charI = 0
	}

	return n, nil
}

func (l *lineReader) Close() error {
	return nil
}

type diskSource struct {
	path string
}

func (d diskSource) Get() io.ReadCloser {
	file, err := os.Open(d.path)
	if err != nil {
		panic(err)
	}

	return file
}
