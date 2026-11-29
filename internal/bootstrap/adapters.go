// This file holds the adapters: they translate one feature's (or platform's) API into the port another
// feature declares in its ports.go. One small type per port; no logic beyond
// mapping. When a feature needs something from outside, it declares the
// interface it wants and the adapter lives here, so features never import each
// other and platform stays free of feature knowledge.
//
// There are none at the moment: identity queues its emails through the mail
// queue it is given as a storage dependency (identity/postgres), and the notes
// feature needs nothing from outside.

package bootstrap
