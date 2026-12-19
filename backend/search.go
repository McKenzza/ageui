package main

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Live matches come from the browser's cluster snapshots. Only completed jobs
// require a server lookup, under the same owner and reader limits as history.
func (a *application) serveSearch(w http.ResponseWriter, r *http.Request, token, owner string) {
	params := r.URL.Query()
	q := strings.TrimSpace(params.Get("q"))
	cursor := params.Get("cursor")
	limit := 5
	var err error
	if params.Has("limit") {
		limit, err = strconv.Atoi(params.Get("limit"))
	}
	invalid := func() { writeError(w, 400, "invalid_search", "Проверьте параметры поиска.") }
	if err != nil || limit < 1 || limit > 20 || len(q) > 256 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) || len(cursor) > maxHistoryCursorLength ||
		(params.Has("scope") && params.Get("scope") != "history") || (params.Has("range") && params.Get("range") != "all") {
		invalid()
		return
	}
	// The search endpoint accepts the same owner-scoped field filters as history,
	// but numeric text is an exact ID and plain text spans all three fields.
	filters, err := parseHistoryFilters(params)
	if err != nil {
		invalid()
		return
	}
	days := 30
	if params.Has("days") {
		days, err = strconv.Atoi(params.Get("days"))
		if err != nil || days < 1 || days > 36500 || params.Has("range") {
			invalid()
			return
		}
	}
	if params.Has("ended_from") || params.Has("ended_before") ||
		(q == "" && filters.result == "" && filters.queue == "" && filters.node == "" && !params.Has("days")) {
		invalid()
		return
	}
	filters.global = true
	filters.query = ""
	if q != "" && strings.Trim(q, "0123456789") == "" {
		filters.exactID, err = strconv.ParseInt(q, 10, 64)
		if err != nil || filters.exactID <= 0 {
			invalid()
			return
		}
	} else {
		filters.search = strings.ToLower(q)
	}
	if params.Get("range") != "all" && (filters.exactID == 0 || params.Has("days")) {
		filters.from = time.Now().UTC().AddDate(0, 0, -days).Unix()
	}
	var page historyPage
	if a.historyArchive.useIndex(cursor) {
		if a.historyArchive == nil || (cursor != "" && !strings.Contains(cursor, ":next:")) {
			err = errHistoryCursor
		} else {
			page, err = a.historyArchive.page(r.Context(), owner, cursor, limit, filters, 0, true)
		}
	} else {
		// Do not extend the accounting window for each keystroke.
		page, err = a.accounting.page(r.Context(), a.accountingFile, owner, cursor, limit, a.accountingBytes, filters, false, 0, 0)
	}
	page.TotalPages = 0
	page.PreviousCursor = ""
	a.writeHistoryPage(w, r, token, page, err)
}
