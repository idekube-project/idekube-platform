package api

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/core/db"
)

// DefaultBatchChunkSize bounds how many items run in one committed transaction
// during BatchChunked so large bulk actions do not hold row locks for tens of seconds.
const DefaultBatchChunkSize = 25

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

// BatchChunked deduplicates ids and commits them in chunks of at most chunkSize
// items, each chunk in its own transaction on pool with a nested savepoint per
// item. Items are added to Succeeded only once their chunk commits.
func BatchChunked[ID comparable](ctx context.Context, pool *pgxpool.Pool, chunkSize int, ids []ID,
	key func(ID) string, action func(tx *db.Tx, id ID) error,
) (BatchResult, error) {
	if chunkSize <= 0 {
		chunkSize = DefaultBatchChunkSize
	}
	unique := make([]ID, 0, len(ids))
	seen := make(map[ID]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	result := BatchResult{Succeeded: []string{}, Failed: map[string]apierr.ErrorBody{}}
	for chunk := range slices.Chunk(unique, chunkSize) {
		var chunkResult BatchResult
		err := db.In(ctx, pool, func(tx *db.Tx) error {
			var err error
			chunkResult, err = Batch(ctx, tx, chunk, key, action)
			return err
		})
		if err != nil {
			return result, err
		}
		result.Succeeded = append(result.Succeeded, chunkResult.Succeeded...)
		maps.Copy(result.Failed, chunkResult.Failed)
	}
	return result, nil
}
