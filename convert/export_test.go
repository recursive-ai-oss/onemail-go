package convert

// SetBeforeReplace runs f when an addition to a PST is about to take the
// original's place.
func SetBeforeReplace(f func()) { beforeReplace = f }
