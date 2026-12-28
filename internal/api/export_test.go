package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/overnite22/relay-public/internal/auth"
	"github.com/overnite22/relay-public/internal/store"
	"github.com/overnite22/relay-public/internal/vault"
)

func importExportServer(t *testing.T, admins ...string) *Server {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, _ := vault.New(bytes.Repeat([]byte{7}, 32))
	a, _ := auth.New(auth.Config{Mode: "dev", DevUser: "owner@local"})
	return New(Options{Store: st, Vault: v, Auth: a, DataDir: dir, AdminUsers: admins})
}

func call(s *Server, method, path, body string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Relay", "1")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	out := httptest.NewRecorder()
	s.Handler().ServeHTTP(out, req)
	return out
}

func TestImportFormatsAndExport(t *testing.T) {
	s := importExportServer(t)
	data, _ := os.ReadFile("../imports/testdata/confCons-protege.xml")
	if out := call(s, "POST", "/api/import/mremoteng/preview", string(data)); out.Code != 400 || !strings.Contains(out.Body.String(), "mot de passe maître") {
		t.Fatalf("aperçu sans mot de passe : %d %s", out.Code, out.Body)
	}
	out := call(s, "POST", "/api/import/mremoteng/apply?folder=Labo", string(data), "X-Relay-Import-Password", "Maitre-Synth-09") // gitleaks:allow (synthetic)
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"entries":4`) {
		t.Fatalf("application : %d %s", out.Code, out.Body)
	}
	kp, _ := os.ReadFile("../imports/testdata/keepass.xml")
	if out := call(s, "POST", "/api/import/keepass/apply?link=1", string(kp)); out.Code != 200 {
		t.Fatalf("keepass : %d %s", out.Code, out.Body)
	}
	cs, _ := s.opt.Store.ListCredentials(context.Background())
	found := false
	for _, c := range cs {
		found = found || c.Name == "Import KeePass / Serveurs / srv-lab-web" && c.TOTPEnc != ""
	}
	if !found {
		t.Fatal("identifiant KeePass groupé absent")
	}
	ev, _ := s.opt.Store.ListAudit(context.Background(), 10)
	var log bytes.Buffer
	_ = json.NewEncoder(&log).Encode(ev)
	if !strings.Contains(log.String(), "import mremoteng : 4 entrée(s), 2 identifiant(s)") || strings.Contains(log.String(), "Synth") {
		t.Fatalf("audit : %s", log.String())
	}

	// Export sans secrets par défaut ; avec secrets : administrateurs seulement.
	out = call(s, "POST", "/api/export", `{"format":"json"}`)
	if out.Code != 200 || strings.Contains(out.Body.String(), "Synth") || !strings.Contains(out.Body.String(), "srv-lab-ad") {
		t.Fatalf("export json : %d", out.Code)
	}
	if out = call(s, "POST", "/api/export", `{"format":"csv","includeSecrets":true,"confirmSecrets":"EXPORTER"}`); out.Code != 403 {
		t.Fatalf("non-admin : %d", out.Code)
	}
	s.opt.AdminUsers = []string{"owner@local"}
	if out = call(s, "POST", "/api/export", `{"format":"csv","includeSecrets":true}`); out.Code != 400 {
		t.Fatalf("sans confirmation : %d", out.Code)
	}
	out = call(s, "POST", "/api/export", `{"format":"csv","includeSecrets":true,"confirmSecrets":"EXPORTER"}`)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "Rdp-Synth-08") || !strings.Contains(out.Body.String(), "Labo/Labo/Linux") {
		t.Fatalf("export csv : %d %s", out.Code, out.Body)
	}
	// Aller-retour : le CSV exporté se réimporte.
	if out = call(s, "POST", "/api/import/csv/preview", out.Body.String()); out.Code != 200 || !strings.Contains(out.Body.String(), `"name":"srv-lab-vnc"`) {
		t.Fatalf("réimport csv : %d %s", out.Code, out.Body)
	}
}
