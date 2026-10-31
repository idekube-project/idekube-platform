package db

import (
	"context"
	"errors"
	"fmt"
)

type ActorType string

const (
	ActorUser     ActorType = "USER"
	ActorService  ActorType = "SERVICE"
	ActorSystem   ActorType = "SYSTEM"
	ActorOperator ActorType = "OPERATOR"
)

// Actor identifies who performed an action for audit purposes: a userId, serviceIdentityId, "system", or "<os user>@<host>".
type Actor struct {
	Type ActorType
	ID   string
}

func (a Actor) validate() error {
	switch a.Type {
	case ActorUser, ActorService, ActorSystem, ActorOperator:
	default:
		return fmt.Errorf("db: unknown actor type %q", a.Type)
	}
	if a.ID == "" {
		return fmt.Errorf("db: %s actor without ID", a.Type)
	}
	return nil
}

// TenantScope restricts a tenant-table query to teams. Predicates reference only the caller's column, never another table.
// db.Repository accepts only scopes built by TeamScope, SubtreeScope, and GlobalScope.
type TenantScope interface {
	Predicate(teamColumn string) Fragment
}

// ScopeAuditHook records each GlobalScope use in the caller's transaction; an error fails the query.
type ScopeAuditHook interface {
	OnGlobalScope(ctx context.Context, tx Tx, reason string, actor Actor) error
}

type teamScope struct {
	teamID string
}

type subtreeScope struct {
	teamIDs []string
}

type globalScope struct {
	reason string
	actor  Actor
}

func TeamScope(teamID string) TenantScope {
	return teamScope{teamID: teamID}
}

// SubtreeScope takes the team IDs that tenancy resolved for a subtree in the caller's transaction.
func SubtreeScope(teamIDs []string) TenantScope {
	return subtreeScope{teamIDs: append([]string(nil), teamIDs...)}
}

// GlobalScope spans all teams; every query through db.Repository audits it via ScopeAuditHook and requires a reason.
// The audit is written in the query's transaction, so a GlobalScope query needs a read-write transaction even when it
// only reads; in a read-only one it fails before anything runs.
func GlobalScope(reason string, actor Actor) TenantScope {
	return globalScope{reason: reason, actor: actor}
}

func (s teamScope) Predicate(teamColumn string) Fragment {
	return Fragment{SQL: teamColumn + " = $1", Args: []any{s.teamID}}
}

func (s subtreeScope) Predicate(teamColumn string) Fragment {
	return Fragment{SQL: teamColumn + " = ANY($1)", Args: []any{append([]string(nil), s.teamIDs...)}}
}

func (s globalScope) Predicate(string) Fragment {
	if s.validate() != nil {
		return Fragment{SQL: "FALSE"}
	}
	return Fragment{SQL: "TRUE"}
}

func (s teamScope) validate() error {
	if s.teamID == "" {
		return errors.New("db: TeamScope with empty team ID")
	}
	return nil
}

func (s subtreeScope) validate() error {
	if len(s.teamIDs) == 0 {
		return errors.New("db: SubtreeScope without team IDs")
	}
	for _, id := range s.teamIDs {
		if id == "" {
			return errors.New("db: SubtreeScope with empty team ID")
		}
	}
	return nil
}

func (s globalScope) validate() error {
	if s.reason == "" {
		return errors.New("db: GlobalScope without reason")
	}
	if err := s.actor.validate(); err != nil {
		return fmt.Errorf("db: GlobalScope: %w", err)
	}
	return nil
}
