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

// TestSettingsChangeRecords: the records of darban settings (G16) read as JSON, a count OpenVPN could not give as null,
// and a value a line did not have before as null too.
func TestSettingsChangeRecords(t *testing.T) {
	in := "plan\tb7d9f1a3c5e24b6d8f0a2c4e6b8d0f13\t1796083800\t-\ttrue\t2\tfalse\tfalse\n" +
		"change\tserver.conf\tport\t1194\t443\n" +
		"change\tserver.conf\tclient_dns\t-\t1.1.1.1 1.0.0.1\n" +
		"applied\tb7d9f1a3c5e24b6d8f0a2c4e6b8d0f13\t1796083320\n" +
		"waiting\tb7d9f1a3c5e24b6d8f0a2c4e6b8d0f13\t1796083320\t87\ttrue\n" +
		"confirmed\tb7d9f1a3c5e24b6d8f0a2c4e6b8d0f13\n" +
		"rolled_back\tb7d9f1a3c5e24b6d8f0a2c4e6b8d0f13\n" +
		"link_cert\tself\ncert_source\town\tno\tnot_set\ncert_source\tself\tyes\t-\n"
	var out bytes.Buffer
	if err := JSON(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`{"kind":"plan","id":"b7d9f1a3c5e24b6d8f0a2c4e6b8d0f13","expires":"1796083800","sessions_cut":null,"resend_profiles":"true","links_open":"2","links_move":"false","cert_mismatch":"false"}`,
		`{"kind":"change","where":"server.conf","field":"port","old":"1194","new":"443"}`,
		`{"kind":"change","where":"server.conf","field":"client_dns","old":null,"new":"1.1.1.1 1.0.0.1"}`,
		`{"kind":"applied","plan":"b7d9f1a3c5e24b6d8f0a2c4e6b8d0f13","deadline":"1796083320"}`,
		`{"kind":"waiting","plan":"b7d9f1a3c5e24b6d8f0a2c4e6b8d0f13","deadline":"1796083320","left":"87","links_move":"true"}`,
		`{"kind":"confirmed","plan":"b7d9f1a3c5e24b6d8f0a2c4e6b8d0f13"}`,
		`{"kind":"rolled_back","plan":"b7d9f1a3c5e24b6d8f0a2c4e6b8d0f13"}`,
		`{"kind":"link_cert","source":"self"}`,
		`{"kind":"cert_source","source":"own","available":"no","reason":"not_set"}`,
		`{"kind":"cert_source","source":"self","available":"yes","reason":null}`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in %s", want, out.String())
		}
	}
}
