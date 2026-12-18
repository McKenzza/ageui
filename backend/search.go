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
	if err != nil || limit < 1 || limit > 20 || q == "" || len(q) > 256 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) || len(cursor) > maxHistoryCursorLength ||
		(params.Has("scope") && params.Get("scope") != "history") || (params.Has("range") && params.Get("range") != "all") {
		invalid()
		return
	}
	var filters historyFilters
	if strings.Trim(q, "0123456789") == "" {
		filters.exactID, err = strconv.ParseInt(q, 10, 64)
		if err != nil || filters.exactID == 0 {
			invalid()
			return
		}
	} else {
		filters.search = strings.ToLower(q)
		if params.Get("range") != "all" {
			filters.from = time.Now().Add(-30 * 24 * time.Hour).Unix()
		}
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
