package excel

const batchSize = 1000

// Result counts processed data rows, excluding headers and skipped blank rows.
type Result struct {
	Total     int `json:"total"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
}

// Progress receives a snapshot of an operation in progress.
type Progress func(Result)

func (r Result) report(progress Progress) {
	if progress != nil {
		progress(r)
	}
}
