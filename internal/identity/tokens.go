package identity

// Token prefixes say what a token is for. They let a malformed or misdirected
// token (an access token presented as a refresh token, say) be rejected before
// any database lookup, and make leaked tokens easy to spot in logs.
const (
	TokenPrefixAccess  = "at_"
	TokenPrefixRefresh = "rt_"
	TokenPrefixEmail   = "et_"
	TokenPrefixInvite  = "iv_"
)
