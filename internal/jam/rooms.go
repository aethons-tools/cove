package jam

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/aethons-tools/cove/internal/ident"
)

// Rooms as roster channels (intercom slice 2a): a project's roster channels
// are its live rooms. A project doc's stored Roster.Channels is empty once
// roster_schema 5 has run.

// planRoom plans roster channel rc of project p as a room (an upsert by
// name, against the store and the rooms the plan already holds). A room
// binds nothing: the surface an older Jam bound rc to is dropped, noted in
// the report. Reads (and extends) the plan's channels, so one plan may hold
// several rooms. Caller holds mu.
func (m *memState) planRoom(plan *humanPlan, p Project, rc RosterChannel) {
	if rc.Ref != "" {
		plan.report.Notes = append(plan.report.Notes, fmt.Sprintf(
			"project %s: room %q dropped its %s binding %s: a room binds nothing", p.Name, rc.Name, cmp.Or(rc.Service, "linear"), rc.Ref))
	}
	if slices.ContainsFunc(plan.channels, func(c Channel) bool {
		return c.ProjectID == p.ID && c.Kind == SourceRoom && c.Key == rc.Name
	}) {
		return
	}
	if _, ok := m.liveChannelByKey(p.ID, SourceRoom, rc.Name); ok {
		return
	}
	plan.channels = append(plan.channels, Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: rc.Name, Label: rc.Name, Status: StatusLive})
}

// planRooms is registry migration step 5: every project doc's roster
// channels become rooms, and the doc drops them. It reads the docs earlier
// steps planned. Caller holds mu.
func (m *memState) planRooms(plan *humanPlan) {
	for _, name := range slices.Sorted(mapsKeys(m.projects)) {
		i := slices.IndexFunc(plan.projects, func(p Project) bool { return p.Name == name })
		p := m.projects[name]
		if i >= 0 {
			p = plan.projects[i]
		}
		if len(p.Roster.Channels) == 0 || p.ID == "" {
			continue
		}
		for _, rc := range p.Roster.Channels {
			m.planRoom(plan, p, rc)
		}
		p = copyProject(p)
		p.Roster.Channels = nil
		if i >= 0 {
			plan.projects[i] = p
		} else {
			plan.projects = append(plan.projects, p)
		}
	}
}
