package auth

import (
	"time"
)

// Status describes the stored sign-in.
type Status struct {
	Location   string
	DataCenter DataCenter
	Scopes     []string
	Expiry     time.Time // Of the access token. Zero if there is none.
	Fresh      bool      // Whether the next command uses the access token as it is.
}

// StoredStatus reads the stored sign-in without using the network.
func (c *Credentials) StoredStatus() (Status, error) {
	dir, err := c.cfg.StoreDir()
	if err != nil {
		return Status{}, err
	}
	store, tokens, err := openTokens(dir)
	if err != nil {
		return Status{}, signInIfMissing(err)
	}
	dc, err := c.cfg.storedDataCenter(tokens.DataCenter)
	if err != nil {
		return Status{}, err
	}
	status := Status{Location: store.String(), DataCenter: dc, Scopes: tokens.Scopes, Fresh: c.fresh(tokens)}
	if tokens.AccessToken != "" {
		status.Expiry = tokens.Expiry
	}
	return status, nil
}
