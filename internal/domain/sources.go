package domain

import (
	"context"

	"github.com/google/uuid"
)

// A page an automation wrote data into, from a database, an API or another
// app, is read only by those who may see that data (docs/adr/0038): whoever
// owns a connection decides who sees what comes through it, whoever shares
// the page.

// Source is a connection whose data a page holds.
type Source struct {
	// Connection is the connection, or uuid.Nil once it was removed.
	Connection uuid.UUID
	// Name is the connection's, for saying why someone does not see a page;
	// empty once it was removed.
	Name string
	// Owner is whose the connection is, or was when removed; nil for the
	// instance's.
	Owner *uuid.UUID
	// OwnerEmail names them, when there is one.
	OwnerEmail string
	// Grants are who it is shared with, to see its data or to use it. A
	// removed connection has none: its owner alone still sees its data.
	Grants []Grant
}

// Sees reports whether the actor may see the data a page holds from it: the
// connection is theirs, or the instance's and they are a person, or it is
// shared with them or a group of theirs. codna_hidden_documents (migration
// 00039) is the same rule in SQL.
func (s Source) Sees(a Actor) bool {
	if a.IsManagement() {
		return false
	}
	// An agent answering someone sees only what they may see as well.
	if a.Asker != nil && !s.Sees(Actor{ID: a.Asker.ID, Kind: KindPerson, GroupIDs: a.Asker.GroupIDs}) {
		return false
	}
	if s.Owner == nil {
		return !a.IsAgent()
	}
	if *s.Owner == a.ID {
		return true
	}
	for _, k := range a.AclKeys() {
		for _, g := range s.Grants {
			if NewAclKey(g.PrincipalType, g.PrincipalID) == k {
				return true
			}
		}
	}
	return false
}

// Unseen is the first of the page's sources whose data the actor may not
// see, if any.
func (d DocumentFacts) Unseen(a Actor) (Source, bool) {
	for _, s := range d.Sources {
		if !s.Sees(a) {
			return s, true
		}
	}
	return Source{}, false
}

// hidesData reports a page that holds data the actor may not see.
func (d DocumentFacts) hidesData(a Actor) bool {
	_, hidden := d.Unseen(a)
	return hidden
}

// Marks are where the data an automation's run writes may have come from:
// the connections it read or was started by, the automation, whose state may
// carry data from earlier runs, and the pages it was given.
type Marks struct {
	Connections []uuid.UUID
	Automation  *uuid.UUID
	Pages       []uuid.UUID
}

// Empty reports marks that mark nothing.
func (m Marks) Empty() bool {
	return len(m.Connections) == 0 && m.Automation == nil && len(m.Pages) == 0
}

type marksKey struct{}

// WithMarks says the content written with ctx may hold data from these
// sources, so each page written is marked with them.
func WithMarks(ctx context.Context, m Marks) context.Context {
	return context.WithValue(ctx, marksKey{}, m)
}

// MarksFrom are the marks WithMarks gave, if any.
func MarksFrom(ctx context.Context) (Marks, bool) {
	m, ok := ctx.Value(marksKey{}).(Marks)
	return m, ok && !m.Empty()
}
