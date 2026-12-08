package access

import (
	"context"
	"testing"
)

func TestMemoryLoadWorkspace(t *testing.T) {
	ctx := context.Background()
	store := NewMemory()
	if err := store.Share(ctx, "a", "bob", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := store.Share(ctx, "b", "carol", "alice"); err != nil {
		t.Fatal(err)
	}

	state, err := LoadWorkspace(ctx, store, "a")
	if err != nil {
		t.Fatal(err)
	}
	if !state.IsShared("a", "bob") {
		t.Fatal("workspace a share missing")
	}
	if state.IsShared("b", "carol") || len(state.WorkspaceShares("b")) != 0 {
		t.Fatal("workspace b leaked into targeted load")
	}
}
