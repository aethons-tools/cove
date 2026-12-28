package adminui

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// The projects JSON API: the project list and a project's pages with their
// writes — the same store and jam calls as projects.go and project_edit.go.

func contextPanelOf(p contextPanel) ContextPanel {
	out := ContextPanel{Scope: p.Scope, Core: p.Core, CoreBytes: p.CoreBytes, Budget: p.Budget, Over: p.Over, Empty: p.Empty,
		ShowResources: p.ShowResources, Leaves: []ContextLeaf{}, Resources: []ContextResource{}, YAML: p.YAML,
		Limits:    ContextLimits{CoreBudget: p.Budget, MaxReadWhen: sessionctx.MaxReadWhen, MaxLeaves: sessionctx.MaxLeaves, MaxLeafBytes: sessionctx.MaxLeafBytes},
		LeafBytes: p.LeafBytes, DeliveredBytes: p.DeliveredBytes}
	if p.ShowResources {
		out.Limits.MaxResources = sessionctx.MaxResources
	}
	for _, l := range p.Leaves {
		out.Leaves = append(out.Leaves, ContextLeaf{Name: l.Name, ReadWhen: l.ReadWhen, Body: l.Body, Bytes: len(l.Body)})
	}
	for _, r := range p.Resources {
		out.Resources = append(out.Resources, ContextResource{Name: r.Name, Kind: string(r.Kind), Ref: r.Ref, Note: r.Note})
	}
	return out
}

func chainRowOf(c chainView) ChainRow {
	out := ChainRow{Category: c.Category, Tiers: []TierRow{}, Spec: c.Spec}
	for _, t := range c.Tiers {
		tr := TierRow{Targets: []TargetRow{}, Timeout: t.Timeout}
		for _, x := range t.Targets {
			tr.Targets = append(tr.Targets, TargetRow{Text: x.Text, Unknown: x.Unknown})
		}
		out.Tiers = append(out.Tiers, tr)
	}
	return out
}

func toCellsOf(cs []toCell) []ToCell {
	out := []ToCell{}
	for _, c := range cs {
		out = append(out, ToCell{Target: c.Target, External: c.External})
	}
	return out
}

func squawkRowsOf(t squawkTable) []SquawkRow {
	out := []SquawkRow{}
	for _, r := range t.Rows {
		out = append(out, SquawkRow{At: r.At, From: r.From, FromID: r.FromID, FromShortID: r.FromShort, AgentID: r.AgentID, Channel: r.Channel, ChannelID: r.ChannelID, ChannelShortID: r.ChannelShort,
			Project: r.Project, Body: string(r.Body), Plain: r.Plain, To: toCellsOf(r.To)})
	}
	return out
}

func projectDetailOf(ctx context.Context, store jam.Store, img jam.ImageResolver, msgs SquawkReader, wk workAPI, name string, withLog bool) (ProjectDetail, bool) {
	section := sectionOverview
	if withLog {
		section = sectionIntercom
	}
	d, ok := buildProjectDetail(ctx, store, img, msgs, name, section)
	if !ok {
		return ProjectDetail{}, false
	}
	out := ProjectDetail{Name: name, InUseBy: d.InUseBy, Renamable: name != "default",
		ChatService: d.ChatService, ChatServices: append([]string{}, d.ChatServices...), Members: []MemberRow{}, Rooms: []RoomRow{},
		Roles: len(d.Roles), Agents: d.Agents, LiveAgents: d.LiveCoves, Escalation: []ChainRow{}, DefaultChain: chainRowOf(d.DefaultChain),
		Context: contextPanelOf(d.Context), LogConfigured: d.LogConfigured, Squawks: squawkRowsOf(d.Squawks),
		AcceptSessionsFrom: []string{}, OtherProjects: []string{}, Writers: []string{}, Approvers: []string{},
		RoleNames: []string{}}
	if p, ok := store.GetProject(name); ok {
		out.Notes = operatorNotesOf(p.OperatorNotes)
		booksOf(store, p, &out)
		wk.workOf(p, &out)
		out.AcceptSessionsFrom = acceptSessionsFromNames(store, p.AcceptSessionsFrom)
		for _, o := range slices.Sorted(slices.Values(store.ListProjects())) {
			if q, ok := store.GetProject(o); ok && q.ID != p.ID {
				out.OtherProjects = append(out.OtherProjects, o)
			}
		}
	}
	for _, r := range store.ListRoles(name) {
		out.RoleNames = append(out.RoleNames, r.Name)
	}
	slices.Sort(out.RoleNames)
	for _, m := range d.Members {
		row := MemberRow{UserID: string(m.UserID), Name: m.Name, Handle: m.Handle, Delivery: []DeliveryRow{}, DeliverySpec: m.DeliverySpec}
		for _, p := range m.Delivery {
			row.Delivery = append(row.Delivery, DeliveryRow{Service: p.Service, Address: p.Address})
		}
		out.Members = append(out.Members, row)
	}
	for _, r := range d.Rooms {
		out.Rooms = append(out.Rooms, RoomRow{Name: r.Name, Connection: r.Connection, Kind: r.Kind, Ref: r.Ref, PostOnly: r.PostOnly})
	}
	for _, c := range d.Escalation {
		out.Escalation = append(out.Escalation, chainRowOf(c))
	}
	return out, true
}

func projectCreated(name string) Created {
	return Created{ID: name, Path: "config/projects/" + url.PathEscape(name)}
}

func apiProjects(api *http.ServeMux, src frameSource, msgs SquawkReader, wk workAPI, log *slog.Logger) {
	store := src.store
	api.HandleFunc("GET "+apiPrefix+"projects", func(w http.ResponseWriter, r *http.Request) {
		out := ProjectsResponse{Projects: []ProjectRow{}}
		for _, name := range slices.Sorted(slices.Values(store.ListProjects())) {
			p, ok := store.GetProject(name)
			if !ok {
				continue
			}
			out.Projects = append(out.Projects, ProjectRow{Name: name, Members: len(store.ListMembers(p.ID)), Roles: len(store.ListRoles(name)),
				Rooms: len(jam.ListRooms(store, p))})
		}
		slices.SortFunc(out.Projects, func(a, b ProjectRow) int { return cmp.Compare(a.Name, b.Name) })
		writeJSON(w, http.StatusOK, out)
	})
	api.HandleFunc("POST "+apiPrefix+"projects", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		if !decodeJSON(w, r, &body) {
			return
		}
		name := strings.TrimSpace(body.Name)
		if err := store.CreateProject(name); err != nil {
			apiFail(w, err, http.StatusBadRequest)
			return
		}
		log.Info("ui project created", "operator", jam.OperatorID(r), "project", name)
		writeJSON(w, http.StatusCreated, projectCreated(name))
	})
	api.HandleFunc("GET "+apiPrefix+"projects/{project}", func(w http.ResponseWriter, r *http.Request) {
		d, ok := projectDetailOf(r.Context(), store, src.img, msgs, wk, r.PathValue("project"), r.URL.Query().Get("section") == string(sectionIntercom))
		if !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such project")
			return
		}
		writeJSON(w, http.StatusOK, d)
	})
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/rename", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name string }
		if !decodeJSON(w, r, &body) {
			return
		}
		old, name := r.PathValue("project"), strings.TrimSpace(body.Name)
		if err := store.RenameProject(old, name); err != nil {
			apiFail(w, err, http.StatusBadRequest)
			return
		}
		log.Info("ui project renamed", "operator", jam.OperatorID(r), "project", old, "name", name)
		writeJSON(w, http.StatusOK, projectCreated(name))
	})
	api.HandleFunc("DELETE "+apiPrefix+"projects/{project}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("project")
		if err := store.RemoveProject(name); err != nil {
			apiFail(w, err, http.StatusBadRequest)
			return
		}
		log.Info("ui project removed", "operator", jam.OperatorID(r), "project", name)
		w.WriteHeader(http.StatusNoContent)
	})

	// edit runs one section write on {project} (a POST's JSON body decoded
	// into fields) and answers with the project, as registerProjectEdits does.
	type fields struct {
		ContextSave                                                     // the context write's
		Service, User, Delivery, Name, Connection, Ref, Category, Tiers string
		Add                                                             bool
		Projects                                                        []string // accept-sessions-from's
		ProjectBooksSave                                                         // books's
		ProjectWorkSave                                                          // work's
	}
	edit := func(what string, apply func(r *http.Request, project string, f fields) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var f fields
			if (r.Method == http.MethodPost || r.Method == http.MethodPut) && !decodeJSON(w, r, &f) {
				return
			}
			project := r.PathValue("project")
			if _, ok := store.GetProject(project); !ok {
				writeAPIError(w, http.StatusNotFound, "not_found", "project "+`"`+project+`"`+" not found")
				return
			}
			if err := apply(r, project, f); err != nil {
				apiFail(w, err, http.StatusBadRequest)
				return
			}
			log.Info("ui project "+what, "operator", jam.OperatorID(r), "project", project)
			d, ok := projectDetailOf(r.Context(), store, src.img, msgs, wk, project, r.URL.Query().Get("section") == string(sectionIntercom))
			if !ok {
				writeAPIError(w, http.StatusNotFound, "not_found", "project no longer exists")
				return
			}
			writeJSON(w, http.StatusOK, d)
		}
	}
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/context", edit("context set", func(_ *http.Request, project string, f fields) error {
		b, err := contextBody(f.ContextSave)
		if err != nil {
			return err
		}
		return jam.SetProjectContextChecked(store, project, b)
	}))
	api.HandleFunc("DELETE "+apiPrefix+"projects/{project}/context", edit("context cleared", func(_ *http.Request, project string, _ fields) error {
		return jam.SetProjectContextChecked(store, project, jam.ContextBody{})
	}))
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/chat-service", edit("chat service set", func(_ *http.Request, project string, f fields) error {
		return store.SetChatService(project, strings.TrimSpace(f.Service))
	}))
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/members", edit("member put", func(_ *http.Request, project string, f fields) error {
		return putMember(store, project, f.User, f.Delivery, f.Add)
	}))
	api.HandleFunc("DELETE "+apiPrefix+"projects/{project}/members/{user}", edit("member removed", func(r *http.Request, project string, _ fields) error {
		return removeMember(store, project, r.PathValue("user"))
	}))
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/rooms", edit("room put", func(_ *http.Request, project string, f fields) error {
		return putRoom(store, project, f.Name, f.Connection, f.Ref)
	}))
	api.HandleFunc("DELETE "+apiPrefix+"projects/{project}/rooms/{name}", edit("room removed", func(r *http.Request, project string, _ fields) error {
		return registryErr(jam.RemoveRoom(store, project, r.PathValue("name")))
	}))
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/escalation", edit("escalation set", func(_ *http.Request, project string, f fields) error {
		return setEscalation(store, project, f.Category, f.Tiers)
	}))
	api.HandleFunc("DELETE "+apiPrefix+"projects/{project}/escalation", edit("escalation cleared", func(r *http.Request, project string, _ fields) error {
		return store.SetEscalationPolicy(project, r.URL.Query().Get("category"), nil)
	}))
	api.HandleFunc("PUT "+apiPrefix+"projects/{project}/accept-sessions-from", edit("accept-sessions-from set", func(_ *http.Request, project string, f fields) error {
		return setAcceptSessionsFrom(store, project, f.Projects)
	}))
	api.HandleFunc("PUT "+apiPrefix+"projects/{project}/books", edit("books set", func(_ *http.Request, project string, f fields) error {
		return setProjectBooks(store, project, f.ProjectBooksSave)
	}))
	api.HandleFunc("PUT "+apiPrefix+"projects/{project}/work", edit("work set", func(_ *http.Request, project string, f fields) error {
		return wk.set(store, project, f.ProjectWorkSave)
	}))
	api.HandleFunc("POST "+apiPrefix+"projects/{project}/work/cutover", edit("work cut over", func(_ *http.Request, project string, f fields) error {
		return wk.cutover(store, project, f.ProjectWorkSave)
	}))
}

// setAcceptSessionsFrom replaces project's accept-sessions-from with from:
// each entry a project of this Jam (its name or id), or "*". Only the
// entries the save adds must be live projects, so an entry for a removed
// project doesn't block other edits; the store refuses the project itself.
func setAcceptSessionsFrom(store jam.Store, project string, from []string) error {
	self, _ := store.GetProject(project)
	for _, e := range from {
		if e = strings.TrimSpace(e); e == "*" {
			continue
		}
		if slices.Contains(self.AcceptSessionsFrom, e) {
			continue // kept, even a removed project's id
		}
		if p, ok := store.GetProject(e); e == "" || !ok || p.Status == jam.StatusRemoved {
			return fmt.Errorf("%q is not a project of this Jam", e)
		}
	}
	return store.SetAcceptSessionsFrom(project, from)
}

// acceptSessionsFromNames is a project's stored accept-sessions-from as
// shown: each live project by name; "*", and a removed project's id, as is.
func acceptSessionsFromNames(store jam.Store, from []string) []string {
	out := []string{}
	for _, e := range from {
		if p, ok := store.GetProject(e); ok && e != "*" && p.Status != jam.StatusRemoved {
			e = p.Name
		}
		out = append(out, e)
	}
	return out
}
