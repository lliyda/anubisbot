package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMergeBuiltinRPCs_AddsMissingWithoutActivating(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chain.json")

	old := ChainConfig{
		ChainID:      6714,
		ActiveRpcID:  "official",
		ActiveRpcIDs: []string{"official", "rpc1", "rpc2"},
		RPCs: []RPCEndpoint{
			{ID: "official", Name: "rpc.anubispace.org", URL: "https://rpc.anubispace.org", Builtin: true},
			{ID: "rpc1", Name: "rpc1", URL: "https://rpc1.anubispace.org", Builtin: true},
			{ID: "rpc2", Name: "rpc2", URL: "https://rpc2.anubispace.org", Builtin: true},
		},
	}
	b, err := json.MarshalIndent(old, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	added, changed, err := MergeBuiltinRPCs(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected changed")
	}
	wantAdd := map[string]bool{"rpc3": true, "rpc4": true}
	if len(added) != 2 {
		t.Fatalf("added=%v want rpc3,rpc4", added)
	}
	for _, id := range added {
		if !wantAdd[id] {
			t.Fatalf("unexpected added id %q", id)
		}
	}

	got, err := LoadChain(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ActiveRpcIDs) != 3 || got.ActiveRpcIDs[0] != "official" || got.ActiveRpcIDs[1] != "rpc1" || got.ActiveRpcIDs[2] != "rpc2" {
		t.Fatalf("activeRpcIds should stay unchanged, got %v", got.ActiveRpcIDs)
	}
	ids := map[string]RPCEndpoint{}
	for _, ep := range got.RPCs {
		ids[ep.ID] = ep
	}
	for _, id := range []string{"rpc3", "rpc4"} {
		ep, ok := ids[id]
		if !ok || !ep.Builtin || ep.URL == "" {
			t.Fatalf("missing builtin %s: %+v", id, ep)
		}
	}

	// idempotent
	added2, changed2, err := MergeBuiltinRPCs(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed2 || len(added2) != 0 {
		t.Fatalf("second merge should be no-op, added=%v changed=%v", added2, changed2)
	}
}

func TestMergeBuiltinRPCs_SkipsCustomSameID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chain.json")

	old := ChainConfig{
		ChainID:      6714,
		ActiveRpcID:  "rpc3",
		ActiveRpcIDs: []string{"rpc3"},
		RPCs: []RPCEndpoint{
			{ID: "rpc3", Name: "my-rpc3", URL: "https://example.invalid/rpc3", Builtin: false},
		},
	}
	b, _ := json.MarshalIndent(old, "", "  ")
	_ = os.WriteFile(path, append(b, '\n'), 0o644)

	_, changed, err := MergeBuiltinRPCs(path)
	if err != nil {
		t.Fatal(err)
	}
	// May still add rpc4 / others, but rpc3 custom must remain
	got, err := LoadChain(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, ep := range got.RPCs {
		if ep.ID == "rpc3" {
			if ep.Builtin || ep.URL != "https://example.invalid/rpc3" {
				t.Fatalf("custom rpc3 overwritten: %+v", ep)
			}
			return
		}
	}
	t.Fatal("rpc3 missing")
	_ = changed
}

func TestMergeBuiltinRPCs_UpdatesBuiltinURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chain.json")

	var defaults ChainConfig
	if err := json.Unmarshal(defaultChainJSON, &defaults); err != nil {
		t.Fatal(err)
	}
	var rpc1URL string
	for _, ep := range defaults.RPCs {
		if ep.ID == "rpc1" {
			rpc1URL = ep.URL
			break
		}
	}
	if rpc1URL == "" {
		t.Fatal("defaults missing rpc1")
	}

	old := ChainConfig{
		ChainID:      6714,
		ActiveRpcID:  "rpc1",
		ActiveRpcIDs: []string{"rpc1"},
		RPCs: []RPCEndpoint{
			{ID: "rpc1", Name: "old-name", URL: "https://old.example/rpc1", Builtin: true},
		},
	}
	b, _ := json.MarshalIndent(old, "", "  ")
	_ = os.WriteFile(path, append(b, '\n'), 0o644)

	_, changed, err := MergeBuiltinRPCs(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected url sync")
	}
	got, _ := LoadChain(path)
	for _, ep := range got.RPCs {
		if ep.ID == "rpc1" {
			if ep.URL != rpc1URL || ep.Name != "rpc1" {
				t.Fatalf("rpc1 not synced: %+v want url %s", ep, rpc1URL)
			}
			return
		}
	}
	t.Fatal("rpc1 missing")
}
