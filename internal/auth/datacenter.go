package auth

import (
	"fmt"
	"strings"
)

// DataCenter is a Zoho region. An account belongs to exactly one, and only the
// servers of that region accept its tokens.
type DataCenter struct {
	Code     string // As in user_location and in Zoho's server list.
	Name     string
	Accounts string // The sign-in server.
	API      string // The Zoho Sprints API.
}

// DataCenters are the regions that zspr can use. The list must not become
// configurable for users, because these servers receive tokens and client secrets.
type DataCenters []DataCenter

// ZohoDataCenters follows https://accounts.zoho.com/oauth/serverinfo. That list
// also has "inec", which has no Zoho Sprints API. Zoho does not document the
// addresses of the API for each region, but each of these answers as the API.
var ZohoDataCenters = DataCenters{
	{"us", "United States", "https://accounts.zoho.com", "https://sprintsapi.zoho.com"},
	{"eu", "Europe", "https://accounts.zoho.eu", "https://sprintsapi.zoho.eu"},
	{"in", "India", "https://accounts.zoho.in", "https://sprintsapi.zoho.in"},
	{"au", "Australia", "https://accounts.zoho.com.au", "https://sprintsapi.zoho.com.au"},
	{"jp", "Japan", "https://accounts.zoho.jp", "https://sprintsapi.zoho.jp"},
	{"ca", "Canada", "https://accounts.zohocloud.ca", "https://sprintsapi.zohocloud.ca"},
	{"sa", "Saudi Arabia", "https://accounts.zoho.sa", "https://sprintsapi.zoho.sa"},
	{"uk", "United Kingdom", "https://accounts.zoho.uk", "https://sprintsapi.zoho.uk"},
	{"ae", "United Arab Emirates", "https://accounts.zoho.ae", "https://sprintsapi.zoho.ae"},
	{"sg", "Singapore", "https://accounts.zoho.sg", "https://sprintsapi.zoho.sg"},
}

// Domain is the part of the addresses that users see in their browser.
func (dc DataCenter) Domain() string { return strings.TrimPrefix(dc.Accounts, "https://accounts.") }

// defaultDataCenter is where the built-in client is registered. It also applies
// to credentials that do not name a data center.
const defaultDataCenter = "sa"

// Find returns the data center with this code, or the default one for "".
func (list DataCenters) Find(code string) (DataCenter, error) {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		code = defaultDataCenter
	}
	codes := make([]string, len(list))
	for i, dc := range list {
		if dc.Code == code {
			return dc, nil
		}
		codes[i] = dc.Code
	}
	return DataCenter{}, fmt.Errorf("unknown data center: use one of %s", strings.Join(codes, ", "))
}

// HasAPI reports whether origin is the Zoho Sprints API of a data center.
func (list DataCenters) HasAPI(origin string) bool {
	for _, dc := range list {
		if dc.API == origin {
			return true
		}
	}
	return false
}

// storedDataCenter is Find for a code from the credential store.
func (cfg Config) storedDataCenter(code string) (DataCenter, error) {
	dc, err := cfg.DataCenters.Find(code)
	if err != nil {
		return dc, &SignInError{"this version of zspr does not know the data center of the stored sign-in: update zspr, or run zspr auth login"}
	}
	return dc, nil
}
