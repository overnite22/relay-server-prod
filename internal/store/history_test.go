package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func field(v Version, label string) VersionField {
	for _, f := range v.Fields {
		if f.Label == label {
			return f
		}
	}
	return VersionField{}
}

func TestEntryVersions(t *testing.T) {
	ctx := WithActor(context.Background(), "alice@example.com")
	s := open(t)
	cred := must[Credential](t)(s.SaveCredential(ctx, Credential{ID: NewID(), Name: "root lab", PasswordEnc: "v1:xx"}))
	a := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "A"}))
	b := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "B", ParentID: &a.ID}))
	e := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1", FolderID: &a.ID, CredentialID: &cred.ID, Settings: []byte(`{"tags":["prod","web"],"fontSize":14}`)}))
	list := func() []Version { return must[[]Version](t)(s.ListVersions(ctx, ItemEntry, e.ID)) }
	must[Entry](t)(s.SaveEntry(ctx, e)) // rien n'a changé
	e.Settings = []byte(`{ "fontSize": 14, "tags": ["prod","web"] }`)
	must[Entry](t)(s.SaveEntry(ctx, e)) // ordre des clés seulement
	if v := list(); len(v) != 0 {
		t.Fatalf("version sans changement : %+v", v)
	}
	first := e
	e.Host, e.FolderID, e.CredentialID, e.Settings = "203.0.113.2", &b.ID, nil, []byte(`{"tags":["prod"],"fontSize":14}`)
	e = must[Entry](t)(s.SaveEntry(ctx, e))
	v := list()
	if len(v) != 1 || v[0].User != "alice@example.com" || !reflect.DeepEqual(v[0].Changed, []string{"Dossier", "Hôte", "Identifiant", "Étiquettes"}) {
		t.Fatalf("versions : %+v", v)
	}
	for label, want := range map[string]VersionField{
		"Hôte":             {"Hôte", "203.0.113.1", "203.0.113.2", true},
		"Dossier":          {"Dossier", "A", "A / B", true},
		"Identifiant":      {"Identifiant", "root lab", "", true},
		"Étiquettes":       {"Étiquettes", "prod, web", "prod", true},
		"Nom":              {"Nom", "srv-lab-01", "srv-lab-01", false},
		"Taille de police": {"Taille de police", "14", "14", false},
	} {
		if got := field(v[0], label); got != want {
			t.Errorf("%s : %+v", label, got)
		}
	}
	back, _, err := s.RestoreEntryVersion(ctx, e.ID, v[0].ID)
	if err != nil || back.Host != first.Host || *back.FolderID != a.ID || back.CredentialID == nil {
		t.Fatalf("restauration : %+v %v", back, err)
	}
	if v = list(); len(v) != 2 || field(v[0], "Hôte").Old != "203.0.113.2" {
		t.Fatalf("la restauration ne crée pas de version : %+v", v)
	}
	// Déjà dans cet état : rien de plus.
	if _, _, err := s.RestoreEntryVersion(ctx, e.ID, v[1].ID); err != nil || len(list()) != 2 {
		t.Fatalf("doublon : %v", err)
	}
	if _, _, err := s.RestoreEntryVersion(ctx, e.ID, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	// Références disparues : dossier actuel, aucun identifiant.
	if err := s.DeleteFolder(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	if got := field(list()[0], "Dossier").Old; got != "B (en corbeille)" {
		t.Fatalf("dossier en corbeille : %q", got)
	}
	back, _, err = s.RestoreEntryVersion(ctx, e.ID, list()[0].ID)
	if err != nil || back.Host != "203.0.113.2" || *back.FolderID != a.ID {
		t.Fatalf("restauration sans le dossier : %+v %v", back, err)
	}
	for i := range MaxVersions + 5 {
		back.Name = fmt.Sprintf("srv-lab-%02d", i+10)
		must[Entry](t)(s.SaveEntry(ctx, back))
	}
	if v = list(); len(v) != MaxVersions || field(v[0], "Nom").Old != "srv-lab-33" {
		t.Fatalf("%d versions, dernière %q", len(v), field(v[0], "Nom").Old)
	}
	// En corbeille : plus d'historique consultable, retrouvé à la restauration.
	if err := s.DeleteEntry(ctx, e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListVersions(ctx, ItemEntry, e.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	must[TrashRestored](t)(s.RestoreTrash(ctx, must[TrashItem](t)(s.Trashed(ctx, e.ID)).ID))
	if len(list()) != MaxVersions {
		t.Fatal("historique perdu")
	}
}

func TestVersionsHoldNoSecret(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	settings := func(code, open string, hidden bool) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"customFields":[{"name":"code","value":%q,"hidden":true},{"name":"baie","value":%q,"hidden":%t}],"gatewayPassword":"Passerelle-Synth"}`, code, open, hidden))
	}
	e := must[Entry](t)(s.SaveEntry(ctx, Entry{Name: "portail", Kind: KindWeb, URL: "https://bob:Url-Synth@web.example.com/", Settings: settings("Code-Synth-1", "Baie-Synth", false)}))
	raw := func() string {
		var all string
		if err := s.db.QueryRow(`SELECT COALESCE(group_concat(data || changed), '') FROM item_versions`).Scan(&all); err != nil {
			t.Fatal(err)
		}
		return all
	}
	e.Settings = settings("Code-Synth-2", "Baie-Synth", false)
	e = must[Entry](t)(s.SaveEntry(ctx, e))
	v := must[[]Version](t)(s.ListVersions(ctx, ItemEntry, e.ID))
	if len(v) != 1 || !reflect.DeepEqual(v[0].Changed, []string{"Champ « code »"}) {
		t.Fatalf("champ masqué : %+v", v)
	}
	if f := field(v[0], "Champ « code »"); f.Changed || !strings.Contains(f.Old, "masqué") || !strings.Contains(f.Current, "masqué") {
		t.Fatalf("comparaison d'un champ masqué : %+v", f)
	}
	if f := field(v[0], "URL"); f.Changed || f.Old != "https://bob@web.example.com/" || f.Current != f.Old {
		t.Fatalf("URL : %+v", f)
	}
	if all := raw(); strings.Contains(all, "Code-Synth") || strings.Contains(all, "Url-Synth") || strings.Contains(all, "Passerelle-Synth") {
		t.Fatalf("secret dans l'historique : %s", all)
	}
	if !strings.Contains(raw(), "Baie-Synth") {
		t.Fatal("champ visible absent")
	}
	// Champ déclaré masqué après coup : retiré aussi des versions existantes.
	e.Settings = settings("Code-Synth-2", "Baie-Synth", true)
	e = must[Entry](t)(s.SaveEntry(ctx, e))
	if strings.Contains(raw(), "Baie-Synth") {
		t.Fatal("ancienne valeur visible d'un champ désormais masqué")
	}
	// La restauration garde les secrets actuels.
	e.Name = "portail 2"
	e = must[Entry](t)(s.SaveEntry(ctx, e))
	v = must[[]Version](t)(s.ListVersions(ctx, ItemEntry, e.ID))
	back, _, err := s.RestoreEntryVersion(ctx, e.ID, v[len(v)-1].ID)
	if err != nil || back.Name != "portail" || back.URL != e.URL || canonical(back.Settings) != canonical(e.Settings) {
		t.Fatalf("restauration : %+v %v", back, err)
	}
	if out, _ := json.Marshal(v); strings.Contains(string(out), "Synth") {
		t.Fatalf("secret renvoyé par l'API : %s", out)
	}
}

func TestSyncDoesNotFloodHistory(t *testing.T) {
	s := open(t)
	user := WithActor(context.Background(), "alice@example.com")
	sync := WithSyncActor(context.Background(), "synchronisation NetBox")
	e := must[Entry](t)(s.SaveEntry(user, Entry{Name: "srv-lab-01", Kind: KindSSH, Host: "203.0.113.1"}))
	e.Notes = "note"
	must[Entry](t)(s.SaveEntry(user, e))
	for i := 2; i < 40; i++ {
		e.Host = fmt.Sprintf("203.0.113.%d", i)
		must[Entry](t)(s.SaveEntry(sync, e))
	}
	v := must[[]Version](t)(s.ListVersions(user, ItemEntry, e.ID))
	if len(v) != 2 || !v[0].BySync || field(v[0], "Hôte").Old != "203.0.113.1" || v[1].User != "alice@example.com" {
		t.Fatalf("versions : %+v", v)
	}
	// Retour à l'état d'avant la synchronisation : plus rien à garder.
	e.Host = "203.0.113.1"
	must[Entry](t)(s.SaveEntry(sync, e))
	if v = must[[]Version](t)(s.ListVersions(user, ItemEntry, e.ID)); len(v) != 1 || v[0].BySync {
		t.Fatalf("versions : %+v", v)
	}
}

func TestFolderVersions(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	cred := must[Credential](t)(s.SaveCredential(ctx, Credential{ID: NewID(), Name: "root lab"}))
	a := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "A", Settings: []byte(`{"icon":"server"}`)}))
	b := must[Folder](t)(s.SaveFolder(ctx, Folder{Name: "B"}))
	must[Folder](t)(s.SaveFolder(ctx, Folder{ID: a.ID, Name: "A"})) // sans settings : conservés
	if err := s.SetFolderCredentials(ctx, a.ID, map[string]*string{}); err != nil {
		t.Fatal(err)
	}
	list := func() []Version { return must[[]Version](t)(s.ListVersions(ctx, ItemFolder, a.ID)) }
	if v := list(); len(v) != 0 {
		t.Fatalf("version sans changement : %+v", v)
	}
	if err := s.SetFolderCredentials(ctx, a.ID, map[string]*string{KindSSH: &cred.ID}); err != nil {
		t.Fatal(err)
	}
	must[Folder](t)(s.SaveFolder(ctx, Folder{ID: a.ID, Name: "A2", ParentID: &b.ID, Settings: []byte(`{"icon":"cloud"}`)}))
	v := list()
	if len(v) != 2 || !reflect.DeepEqual(v[0].Changed, []string{"Nom", "Dossier parent", "Icône"}) || !reflect.DeepEqual(v[1].Changed, []string{"Identifiant SSH par défaut"}) {
		t.Fatalf("versions : %+v", v)
	}
	if f := field(v[1], "Identifiant SSH par défaut"); f.Old != "" || f.Current != "root lab" {
		t.Fatalf("identifiant : %+v", f)
	}
	f, _, err := s.RestoreFolderVersion(ctx, a.ID, v[0].ID)
	if err != nil || f.Name != "A" || f.ParentID != nil || string(f.Settings) != `{"icon":"server"}` || f.Credentials[KindSSH] == nil {
		t.Fatalf("restauration : %+v %v", f, err)
	}
	if len(list()) != 3 {
		t.Fatal("la restauration ne crée pas de version")
	}
	// Restaurer A sous B alors que B est désormais dans A : pas de cycle.
	must[Folder](t)(s.SaveFolder(ctx, Folder{ID: b.ID, Name: "B", ParentID: &a.ID}))
	f, _, err = s.RestoreFolderVersion(ctx, a.ID, list()[0].ID)
	if err != nil || f.Name != "A2" || f.ParentID != nil {
		t.Fatalf("restauration cyclique : %+v %v", f, err)
	}
}

// Même texte que Relay Desktop (core/src/history.rs, tunnels_are_readable).
func TestTunnelsAreReadable(t *testing.T) {
	raw := json.RawMessage(`[
		{"type":"local","name":"Web interne","listenHost":"127.0.0.1","listenPort":8080,"destHost":"db","destPort":80,"auto":true},
		{"type":"remote","name":"","listenHost":"","listenPort":9000,"destHost":"127.0.0.1","destPort":22,"auto":true},
		{"type":"dynamic","name":"","listenHost":"*","listenPort":0,"auto":false}]`)
	want := "Web interne : 127.0.0.1:8080 → db:80\nserveur 127.0.0.1:9000 → 127.0.0.1:22\nSOCKS5 0.0.0.0 (port automatique)"
	if got := tunnelsText(raw); got != want {
		t.Fatalf("%q", got)
	}
	if !isSecretKey("gatewayPassword") || isSecretKey("webPasswordSelector") {
		t.Fatal("réglage secret mal reconnu")
	}
}
