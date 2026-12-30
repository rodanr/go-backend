package domain

// Token prefixes distinguish token classes before any database lookup.
const (
	TokenPrefixAccess  = "at_"
	TokenPrefixRefresh = "rt_"
	TokenPrefixEmail   = "et_"
	TokenPrefixInvite  = "iv_"
)
