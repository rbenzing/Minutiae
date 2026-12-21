package comms

// SetBounds sets the address, link and membership bounds until the returned function runs.
func SetBounds(addresses, links, memberships int) (restore func()) {
	a, l, m := maxAddresses, maxLinks, maxMemberships
	maxAddresses, maxLinks, maxMemberships = addresses, links, memberships
	return func() { maxAddresses, maxLinks, maxMemberships = a, l, m }
}
