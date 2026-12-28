package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/overnite22/relay-public/internal/auth"
	"github.com/overnite22/relay-public/internal/store"
	"github.com/overnite22/relay-public/internal/vault"
)

// Identifiants saisis à l'ouverture : validation stricte, substitution dans la
// configuration guacd, aucune trace en base.
func TestConnectWithPromptedCredentials(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v, _ := vault.New(bytes.Repeat([]byte{1}, 32))
	a, _ := auth.New(auth.Config{Mode: "dev", DevUser: "moi@example.com"})
	s := New(Options{Store: st, Vault: v, Auth: a, GuacdAddr: "127.0.0.1:1"})
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	post := func(path string, body any) (int, map[string]string) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Relay", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		out := map[string]string{}
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}
	en, err := st.SaveEntry(t.Context(), store.Entry{Name: "srv", Kind: "rdp", Host: "203.0.113.10", Username: "preset",
		Settings: json.RawMessage(`{"promptCredentials":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/entries/" + en.ID + "/connect"
	for _, bad := range []map[string]any{
		{"username": "a\nb", "password": "x"},
		{"username": "", "password": ""},
		{"username": "u", "password": "x", "extra": 1},
	} {
		if code, _ := post(path, map[string]any{"credentials": bad}); code != http.StatusBadRequest {
			t.Fatalf("%v accepté (%d)", bad, code)
		}
	}
	code, out := post(path, map[string]any{"width": 800, "height": 600, "credentials": map[string]string{"username": "typed", "password": "s3cret", "domain": "CORP"}})
	if code != 200 {
		t.Fatal(code, out)
	}
	p, ok := s.tokens.take(out["token"], "moi@example.com")
	if !ok || !p.prompted {
		t.Fatal("jeton absent ou non marqué")
	}
	if p.cfg.Params["username"] != "typed" || p.cfg.Params["password"] != "s3cret" || p.cfg.Params["domain"] != "CORP" {
		t.Fatalf("identifiants non appliqués : %v", p.cfg.Params["username"])
	}
	got, _ := st.GetEntry(t.Context(), en.ID)
	if got.Username != "preset" {
		t.Fatal("l'entrée ne doit pas être modifiée")
	}
	events, _ := st.ListAudit(t.Context(), 100)
	for _, ev := range events {
		if bytes.Contains([]byte(ev.Detail+ev.Target), []byte("s3cret")) {
			t.Fatal("mot de passe dans l'audit")
		}
	}
}
