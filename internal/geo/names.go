package geo

import (
	"sort"
	"strings"
)

// CleanName is the name in lower case, without a final dot, as DNS has it: labels of letters, digits and hyphens
// with a dot between them, at least two of them, at most 253 characters. Only the first label may hold an
// underscore. It reports false when the text is not a name.
func CleanName(text string) (string, bool) {
	name := strings.ToLower(trim(text))
	name = strings.TrimRight(name, ".")
	if len(name) < 1 || len(name) > 253 {
		return "", false
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return "", false
	}
	for i, label := range labels {
		if !goodLabel(label, i == 0) {
			return "", false
		}
	}
	return name, true
}

func goodLabel(label string, first bool) bool {
	if len(label) < 1 || len(label) > 63 {
		return false
	}
	edge := func(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || first && c == '_' }
	for i := 0; i < len(label); i++ {
		c := label[i]
		if !edge(c) && c != '-' {
			return false
		}
	}
	return edge(label[0]) && edge(label[len(label)-1])
}

// ParseNames returns the names of a list, from lines domain:<name> or full:<name>: the name and all under it. Other
// kinds, such as keyword: or regexp:, cannot be told to DNS and are left out; too many lines that are no name refuse
// the whole list.
func ParseNames(text, name string) (map[string]bool, error) {
	found := map[string]bool{}
	bad, count := 0, 0
	for _, raw := range lines(text) {
		line := trim(raw)
		if line == "" || line[0] == '#' {
			continue
		}
		count++
		kind, value, _ := strings.Cut(line, ":")
		if kind != "domain" && kind != "full" {
			continue
		}
		value, _, _ = strings.Cut(value, "@")
		clean, ok := CleanName(value)
		if !ok {
			bad++
			continue
		}
		found[clean] = true
	}
	if count > 0 && float64(bad)/float64(count) > maxBadShare {
		return nil, refuse("%s: %d of its %d lines are not names", name, bad, count)
	}
	return found, nil
}

func sortedNames(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
