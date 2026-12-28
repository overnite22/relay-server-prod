package store

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
)

// Sauvegarde d'un serveur antérieur aux étiquettes, extraits, corbeille et
// historiques : ni ces colonnes ni ces tables.
func TestRestoreSnapshotBeforeOrganize(t *testing.T) {
	ctx := context.Background()
	open := func() *Store {
		st, err := Open(filepath.Join(t.TempDir(), "relay.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return st
	}
	src, dst := open(), open()
	folder, err := src.SaveFolder(ctx, Folder{Name: "Lab"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1", FolderID: &folder.ID}); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snap.Tables = slices.DeleteFunc(snap.Tables, func(x SnapshotTable) bool { return snapshotOptional[x.Name] })
	for i := range snap.Tables {
		table := &snap.Tables[i]
		for _, name := range addedColumns[table.Name] {
			at := slices.Index(table.Columns, name)
			if at < 0 {
				t.Fatalf("%s.%s absente", table.Name, name)
			}
			table.Columns = slices.Delete(table.Columns, at, at+1)
			for j := range table.Rows {
				table.Rows[j] = slices.Delete(table.Rows[j], at, at+1)
			}
		}
		if table.Name == "folders" && slices.Contains(table.Columns, "settings") {
			t.Fatal("folders.settings doit être une colonne ajoutée")
		}
	}
	if err := dst.RestoreSnapshot(ctx, snap, nil); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range got.Tables {
		if (x.Name == "folders" || x.Name == "entries") && len(x.Rows) != 1 {
			t.Fatalf("%s : %d ligne(s)", x.Name, len(x.Rows))
		}
	}
}
