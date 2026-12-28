package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/overnite22/relay-public/internal/store"
)

type trashList struct {
	RetentionDays int               `json:"retentionDays"`
	Items         []store.TrashItem `json:"items"`
}

func (e *env) raw(method, path, body string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	req.Header.Set("X-Relay", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *env) auditActions() map[string]store.AuditEvent {
	events, err := e.st.ListAudit(context.Background(), 500)
	if err != nil {
		e.t.Fatal(err)
	}
	out := map[string]store.AuditEvent{}
	for _, a := range events {
		out[a.Action] = a
	}
	return out
}

// TestTrashIsInvisibleEverywhere : un élément supprimé n'est renvoyé par aucune
// route autre que la corbeille, et ne peut plus servir à rien.
func TestTrashIsInvisibleEverywhere(t *testing.T) {
	e := newEnv(t, "")
	var folder store.Folder
	var cred store.Credential
	var a, b, inherited store.Entry
	e.do("POST", "/api/credentials", map[string]any{"name": "cred-poubelle", "username": "root", "password": "Mdp-Synth-1", "totp": "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}, &cred)
	e.do("POST", "/api/folders", map[string]any{"name": "dossier-poubelle"}, &folder)
	e.do("PUT", "/api/folders/"+folder.ID+"/credentials", map[string]any{"credentials": map[string]any{"ssh": cred.ID}}, nil)
	entry := func(name string, folderID any) map[string]any {
		return map[string]any{"name": name, "kind": "ssh", "host": "203.0.113.7", "port": 22, "folderId": folderID}
	}
	e.do("POST", "/api/entries", entry("srv-poubelle", folder.ID), &a)
	e.do("POST", "/api/entries", entry("srv-reste", nil), &b)
	e.do("POST", "/api/entries", entry("srv-herite", folder.ID), &inherited)
	if code := e.do("POST", "/api/workspaces", map[string]any{"name": "ws", "entryIds": []string{a.ID, b.ID}}, nil); code != 200 {
		t.Fatal(code)
	}
	if code, body := e.raw("GET", "/api/duplicates", ""); code != 200 || !strings.Contains(body, "srv-poubelle") {
		t.Fatalf("doublon attendu avant suppression : %s", body)
	}
	// Les clients existants suppriment comme avant (204 sans corps).
	for _, path := range []string{"/api/folders/" + folder.ID, "/api/credentials/" + cred.ID} {
		if code, body := e.raw("DELETE", path, ""); code != http.StatusNoContent || body != "" {
			t.Fatalf("%s : %d %s", path, code, body)
		}
	}
	for _, path := range []string{"/api/tree", "/api/credentials", "/api/duplicates", "/api/workspaces", "/api/connection-status"} {
		code, body := e.raw("GET", path, "")
		if code != 200 || strings.Contains(body, "poubelle") || strings.Contains(body, a.ID) || strings.Contains(body, cred.ID) || strings.Contains(body, inherited.ID) {
			t.Errorf("%s : %d %s", path, code, body)
		}
	}
	for _, format := range []string{"json", "csv"} {
		if code, body := e.raw("POST", "/api/export", `{"format":"`+format+`"}`); code != 200 || strings.Contains(body, "poubelle") || !strings.Contains(body, "srv-reste") {
			t.Errorf("export %s : %d %s", format, code, body)
		}
	}
	for _, c := range [][3]string{
		{"GET", "/api/entries/" + a.ID, ""},
		{"DELETE", "/api/entries/" + a.ID, ""},
		{"GET", "/api/entries/" + a.ID + "/attachments", ""},
		{"GET", "/api/entries/" + a.ID + "/history", ""},
		{"GET", "/api/folders/" + folder.ID + "/history", ""},
		{"POST", "/api/entries/" + a.ID + "/connect", `{}`},
		{"POST", "/api/entries/" + a.ID + "/test-connection", ""},
		{"POST", "/api/entries/" + b.ID + "/merge", `{"ids":["` + a.ID + `"]}`},
		{"POST", "/api/credentials/" + cred.ID + "/reveal", `{"field":"password"}`},
		{"GET", "/api/credentials/" + cred.ID + "/totp", ""},
	} {
		if code, body := e.raw(c[0], c[1], c[2]); code != http.StatusNotFound || strings.Contains(body, "Synth") {
			t.Errorf("%s %s : %d %s", c[0], c[1], code, body)
		}
	}
	if code, body := e.raw("POST", "/api/commands/run", `{"entryIds":["`+a.ID+`"],"command":"uptime","sudo":false,"timeoutSec":5,"concurrency":1}`); code < 400 {
		t.Errorf("commande sur une entrée en corbeille : %d %s", code, body)
	}
	if code, body := e.raw("POST", "/api/workspaces", `{"name":"x","entryIds":["`+a.ID+`"]}`); code != 400 {
		t.Errorf("espace de travail : %d %s", code, body)
	}
	if code, body := e.raw("POST", "/api/entries", `{"name":"x","kind":"ssh","host":"h","credentialId":"`+cred.ID+`"}`); code != 400 {
		t.Errorf("identifiant en corbeille accepté : %d %s", code, body)
	}

	var list trashList
	if code := e.do("GET", "/api/trash", nil, &list); code != 200 || list.RetentionDays != 30 || len(list.Items) != 2 {
		t.Fatalf("corbeille : %d %+v", code, list)
	}
	if _, body := e.raw("GET", "/api/trash", ""); strings.Contains(body, "Synth") || strings.Contains(body, "v1:") {
		t.Fatalf("secret dans la corbeille : %s", body)
	}
	for _, item := range list.Items {
		if item.DeletedBy != "moi@lab.fr" {
			t.Fatalf("auteur : %+v", item)
		}
		if code := e.do("POST", "/api/trash/"+item.ID+"/restore", nil, nil); code != 200 {
			t.Fatalf("restauration : %d", code)
		}
	}
	// Héritage retrouvé, secret toujours déchiffrable.
	id, err := e.st.EffectiveCredentialID(context.Background(), inherited)
	if err != nil || id == nil || *id != cred.ID {
		t.Fatalf("héritage : %v %v", id, err)
	}
	var rev map[string]string
	if e.do("POST", "/api/credentials/"+cred.ID+"/reveal", map[string]string{"field": "password"}, &rev); rev["value"] != "Mdp-Synth-1" {
		t.Fatalf("secret perdu : %v", rev)
	}
	audit := e.auditActions()
	if d := audit["folder.delete"]; d.Target != "dossier-poubelle" || !strings.Contains(d.Detail, "2 entrée(s)") || audit["trash.restore"].Target == "" {
		t.Fatalf("journal : %+v", audit)
	}
}

func TestTrashSettingsEmptyAndDelete(t *testing.T) {
	e := newEnv(t, "")
	for _, name := range []string{"srv-lab-01", "srv-lab-02"} {
		var x store.Entry
		e.do("POST", "/api/entries", map[string]any{"name": name, "kind": "ssh", "host": "203.0.113.1"}, &x)
		e.do("DELETE", "/api/entries/"+x.ID, nil, nil)
	}
	var list trashList
	if code := e.do("PUT", "/api/trash/settings", map[string]any{"retentionDays": 0}, &list); code != 200 || list.RetentionDays != 0 || list.Items[0].ExpiresAt != nil {
		t.Fatalf("réglage : %d %+v", code, list)
	}
	for _, bad := range []string{`{}`, `{"retentionDays":-1}`, `{"retentionDays":99999}`} {
		if code, _ := e.raw("PUT", "/api/trash/settings", bad); code != 400 {
			t.Errorf("réglage %s : %d", bad, code)
		}
	}
	if code := e.do("DELETE", "/api/trash/"+list.Items[0].ID, nil, nil); code != 204 {
		t.Fatal(code)
	}
	var out map[string]int
	if code := e.do("DELETE", "/api/trash", nil, &out); code != 200 || out["deleted"] != 1 {
		t.Fatalf("%d %v", code, out)
	}
	audit := e.auditActions()
	for _, action := range []string{"trash.settings", "trash.delete", "trash.empty"} {
		if audit[action].User != "moi@lab.fr" {
			t.Errorf("%s absent du journal", action)
		}
	}
}

func TestVersionsOverHTTP(t *testing.T) {
	e := newEnv(t, "")
	var x store.Entry
	body := map[string]any{"name": "srv-lab-01", "kind": "ssh", "host": "203.0.113.1", "settings": map[string]any{"customFields": []map[string]any{{"name": "code", "value": "Code-Synth", "hidden": true}}}}
	e.do("POST", "/api/entries", body, &x)
	body["host"] = "203.0.113.2"
	e.do("PUT", "/api/entries/"+x.ID, body, &x)
	var v []store.Version
	if code := e.do("GET", "/api/entries/"+x.ID+"/history", nil, &v); code != 200 || len(v) != 1 || v[0].User != "moi@lab.fr" || v[0].Changed[0] != "Hôte" {
		t.Fatalf("%d %+v", code, v)
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), "Synth") {
		t.Fatalf("champ masqué exposé : %s", raw)
	}
	id, _ := json.Marshal(v[0].ID)
	if code := e.do("POST", "/api/entries/"+x.ID+"/history/"+string(id)+"/restore", nil, &x); code != 200 || x.Host != "203.0.113.1" || !strings.Contains(string(x.Settings), "Code-Synth") {
		t.Fatalf("%d %+v", code, x)
	}
	if code, _ := e.raw("POST", "/api/entries/"+x.ID+"/history/abc/restore", ""); code != 404 {
		t.Fatal(code)
	}
	var f store.Folder
	e.do("POST", "/api/folders", map[string]any{"name": "A"}, &f)
	e.do("PUT", "/api/folders/"+f.ID, map[string]any{"name": "B"}, &f)
	if code := e.do("GET", "/api/folders/"+f.ID+"/history", nil, &v); code != 200 || len(v) != 1 {
		t.Fatalf("%d %+v", code, v)
	}
	id, _ = json.Marshal(v[0].ID)
	if code := e.do("POST", "/api/folders/"+f.ID+"/history/"+string(id)+"/restore", nil, &f); code != 200 || f.Name != "A" {
		t.Fatalf("%d %+v", code, f)
	}
	if a := e.auditActions(); a["entry.restore-version"].Target != "srv-lab-01" || a["folder.restore-version"].Target != "A" {
		t.Fatalf("journal : %+v", a)
	}
	var me struct{ Features []string }
	if e.do("GET", "/api/me", nil, &me); len(me.Features) != 3 {
		t.Fatalf("fonctions annoncées : %v", me.Features)
	}
}

// TestMergeTrashesDuplicates : les doublons fusionnés restent récupérables.
func TestMergeTrashesDuplicates(t *testing.T) {
	e := newEnv(t, "")
	var keep, other store.Entry
	e.do("POST", "/api/entries", map[string]any{"name": "garder", "kind": "ssh", "host": "203.0.113.1"}, &keep)
	e.do("POST", "/api/entries", map[string]any{"name": "doublon", "kind": "ssh", "host": "203.0.113.1", "notes": "n"}, &other)
	if code := e.do("POST", "/api/entries/"+keep.ID+"/merge", map[string]any{"ids": []string{other.ID}}, nil); code != 200 {
		t.Fatal(code)
	}
	if item, err := e.st.Trashed(context.Background(), other.ID); err != nil || item.DeletedBy != "moi@lab.fr" {
		t.Fatalf("%+v %v", item, err)
	}
}
