package auth

// Status describes the stored sign-in.
type Status struct {
	Location   string
	DataCenter DataCenter
	Scopes     []string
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
	return Status{Location: store.String(), DataCenter: dc, Scopes: tokens.Scopes}, nil
}
