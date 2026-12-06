package caindex

// Entry is one client of the list, as the JSON views (internal/clijson) describe it.
type Entry struct {
	// CN is the common name of the certificate: the client's ID.
	CN string
	// Name is the name in the client's record, "" when it has none.
	Name string
	// Label is VALID, EXPIRED, REVOKED, BAD-DATE or the index's own state letter.
	Label string
	// Expires is the end of the certificate in seconds since the epoch, 0 when the date cannot be read.
	Expires int64
	// SeenUS is when a VALID client was last seen, in microseconds as its record holds it, "" when it never was.
	SeenUS string
}

// Block is a valid certificate this tool will not revoke, with the code of why (blockBeforeCert, blockByCert).
type Block struct{ CN, Why string }

// Listing is what "darban list" lists, before it is laid out.
type Listing struct {
	Entries []Entry
	// Hidden is how many revoked clients were left out.
	Hidden  int
	Blocks  []Block
	Pending []string
}

// Describe is the list, for a program to read: the same rows, hidden count, blocks and pending names as List writes,
// in the order of index.txt.
func Describe(idx *Index, o Options) Listing {
	l := listOf(idx, o)
	out := Listing{Hidden: l.hidden, Pending: l.pending}
	for _, r := range l.rows {
		seen := r.seen
		if seen == "-" {
			seen = ""
		}
		out.Entries = append(out.Entries, Entry{CN: r.cn, Name: r.named, Label: r.label, Expires: r.epoch, SeenUS: seen})
	}
	for _, b := range l.blocks {
		out.Blocks = append(out.Blocks, Block{CN: b.cn, Why: b.why})
	}
	return out
}
