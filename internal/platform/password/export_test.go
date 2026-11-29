package password

// Hold takes one hashing permit and returns its release, so tests can fill the
// queue deterministically instead of racing a slow hash with a sleep.
func (h *Hasher) Hold() (release func()) {
	h.sem <- struct{}{}
	return func() { <-h.sem }
}
