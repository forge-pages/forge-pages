package apitypes

type Page[T any] struct {
	Items    []T      `json:"items"`
	Page     int      `json:"page"`
	PageSize int      `json:"page_size"`
	Total    int      `json:"total"`
	Failures []string `json:"failures,omitempty"`
}
