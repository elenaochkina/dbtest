package benchmark

import (
	"bytes"
	"os"
	"regexp"
)

// Progress copies each complete line written to it that matches its pattern
// to stderr, as the line arrives.
type Progress struct {
	pattern *regexp.Regexp
	pending []byte
}

// NewProgress returns a Progress that copies lines matching pattern.
func NewProgress(pattern *regexp.Regexp) *Progress {
	return &Progress{pattern: pattern}
}

func (p *Progress) Write(data []byte) (int, error) {
	p.pending = append(p.pending, data...)
	for {
		end := bytes.IndexByte(p.pending, '\n')
		if end < 0 {
			break
		}
		if line := p.pending[:end+1]; p.pattern.Match(line) {
			os.Stderr.Write(line)
		}
		p.pending = p.pending[end+1:]
	}
	return len(data), nil
}
