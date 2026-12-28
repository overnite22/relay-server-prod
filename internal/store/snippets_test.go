package store

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSnippetsMigrationAndRules(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "relay.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Base antérieure : commandes enregistrées sans les colonnes des extraits.
	for _, col := range addedColumns["saved_commands"] {
		if _, err := st.db.Exec("ALTER TABLE saved_commands DROP COLUMN " + col); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.db.Exec(`INSERT INTO saved_commands VALUES ('c1', 'Disque', 'df -h', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	c, err := st.GetSavedCommand(ctx, "c1")
	if err != nil || c.Command != "df -h" || !c.Sudo || c.Enter || c.Category != "" {
		t.Fatalf("migration : %+v %v", c, err)
	}
	for _, ok := range []string{"", "ctrl+shift+k", "Alt+Shift+K", "alt+f5", "shift+f1", "ctrl+shift+f12"} {
		c.Shortcut = ok
		if c, err = st.SaveCommand(ctx, c); err != nil || c.Shortcut != strings.ToLower(ok) {
			t.Fatalf("raccourci %q : %+v %v", ok, c, err)
		}
	}
	for _, bad := range []string{"k", "f5", "ctrl+k", "ctrl+alt+shift+k", "ctrl+f13", "maj+k"} {
		x := c
		x.Shortcut = bad
		if _, err := st.SaveCommand(ctx, x); !errors.As(err, new(ErrInvalid)) {
			t.Fatalf("raccourci %q accepté : %v", bad, err)
		}
	}
	c.Command = strings.Repeat("x", maxSnippetText+1)
	if _, err := st.SaveCommand(ctx, c); !errors.As(err, new(ErrInvalid)) {
		t.Fatalf("texte trop long accepté : %v", err)
	}
}

// Une sauvegarde faite avant les extraits reste restaurable.
func TestRestoreSnapshotBeforeSnippets(t *testing.T) {
	ctx := context.Background()
	st := open(t)
	if _, err := st.SaveCommand(ctx, SavedCommand{Name: "Disque", Command: "df -h", Category: "Système"}); err != nil {
		t.Fatal(err)
	}
	snap, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RestoreSnapshot(ctx, snap, nil); err != nil {
		t.Fatalf("restauration actuelle : %v", err)
	}
	if list, _ := st.ListSavedCommands(ctx); len(list) != 1 || list[0].Category != "Système" {
		t.Fatalf("restauration actuelle : %+v", list)
	}
	i := slices.IndexFunc(snap.Tables, func(x SnapshotTable) bool { return x.Name == "saved_commands" })
	old := &snap.Tables[i]
	for _, col := range addedColumns["saved_commands"] {
		k := slices.Index(old.Columns, col)
		old.Columns = slices.Delete(old.Columns, k, k+1)
		old.Rows[0] = slices.Delete(old.Rows[0], k, k+1)
	}
	if err := st.RestoreSnapshot(ctx, snap, nil); err != nil {
		t.Fatalf("ancienne sauvegarde : %v", err)
	}
	if list, _ := st.ListSavedCommands(ctx); len(list) != 1 || list[0].Command != "df -h" || list[0].Category != "" {
		t.Fatalf("ancienne sauvegarde : %+v", list)
	}
	old.Columns[1] = "inconnue"
	if err := st.RestoreSnapshot(ctx, snap, nil); err == nil {
		t.Fatal("colonne inconnue acceptée")
	}
}
