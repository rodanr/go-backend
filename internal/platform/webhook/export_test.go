package webhook

// HoldAllReceivers fills every receiving slot and returns the release, so a test
// can show the full-queue answer without racing real deliveries.
func (r *Registry) HoldAllReceivers() (release func()) {
	for range cap(r.receiving) {
		r.receiving <- struct{}{}
	}
	return func() {
		for range cap(r.receiving) {
			<-r.receiving
		}
	}
}
