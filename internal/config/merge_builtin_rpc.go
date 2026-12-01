package config

import (
	"encoding/json"
	"fmt"
	"path/filepath"
)

// MergeBuiltinRPCs merges builtin RPC endpoints from embedded defaults into the
// on-disk chain config. New builtins are appended to rpcs but NOT to activeRpcIds
// (appear as unchecked until the user enables them). Custom (non-builtin) entries
// with the same id are left untouched. Returns ids that were newly added.
func MergeBuiltinRPCs(chainPath string) (added []string, changed bool, err error) {
	var defaults ChainConfig
	if err := json.Unmarshal(defaultChainJSON, &defaults); err != nil {
		return nil, false, fmt.Errorf("parse embedded chain defaults: %w", err)
	}
	disk, err := LoadChain(chainPath)
	if err != nil {
		return nil, false, err
	}

	byID := make(map[string]int, len(disk.RPCs))
	for i, ep := range disk.RPCs {
		byID[ep.ID] = i
	}

	for _, def := range defaults.RPCs {
		if def.ID == "" || !def.Builtin {
			continue
		}
		if i, ok := byID[def.ID]; ok {
			cur := disk.RPCs[i]
			if !cur.Builtin {
				continue // user custom with same id
			}
			if cur.URL != def.URL || cur.Name != def.Name || !cur.Builtin {
				disk.RPCs[i].URL = def.URL
				disk.RPCs[i].Name = def.Name
				disk.RPCs[i].Builtin = true
				changed = true
			}
			continue
		}
		disk.RPCs = append(disk.RPCs, RPCEndpoint{
			ID:      def.ID,
			Name:    def.Name,
			URL:     def.URL,
			Builtin: true,
		})
		byID[def.ID] = len(disk.RPCs) - 1
		added = append(added, def.ID)
		changed = true
	}

	if !changed {
		return nil, false, nil
	}
	if err := SaveChain(chainPath, disk); err != nil {
		return added, true, err
	}
	return added, true, nil
}

// mergeBuiltinRPCsUnderRoot runs MergeBuiltinRPCs on root/config/chain.json.
func mergeBuiltinRPCsUnderRoot(root string) (added []string, err error) {
	if root == "" {
		root = "."
	}
	path := filepath.Join(root, "config", "chain.json")
	added, _, err = MergeBuiltinRPCs(path)
	return added, err
}
