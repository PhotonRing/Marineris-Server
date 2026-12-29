package api

import (
	"net/http"
	"strconv"
)

// askedPage is the page of a list that the address asks for, from 1.
func askedPage(r *http.Request) (int, error) {
	v := r.URL.Query().Get("page")
	if v == "" {
		return 1, nil
	}
	page, err := strconv.Atoi(v)
	if err != nil || page < 1 {
		return 0, fieldError("page", "must be a number from 1")
	}
	return page, nil
}

// pageOf is the page to show, and how many there are: a page that is no more is
// the last one.
func pageOf(asked, total, perPage int) (page, pages int) {
	pages = max(1, (total+perPage-1)/perPage)
	return min(asked, pages), pages
}
