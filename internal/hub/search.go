package hub

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Global search across drafts/tasks, messages, file names and audit records
// (PRD 5.7). Results are summaries only; no secret file content is returned.

const searchSummaryRunes = 160

func containsFold(haystack, needleLower string) bool {
	return strings.Contains(strings.ToLower(haystack), needleLower)
}

func (h *Hub) handleWebSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.writeError(w, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "method not allowed")
		return
	}
	if _, ok := h.authenticateWebSession(r); !ok {
		h.writeError(w, http.StatusUnauthorized, ErrUnauthenticated, "unauthenticated")
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		h.writeError(w, http.StatusBadRequest, ErrBadRequest, "q is required")
		return
	}
	limit := h.cfg.SearchLimit
	if limit <= 0 {
		limit = 20
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 50 {
		limit = 50
	}
	q := strings.ToLower(query)

	h.mu.Lock()
	drafts := make([]SearchResult, 0)
	for _, d := range h.taskDrafts {
		if d == nil {
			continue
		}
		if containsFold(d.ID, q) || containsFold(d.Body, q) {
			drafts = append(drafts, SearchResult{
				Type:      "draft",
				ID:        d.ID,
				Title:     "Draf " + d.ID,
				Summary:   summarizeBody(d.Body, searchSummaryRunes),
				ThreadID:  d.ThreadID,
				CreatedAt: d.CreatedAt,
			})
		}
	}

	messages := make([]SearchResult, 0)
	for _, m := range h.messages {
		if containsFold(m.ID, q) || containsFold(m.Body, q) {
			messages = append(messages, SearchResult{
				Type:      "message",
				ID:        m.ID,
				Title:     "Pesan " + m.Kind + " dari " + m.SenderID,
				Summary:   summarizeBody(m.Body, searchSummaryRunes),
				ThreadID:  m.ThreadID,
				CreatedAt: m.CreatedAt,
			})
		}
	}

	audits := make([]SearchResult, 0)
	for _, ev := range h.audits {
		if containsFold(ev.Action, q) || containsFold(ev.Target, q) || containsFold(ev.Detail, q) || containsFold(ev.ActorID, q) {
			audits = append(audits, SearchResult{
				Type:      "audit",
				ID:        ev.AuditID,
				Title:     ev.Action,
				Summary:   summarizeBody(ev.Target+" · "+ev.Detail, searchSummaryRunes),
				CreatedAt: ev.CreatedAt,
			})
		}
	}
	h.mu.Unlock()

	// File matches come from the read-only index (names only, never contents).
	files := make([]SearchResult, 0)
	if entries, _, err := h.indexFiles(); err == nil {
		for _, f := range entries {
			if containsFold(f.Path, q) {
				files = append(files, SearchResult{
					Type:      "file",
					ID:        f.Path,
					Title:     f.Name,
					Summary:   f.Path,
					CreatedAt: f.ModifiedAt,
				})
			}
		}
	}

	sortByCreatedDesc := func(items []SearchResult) {
		sort.Slice(items, func(i, j int) bool {
			if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
				return items[i].CreatedAt.After(items[j].CreatedAt)
			}
			return items[i].ID < items[j].ID
		})
	}
	sortByCreatedDesc(drafts)
	sortByCreatedDesc(messages)
	sortByCreatedDesc(files)
	sortByCreatedDesc(audits)

	total := len(drafts) + len(messages) + len(files) + len(audits)
	results := make([]SearchResult, 0, limit)
	// Deterministic type priority so a narrow limit still surfaces the most
	// relevant work items before audit noise.
	for _, group := range [][]SearchResult{drafts, messages, files, audits} {
		for _, res := range group {
			if len(results) >= limit {
				break
			}
			results = append(results, res)
		}
		if len(results) >= limit {
			break
		}
	}

	h.writeJSON(w, http.StatusOK, map[string]interface{}{
		"ok": true,
		"data": SearchData{
			Query:   query,
			Results: results,
			Counts: map[string]int{
				"draft":   len(drafts),
				"message": len(messages),
				"file":    len(files),
				"audit":   len(audits),
			},
			Limit:     limit,
			Truncated: total > len(results),
		},
	})
}
