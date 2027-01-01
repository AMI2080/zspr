package cli

import "testing"

func TestDescribeScopes(t *testing.T) {
	tests := []struct {
		name   string
		scopes []string
		want   string
	}{
		{"table", []string{"ZohoSprints.teams.READ", "ZohoSprints.items.UPDATE", "ZohoSprints.items.READ", "ZohoSprints.custommodulerecords.ALL"}, "" +
			"Permissions:   PART                  READ     CREATE   UPDATE   DELETE\n" +
			"               teams                 yes      -        -        -\n" +
			"               items                 yes      -        yes      -\n" +
			"               custommodulerecords   yes      yes      yes      yes\n"},
		// Scopes that do not fit in the table are never hidden.
		{"others", []string{"ZohoSprints.extensions.READ", "ZohoSprints.extensions.WRITE", "ZohoCRM.items.READ", "ZohoSprints.a\x1b[2J.READ"}, "" +
			"Permissions:   PART         READ     CREATE   UPDATE   DELETE\n" +
			"               extensions   yes      -        -        -\n" +
			"Other scopes:  ZohoSprints.extensions.WRITE\n" +
			"               ZohoCRM.items.READ\n" +
			"               \"ZohoSprints.a\\x1b[2J.READ\"\n"},
		{"only others", []string{"ZohoSprints..READ", "a"}, "Other scopes:  ZohoSprints..READ\n               a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeScopes(tt.scopes); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}
