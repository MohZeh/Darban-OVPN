package v1

// Example is one file of examples/: a request of one verb, and the core's answer to it. examples/<verb>.json has
// one for each verb, with status ok; examples/frame/ holds answers that are partial or failed. Later tests compare
// the core's real answers with them (G8b, G8c).
type Example struct {
	Request  Request  `json:"request"`
	Response Response `json:"response"`
}
