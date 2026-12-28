package store

import (
	"context"
	"errors"
	"testing"
)

// L'historique suit l'identifiant en corbeille, invisible, et ne disparaît
// qu'à la suppression définitive.
func TestCredentialHistorySurvivesTheTrash(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	count := func(s *Store) (n int) {
		t.Helper()
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM credential_versions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	create := func(name string) string {
		t.Helper()
		c := must[Credential](t)(s.SaveCredential(ctx, Credential{ID: NewID(), Name: name, Username: "root", PasswordEnc: "v1:ancien"}))
		previous := &CredentialVersion{ID: NewID(), Username: c.Username, PasswordEnc: c.PasswordEnc, Changed: []string{"password"}, Author: "alice"}
		c.PasswordEnc = "v1:nouveau"
		must[Credential](t)(s.UpdateCredential(ctx, c, previous, ""))
		return c.ID
	}
	kept, gone, emptied := create("gardé"), create("jeté"), create("vidé")
	for _, id := range []string{kept, gone, emptied} {
		if err := s.DeleteCredential(ctx, id); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ListCredentialVersions(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("historique visible depuis la corbeille : %v", err)
		}
	}
	if n := count(s); n != 3 {
		t.Fatalf("historique perdu à la mise en corbeille : %d", n)
	}

	restore := func(s *Store, id string) {
		t.Helper()
		must[TrashRestored](t)(s.RestoreTrash(ctx, must[TrashItem](t)(s.Trashed(ctx, id)).ID))
		if v := must[[]CredentialVersion](t)(s.ListCredentialVersions(ctx, id)); len(v) != 1 || v[0].PasswordEnc != "v1:ancien" {
			t.Fatalf("historique après restauration : %+v", v)
		}
	}
	// Sauvegarde restaurée ailleurs, deux fois de suite : même contenu.
	snap := must[Snapshot](t)(s.Snapshot(ctx))
	copied := open(t)
	for range 2 {
		if err := copied.RestoreSnapshot(ctx, snap, nil); err != nil {
			t.Fatal(err)
		}
		if n := count(copied); n != 3 {
			t.Fatalf("historique dans la sauvegarde : %d", n)
		}
		restore(copied, gone)
	}

	restore(s, kept)
	must[string](t)(s.DeleteTrash(ctx, must[TrashItem](t)(s.Trashed(ctx, gone)).ID))
	if n := count(s); n != 2 {
		t.Fatalf("après une suppression définitive : %d", n)
	}
	must[int64](t)(s.EmptyTrash(ctx))
	if n := count(s); n != 1 {
		t.Fatalf("après avoir vidé la corbeille : %d", n)
	}
}
