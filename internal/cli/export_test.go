package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// On a terminal an export is made safe, however its bytes are split.
func TestSafeWriter(t *testing.T) {
	const text = "id,título\r\n1,\x1b[2Jclean\u009b\r\n2,€\r"
	for size := 1; size <= len(text); size++ {
		var out bytes.Buffer
		w := &safeWriter{w: &out}
		for rest := []byte(text); len(rest) > 0; {
			n := min(size, len(rest))
			if got, err := w.Write(rest[:n]); got != n || err != nil {
				t.Fatalf("Write = %d, %v", got, err)
			}
			rest = rest[n:]
		}
		if err := w.flush(); err != nil {
			t.Fatal(err)
		}
		if want := "id,título\n1,\uFFFD[2Jclean\uFFFD\n2,€\uFFFD"; out.String() != want {
			t.Errorf("by %d: %q, want %q", size, out.String(), want)
		}
	}
}

// A write that fails halfway leaves the file there was, and nothing else.
func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.csv")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	cut := errors.New("cut short")
	err := writeFile(path, func(w io.Writer) error {
		_, _ = io.WriteString(w, "half")
		return cut
	})
	if got, _ := os.ReadFile(path); !errors.Is(err, cut) || string(got) != "old" {
		t.Errorf("err = %v, file = %q", err, got)
	}
	if err := writeFile(path, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "new" {
		t.Errorf("file = %q", got)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

// A link keeps pointing at its file, which gets the export; a device is
// written to.
func TestWriteFileThrough(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "real.csv"), filepath.Join(dir, "link.csv")
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	put := func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }
	if err := writeFile(link, put); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(real); string(got) != "new" {
		t.Errorf("target = %q", got)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link is gone: %v, %v", fi, err)
	}
	if err := writeFile(os.DevNull, put); err != nil {
		t.Errorf("%s: %v", os.DevNull, err)
	}
}
