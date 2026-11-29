package workspace

import (
	"encoding/json"
	"errors"

	"github.com/idekube-project/idekube-platform/backend/core/apierr"
	"github.com/idekube-project/idekube-platform/backend/modules/user"
)

const (
	maxWorkspaceSSHKeys    = 50
	maxWorkspaceSSHKeySize = 16384
)

func normalizeSSHKeys(raw []string) ([]string, json.RawMessage, error) {
	if len(raw) > maxWorkspaceSSHKeys {
		return nil, nil, apierr.Invalid("ssh_keys: at most %d keys are allowed", maxWorkspaceSSHKeys)
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for i, line := range raw {
		if len(line) > maxWorkspaceSSHKeySize {
			return nil, nil, apierr.Invalid("ssh_keys[%d]: key exceeds %d bytes", i, maxWorkspaceSSHKeySize)
		}
		key, fp, _, err := user.ParseSSHKey(line)
		if err != nil {
			msg := err.Error()
			if apiErr, ok := errors.AsType[*apierr.Error](err); ok {
				msg = apiErr.Message
			}
			return nil, nil, apierr.Invalid("ssh_keys[%d]: %s", i, msg)
		}
		if seen[fp] {
			continue
		}
		seen[fp] = true
		out = append(out, key)
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, nil, err
	}
	return out, encoded, nil
}

func decodeSSHKeys(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return []string{}
	}
	var keys []string
	if err := json.Unmarshal(raw, &keys); err != nil || keys == nil {
		return []string{}
	}
	return keys
}
