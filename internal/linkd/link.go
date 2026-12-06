package linkd

// Link is one temporary link that still works, as its record says. Key is the SHA-256 of its token, the name of its
// files: it names the link, and never opens it. Name is the profile it hands out. Transport is the record's field
// "transport", udp or tcp, for a profile written for one; "" for one written for every endpoint of the server.
type Link struct {
	Key       string
	Name      string
	Created   int64
	Expires   int64
	Transport string
}
