package excel

import "io"

type options struct {
	sheet    string
	failures io.Writer
	progress Progress
}

// Option configures a single workbook operation.
type Option func(*options)

// WithSheetName selects a sheet on import or names the sheet on export.
func WithSheetName(name string) Option {
	return func(o *options) { o.sheet = name }
}

// WithFailures writes a correction workbook if an import rejects any rows.
func WithFailures(dst io.Writer) Option {
	return func(o *options) { o.failures = dst }
}

// WithProgress reports cumulative counts after each batch.
func WithProgress(report Progress) Option {
	return func(o *options) { o.progress = report }
}

func configure(opts []Option) options {
	var o options
	for _, apply := range opts {
		apply(&o)
	}
	return o
}
