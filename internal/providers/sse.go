package providers

import (
	"bufio"
	"io"
	"strings"
)

// sseEvent is one dispatched Server-Sent Event. Event is the event field or
// empty when the stream did not name one; Data joins multi-line data fields
// with "\n".
type sseEvent struct {
	Event string
	Data  string
}

// sseParser incrementally decodes an SSE byte stream. It accepts LF, CRLF and
// CR line endings, ignores comment lines starting with ':', joins multiple
// data lines with '\n', dispatches on blank lines, and flushes a final event
// that reaches EOF without a trailing blank line.
type sseParser struct {
	reader   *bufio.Reader
	pending  []byte
	skipLF   bool
	event    string
	data     []string
	reachedE bool
}

func newSSEParser(r io.Reader) *sseParser {
	return &sseParser{reader: bufio.NewReader(r)}
}

// next returns the next event, or io.EOF when the stream is exhausted.
func (p *sseParser) next() (sseEvent, error) {
	for {
		b, err := p.reader.ReadByte()
		if err != nil {
			if err != io.EOF {
				return sseEvent{}, err
			}
			if p.reachedE {
				return sseEvent{}, io.EOF
			}
			p.reachedE = true
			if len(p.pending) > 0 {
				line := string(p.pending)
				p.pending = p.pending[:0]
				if event, ok := p.processLine(line); ok {
					return event, nil
				}
			}
			if event, ok := p.flush(); ok {
				return event, nil
			}
			return sseEvent{}, io.EOF
		}

		switch b {
		case '\n':
			if p.skipLF {
				p.skipLF = false
				continue
			}
			if event, ok := p.endLine(); ok {
				return event, nil
			}
		case '\r':
			p.skipLF = true
			if event, ok := p.endLine(); ok {
				return event, nil
			}
		default:
			p.skipLF = false
			p.pending = append(p.pending, b)
		}
	}
}

func (p *sseParser) endLine() (sseEvent, bool) {
	line := string(p.pending)
	p.pending = p.pending[:0]
	return p.processLine(line)
}

func (p *sseParser) processLine(line string) (sseEvent, bool) {
	if line == "" {
		return p.flush()
	}
	if strings.HasPrefix(line, ":") {
		return sseEvent{}, false
	}
	field, value, found := strings.Cut(line, ":")
	if !found {
		field = line
		value = ""
	} else if rest, ok := strings.CutPrefix(value, " "); ok {
		value = rest
	}
	switch field {
	case "event":
		p.event = value
	case "data":
		p.data = append(p.data, value)
	}
	return sseEvent{}, false
}

func (p *sseParser) flush() (sseEvent, bool) {
	if p.event == "" && len(p.data) == 0 {
		return sseEvent{}, false
	}
	event := sseEvent{Event: p.event, Data: strings.Join(p.data, "\n")}
	p.event = ""
	p.data = p.data[:0]
	return event, true
}
