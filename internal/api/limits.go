package api

import (
	"errors"
	"io"
	"time"
)

// How long a peer may take at either end of a request, so that one that connects and sends nothing, or reads nothing,
// does not hold a process for ever (#134). Nothing limits the time between them: a long action that is under way is never
// ended for its time.
const (
	// RequestLimit is the most time a whole request may take to come, from the first byte to the end of its writing side.
	RequestLimit = 30 * time.Second
	// WriteStall is the most time one part of a response may wait for its reader.
	WriteStall = 60 * time.Second
	// responsePart is how much of a response is written at once, each part within WriteStall. A slow reader that goes on
	// reading is never cut: only one that stops.
	responsePart = 64 << 10
)

var errTimedOut = errors.New("timed out")

// readWithin reads r to its end, at most most bytes, within limit; 0 is no limit. On errTimedOut it returns what came
// before the limit. A read still waiting then is left behind: the process ends with its one request.
func readWithin(r io.Reader, most int64, limit time.Duration) ([]byte, error) {
	type part struct {
		data []byte
		err  error
	}
	parts := make(chan part, 1)
	go func() {
		lr := io.LimitReader(r, most)
		for {
			buf := make([]byte, 32<<10)
			n, err := lr.Read(buf)
			parts <- part{buf[:n], err}
			if err != nil {
				return
			}
		}
	}()
	var timeout <-chan time.Time
	if limit > 0 {
		t := time.NewTimer(limit)
		defer t.Stop()
		timeout = t.C
	}
	var out []byte
	for {
		select {
		case p := <-parts:
			out = append(out, p.data...)
			if errors.Is(p.err, io.EOF) {
				return out, nil
			}
			if p.err != nil {
				return out, p.err
			}
		case <-timeout:
			return out, errTimedOut
		}
	}
}

// writeWithin writes data to w in parts of responsePart, each within stall; 0 is no limit. A write still waiting after
// errTimedOut is left behind, as in readWithin.
func writeWithin(w io.Writer, data []byte, stall time.Duration) error {
	for len(data) > 0 {
		chunk := data[:min(len(data), responsePart)]
		data = data[len(chunk):]
		done := make(chan error, 1)
		go func() {
			_, err := w.Write(chunk)
			done <- err
		}()
		if stall <= 0 {
			if err := <-done; err != nil {
				return err
			}
			continue
		}
		t := time.NewTimer(stall)
		select {
		case err := <-done:
			t.Stop()
			if err != nil {
				return err
			}
		case <-t.C:
			return errTimedOut
		}
	}
	return nil
}
