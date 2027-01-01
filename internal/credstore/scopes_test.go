package credstore

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestScopeList(t *testing.T) {
	tests := []struct {
		name   string
		scopes ScopeList
		stored string
		want   ScopeList
	}{
		{"none", nil, `[]`, nil},
		{"one", ScopeList{"Z.a.READ"}, `["Z.a.READ"]`, ScopeList{"Z.a.READ"}},
		{"grouped", ScopeList{"Z.a.READ", "Z.b.READ", "Z.a.DELETE"}, `["Z.a.READ,DELETE","Z.b.READ"]`, ScopeList{"Z.a.READ", "Z.a.DELETE", "Z.b.READ"}},
		{"Zoho Sprints", ScopeList{"ZohoSprints.a.READ", "ZohoSprints.a.CREATE", "ZohoSprintsX.a.READ"}, `[".a.READ,CREATE","ZohoSprintsX.a.READ"]`,
			ScopeList{"ZohoSprints.a.READ", "ZohoSprints.a.CREATE", "ZohoSprintsX.a.READ"}},
		{"without dots", ScopeList{"x", "y"}, `["x","y"]`, ScopeList{"x", "y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := json.Marshal(tt.scopes)
			if string(data) != tt.stored || err != nil {
				t.Errorf("stored = %s, %v; want %s", data, err, tt.stored)
			}
			var got ScopeList
			if err := json.Unmarshal(data, &got); err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("read = %q, %v; want %q", got, err, tt.want)
			}
		})
	}

	// From before zspr grouped them.
	var got ScopeList
	if err := json.Unmarshal([]byte(`["ZohoSprints.a.READ","ZohoSprints.a.CREATE"]`), &got); err != nil || !slices.Equal(got, ScopeList{"ZohoSprints.a.READ", "ZohoSprints.a.CREATE"}) {
		t.Errorf("old form = %q, %v", got, err)
	}
}
