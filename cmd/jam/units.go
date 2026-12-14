package main

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/unitsync"
)

// unitLabelSet is each project's label prefixes, as its running
// requisitioner block sets them: a unit's dispatch and class come from its
// issue's labels (work-unit-stream.md#the-state). It is a copy the
// requisitionerSet keeps (set), not a read of the store: the units store
// calls it within an append, which may hold the store's lock. A project
// without a block has the defaults.
type unitLabelSet struct {
	m atomic.Pointer[map[ident.ID]jam.LabelPrefixes]
}

// set holds blocks' prefixes, by project id, in place of those before.
func (l *unitLabelSet) set(blocks map[string]jam.ProjectRequisitioner) {
	m := make(map[ident.ID]jam.LabelPrefixes, len(blocks))
	for project, r := range blocks {
		switch {
		case r.Linear != nil:
			m[ident.ID(project)] = jam.LabelPrefixes{Dispatch: r.Linear.DispatchLabelPrefix, Class: r.Linear.ClassLabelPrefix}
		case r.GitHub != nil:
			m[ident.ID(project)] = jam.LabelPrefixes{Dispatch: r.GitHub.DispatchLabelPrefix, Class: r.GitHub.ClassLabelPrefix}
		case r.GitLab != nil:
			m[ident.ID(project)] = jam.LabelPrefixes{Dispatch: r.GitLab.DispatchLabelPrefix, Class: r.GitLab.ClassLabelPrefix}
		}
	}
	l.m.Store(&m)
}

// labels is the set as the units store reads it.
func (l *unitLabelSet) labels() jam.UnitLabels {
	return func(project ident.ID) jam.LabelPrefixes {
		if m := l.m.Load(); m != nil {
			return (*m)[project]
		}
		return jam.LabelPrefixes{}
	}
}

// unitWorkLog posts an outbox's entries in a unit's work log, as a notice
// from the unit's last worker: a unit with no log, or none that ever had a
// worker, has no one to tell, and nothing is posted.
func unitWorkLog(st interface {
	GetChannel(id ident.ID) (jam.Channel, bool)
}, ic *jam.Intercom) unitsync.WorkLogPoster {
	return func(_ context.Context, u jam.UnitState, text string) error {
		if u.Log == "" || len(u.Workers) == 0 {
			return nil
		}
		ch, ok := st.GetChannel(u.Log)
		if !ok || ch.Status != jam.StatusLive {
			return nil
		}
		from := u.Workers[len(u.Workers)-1].Session
		id := fmt.Sprintf("notice:outbox:%s:%d", u.ID, time.Now().UnixNano())
		_, err := ic.PostTrusted(ch, intercom.Squawk{ID: id, From: from, Body: text, ContentType: intercom.ContentPlain})
		return err
	}
}
