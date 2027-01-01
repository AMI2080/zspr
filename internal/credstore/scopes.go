package credstore

import (
	"encoding/json"
	"slices"
	"strings"
)

// ScopeList is stored in a short form, because Windows limits an entry to 2560
// bytes and every scope of Zoho Sprints by its full name needs more. Scopes that
// differ only in the last part share an item, and the name of the product is left out:
// ".items.READ,CREATE" means ZohoSprints.items.READ and ZohoSprints.items.CREATE.
// Full names have no comma and no dot at the start, so older sign-ins stay readable.
type ScopeList []string

const scopeProduct = "ZohoSprints"

func (l ScopeList) MarshalJSON() ([]byte, error) {
	groups := []string{}
	index := map[string]int{} // Of the group for each prefix, such as "ZohoSprints.items.".
	for _, scope := range l {
		dot := strings.LastIndex(scope, ".") + 1
		prefix, action := scope[:dot], scope[dot:]
		if i, ok := index[prefix]; ok && prefix != "" {
			groups[i] += "," + action
			continue
		}
		index[prefix] = len(groups)
		if strings.HasPrefix(scope, scopeProduct+".") {
			scope = strings.TrimPrefix(scope, scopeProduct)
		}
		groups = append(groups, scope)
	}
	return json.Marshal(groups)
}

// UnmarshalJSON returns full names. Scopes with the same prefix are together.
func (l *ScopeList) UnmarshalJSON(data []byte) error {
	var groups []string
	if err := json.Unmarshal(data, &groups); err != nil {
		return err
	}
	*l = slices.Grow((*l)[:0], len(groups))
	for _, group := range groups {
		if strings.HasPrefix(group, ".") {
			group = scopeProduct + group
		}
		first, rest, more := strings.Cut(group, ",")
		*l = append(*l, first)
		if more {
			prefix := first[:strings.LastIndex(first, ".")+1]
			for action := range strings.SplitSeq(rest, ",") {
				*l = append(*l, prefix+action)
			}
		}
	}
	return nil
}
