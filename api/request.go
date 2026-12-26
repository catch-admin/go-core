package api

import (
	"cmp"

	"go.laravel.com/pagination"
)

const DefaultPageSize = 20

type PageParams struct {
	Current int `json:"current,omitzero"`
	Size    int `json:"size,omitzero"`
}

// Page applies defaults after the endpoint validates its size limit.
func (p PageParams) Page() pagination.Page {
	return pagination.Page{
		Name:   "current",
		Number: max(p.Current, 1),
		Size:   cmp.Or(p.Size, DefaultPageSize),
	}
}
