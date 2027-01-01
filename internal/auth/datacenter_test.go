package auth

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestZohoDataCenters(t *testing.T) {
	seen := map[string]bool{}
	for _, dc := range ZohoDataCenters {
		accounts, err := url.Parse(dc.Accounts)
		check(t, err)
		api, err := url.Parse(dc.API)
		check(t, err)
		if accounts.Scheme != "https" || api.Scheme != "https" || dc.Name == "" || seen[dc.Code] {
			t.Errorf("invalid or repeated entry: %+v", dc)
		}
		seen[dc.Code] = true
		// A wrong domain would send the tokens of one region to another.
		domain := strings.TrimPrefix(accounts.Host, "accounts.")
		if api.Host != "sprintsapi."+domain || !slices.Contains(zohoAccountsHosts, accounts.Host) {
			t.Errorf("%s: the servers are %s and %s", dc.Code, accounts.Host, api.Host)
		}
		if !ZohoDataCenters.HasAPI(dc.API) {
			t.Errorf("%s: its API is not trusted", dc.Code)
		}
	}
	for code, want := range map[string]string{"": "sa", "eu": "eu", " US\n": "us"} {
		if dc, err := ZohoDataCenters.Find(code); err != nil || dc.Code != want {
			t.Errorf("Find(%q) = %q, %v", code, dc.Code, err)
		}
	}
	if _, err := ZohoDataCenters.Find("cn"); err == nil || !strings.Contains(err.Error(), "us, eu") {
		t.Errorf("error = %v", err)
	}
	for _, origin := range []string{"", "https://sprintsapi.zoho.com.example.com", "http://sprintsapi.zoho.com", "https://accounts.zoho.com"} {
		if ZohoDataCenters.HasAPI(origin) {
			t.Errorf("%q is trusted", origin)
		}
	}
}
