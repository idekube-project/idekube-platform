package api

import (
	"context"
	"errors"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
)

// BatchResult tells which ids of a batch an action applied to, and why it
// did not to the others, each with its error's code and message.
type BatchResult struct {
	Succeeded []string                    `json:"succeeded"`
	Failed    map[string]apierr.ErrorBody `json:"failed"`
}

// Batch applies action to each id in a savepoint of its own: an error meant
// for the client fails that id alone, any other the whole request.
func Batch[ID comparable](ctx context.Context, tx *db.Tx, ids []ID, key func(ID) string,
	action func(tx *db.Tx, id ID) error,
) (BatchResult, error) {
	result := BatchResult{Succeeded: []string{}, Failed: map[string]apierr.ErrorBody{}}
	seen := map[ID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		err := tx.Nested(ctx, func(tx *db.Tx) error { return action(tx, id) })
		if apiErr, ok := errors.AsType[*apierr.Error](err); ok {
			result.Failed[key(id)] = apiErr.ErrorBody
			continue
		}
		if err != nil {
			return result, err
		}
		result.Succeeded = append(result.Succeeded, key(id))
	}
	return result, nil
}
