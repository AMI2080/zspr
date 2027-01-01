// Package request turns command-line input into Zoho Sprints API requests.
package request

import (
	"fmt"
	"net/url"
	"strings"
)

// Field is one key=value pair. Fields are kept in slices so that order and
// repeated keys survive.
type Field struct {
	Key   string
	Value string
}

// ParseFields splits each argument at its first "=".
func ParseFields(args []string) ([]Field, error) {
	fields := make([]Field, 0, len(args))
	for _, arg := range args {
		key, value, found := strings.Cut(arg, "=")
		if !found {
			return nil, fmt.Errorf("invalid field %q: expected key=value", arg)
		}
		if key == "" {
			return nil, fmt.Errorf("invalid field %q: the key is empty", arg)
		}
		fields = append(fields, Field{Key: key, Value: value})
	}
	return fields, nil
}

// encodeFields URL-encodes fields in order. url.Values.Encode is not used
// because it sorts keys.
func encodeFields(fields []Field) string {
	pairs := make([]string, len(fields))
	for i, f := range fields {
		pairs[i] = escape(f.Key) + "=" + escape(f.Value)
	}
	return strings.Join(pairs, "&")
}

// escape writes spaces as %20, which is read the same way in queries and forms.
func escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}
