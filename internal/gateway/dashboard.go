package gateway

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"slices"
	"strings"
)

//go:embed dashboard.html
var dashboardHTML string

var dashboardTemplate = template.Must(template.New("dashboard").Parse(dashboardHTML))

func (g *gateway) dashboard(w http.ResponseWriter, r *http.Request) {
	page := struct {
		Assignment string
		Rows       []summaryRow
		Error      string
	}{Assignment: strings.TrimSpace(r.URL.Query().Get("assignment"))}

	status := http.StatusOK
	if page.Assignment != "" {
		var err error
		page.Rows, status, err = g.summaryRows(r.Context(), page.Assignment)
		if err != nil {
			page.Error = err.Error()
		}
		slices.SortStableFunc(page.Rows, func(a, b summaryRow) int {
			return b.SubmittedAt.Compare(a.SubmittedAt)
		})
	}
	var body bytes.Buffer
	if err := dashboardTemplate.Execute(&body, page); err != nil {
		http.Error(w, "Не удалось показать сводку", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	body.WriteTo(w)
}
