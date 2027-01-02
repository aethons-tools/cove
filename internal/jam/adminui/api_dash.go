package adminui

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/numfmt"
)

// The JSON API of the admin's own pages: the dashboard and the Jam context
// card's writes, Health, the channel log and search — the twins of
// dashboard.html, context_edit.go, health.go, intercom.go and search.go.

// dashAPI is what the dashboard reads beside the store: the Studio Managers
// (nil: no Managers panel), the supervisor (the studio table) and
// Alertmanager's URL (Health's silences).
type dashAPI struct {
	managers func() []jam.ManagerStatus
	sup      *jam.Supervisor
	amURL    string
}

func attnRowsOf(items []attnItem) []AttnRow {
	out := []AttnRow{}
	for _, it := range items {
		out = append(out, AttnRow{Kind: string(it.Kind), Why: it.Why, Path: appPath(it.Href)})
	}
	return out
}

func managerRowsOf(ms []jam.ManagerStatus, now time.Time) []ManagerRow {
	out := []ManagerRow{}
	for _, m := range ms {
		row := ManagerRow{Name: m.Name, Connected: m.Connected, Version: m.Version, Docker: m.Docker, Studios: m.Studios, Capacity: m.Capacity, Strays: []string{}, Activities: []string{}}
		for _, a := range m.Activities {
			row.Activities = append(row.Activities, activityLine(a, now))
		}
		if !m.LastSeen.IsZero() {
			row.LastSeen = m.LastSeen.Format("15:04:05")
		}
		for _, s := range m.Strays {
			row.Strays = append(row.Strays, s.ActorID)
		}
		row.Host = managerHostOf(m.Host)
		out = append(out, row)
	}
	return out
}

// activityLine is a manager activity for the dashboard: what, its step, and
// for how long: "preparing kit web@v2: building step 7/12 (2m)".
func activityLine(a jam.ManagerActivity, now time.Time) string {
	var s string
	switch a.Kind {
	case jam.ActivityPrepareKit:
		s = "preparing kit " + a.Kit.String()
	case jam.ActivityBuildKitDraft:
		s = "building kit draft " + a.Kit.ID
	case jam.ActivityCleanup:
		s = "cleaning disk"
	default:
		s = a.Kind
	}
	if p := a.Progress(); p != "" {
		s += ": " + p
	}
	if !a.Started.IsZero() {
		s += " (" + a.Age(now) + ")"
	}
	return s
}

func managerHostOf(h *jam.HostStats) *ManagerHost {
	if h == nil {
		return nil
	}
	out := &ManagerHost{}
	if !h.At.IsZero() {
		out.At = h.At.Format("15:04:05")
	}
	if h.MemTotal > 0 {
		out.Mem = numfmt.Bytes(h.MemUsed) + " / " + numfmt.Bytes(h.MemTotal)
		out.MemPct = int(min(h.MemUsed*100/h.MemTotal, 100))
	}
	if pct, ok := h.DiskPercent(); ok {
		out.Disk = numfmt.Bytes(h.DiskUsed) + " / " + numfmt.Bytes(h.DiskTotal)
		out.DiskPct = min(pct, 100)
	}
	r := h.Reclaimable
	out.Reclaimable = numfmt.Bytes(r.Images + r.BuildCache + r.Volumes)
	out.ReclaimableDetail = "images " + numfmt.Bytes(r.Images) + " · build cache " + numfmt.Bytes(r.BuildCache) + " · volumes " + numfmt.Bytes(r.Volumes)
	if c := h.LastCleanup; c != nil {
		out.LastCleanup = cleanupLine(*c)
	}
	return out
}

// cleanupLine is a cleanup record for the dashboard: when, what it freed and
// why; a failure alone when it freed nothing, else appended.
func cleanupLine(c jam.CleanupRecord) string {
	s := c.At.Format("Jan 2 15:04") + ": "
	if c.Err != "" && c.Freed == 0 {
		return s + "failed: " + c.Err
	}
	s += "freed " + numfmt.Bytes(c.Freed)
	if c.Reason != "" {
		s += " (" + c.Reason + ")"
	}
	if c.Err != "" {
		s += "; failed: " + c.Err
	}
	return s
}

func searchResultOf(d searchData) SearchResult {
	out := SearchResult{Q: d.Q, TooShort: d.TooShort, Total: d.Total, Groups: []SearchGroup{}, Jump: appPath(d.exactJump())}
	for _, g := range d.Groups {
		sg := SearchGroup{Key: g.Key, Name: g.Name, Count: g.Count, Hits: []SearchHit{}}
		if g.MoreURL != "" {
			sg.More = appPath(g.MoreURL)
		}
		for _, h := range g.Hits {
			sg.Hits = append(sg.Hits, SearchHit{Title: h.Title, Sub: h.Sub, Path: appPath(h.URL), Exact: h.Exact})
		}
		out.Groups = append(out.Groups, sg)
	}
	return out
}

func apiDash(api *http.ServeMux, src frameSource, msgs SquawkReader, da dashAPI, log *slog.Logger) {
	store := src.store
	jamContext := func() ContextPanel { return contextPanelOf(jamPanel(store)) }
	api.HandleFunc("GET "+apiPrefix+"dashboard", func(w http.ResponseWriter, r *http.Request) {
		items := src.items()
		s := dashboardStats(store)
		d := Dashboard{
			Stats: DashStats{Studios: s.Studios, Running: s.Running, Waiting: s.Waiting, SettingUp: s.SettingUp, Idled: s.Idled, Attention: s.Attention,
				Projects: s.Projects, Agents: s.Agents, Users: s.Users, Specs: s.Specs},
			Attention: attnRowsOf(inScope(items, "", "")), JamNotes: operatorNotesOf(store.GetJamNotes()),
			HasManagers: da.managers != nil, Managers: []ManagerRow{}, Coves: coveRows(newShortIDs(r.Context(), store), jam.CoveSummaries(store, da.sup), items),
		}
		if da.managers != nil {
			d.Managers = managerRowsOf(da.managers(), time.Now())
		}
		writeJSON(w, http.StatusOK, d)
	})
	api.HandleFunc("GET "+apiPrefix+"health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, healthOf(r.Context(), src.conds, da.amURL))
	})
	api.HandleFunc("POST "+apiPrefix+"health/silence", func(w http.ResponseWriter, r *http.Request) {
		var f SilenceRequest
		if !decodeJSON(w, r, &f) {
			return
		}
		switch {
		case !silenceHours[f.Hours]:
			writeAPIError(w, http.StatusBadRequest, "bad_request", "a silence lasts 4 or 24 hours")
			return
		case !src.conds.IsOpen(f.Key):
			writeAPIError(w, http.StatusNotFound, "not_found", "no open condition "+f.Key)
			return
		case da.amURL == "":
			writeAPIError(w, http.StatusConflict, "conflict", amOffNote)
			return
		}
		// createdBy names the operator as the app's principal menu does.
		p, _ := appui.PrincipalFrom(r)
		by := p.DisplayName()
		if by == "" {
			by = "jam"
		}
		if err := (alertmanager{da.amURL}).silence(r.Context(), f.Key, by, time.Duration(f.Hours)*time.Hour); err != nil {
			log.Warn("ui silence failed", "operator", by, "key", f.Key, "err", err)
			writeAPIError(w, http.StatusBadGateway, "bad_gateway", "Alertmanager didn't take the silence; Jam's log has why")
			return
		}
		log.Info("ui condition silenced", "operator", by, "key", f.Key, "hours", f.Hours)
		writeJSON(w, http.StatusOK, healthOf(r.Context(), src.conds, da.amURL))
	})
	api.HandleFunc("GET "+apiPrefix+"intercom", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		data := squawksData{Configured: msgs != nil}
		data.Legacy = q.Get("log") == "legacy"
		out := ChannelLog{Configured: msgs != nil, Legacy: data.Legacy, Rows: []SquawkRow{}}
		if msgs != nil {
			f := parseSquawkQuery(q, &data)
			if err := resolveParticipant(r.Context(), store, &f); err != nil {
				writeAPIError(w, http.StatusInternalServerError, "internal", "looking up participant "+f.Participant+": "+err.Error())
				return
			}
			t := filterSquawks(r.Context(), store, msgs, f, 0)
			out.Rows = squawkRowsOf(t)
			// A bad date still counts as filtering, as on the old page.
			out.Filtered, out.BadDate = t.Filtered || data.Since != "" || data.Until != "", data.BadDate
		}
		writeJSON(w, http.StatusOK, out)
	})
	api.HandleFunc("GET "+apiPrefix+"search", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, searchResultOf(search(r.Context(), store, msgs, r.URL.Query().Get("q"))))
	})
	// The Jam context card reads here, not from the dashboard: jam/context is
	// a config path, served from the tab's branch, where its writes go.
	api.HandleFunc("GET "+apiPrefix+"jam/context", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, jamContext())
	})
	api.HandleFunc("POST "+apiPrefix+"jam/context", func(w http.ResponseWriter, r *http.Request) {
		var f ContextSave
		if !decodeJSON(w, r, &f) {
			return
		}
		b, err := contextBody(f)
		if err != nil {
			apiFail(w, err, http.StatusBadRequest)
			return
		}
		if err := setJamContext(store, log, r, "set", b); err != nil {
			apiFail(w, err, http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, jamContext())
	})
	api.HandleFunc("DELETE "+apiPrefix+"jam/context", func(w http.ResponseWriter, r *http.Request) {
		if err := setJamContext(store, log, r, "cleared", jam.ContextBody{}); err != nil {
			apiFail(w, err, http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, jamContext())
	})
}
