package records

import (
	"bytes"
	"strings"
	"testing"
)

func TestJSON(t *testing.T) {
	in := "client\tali\tcreated\nblock\tbob\tmissing\t-\nempty\nrow\t1\tعلی\tVALID\t0\t-\tV\t-\t  a \\n \"b\"\n"
	var out bytes.Buffer
	if err := JSON(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	want := `[{"kind":"client","name":"ali","event":"created"},{"kind":"block","name":"bob","reason":"missing","serial":null},` +
		`{"kind":"empty"},{"kind":"row","rank":"1","name":"علی","label":"VALID","expires":"0","day":null,"state":"V",` +
		`"last_seen":null,"text":"  a \\n \"b\""}]` + "\n"
	if out.String() != want {
		t.Errorf("got  %s\nwant %s", out.String(), want)
	}
	out.Reset()
	if err := JSON(strings.NewReader(""), &out); err != nil || out.String() != "[]\n" {
		t.Errorf("no records: %q, %v", out.String(), err)
	}
}

func TestJSONRefusesWhatItCannotName(t *testing.T) {
	for _, in := range []string{
		"nonsense\tx\n",           // a kind it does not know
		"client\tali\n",           // a field too few
		"client\tali\tx\ty\n",     // a field too many
		"client\t\tcreated\n",     // an empty field
		"client\tali\t\xff\n",     // not UTF-8
		"client\tali\tok\n\n",     // an empty line is no record
		"cancelled\tali\x00b\n",   // NUL
		"client\tali\tcreated\nx", // the last record bad: nothing at all is written
	} {
		var out bytes.Buffer
		if err := JSON(strings.NewReader(in), &out); err == nil || out.Len() != 0 {
			t.Errorf("%q: %v, wrote %q", in, err, out.String())
		}
	}
}

func TestEveryKindHasNamedFields(t *testing.T) {
	for kind, names := range Kinds {
		if !Valid(kind) {
			t.Errorf("kind %q", kind)
		}
		seen := map[string]bool{"kind": true}
		for _, name := range names {
			name = strings.TrimSuffix(name, "?")
			if name == "" || seen[name] {
				t.Errorf("%s: field %q", kind, name)
			}
			seen[name] = true
		}
	}
}
