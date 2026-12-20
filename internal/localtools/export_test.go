package localtools

import "time"

// SetSearchLimits replaces the search budgets for one test and returns a
// function that restores them. Tests using it must not run in parallel.
func SetSearchLimits(entries int, bytes int64, deadline time.Duration) (restore func()) {
	e, b, d := maxSearchEntries, maxSearchBytes, searchDeadline
	maxSearchEntries, maxSearchBytes, searchDeadline = entries, bytes, deadline
	return func() { maxSearchEntries, maxSearchBytes, searchDeadline = e, b, d }
}
