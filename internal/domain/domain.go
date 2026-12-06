// Package domain holds CoDNA's core vocabulary and its permission policy.
//
// Nothing here touches a database, an index, or the network. That is
// deliberate: the permission rules are the part of CoDNA most expensive to get
// wrong, and keeping them as pure functions means they can be tested against an
// exhaustive truth table rather than inferred from integration tests.
package domain

import (
	"fmt"

	"github.com/google/uuid"
)

// Space is where a document lives. See docs/adr/0004-three-spaces.md.
type Space string

const (
	// SpaceRaw holds verbatim ingested material. Evidence, never edited.
	SpaceRaw Space = "raw"
	// SpaceWiki holds curated knowledge. The space that answers questions.
	SpaceWiki Space = "wiki"
	// SpaceOutput holds task artifacts. Disposable by design.
	SpaceOutput Space = "output"
)

var AllSpaces = []Space{SpaceRaw, SpaceWiki, SpaceOutput}

func (s Space) Valid() bool {
	switch s {
	case SpaceRaw, SpaceWiki, SpaceOutput:
		return true
	}
	return false
}

// Immutable reports whether documents in this space may be edited in place.
//
// Raw is immutable, for everyone: if ingested material can be
// edited, nothing derived from it can be trusted to reflect what was actually
// received. Corrections supersede rather than overwrite.
func (s Space) Immutable() bool { return s == SpaceRaw }

func (s Space) String() string { return string(s) }

// Permission is what a grant confers.
type Permission string

const (
	PermissionRead  Permission = "read"
	PermissionWrite Permission = "write"
)

func (p Permission) Valid() bool { return p == PermissionRead || p == PermissionWrite }

// PrincipalType distinguishes a user grant from a group grant.
type PrincipalType string

const (
	PrincipalUser  PrincipalType = "user"
	PrincipalGroup PrincipalType = "group"
)

func (p PrincipalType) Valid() bool { return p == PrincipalUser || p == PrincipalGroup }

// DocumentStatus is orthogonal to permissions: it affects default search
// filtering and listing, not who may do what.
type DocumentStatus string

const (
	StatusDraft    DocumentStatus = "draft"
	StatusActive   DocumentStatus = "active"
	StatusArchived DocumentStatus = "archived"
)

func (s DocumentStatus) Valid() bool {
	switch s {
	case StatusDraft, StatusActive, StatusArchived:
		return true
	}
	return false
}

// LinkState is the four-state machine described in docs/linking.md.
type LinkState string

const (
	// LinkResolved: target exists and the href matches its current address.
	LinkResolved LinkState = "resolved"
	// LinkStaleText: target exists but moved; the written href is out of date.
	LinkStaleText LinkState = "stale_text"
	// LinkPending: the href names an address no document occupies yet.
	LinkPending LinkState = "pending"
	// LinkBroken: the target is tombstoned.
	LinkBroken LinkState = "broken"
)

func (s LinkState) Valid() bool {
	switch s {
	case LinkResolved, LinkStaleText, LinkPending, LinkBroken:
		return true
	}
	return false
}

// NeedsDecision reports whether this state should be put in front of the
// linking document's author as something to resolve.
func (s LinkState) NeedsDecision() bool {
	return s == LinkStaleText || s == LinkBroken
}

// AclKey is the string form of a principal, used both in Postgres reasoning and
// as the value stored in the Typesense acl_read array: "user:<uuid>" or
// "group:<uuid>".
type AclKey string

func NewAclKey(t PrincipalType, id uuid.UUID) AclKey {
	return AclKey(fmt.Sprintf("%s:%s", t, id))
}

func (k AclKey) String() string { return string(k) }

// NewID returns a UUIDv7: time-sortable, so index inserts stay local and
// "most recent" queries are an index scan rather than a sort.
func NewID() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		// NewV7 fails only if the system entropy source fails, in which case
		// nothing else in the process is trustworthy either.
		panic(fmt.Sprintf("codna: cannot generate UUIDv7: %v", err))
	}
	return id
}
