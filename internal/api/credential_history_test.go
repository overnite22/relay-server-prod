package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/overnite22/relay-public/internal/auth"
	"github.com/overnite22/relay-public/internal/store"
	"github.com/overnite22/relay-public/internal/vault"
)

type history []store.CredentialVersion

func (e *env) history(id string) history {
	e.t.Helper()
	var h history
	if code := e.do("GET", "/api/credentials/"+id+"/history", nil, &h); code != 200 {
		e.t.Fatalf("historique : %d", code)
	}
	return h
}

func (e *env) secret(path, field string) string {
	e.t.Helper()
	var v map[string]string
	if code := e.do("POST", path+"/reveal", map[string]string{"field": field}, &v); code != 200 {
		e.t.Fatalf("révélation %s : %d", path, code)
	}
	return v["value"]
}

func TestCredentialHistory(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	var c store.Credential
	e.do("POST", "/api/credentials", map[string]any{"name": "compte-lab", "username": "ancien", "domain": "LAB", "password": "secret-1"}, &c)
	path := "/api/credentials/" + c.ID
	save := func(body map[string]any) {
		t.Helper()
		body["name"] = "compte-lab"
		if code := e.do("PUT", path, body, &c); code != 200 {
			t.Fatalf("enregistrement : %d", code)
		}
	}
	// Ni une création, ni un compte modifié, ni le même secret ne créent de version.
	save(map[string]any{"username": "ancien", "domain": "LAB", "notes": "n"})
	save(map[string]any{"username": "ancien", "domain": "LAB", "password": "secret-1"})
	// Ajouter un secret qui n'existait pas ne perd rien.
	save(map[string]any{"username": "ancien", "domain": "LAB", "totp": "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"})
	if h := e.history(c.ID); len(h) != 0 {
		t.Fatalf("versions inutiles : %+v", h)
	}
	save(map[string]any{"username": "nouveau", "password": "secret-2"})
	h := e.history(c.ID)
	if len(h) != 1 || h[0].Username != "ancien" || h[0].Domain != "LAB" || h[0].Author != "moi@lab.fr" || !slices.Equal(h[0].Changed, []string{"password"}) || !h[0].HasPassword || !h[0].HasTOTP || h[0].HasPrivateKey {
		t.Fatalf("version : %+v", h)
	}
	first := path + "/history/" + h[0].ID
	if v := e.secret(first, "password"); v != "secret-1" {
		t.Fatalf("ancien mot de passe : %q", v)
	}
	// Le chiffré d'une version ne se lit pas à la place du secret courant.
	stored, _ := e.st.GetCredentialVersion(ctx, c.ID, h[0].ID)
	v, _ := vault.New(bytes.Repeat([]byte{1}, 32))
	if _, err := v.Open(stored.PasswordEnc, aad(c.ID, "password")); err == nil || strings.Contains(stored.PasswordEnc, "secret-1") {
		t.Fatal("version non liée à l'historique")
	}
	// Restauration : compte et secrets reviennent, la version courante prend sa place.
	if code := e.do("POST", first+"/restore", nil, &c); code != 200 || c.Username != "ancien" || c.Domain != "LAB" || c.Notes != "" {
		t.Fatalf("restauration : %d %+v", code, c)
	}
	if e.secret(path, "password") != "secret-1" {
		t.Fatal("mot de passe non restauré")
	}
	h = e.history(c.ID)
	if len(h) != 1 || h[0].Username != "nouveau" || e.secret(path+"/history/"+h[0].ID, "password") != "secret-2" {
		t.Fatalf("après restauration : %+v", h)
	}
	if code := e.do("POST", first+"/restore", nil, nil); code != http.StatusNotFound {
		t.Fatalf("version déjà restaurée : %d", code)
	}
	// Dix versions au plus.
	for i := range 14 {
		save(map[string]any{"password": fmt.Sprintf("secret-r%d", i)})
	}
	h = e.history(c.ID)
	if len(h) != store.MaxCredentialVersions || e.secret(path+"/history/"+h[0].ID, "password") != "secret-r12" || e.secret(path+"/history/"+h[9].ID, "password") != "secret-r3" {
		t.Fatalf("rotation : %d", len(h))
	}
	// Une version ne se lit que par son identifiant.
	var other store.Credential
	e.do("POST", "/api/credentials", map[string]any{"name": "autre", "password": "x"}, &other)
	if code := e.do("POST", "/api/credentials/"+other.ID+"/history/"+h[0].ID+"/reveal", map[string]string{"field": "password"}, nil); code != http.StatusNotFound {
		t.Fatalf("version lue par un autre identifiant : %d", code)
	}
	if code := e.do("POST", path+"/history/"+h[0].ID+"/reveal", map[string]string{"field": "notes"}, nil); code != http.StatusBadRequest {
		t.Fatalf("champ inconnu : %d", code)
	}
	if code := e.do("DELETE", path+"/history", nil, nil); code != http.StatusNoContent || len(e.history(c.ID)) != 0 {
		t.Fatalf("purge : %d", code)
	}
	save(map[string]any{"password": "dernier"})
	// En corbeille, l'historique est gardé mais illisible ; vidée, il disparaît.
	e.do("DELETE", path, nil, nil)
	if code := e.do("GET", path+"/history", nil, nil); code != http.StatusNotFound {
		t.Fatalf("historique lisible depuis la corbeille : %d", code)
	}
	if n, err := e.st.EmptyTrash(ctx); err != nil || n != 1 {
		t.Fatalf("corbeille : %d, %v", n, err)
	}
	if n, _ := e.st.PurgeCredentialVersions(ctx, c.ID); n != 0 {
		t.Fatal("historique gardé après la suppression de l'identifiant")
	}

	events, _ := e.st.ListAudit(ctx, 1000)
	actions := map[string]int{}
	for _, ev := range events {
		actions[ev.Action]++
		if strings.Contains(ev.Detail+ev.Target, "secret-") {
			t.Fatalf("secret dans le journal : %+v", ev)
		}
	}
	if actions["credential.history.reveal"] != 4 || actions["credential.history.restore"] != 1 || actions["credential.history.purge"] != 1 {
		t.Fatalf("journal : %v", actions)
	}
}

func TestCredentialHistoryInBackups(t *testing.T) {
	ctx := context.Background()
	server := func(key byte) *Server {
		dir := t.TempDir()
		st, err := store.Open(filepath.Join(dir, "relay.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		v, _ := vault.New(bytes.Repeat([]byte{key}, 32))
		a, _ := auth.New(auth.Config{Mode: "dev", DevUser: "owner@local"})
		return New(Options{Store: st, Vault: v, Auth: a, DataDir: dir, AdminUsers: []string{"owner@local"}, RecordingsDir: filepath.Join(dir, "recordings")})
	}
	call := func(s *Server, method, path, body string, header ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Relay", "1")
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		return w
	}
	source, dest := server(1), server(2)
	sealed, _ := source.opt.Vault.Seal("secret-1", aad("cred", "password"))
	if _, err := source.opt.Store.SaveCredential(ctx, store.Credential{ID: "cred", Name: "compte-lab", PasswordEnc: sealed}); err != nil {
		t.Fatal(err)
	}
	if w := call(source, "PUT", "/api/credentials/cred", `{"name":"compte-lab","password":"secret-2"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	archive := call(source, "POST", "/api/backups/export", `{"password":"mot-de-passe"}`).Body.String()
	// L'autre serveur a une autre clé maître : l'historique est rechiffré.
	if w := call(dest, "POST", "/api/backups/restore", archive, "X-Backup-Password", base64.StdEncoding.EncodeToString([]byte("mot-de-passe"))); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	list, err := dest.opt.Store.ListCredentialVersions(ctx, "cred")
	if err != nil || len(list) != 1 {
		t.Fatal("historique perdu", list, err)
	}
	if w := call(dest, "POST", "/api/credentials/cred/history/"+list[0].ID+"/reveal", `{"field":"password"}`); !strings.Contains(w.Body.String(), `"secret-1"`) {
		t.Fatal("ancien secret illisible après restauration", w.Body)
	}
	// Archive d'avant l'historique : acceptée, l'historique est vidé.
	old, _ := source.opt.Store.Snapshot(ctx)
	old.Tables = slices.DeleteFunc(old.Tables, func(t store.SnapshotTable) bool { return t.Name == "credential_versions" })
	if err := source.opt.Store.RestoreSnapshot(ctx, old, nil); err != nil {
		t.Fatal(err)
	}
	if list, err := source.opt.Store.ListCredentialVersions(ctx, "cred"); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	old.Tables = old.Tables[1:]
	if err := source.opt.Store.RestoreSnapshot(ctx, old, nil); err == nil {
		t.Fatal("archive sans identifiants acceptée")
	}
	// Clé maître remplacée : un secret illisible peut être ressaisi.
	source.opt.Vault = dest.opt.Vault
	if w := call(source, "PUT", "/api/credentials/cred", `{"name":"compte-lab","password":"secret-3"}`); w.Code != 200 {
		t.Fatal("secret illisible impossible à remplacer", w.Code, w.Body)
	}
}
