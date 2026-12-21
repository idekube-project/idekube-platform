package template

import (
	"github.com/google/uuid"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
)

// RevisionStatus is the explicit lifecycle state of a template revision.
type RevisionStatus string

const (
	RevDraft     RevisionStatus = "draft"
	RevPending   RevisionStatus = "pending"
	RevApproved  RevisionStatus = "approved"
	RevRejected  RevisionStatus = "rejected"
	RevWithdrawn RevisionStatus = "withdrawn"
)

// CanTransition reports whether a revision may move from -> to.
func (from RevisionStatus) CanTransition(to RevisionStatus) bool {
	switch from {
	case RevDraft:
		return to == RevPending
	case RevPending:
		return to == RevApproved || to == RevRejected || to == RevWithdrawn
	default:
		return false
	}
}

// IsOpen reports whether a revision is the single open work-in-progress revision.
func (s RevisionStatus) IsOpen() bool {
	return s == RevDraft || s == RevPending
}

// ValidateVisibility enforces that global (teamless) templates are always public.
func ValidateVisibility(teamID *uuid.UUID, visibility string) error {
	if teamID == nil && visibility != "public" {
		return apierr.Invalid("visibility: global templates must be public")
	}
	return nil
}
