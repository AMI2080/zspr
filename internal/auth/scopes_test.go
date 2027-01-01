package auth

import (
	"slices"
	"strings"
	"testing"
)

func TestPermissionScopes(t *testing.T) {
	isDelete := func(scope string) bool { return strings.HasSuffix(scope, ".DELETE") }

	if got := (Permissions{}).Scopes(); !slices.Equal(got, DefaultScopes) {
		t.Errorf("no permissions = %q, want the default scopes", got)
	}
	if got := (Permissions{Tests: true, Other: true}).Scopes(); slices.ContainsFunc(got, isDelete) {
		t.Errorf("without Delete = %q, want no delete scopes", got)
	}
	// Deleting covers only the chosen parts.
	got := (Permissions{Delete: true}).Scopes()
	want := []string{"ZohoSprints.projects.DELETE", "ZohoSprints.sprints.DELETE", "ZohoSprints.items.DELETE", "ZohoSprints.release.DELETE"}
	if !slices.Equal(got[len(DefaultScopes):], want) {
		t.Errorf("Delete adds %q, want %q", got[len(DefaultScopes):], want)
	}

	// Zoho's documentation names 86 scopes in its requests.
	all := (Permissions{Tests: true, Other: true, Delete: true}).Scopes()
	slices.Sort(all)
	if n := len(slices.Compact(slices.Clone(all))); n != 86 || len(all) != n {
		t.Errorf("all permissions = %d scopes, %d different ones, want 86", len(all), n)
	}
}
