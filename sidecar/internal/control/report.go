package control

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/report"
)

// reportNotifyKey stores the end-of-day summary setting; reportNotifiedKey the last local
// date it was sent, so a restart does not send it twice.
const (
	reportNotifyKey   = "report_notify"
	reportNotifiedKey = "report_notified"
)

// reportNotifyWindow is how late the end-of-day summary may still be sent (the computer may
// have been asleep at the chosen time).
const reportNotifyWindow = 2 * time.Hour

var hhmm = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ReportNotify is the end-of-day summary setting (off by default).
type ReportNotify struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time"` // HH:MM, local time
}

func (a *API) reportNotify(ctx context.Context) ReportNotify {
	c := ReportNotify{Time: "21:00"}
	if v, ok, err := a.d.Store.GetSetting(ctx, reportNotifyKey); err == nil && ok {
		var s ReportNotify
		if json.Unmarshal([]byte(v), &s) == nil && hhmm.MatchString(s.Time) {
			c = s
		}
	}
	return c
}

// getReport is GET /api/report?range=today|yesterday|7d|custom&from=YYYY-MM-DD&to=YYYY-MM-DD:
// counts from the audit log only.
func (a *API) getReport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rg, err := report.RangeFor(q.Get("range"), q.Get("from"), q.Get("to"), a.now().In(time.Local))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rep, err := a.buildReport(r.Context(), rg)
	if err != nil {
		a.internal(w, err, "build report")
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (a *API) buildReport(ctx context.Context, rg report.Range) (report.Report, error) {
	rows, err := a.d.Store.ReportRows(ctx, rg.From, rg.To)
	if err != nil {
		return report.Report{}, err
	}
	return report.Build(rows, rg), nil
}

func (a *API) getReportNotify(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.reportNotify(r.Context()))
}

func (a *API) putReportNotify(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in ReportNotify
	if !decode(w, r, &in) {
		return
	}
	if !hhmm.MatchString(in.Time) {
		writeErr(w, http.StatusBadRequest, "time must be HH:MM")
		return
	}
	old := a.reportNotify(ctx)
	b, _ := json.Marshal(in)
	if err := a.d.Store.SetSetting(ctx, reportNotifyKey, string(b)); err != nil {
		a.internal(w, err, "save report setting")
		return
	}
	if old != in {
		// Changing the time today may make it due again; that is what the owner asked for.
		_ = a.d.Store.SetSetting(ctx, reportNotifiedKey, "")
		a.audit(ctx, "settings.report", "report_notify", "ok", strings.Join(configChanges(old, in), "; "))
	}
	a.bus.pub(sseMsg{"report_notify", in})
	writeJSON(w, http.StatusOK, in)
}

// dailySummary is the SSE `daily_report` payload the shell turns into a notification: counts
// only.
type dailySummary struct {
	Agents int `json:"agents"`
	Read   int `json:"read"`
	Sent   int `json:"sent"`
	Alerts int `json:"alerts"`
	Denied int `json:"denied"`
}

// TickReport sends the end-of-day summary once a day at the owner's time (the app calls it
// every minute). Off by default.
func (a *API) TickReport(ctx context.Context) {
	c := a.reportNotify(ctx)
	if !c.Enabled {
		return
	}
	now := a.now().In(time.Local)
	t, _ := time.Parse("15:04", c.Time)
	due := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if now.Before(due) || now.After(due.Add(reportNotifyWindow)) {
		return
	}
	today := now.Format("2006-01-02")
	if v, _, _ := a.d.Store.GetSetting(ctx, reportNotifiedKey); v == today {
		return
	}
	rg, _ := report.RangeFor("today", "", "", now)
	rep, err := a.buildReport(ctx, rg)
	if err != nil {
		a.d.Log.Error().Err(err).Msg("control: daily report failed")
		return
	}
	if err := a.d.Store.SetSetting(ctx, reportNotifiedKey, today); err != nil {
		a.d.Log.Error().Err(err).Msg("control: daily report state not saved")
		return
	}
	t0 := rep.Totals
	a.bus.pub(sseMsg{"daily_report", dailySummary{t0.Agents, t0.Read, t0.Sent, t0.Alerts, t0.Denied}})
}
