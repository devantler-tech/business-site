package identity

import (
	"net/url"
	"slices"
)

const requestHistoryPageSize = 25

type requestHistoryPosition struct {
	triageCursor
	Newer bool
}

func parseRequestHistoryPosition(raw string) (requestHistoryPosition, bool) {
	query, err := url.ParseQuery(raw)
	if err != nil {
		return requestHistoryPosition{}, false
	}
	before, after := query["before"], query["after"]
	if len(before)+len(after) == 0 {
		return requestHistoryPosition{}, true
	}
	if len(before)+len(after) != 1 {
		return requestHistoryPosition{}, false
	}
	cursor, ok := parseTriageCursor(query.Get("before") + query.Get("after"))
	return requestHistoryPosition{triageCursor: cursor, Newer: len(after) == 1}, ok
}

func requestHistoryURL(path, lang string, newer bool, cursor projectRequest) string {
	query := url.Values{"lang": {lang}}
	if cursor.ID != "" {
		direction := "before"
		if newer {
			direction = "after"
		}
		query.Set(direction, encodeTriageCursor(cursor))
	}
	return path + "?" + query.Encode()
}

func (p requestHistoryPosition) page(path, lang string, rows []projectRequest) ([]projectRequest, string, string) {
	if len(rows) == 0 {
		return rows, "", ""
	}
	more := len(rows) > requestHistoryPageSize
	if more {
		rows = rows[:requestHistoryPageSize]
	}
	if p.Newer {
		slices.Reverse(rows)
	}
	var newer, older string
	if more && p.Newer || p.ID != "" && !p.Newer {
		newer = requestHistoryURL(path, lang, true, rows[0])
	}
	if more && !p.Newer || p.Newer {
		older = requestHistoryURL(path, lang, false, rows[len(rows)-1])
	}
	return rows, newer, older
}
