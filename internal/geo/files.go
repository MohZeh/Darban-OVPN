package geo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// writeLines replaces the file in one step: the lines go to a temporary file beside it, which is synced and then
// renamed over it, so a reader sees the old list or the new one, never half of one, and a crash leaves the old one.
func writeLines(path string, lines []string, mode os.FileMode) error {
	var buf bytes.Buffer
	for _, line := range lines {
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".geolist.*")
	if err != nil {
		return err
	}
	name := temp.Name()
	done := false
	defer func() {
		if !done {
			temp.Close()
			os.Remove(name)
		}
	}()
	if _, err := temp.Write(buf.Bytes()); err != nil {
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	done = true
	// The rename is made durable too; a filesystem that cannot sync a folder has still renamed.
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// readFile is the text of a list that is here. A file that is not there is not an error: its list is empty. A file
// that cannot be read is one, so that nothing is ever written in place of a list that could not be read.
func readFile(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ReadRanges reads a list this tool wrote: one range per line. A line that is not one is an error, since the file
// is then not the list it was.
func ReadRanges(path string) ([]Net, error) {
	text, err := readFile(path)
	if err != nil {
		return nil, err
	}
	var out []Net
	for _, raw := range lines(text) {
		line := trim(raw)
		if line == "" {
			continue
		}
		n, ok := parseNet(line, true)
		if !ok {
			return nil, fmt.Errorf("%s: %q is not an address range", path, line)
		}
		out = append(out, n)
	}
	return out, nil
}

// ReadNames reads a list of names this tool wrote: one name per line.
func ReadNames(path string) (map[string]bool, error) {
	text, err := readFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, raw := range lines(text) {
		if line := trim(raw); line != "" {
			out[line] = true
		}
	}
	return out, nil
}
