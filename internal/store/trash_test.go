package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func onlyTrash(t *testing.T, s *Store) TrashItem {
	t.Helper()
	items := must[[]TrashItem](t)(s.ListTrash(context.Background()))
	if len(items) != 1 {
		t.Fatalf("corbeille : %+v", items)
	}
	return items[0]
}

func TestTrashEntryKeepsEverythingAndDisappears(t *testing.T) {
	ctx := WithActor(context.Background(), "alice@example.com")
	s := open(t)
	parent := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "Prod"}))
	folder := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "Linux", ParentID: &parent.ID}))
	e := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.10", FolderID: &folder.ID, Notes: "note", Favorite: true, Settings: []byte(`{"tags":["prod"],"fontSize":14}`)}))
	att := must[Attachment](t)(s.AddAttachment(ctx, e.ID, "procedure.txt", []byte("contenu")))
	other := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-02", Kind: KindSSH, Host: "203.0.113.11"}))
	ws := must[Workspace](t)(s.SaveWorkspace(ctx, "alice@example.com", Workspace{Name: "matin", EntryIDs: []string{e.ID, other.ID}}))
	if err := s.DeleteEntry(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	// Nulle part ailleurs.
	if _, err := s.GetEntry(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("entrée encore lisible : %v", err)
	}
	if list := must[[]Entry](t)(s.ListEntries(ctx)); len(list) != 1 || list[0].ID != other.ID {
		t.Fatalf("liste : %+v", list)
	}
	if ids := must[[]Workspace](t)(s.ListWorkspaces(ctx, "alice@example.com"))[0].EntryIDs; !reflect.DeepEqual(ids, []string{other.ID}) {
		t.Fatalf("espace de travail : %v", ids)
	}
	if _, _, err := s.ReadAttachment(ctx, e.ID, att.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pièce jointe encore lisible : %v", err)
	}
	if _, err := s.AddAttachment(ctx, e.ID, "x", []byte("x")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ajout à une entrée en corbeille : %v", err)
	}
	if _, err := s.SaveEntry(ctx, e); !errors.Is(err, ErrNotFound) {
		t.Fatalf("modification d'une entrée en corbeille : %v", err)
	}
	if err := s.DeleteEntry(ctx, e.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("double suppression : %v", err)
	}
	item := onlyTrash(t, s)
	if item.Kind != ItemEntry || item.ItemID != e.ID || item.Name != e.Name || item.DeletedBy != "alice@example.com" || item.Origin != "Prod / Linux" ||
		!item.OriginExists || item.Attachments != 1 || item.Detail != "SSH · 203.0.113.10:22" || item.ExpiresAt == nil || time.Until(*item.ExpiresAt) < 29*24*time.Hour {
		t.Fatalf("élément : %+v", item)
	}
	out := must[TrashRestored](t)(s.RestoreTrash(ctx, item.ID))
	if out.AtRoot || out.ItemID != e.ID {
		t.Fatalf("restauration : %+v", out)
	}
	if back := must[Entry](t)(s.GetEntry(ctx, e.ID)); !reflect.DeepEqual(back, e) {
		t.Fatalf("entrée altérée :\n%+v\n%+v", back, e)
	}
	if _, data, err := s.ReadAttachment(ctx, e.ID, att.ID); err != nil || string(data) != "contenu" {
		t.Fatalf("pièce jointe perdue : %v", err)
	}
	if got := must[[]Workspace](t)(s.ListWorkspaces(ctx, "alice@example.com"))[0]; !reflect.DeepEqual(got.EntryIDs, ws.EntryIDs) {
		t.Fatalf("espace de travail après restauration : %v", got.EntryIDs)
	}
	if len(must[[]TrashItem](t)(s.ListTrash(ctx))) != 0 {
		t.Fatal("élément encore en corbeille")
	}
}

func TestTrashFolderAsOneBlock(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	cred := must[Credential](t)(s.SaveCredential(ctx, Credential{ID: NewID(), Name: "root", PasswordEnc: "v1:xx"}))
	top := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "Site"}))
	a := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "A", ParentID: &top.ID, Settings: []byte(`{"icon":"server"}`)}))
	b := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "B", ParentID: &a.ID}))
	if err := s.SetFolderCredentials(ctx, a.ID, map[string]*string{KindSSH: &cred.ID, KindRDP: nil}); err != nil {
		t.Fatal(err)
	}
	e1 := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1", FolderID: &a.ID}))
	e2 := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-02", Kind: KindSSH, Host: "203.0.113.2", FolderID: &b.ID}))
	// Une entrée déjà en corbeille garde son propre élément.
	e3 := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-03", Kind: KindSSH, Host: "203.0.113.3", FolderID: &b.ID}))
	if err := s.DeleteEntry(ctx, e3.ID); err != nil {
		t.Fatal(err)
	}
	alone := onlyTrash(t, s)
	if err := s.DeleteFolder(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if fs := must[[]Folder](t)(s.ListFolders(ctx)); len(fs) != 1 || len(must[[]Entry](t)(s.ListEntries(ctx))) != 0 {
		t.Fatalf("contenu encore présent : %+v", fs)
	}
	if id := must[*string](t)(s.EffectiveCredentialID(ctx, Entry{Kind: KindSSH, FolderID: &top.ID})); id != nil {
		t.Fatal("identifiant hérité d'un dossier en corbeille")
	}
	item := must[TrashItem](t)(s.Trashed(ctx, a.ID))
	if item.Entries != 2 || item.Folders != 1 || item.Origin != "Site" {
		t.Fatalf("dossier en corbeille : %+v", item)
	}
	// Son dossier est en corbeille : l'entrée seule revient à la racine.
	if items := must[[]TrashItem](t)(s.ListTrash(ctx)); items[1].ID != alone.ID || items[1].OriginExists {
		t.Fatalf("origine : %+v", items)
	}
	if out := must[TrashRestored](t)(s.RestoreTrash(ctx, alone.ID)); !out.AtRoot {
		t.Fatalf("restauration : %+v", out)
	}
	if e := must[Entry](t)(s.GetEntry(ctx, e3.ID)); e.FolderID != nil {
		t.Fatalf("entrée hors racine : %+v", e)
	}
	must[TrashRestored](t)(s.RestoreTrash(ctx, item.ID))
	for _, want := range []Entry{e1, e2} {
		if got := must[Entry](t)(s.GetEntry(ctx, want.ID)); !reflect.DeepEqual(got, want) {
			t.Fatalf("entrée altérée : %+v", got)
		}
	}
	var back Folder
	for _, f := range must[[]Folder](t)(s.ListFolders(ctx)) {
		if f.ID == a.ID {
			back = f
		}
	}
	if back.ParentID == nil || *back.ParentID != top.ID || !strings.Contains(string(back.Settings), "server") {
		t.Fatalf("dossier restauré : %+v", back)
	}
	if _, explicit := back.Credentials[KindRDP]; !explicit || back.Credentials[KindSSH] == nil || *back.Credentials[KindSSH] != cred.ID {
		t.Fatalf("identifiants du dossier : %+v", back.Credentials)
	}
	if id := must[*string](t)(s.EffectiveCredentialID(ctx, e2)); id == nil || *id != cred.ID {
		t.Fatal("héritage perdu")
	}
	// Dossier d'origine disparu : retour à la racine.
	if err := s.DeleteFolder(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteFolder(ctx, top.ID); err != nil {
		t.Fatal(err)
	}
	if out := must[TrashRestored](t)(s.RestoreTrash(ctx, must[TrashItem](t)(s.Trashed(ctx, a.ID)).ID)); !out.AtRoot {
		t.Fatalf("restauration : %+v", out)
	}
	if f := must[Folder](t)(s.getFolder(ctx, a.ID)); f.ParentID != nil {
		t.Fatalf("dossier hors racine : %+v", f)
	}
}

func TestTrashCredentialRelinks(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	cred := must[Credential](t)(s.SaveCredential(ctx, Credential{ID: NewID(), Name: "root", Username: "root", Domain: "LAB", PasswordEnc: "v1:mdp", TOTPEnc: "v1:otp"}))
	folder := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "A"}))
	if err := s.SetFolderCredentials(ctx, folder.ID, map[string]*string{KindSSH: &cred.ID}); err != nil {
		t.Fatal(err)
	}
	save := func(name string) Entry {
		return must[Entry](t)(s.SaveEntry(ctx, Entry{Name: name, Kind: KindSSH, Host: "203.0.113.1", CredentialID: &cred.ID}))
	}
	live, changed, before, after := save("vivante"), save("modifiée"), save("supprimée avant"), save("supprimée après")
	if err := s.DeleteEntry(ctx, before.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteCredential(ctx, cred.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEntry(ctx, after.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetCredential(ctx, cred.ID); !errors.Is(err, ErrNotFound) || len(must[[]Credential](t)(s.ListCredentials(ctx))) != 0 {
		t.Fatal("identifiant encore présent")
	}
	if e := must[Entry](t)(s.GetEntry(ctx, live.ID)); e.CredentialID != nil {
		t.Fatal("entrée encore liée à un identifiant en corbeille")
	}
	other := must[Credential](t)(s.SaveCredential(ctx, Credential{ID: NewID(), Name: "autre"}))
	changed.CredentialID = &other.ID
	must[Entry](t)(s.SaveEntry(ctx, changed))
	// Restaurée avant son identifiant, l'entrée le retrouvera.
	must[TrashRestored](t)(s.RestoreTrash(ctx, must[TrashItem](t)(s.Trashed(ctx, before.ID)).ID))
	if e := must[Entry](t)(s.GetEntry(ctx, before.ID)); e.CredentialID != nil {
		t.Fatal("référence à un identifiant en corbeille")
	}
	item := must[TrashItem](t)(s.Trashed(ctx, cred.ID))
	if item.Detail != `LAB\root` {
		t.Fatalf("détail : %+v", item)
	}
	if raw, _ := json.Marshal(item); strings.Contains(string(raw), "v1:") {
		t.Fatalf("secret exposé : %s", raw)
	}
	must[TrashRestored](t)(s.RestoreTrash(ctx, item.ID))
	must[TrashRestored](t)(s.RestoreTrash(ctx, must[TrashItem](t)(s.Trashed(ctx, after.ID)).ID))
	if c := must[Credential](t)(s.GetCredential(ctx, cred.ID)); !reflect.DeepEqual(c, cred) {
		t.Fatalf("identifiant altéré : %+v", c)
	}
	for id, want := range map[string]string{live.ID: cred.ID, before.ID: cred.ID, after.ID: cred.ID, changed.ID: other.ID} {
		if e := must[Entry](t)(s.GetEntry(ctx, id)); e.CredentialID == nil || *e.CredentialID != want {
			t.Fatalf("%s : lien %v", e.Name, e.CredentialID)
		}
	}
	if c := must[map[string]*string](t)(s.folderCredentials(ctx, folder.ID)); c[KindSSH] == nil || *c[KindSSH] != cred.ID {
		t.Fatalf("dossier : %v", c)
	}
}

func TestTrashDeleteEmptyAndPurge(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	trash := func(name string) TrashItem {
		e := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: name, Kind: KindSSH, Host: "203.0.113.1"}))
		e.Host = "203.0.113.2"
		must[Entry](t)(s.SaveEntry(ctx, e))
		must[Attachment](t)(s.AddAttachment(ctx, e.ID, "a", []byte("a")))
		if err := s.DeleteEntry(ctx, e.ID); err != nil {
			t.Fatal(err)
		}
		return must[TrashItem](t)(s.Trashed(ctx, e.ID))
	}
	count := func(table string) (n int) {
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	a, _, c := trash("a"), trash("b"), trash("c")
	if name := must[string](t)(s.DeleteTrash(ctx, a.ID)); name != "a" {
		t.Fatal(name)
	}
	if _, err := s.DeleteTrash(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.RestoreTrash(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if count("trash_entries") != 2 || count("trash_attachments") != 2 || count("item_versions") != 2 {
		t.Fatal("restes après suppression définitive")
	}
	old := time.Now().AddDate(0, 0, -31).UnixMilli()
	if _, err := s.db.Exec(`UPDATE trash_items SET deleted_at = ? WHERE id = ?`, old, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTrashDays(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if n := must[int64](t)(s.PurgeTrash(ctx)); n != 0 || onlyExpiry(t, s) {
		t.Fatalf("purge malgré 0 = jamais : %d", n)
	}
	if err := s.SetTrashDays(ctx, -1); !isInvalid(err) {
		t.Fatal(err)
	}
	if err := s.SetTrashDays(ctx, 30); err != nil {
		t.Fatal(err)
	}
	if n := must[int64](t)(s.PurgeTrash(ctx)); n != 1 || onlyTrash(t, s).Name != "b" {
		t.Fatalf("purge : %d", n)
	}
	if n := must[int64](t)(s.EmptyTrash(ctx)); n != 1 || count("trash_entries")+count("trash_attachments")+count("item_versions") != 0 {
		t.Fatalf("vidage : %d", n)
	}
}

func onlyExpiry(t *testing.T, s *Store) bool {
	for _, i := range must[[]TrashItem](t)(s.ListTrash(context.Background())) {
		if i.ExpiresAt != nil {
			return true
		}
	}
	return false
}

func syncedEntry(t *testing.T, s *Store) (Source, Entry) {
	t.Helper()
	ctx := context.Background()
	src := must[Source](t)(s.SaveSource(ctx, Source{ID: NewID(), Kind: SourceNetBox, Name: "NetBox", URL: "https://netbox.example.com"}))
	return src, must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1", SourceID: &src.ID, ExternalID: "vm/1"}))
}

func TestTrashSyncedEntry(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	src, e := syncedEntry(t, s)
	if err := s.DeleteEntry(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if ex := must[map[string]bool](t)(s.SyncExclusions(ctx, src.ID)); !ex["vm/1"] {
		t.Fatal("entrée en corbeille non exclue de la synchronisation")
	}
	if len(must[[]Entry](t)(s.ListSourceEntries(ctx, src.ID))) != 0 {
		t.Fatal("entrée en corbeille listée pour la source")
	}
	must[TrashRestored](t)(s.RestoreTrash(ctx, onlyTrash(t, s).ID))
	if ex := must[map[string]bool](t)(s.SyncExclusions(ctx, src.ID)); len(ex) != 0 {
		t.Fatal("exclusion conservée après restauration")
	}
	if back := must[Entry](t)(s.GetEntry(ctx, e.ID)); back.SourceID == nil || back.ExternalID != "vm/1" {
		t.Fatalf("synchronisation non reprise : %+v", back)
	}
	// Recréée entre-temps (exclusions effacées) : la copie restaurée est détachée.
	if err := s.DeleteEntry(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1", SourceID: &src.ID, ExternalID: "vm/1"}))
	if out := must[TrashRestored](t)(s.RestoreTrash(ctx, onlyTrash(t, s).ID)); out.Detached != 1 {
		t.Fatalf("restauration : %+v", out)
	}
	if back := must[Entry](t)(s.GetEntry(ctx, e.ID)); back.SourceID != nil {
		t.Fatalf("deux entrées pour le même objet : %+v", back)
	}
	// Source supprimée entre-temps.
	_, e2 := syncedEntry(t, s)
	if err := s.DeleteEntry(ctx, e2.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSource(ctx, *e2.SourceID); err != nil {
		t.Fatal(err)
	}
	if out := must[TrashRestored](t)(s.RestoreTrash(ctx, onlyTrash(t, s).ID)); out.Detached != 1 {
		t.Fatalf("restauration : %+v", out)
	}
}

func TestTrashSourceFolderIsRelinked(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	src, e := syncedEntry(t, s)
	folder := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "Renommé"}))
	if err := s.SetSourceFolder(ctx, src.ID, folder.ID); err != nil {
		t.Fatal(err)
	}
	e.FolderID = &folder.ID
	must[Entry](t)(s.SaveEntry(ctx, e))
	if err := s.DeleteFolder(ctx, folder.ID); err != nil {
		t.Fatal(err)
	}
	if !must[map[string]bool](t)(s.SyncExclusions(ctx, src.ID))["vm/1"] {
		t.Fatal("contenu du dossier non exclu")
	}
	must[TrashRestored](t)(s.RestoreTrash(ctx, onlyTrash(t, s).ID))
	if got := must[Source](t)(s.GetSource(ctx, src.ID)); got.FolderID == nil || *got.FolderID != folder.ID {
		t.Fatalf("dossier de la source : %v", got.FolderID)
	}
}

func TestSnapshotCarriesTrashAndAcceptsOlderBackups(t *testing.T) {
	ctx := context.Background()
	src := open(t)
	e := must[Entry](t)(src.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1"}))
	e.Host = "203.0.113.2"
	must[Entry](t)(src.SaveEntry(ctx, e))
	kept := must[Entry](t)(src.SaveEntry(ctx, Entry{Name: "srv-lab-02", Kind: KindSSH, Host: "203.0.113.3"}))
	if err := src.DeleteEntry(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if err := src.SetTrashDays(ctx, 7); err != nil {
		t.Fatal(err)
	}
	snap := must[Snapshot](t)(src.Snapshot(ctx))
	dst := open(t)
	if err := dst.RestoreSnapshot(ctx, snap, nil); err != nil {
		t.Fatal(err)
	}
	if n := must[int](t)(dst.TrashDays(ctx)); n != 7 {
		t.Fatalf("conservation : %d", n)
	}
	must[TrashRestored](t)(dst.RestoreTrash(ctx, onlyTrash(t, dst).ID))
	if v := must[[]Version](t)(dst.ListVersions(ctx, ItemEntry, e.ID)); len(v) != 1 {
		t.Fatalf("historique : %+v", v)
	}
	// Sauvegarde d'avant la corbeille : sans ces tables.
	older := Snapshot{Version: 1}
	for _, table := range snap.Tables {
		if !snapshotOptional[table.Name] {
			older.Tables = append(older.Tables, table)
		}
	}
	if err := dst.RestoreSnapshot(ctx, older, nil); err != nil {
		t.Fatal(err)
	}
	if len(must[[]TrashItem](t)(dst.ListTrash(ctx))) != 0 || must[int](t)(dst.TrashDays(ctx)) != 7 {
		t.Fatal("corbeille ou réglage après une ancienne sauvegarde")
	}
	must[Entry](t)(dst.GetEntry(ctx, kept.ID))
	older.Tables = older.Tables[1:]
	if err := dst.RestoreSnapshot(ctx, older, nil); !isInvalid(err) {
		t.Fatalf("sauvegarde incomplète acceptée : %v", err)
	}
	snap.Tables = append(snap.Tables, SnapshotTable{Name: "inconnue"})
	if err := dst.RestoreSnapshot(ctx, snap, nil); !isInvalid(err) {
		t.Fatalf("table inconnue acceptée : %v", err)
	}
}

// TestMigrationFromPreviousSchema : base d'une version sans corbeille ni historique.
func TestMigrationFromPreviousSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "relay.db")
	s := must[*Store](t)(Open(path))
	e := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1"}))
	for _, table := range []string{"trash_credential_links", "trash_credentials", "trash_attachments", "trash_entries", "trash_folder_credentials", "trash_folders", "trash_items", "item_versions", "app_settings"} {
		if _, err := s.db.Exec("DROP TABLE " + table); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	for range 2 { // idempotente
		s = must[*Store](t)(Open(path))
		if got := must[Entry](t)(s.GetEntry(ctx, e.ID)); !reflect.DeepEqual(got, e) {
			t.Fatalf("entrée altérée : %+v", got)
		}
		s.Close()
	}
	s = must[*Store](t)(Open(path))
	defer s.Close()
	if err := s.DeleteEntry(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	must[TrashRestored](t)(s.RestoreTrash(ctx, onlyTrash(t, s).ID))
}
