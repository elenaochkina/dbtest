package benchmark

import (
	"io"
	"os"
	"regexp"
	"testing"
)

func TestProgressCopiesMatchingLines(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = writer
	progress := NewProgress(regexp.MustCompile(`^progress:`))
	progress.Write([]byte("starting\nprogress: 5.0 s, 10"))
	progress.Write([]byte("0 tps\nother\n"))
	os.Stderr = stderr
	writer.Close()
	copied, _ := io.ReadAll(reader)
	if string(copied) != "progress: 5.0 s, 100 tps\n" {
		t.Errorf("copied %q", copied)
	}
}
