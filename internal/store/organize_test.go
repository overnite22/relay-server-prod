package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestNormalizeOrganization(t *testing.T) {
	raw := json.RawMessage(`{"tags":[" prod ","Prod","linux",""],"customFields":[{"name":" Baie ","value":"B2","hidden":false},{"name":"","value":""},{"name":"PIN","value":"1234","hidden":true}],"icon":"server","color":"#AABBCC","promptCredentials":true,"other":{"k":1}}`)
	out, err := normalizeOrganization(raw, false)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Tags              []string      `json:"tags"`
		CustomFields      []CustomField `json:"customFields"`
		Icon, Color       string
		PromptCredentials bool            `json:"promptCredentials"`
		Other             json.RawMessage `json:"other"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "prod" || got.Tags[1] != "linux" {
		t.Fatalf("tags %v", got.Tags)
	}
	if len(got.CustomFields) != 2 || got.CustomFields[0].Name != "Baie" || !got.CustomFields[1].Hidden {
		t.Fatalf("champs %v", got.CustomFields)
	}
	if got.Icon != "server" || got.Color != "#aabbcc" || !got.PromptCredentials || string(got.Other) != `{"k":1}` {
		t.Fatalf("réglages %s", out)
	}
	// Sans clé d'organisation : inchangé, octet pour octet.
	keep := json.RawMessage(`{ "rdp": {"x": 1} }`)
	if out, _ := normalizeOrganization(keep, false); string(out) != string(keep) {
		t.Fatal("settings réécrits")
	}
	// Valeurs vides retirées.
	if out, _ := normalizeOrganization(json.RawMessage(`{"tags":[],"icon":"","promptCredentials":false}`), false); string(out) != `{}` {
		t.Fatalf("vides : %s", out)
	}
	for _, bad := range []string{`{"icon":"rocket-ship"}`, `{"color":"red"}`, `{"tags":"prod"}`, `{"customFields":[{"name":"","value":"x"}]}`, `{"promptCredentials":"yes"}`} {
		if _, err := normalizeOrganization(json.RawMessage(bad), false); err == nil {
			t.Fatalf("%s accepté", bad)
		}
	}
	// Dossier : seules icône et couleur sont contrôlées.
	if out, err := normalizeOrganization(json.RawMessage(`{"icon":"cloud","tags":"libre"}`), true); err != nil || string(out) != `{"icon":"cloud","tags":"libre"}` {
		t.Fatalf("dossier : %s %v", out, err)
	}
}

func TestFolderSettingsMigrationAndKeep(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	// Base antérieure : dossiers sans colonne settings.
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE folders (id TEXT PRIMARY KEY, parent_id TEXT REFERENCES folders(id) ON DELETE CASCADE, name TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
		INSERT INTO folders VALUES ('f1', NULL, 'Ancien', 1, 1);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f, err := st.getFolder(t.Context(), "f1")
	if err != nil || string(f.Settings) != `{}` {
		t.Fatalf("migration : %s %v", f.Settings, err)
	}
	f.Settings = json.RawMessage(`{"icon":"database","color":"#112233"}`)
	if f, err = st.SaveFolder(t.Context(), f); err != nil || string(f.Settings) != `{"color":"#112233","icon":"database"}` {
		t.Fatalf("enregistrement : %s %v", f.Settings, err)
	}
	// Client antérieur (sans settings) : réglages conservés.
	f.Settings, f.Name = nil, "Renommé"
	if f, err = st.SaveFolder(t.Context(), f); err != nil || string(f.Settings) != `{"color":"#112233","icon":"database"}` {
		t.Fatalf("conservation : %s %v", f.Settings, err)
	}
	if _, err := st.SaveFolder(t.Context(), Folder{Name: "x", Settings: json.RawMessage(`{"color":"bleu"}`)}); err == nil {
		t.Fatal("couleur invalide acceptée")
	}
	list, _ := st.ListFolders(t.Context())
	if len(list) != 1 || list[0].Name != "Renommé" {
		t.Fatal("liste")
	}
}
