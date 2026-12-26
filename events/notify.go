// Package events defines events shared by CatchAdmin plugins.
package events

// Notify carries a ready-to-display message. Only include public data and
// leave To and Data unchanged after dispatch, as listeners may run later.
type Notify struct {
	Type    string // e.g. "excel.export.completed"
	To      []int64
	Title   string
	Content string
	Key     string // optional, unique per recipient for one occurrence
	Data    map[string]any
}
