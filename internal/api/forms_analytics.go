package api

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/doctype"
)

const formAnalyticsReceiptTTL = 30 * 24 * time.Hour

// FormAnalyticsEvent is deliberately a tiny public contract. The browser may
// report opens and starts only; successful submissions are recorded by Engine.
type formAnalyticsEvent struct {
	Event   string `json:"event"`
	EventID string `json:"event_id"`
}

type formAnalyticsDay struct {
	Day       string `json:"day"`
	Opened    int64  `json:"opened"`
	Started   int64  `json:"started"`
	Submitted int64  `json:"submitted"`
}

type formAnalyticsSummary struct {
	Route     string             `json:"route"`
	From      string             `json:"from"`
	To        string             `json:"to"`
	Opened    int64              `json:"opened"`
	Started   int64              `json:"started"`
	Submitted int64              `json:"submitted"`
	Days      []formAnalyticsDay `json:"days"`
}

// HandlePublicFormAnalytics accepts privacy-safe opened/started events for an
// enabled public form. It does not accept answer data or tenant identifiers.
func (h *Handler) HandlePublicFormAnalytics(c *gin.Context) {
	route := strings.TrimSpace(c.Query("route"))
	if route == "" || len(route) > 512 {
		writeError(c, http.StatusBadRequest, "validation.required_field", "A valid form route is required", map[string]any{"field": "route"})
		return
	}
	view := publicAnalyticsView(h.siteRegistry(c), route)
	if view == nil {
		writeError(c, http.StatusNotFound, "view.not_found", "Public form not found", nil)
		return
	}
	var event formAnalyticsEvent
	if err := c.ShouldBindJSON(&event); err != nil {
		writeError(c, http.StatusBadRequest, "validation.invalid_json", "Invalid analytics event", nil)
		return
	}
	event.EventID = strings.TrimSpace(event.EventID)
	if (event.Event != "opened" && event.Event != "started") || len(event.EventID) < 16 || len(event.EventID) > 128 {
		writeError(c, http.StatusBadRequest, "validation.invalid_event", "Only opened or started events with a valid event id are accepted", nil)
		return
	}
	if err := h.recordFormAnalytics(c, view, event.Event, event.EventID); err != nil {
		internalError(c, "recording form analytics", err)
		return
	}
	c.JSON(http.StatusAccepted, Response{Data: map[string]any{"accepted": true}})
}

// HandleSystemFormAnalytics returns only aggregate daily counts to tenant admins.
func (h *Handler) HandleSystemFormAnalytics(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	route := strings.TrimSpace(c.Query("route"))
	if route == "" || len(route) > 512 {
		writeError(c, http.StatusBadRequest, "validation.required_field", "A valid form route is required", map[string]any{"field": "route"})
		return
	}
	view := publicAnalyticsView(h.siteRegistry(c), route)
	if view == nil {
		writeError(c, http.StatusNotFound, "view.not_found", "Public form not found", nil)
		return
	}
	from, to, err := formAnalyticsRange(c.Query("from"), c.Query("to"))
	if err != nil {
		writeError(c, http.StatusBadRequest, "validation.invalid_date_range", err.Error(), nil)
		return
	}
	rows, err := h.siteTx(c).DB.QueryContext(c.Request.Context(), h.siteQuery(c,
		`SELECT event_day,event_type,event_count FROM _undakit_form_analytics_daily WHERE site=? AND route=? AND event_day>=? AND event_day<=? ORDER BY event_day`),
		siteName(c), view.Route, from, to)
	if err != nil {
		internalError(c, "reading form analytics", err)
		return
	}
	defer rows.Close()
	byDay := map[string]*formAnalyticsDay{}
	result := formAnalyticsSummary{Route: view.Route, From: from, To: to, Days: []formAnalyticsDay{}}
	for rows.Next() {
		var day, kind string
		var count int64
		if err := rows.Scan(&day, &kind, &count); err != nil {
			internalError(c, "scanning form analytics", err)
			return
		}
		item := byDay[day]
		if item == nil {
			item = &formAnalyticsDay{Day: day}
			byDay[day] = item
		}
		switch kind {
		case "opened":
			item.Opened += count
			result.Opened += count
		case "started":
			item.Started += count
			result.Started += count
		}
	}
	if err := rows.Err(); err != nil {
		internalError(c, "reading form analytics", err)
		return
	}
	// Submitted is derived from the committed shared response rows, so it
	// cannot drift when a post-commit telemetry write is interrupted.
	submittedRows, err := h.siteTx(c).DB.QueryContext(c.Request.Context(), h.siteQuery(c,
		`SELECT DATE(created_at),COUNT(*) FROM _undakit_form_response WHERE site=? AND route=? AND DATE(created_at)>=? AND DATE(created_at)<=? GROUP BY DATE(created_at) ORDER BY DATE(created_at)`),
		siteName(c), view.Route, from, to)
	if err != nil {
		internalError(c, "reading submitted form analytics", err)
		return
	}
	defer submittedRows.Close()
	for submittedRows.Next() {
		var day string
		var count int64
		if err := submittedRows.Scan(&day, &count); err != nil {
			internalError(c, "scanning submitted form analytics", err)
			return
		}
		item := byDay[day]
		if item == nil {
			item = &formAnalyticsDay{Day: day}
			byDay[day] = item
		}
		item.Submitted += count
		result.Submitted += count
	}
	if err := submittedRows.Err(); err != nil {
		internalError(c, "reading submitted form analytics", err)
		return
	}
	for _, item := range byDay {
		result.Days = append(result.Days, *item)
	}
	// Query order is deterministic; sort the materialized daily map.
	for i := 0; i < len(result.Days); i++ {
		for j := i + 1; j < len(result.Days); j++ {
			if result.Days[j].Day < result.Days[i].Day {
				result.Days[i], result.Days[j] = result.Days[j], result.Days[i]
			}
		}
	}
	c.JSON(http.StatusOK, Response{Data: result})
}

func publicAnalyticsView(reg *doctype.Registry, route string) *doctype.View {
	if !strings.HasPrefix(route, "/") || reg == nil || reg.Views == nil {
		return nil
	}
	view := reg.Views.GetByRoute(route)
	if view == nil || view.PublicAccess == nil || !view.PublicAccess.Enabled || !view.PublicAccess.AllowMutations || !hasPublicFormComponent(view.Components, view.PublicAccess) {
		return nil
	}
	dt := reg.Get(view.SourceDocType)
	if dt == nil || dt.PublicAccess == nil || !dt.PublicAccess.Enabled {
		return nil
	}
	return view
}

func hasPublicFormComponent(components []doctype.ViewComponent, access *doctype.ViewPublicAccess) bool {
	for _, component := range components {
		if component.Type == "public_form" && access.AllowsComponent(component.ID) {
			return true
		}
		if hasPublicFormComponent(component.Components, access) {
			return true
		}
	}
	return false
}

func formAnalyticsRange(from, to string) (string, string, error) {
	now := time.Now().UTC()
	if to == "" {
		to = now.Format(time.DateOnly)
	}
	if from == "" {
		from = now.AddDate(0, 0, -29).Format(time.DateOnly)
	}
	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	if startErr != nil || endErr != nil || end.Before(start) || end.Sub(start) > 366*24*time.Hour {
		return "", "", fmt.Errorf("from and to must be valid dates in an increasing range of at most 367 days")
	}
	return from, to, nil
}

func (h *Handler) recordFormAnalytics(c *gin.Context, view *doctype.View, event, eventID string) error {
	return h.writeFormAnalytics(c, view, event, eventID, true)
}

// recordSubmittedFormAnalytics is called only after the public mutation command
// commits successfully. The record name is the idempotency key for submissions.
func (h *Handler) recordSubmittedFormAnalytics(c *gin.Context, view *doctype.View, responseName string) {
	if responseName == "" {
		return
	}
	if err := h.writeFormAnalytics(c, view, "submitted", responseName, true); err != nil {
		// The response has already committed. Analytics must not turn it into a
		// failed submission, so preserve the response and rely on operational logs.
		c.Error(fmt.Errorf("recording submitted form analytics: %w", err))
	}
}

func (h *Handler) writeFormAnalytics(c *gin.Context, view *doctype.View, event, eventID string, dedupe bool) error {
	const maxAttempts = 3
	for attempt := 0; ; attempt++ {
		err := h.writeFormAnalyticsAttempt(c, view, event, eventID, dedupe)
		if err == nil || attempt+1 >= maxAttempts || !retryableFormAnalyticsError(err) {
			return err
		}
		delay := time.Duration(10*(1<<attempt)) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-c.Request.Context().Done():
			timer.Stop()
			return errors.Join(err, c.Request.Context().Err())
		case <-timer.C:
		}
	}
}

func retryableFormAnalyticsError(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && (mysqlErr.Number == 1205 || mysqlErr.Number == 1213)
}

func (h *Handler) writeFormAnalyticsAttempt(c *gin.Context, view *doctype.View, event, eventID string, dedupe bool) error {
	db := h.siteTx(c).DB
	dialect := h.siteDialect(c)
	tx, err := db.BeginTx(c.Request.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	site := siteName(c)
	if dedupe {
		if _, err := tx.ExecContext(c.Request.Context(), h.siteQuery(c, `DELETE FROM _undakit_form_analytics_receipt WHERE site=? AND expires_at < ?`), site, time.Now().UTC()); err != nil {
			return err
		}
		digest := formAnalyticsEventHash(event, eventID)
		insert := `INSERT INTO _undakit_form_analytics_receipt (site,route,event_hash,expires_at) VALUES (?,?,?,?)`
		result, err := tx.ExecContext(c.Request.Context(), dialect.InsertIgnoreSQL(h.siteQuery(c, insert)), site, view.Route, hex.EncodeToString(digest[:]), time.Now().UTC().Add(formAnalyticsReceiptTTL))
		if err != nil {
			return err
		}
		inserted, err := result.RowsAffected()
		if err != nil || inserted == 0 {
			return tx.Commit()
		}
	}
	versionHash := sha256.Sum256([]byte(viewETag(view)))
	query := `INSERT INTO _undakit_form_analytics_daily (site,route,form_version,event_type,event_day,event_count) VALUES (?,?,?,?,?,1)` + dialect.UpsertIncrement([]string{"site", "route", "form_version", "event_type", "event_day"}, []string{"event_count"})
	if _, err := tx.ExecContext(c.Request.Context(), h.siteQuery(c, query), site, view.Route, hex.EncodeToString(versionHash[:]), event, time.Now().UTC().Format(time.DateOnly)); err != nil {
		return err
	}
	return tx.Commit()
}

func formAnalyticsEventHash(event, eventID string) [32]byte {
	return sha256.Sum256([]byte(event + "|" + eventID))
}
