package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	v1 "github.com/MohZeh/Darban-OVPN/api/v1"
)

// FuzzServe gives the frame any body by any way in: it never panics, every answer passes the result rule, and a
// body it refuses as not of the frame (bad_request) reaches no handler. CI runs it with Go's own fuzzing
// (.github/workflows/ci.yml); the seeds are the examples of api/v1 and the frame's own refusals.
func FuzzServe(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("..", "..", "api", "v1", "examples", "*.json"))
	frames, _ := filepath.Glob(filepath.Join("..", "..", "api", "v1", "examples", "frame", "*.json"))
	for _, path := range append(files, frames...) {
		data, err := os.ReadFile(path)
		if err != nil {
			f.Fatal(err)
		}
		var e struct {
			Request json.RawMessage `json:"request"`
		}
		if json.Unmarshal(data, &e) == nil {
			for way := range 2 {
				f.Add(byte(way), []byte(e.Request))
			}
		}
	}
	for _, seed := range []string{``, `{}`, `[]`, `{"verb":"whoami","params":{},"Params":{}}`,
		`{"verb":"whoami","params":{"a":{"b":[1,{"c":"\u0000"}]}}}`, "{\"verb\":\"\xff\",\"params\":{}}",
		`{"verb":"whoami","actor":{"service":"x"},"params":{}}`,
		`{"verb":"auth.login","params":{"person":"x","password":"y","channel":"local","address":"::1"}}`} {
		f.Add(byte(0), []byte(seed))
	}
	dir := f.TempDir()
	s := New(filepath.Join(dir, "api"), filepath.Join(dir, "identity.json"), filepath.Join(dir, "jobs"))
	s.Now = func() time.Time { return time.Unix(1_800_000_000, 0) }
	s.Auth.Now = s.Now
	calls := map[string]int{}
	s.Handlers = map[string]Handler{}
	for name := range handlers {
		s.Handlers[name] = stub(calls)
	}
	ways := []Way{Sudo, Socket}
	f.Fuzz(func(t *testing.T, way byte, body []byte) {
		before := len(calls)
		total := 0
		for _, n := range calls {
			total += n
		}
		resp := s.Serve(ways[int(way)%len(ways)], body)
		if err := resp.Validate(); err != nil {
			t.Fatalf("%q: %v: %+v", body, err, resp)
		}
		if resp.Status != v1.StatusFailed && resp.Status != v1.StatusOK {
			t.Fatalf("%q: %+v", body, resp)
		}
		after := 0
		for _, n := range calls {
			after += n
		}
		if resp.Code == "DRB-CORE-101" && (after != total || len(calls) != before) {
			t.Fatalf("%q: a bad request reached a handler", body)
		}
	})
}
