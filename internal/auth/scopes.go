package auth

import "slices"

// DefaultScopes are requested when the user does not choose scopes. Delete
// scopes are left out on purpose.
var DefaultScopes = slices.Concat(
	scopes("teams", read),
	scopes("teamusers", read),
	scopes("projects", read, create, update),
	scopes("sprints", read, create, update),
	scopes("items", read, create, update),
	scopes("release", read, create, update),
)

var testScopes = slices.Concat(
	scopes("okr", read, create, update),
	scopes("testfolders", read, create, update),
	scopes("testcases", read, create, update),
	scopes("testsuites", read, update), // Zoho documents no scope to create them.
	scopes("testruns", read, create, update),
)

var otherScopes = slices.Concat(
	scopes("teams", create, update),
	scopes("teamusers", create, update),
	scopes("projectgroups", read, create),
	scopes("projectusers", read, create),
	scopes("projectitemstatus", create, update),
	scopes("epic", read, create, update),
	scopes("timesheets", read, create, update),
	scopes("meetings", read, create, update),
	scopes("comments", read, create, update),
	scopes("expense", read, create, update),
	scopes("custommodulerecords", read, create, update),
	scopes("webhook", read, create, update),
	scopes("automation", read, update),
	scopes("extensions", read, "WRITE", update), // Zoho also uses UPDATE to delete extension data.
	scopes("globalview", read),
	scopes("settings", read),
)

// Permissions are what a sign-in can do in addition to DefaultScopes.
type Permissions struct {
	Tests  bool // Tests and objectives.
	Other  bool // Every other part of the documented API.
	Delete bool // Delete data in the parts above and in the default ones.
}

// AllPermissions gives every scope that Zoho documents for Sprints requests.
var AllPermissions = Permissions{Tests: true, Other: true, Delete: true}

// Scopes returns the default scopes and those for p.
func (p Permissions) Scopes() []string {
	list := slices.Clone(DefaultScopes)
	deletable := []string{"projects", "sprints", "items", "release"}
	if p.Tests {
		list = append(list, testScopes...)
		deletable = append(deletable, "okr", "testfolders", "testcases", "testsuites", "testruns")
	}
	if p.Other {
		list = append(list, otherScopes...)
		deletable = append(deletable, "teams", "teamusers", "projectusers", "projectitemstatus", "epic",
			"timesheets", "meetings", "comments", "expense", "custommodulerecords", "webhook")
	}
	if p.Delete {
		for _, part := range deletable {
			list = append(list, scopes(part, "DELETE")...)
		}
	}
	return list
}

const (
	read   = "READ"
	create = "CREATE"
	update = "UPDATE"
)

func scopes(part string, actions ...string) []string {
	var list []string
	for _, action := range actions {
		list = append(list, "ZohoSprints."+part+"."+action)
	}
	return list
}
