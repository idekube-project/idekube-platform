package workspace

import (
	"context"
	"encoding/json"

	"github.com/idekube-project/idekube-platform/backend/core/db"
	"github.com/idekube-project/idekube-platform/backend/modules/workspace/store"
)

type workspaceTokens struct {
	Access  string
	Sidecar string
}

func (s *Workspaces) sealPair(access, sidecar string) []byte {
	raw, _ := json.Marshal(workspaceTokens{Access: access, Sidecar: sidecar})
	return s.d.Signer.Seal(raw)
}

func (s *Workspaces) protectTokens(w *store.Workspace) {
	if w.AccessToken != "" || w.SidecarToken != "" {
		w.SealedTokens = s.sealPair(w.AccessToken, w.SidecarToken)
		w.AccessToken, w.SidecarToken = "", ""
	}
}

func (s *Workspaces) tokens(w store.Workspace) (workspaceTokens, error) {
	if w.SealedTokens == nil {
		return workspaceTokens{Access: w.AccessToken, Sidecar: w.SidecarToken}, nil
	}
	raw, err := s.d.Signer.Open(w.SealedTokens)
	if err != nil {
		return workspaceTokens{}, err
	}
	var tokens workspaceTokens
	err = json.Unmarshal(raw, &tokens)
	return tokens, err
}

func (s *Workspaces) resealTokens(ctx context.Context, tx *db.Tx) (int, error) {
	q := store.New(tx)
	var after string
	count := 0
	for {
		rows, err := q.ListWorkspaceTokens(ctx, after)
		if err != nil || len(rows) == 0 {
			return count, err
		}
		for _, row := range rows {
			after = row.ID
			var sealed []byte
			if row.SealedTokens == nil {
				sealed = s.sealPair(row.AccessToken, row.SidecarToken)
			} else {
				var changed bool
				sealed, changed, err = s.d.Signer.Reseal(row.SealedTokens)
				if err != nil {
					return count, err
				}
				if !changed {
					continue
				}
			}
			n, err := q.ResealWorkspaceTokens(ctx, store.ResealWorkspaceTokensParams{
				ID: row.ID, AccessToken: row.AccessToken, SidecarToken: row.SidecarToken,
				Previous: row.SealedTokens, SealedTokens: sealed,
			})
			if err != nil {
				return count, err
			}
			count += int(n)
		}
	}
}
