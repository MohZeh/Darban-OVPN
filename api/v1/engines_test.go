package v1

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The contract as a later version could have it, with a second engine, "lantern", that this test invents: it has a part of
// its own in a profile, next to openvpn. Nothing that is in Profile and User today changes.
type laterProfile struct {
	Profile
	Lantern *lanternProfile `json:"lantern,omitempty"`
}

type lanternProfile struct {
	PublicKey string `json:"public_key"`
}

type laterUser struct {
	User
	Profiles []laterProfile `json:"profiles"`
}

// #228: one user holds profiles of two engines. The types of today write and read that user whole, and a program that knows
// only openvpn still reads the user a later core gives: it sees the engine of each profile, works with its own, and skips
// the other.
func TestAUserWithProfilesOfTwoEngines(t *testing.T) {
	phone := Profile{ID: "k3m9x2p7q4w8r5t6", Name: "Phone", Engine: EngineOpenVPN, Status: ProfileActive, Created: 1796083200,
		OpenVPN: &OpenVPNProfile{CAID: strings.Repeat("a", 64)}}
	tablet := Profile{ID: "q2r4t6v8x3z5b7d9", Name: "Tablet", Engine: "lantern", Status: ProfileActive, Created: 1796083200}
	user := User{ID: strings.Repeat("b", 32), Name: "Sara", Status: UserActive, Version: 1, Created: 1796083200,
		Reset: ResetNever, Start: StartFirst, Profiles: []Profile{phone, tablet}}

	data, err := json.Marshal(user)
	if err != nil {
		t.Fatal(err)
	}
	var back User
	if err := Decode(data, &back); err != nil || !reflect.DeepEqual(back, user) {
		t.Errorf("written and read by the types of today: %+v, %v", back, err)
	}
	var top struct {
		Engine   *string `json:"engine"`
		Profiles []map[string]any
	}
	if err := json.Unmarshal(data, &top); err != nil || top.Engine != nil || len(top.Profiles) != 2 {
		t.Fatalf("the user as JSON: %s, %v", data, err)
	}
	if _, part := top.Profiles[1]["openvpn"]; part {
		t.Errorf("a profile of another engine has the part openvpn: %s", data)
	}
	for i, p := range top.Profiles {
		if _, outside := p["ca_id"]; outside {
			t.Errorf("profile %d has a ca_id outside its part: %s", i, data)
		}
	}

	later, err := json.Marshal(laterUser{User: user, Profiles: []laterProfile{{Profile: phone},
		{Profile: tablet, Lantern: &lanternProfile{PublicKey: "k"}}}})
	if err != nil || !strings.Contains(string(later), `"lantern":{"public_key":"k"}`) {
		t.Fatalf("the user of a later core: %s, %v", later, err)
	}
	// As README.md tells a program to read an answer: a key it does not know is no error.
	var seen User
	if err := json.Unmarshal(later, &seen); err != nil || !reflect.DeepEqual(seen, user) {
		t.Fatalf("read by a program that knows only openvpn: %+v, %v", seen, err)
	}
	var mine []string
	for _, p := range seen.Profiles {
		if p.Engine == EngineOpenVPN {
			mine = append(mine, p.ID)
		}
	}
	if len(mine) != 1 || mine[0] != phone.ID {
		t.Errorf("the profiles it works with: %v", mine)
	}
}
