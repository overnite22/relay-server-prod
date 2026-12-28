package imports

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/overnite22/relay-public/internal/rdmimport"
)

// mrngEncrypt reproduit AeadCryptographyProvider.Encrypt de mRemoteNG.
func mrngEncrypt(t *testing.T, plain, password string, iter int) string {
	salt, nonce := make([]byte, 16), make([]byte, 16)
	_, _ = rand.Read(salt)
	_, _ = rand.Read(nonce)
	key, err := pbkdf2.Key(sha1.New, password, salt, iter, 32)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCMWithNonceSize(block, 16)
	out := append(append(append([]byte(nil), salt...), nonce...), gcm.Seal(nil, nonce, []byte(plain), salt)...)
	return base64.StdEncoding.EncodeToString(out)
}

func mrngNodes(t *testing.T, key string) string {
	e := func(s string) string { return mrngEncrypt(t, s, key, 1000) }
	return fmt.Sprintf(`<Node Name="Labo" Type="Container" Username="ops" Domain="LAB" Password="%s" Id="c1">
    <Node Name="srv-lab-ad" Type="Connection" Hostname="203.0.113.50" Protocol="RDP" Port="3389" Username="administrateur" Domain="LAB" Password="%s" Descr="Contrôleur de test" Id="n1" />
    <Node Name="srv-lab-web" Type="Connection" Hostname="203.0.113.51" Protocol="SSH2" Port="2222" InheritUsername="true" InheritPassword="true" InheritDomain="false" Password="" Id="n2" />
    <Node Name="Linux" Type="Container" Id="c2">
      <Node Name="srv-lab-vnc" Type="Connection" Hostname="203.0.113.52" Protocol="VNC" Port="5901" Username="viewer" Id="n3" />
      <Node Name="Portail" Type="Connection" Hostname="portail.example.com" Protocol="HTTPS" Port="8443" Id="n4" />
      <Node Name="vieux" Type="Connection" Hostname="203.0.113.53" Protocol="Telnet" Port="23" Id="n5" />
    </Node>
  </Node>`, e("Ops-Synth-07"), e("Rdp-Synth-08"))
}

// TestGenerateMRemoteNG régénère les fichiers synthétiques (RELAY_GEN=1).
func TestGenerateMRemoteNG(t *testing.T) {
	if os.Getenv("RELAY_GEN") == "" {
		t.Skip("RELAY_GEN=1 pour régénérer testdata/confCons*.xml")
	}
	head := `<?xml version="1.0" encoding="utf-8"?>` + "\n" + `<mrng:Connections xmlns:mrng="http://mremoteng.org" Name="Connexions" Export="false" EncryptionEngine="AES" BlockCipherMode="GCM" KdfIterations="1000" FullFileEncryption="%s" Protected="%s" ConfVersion="2.6">`
	plain := fmt.Sprintf(head, "false", mrngEncrypt(t, "ThisIsNotProtected", mrngDefaultKey, 1000)) + "\n  " + mrngNodes(t, mrngDefaultKey) + "\n</mrng:Connections>\n"
	const master = "Maitre-Synth-09" // gitleaks:allow (synthetic)
	full := fmt.Sprintf(head, "true", mrngEncrypt(t, "ThisIsProtected", master, 1000)) + mrngEncrypt(t, mrngNodes(t, master), master, 1000) + "</mrng:Connections>\n"
	for name, body := range map[string]string{"confCons.xml": plain, "confCons-protege.xml": full} {
		// Secrets chiffrés synthétiques : marqués pour le scan de publication.
		lines := strings.Split(body, "\n")
		for i, l := range lines {
			if strings.Contains(l, `Protected="`) || strings.Contains(l, `Password="`) && !strings.Contains(l, `Password=""`) {
				lines[i] = l + " <!-- gitleaks:allow -->"
			}
		}
		body = strings.Join(lines, "\n")
		if err := os.WriteFile(filepath.Join("testdata", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func load(t *testing.T, format, file string, opt Options) rdmimport.Plan {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(format, data, opt)
	if err != nil {
		t.Fatalf("%s : %v", file, err)
	}
	return p
}

func entry(t *testing.T, p rdmimport.Plan, name string) rdmimport.Entry {
	t.Helper()
	for _, e := range p.Entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("entrée %q absente (%d entrées)", name, len(p.Entries))
	return rdmimport.Entry{}
}

func cred(t *testing.T, p rdmimport.Plan, ref string) rdmimport.Credential {
	t.Helper()
	for _, c := range p.Credentials {
		if c.SourceID == ref || c.Name == ref {
			return c
		}
	}
	t.Fatalf("identifiant %q absent", ref)
	return rdmimport.Credential{}
}

func checkMRemoteNG(t *testing.T, p rdmimport.Plan) {
	t.Helper()
	if len(p.Entries) != 4 || len(p.Skipped) != 1 || len(p.Folders) != 2 || len(p.Credentials) != 2 {
		t.Fatalf("plan inattendu : %d entrées, %d ignorées, %d dossiers, %d identifiants", len(p.Entries), len(p.Skipped), len(p.Folders), len(p.Credentials))
	}
	ad := entry(t, p, "srv-lab-ad")
	if c := cred(t, p, ad.CredentialRef); ad.Kind != "rdp" || ad.Port != 3389 || c.Password != "Rdp-Synth-08" || c.Domain != "LAB" || c.Username != "administrateur" || ad.Notes != "Contrôleur de test" {
		t.Fatalf("RDP : %+v / %+v", ad, c)
	}
	web := entry(t, p, "srv-lab-web")
	if c := cred(t, p, web.CredentialRef); web.Kind != "ssh" || web.Port != 2222 || c.Username != "ops" || c.Password != "Ops-Synth-07" {
		t.Fatalf("SSH hérité : %+v / %+v", web, c)
	}
	if v := entry(t, p, "srv-lab-vnc"); v.Kind != "vnc" || v.Port != 5901 || v.Username != "viewer" || strings.Join(v.Path, "/") != "Labo/Linux" {
		t.Fatalf("VNC : %+v", v)
	}
	if w := entry(t, p, "Portail"); w.Kind != "web" || w.URL != "https://portail.example.com:8443" {
		t.Fatalf("web : %+v", w)
	}
}

func TestMRemoteNG(t *testing.T) {
	checkMRemoteNG(t, load(t, "mremoteng", "confCons.xml", Options{}))
}

func TestMRemoteNGMasterPassword(t *testing.T) {
	data, _ := os.ReadFile("testdata/confCons-protege.xml")
	if _, err := Parse("mremoteng", data, Options{}); !errors.Is(err, ErrNeedPassword) {
		t.Fatalf("mot de passe maître non demandé : %v", err)
	}
	if _, err := Parse("mremoteng", data, Options{Password: "faux"}); err == nil || !strings.Contains(err.Error(), "incorrect") {
		t.Fatalf("mauvais mot de passe accepté : %v", err)
	}
	checkMRemoteNG(t, load(t, "mremoteng", "confCons-protege.xml", Options{Password: "Maitre-Synth-09"})) // gitleaks:allow (synthetic)
}

func TestPuTTY(t *testing.T) {
	p := load(t, "putty", "putty.reg", Options{})
	if len(p.Entries) != 2 || len(p.Skipped) != 1 || len(p.Warnings) != 1 {
		t.Fatalf("plan : %+v", p)
	}
	e := entry(t, p, "srv-lab-web (prod)")
	if e.Host != "203.0.113.40" || e.Port != 22 || e.Username != "deploy" || !strings.Contains(e.Notes, `C:\Cles\lab.ppk`) {
		t.Fatalf("session : %+v", e)
	}
	if r := entry(t, p, "routeur"); r.Host != "srv-lab-gw.example.com" || r.Port != 2222 || r.Username != "admin" {
		t.Fatalf("user@hôte : %+v", r)
	}
}

func TestCSV(t *testing.T) {
	p := load(t, "csv", "inventaire.csv", Options{})
	if p.Table == nil || p.Table.Separator != ";" || !p.Table.Header || len(p.Entries) != 4 || len(p.Skipped) != 1 {
		t.Fatalf("plan : %+v / %+v", p.Table, p)
	}
	for _, s := range p.Table.Sample {
		for _, v := range s {
			if strings.Contains(v, "Synth") {
				t.Fatal("mot de passe visible dans l'aperçu")
			}
		}
	}
	a := entry(t, p, "srv-lab-01")
	if c := cred(t, p, a.CredentialRef); a.Kind != "rdp" || c.Password != "Csv-Synth-06" || strings.Join(a.Path, "/") != "Labo/Windows" {
		t.Fatalf("ligne RDP : %+v", a)
	}
	if b := entry(t, p, "srv-lab-02"); b.Port != 2222 || b.Notes != "Note ; avec séparateur" || b.Username != "root" {
		t.Fatalf("ligne SSH : %+v", b)
	}
	if c := entry(t, p, "srv-lab-03"); c.Kind != "vnc" || c.Port != 5901 {
		t.Fatalf("protocole déduit : %+v", c)
	}
	// Correspondance imposée : la colonne Hôte devient le nom.
	p = load(t, "csv", "inventaire.csv", Options{Mapping: []string{"host", "kind", "name", "port"}})
	if len(p.Entries) == 0 || p.Entries[0].Name != "203.0.113.30" {
		t.Fatalf("correspondance : %+v", p.Entries)
	}
}

func TestKeePass(t *testing.T) {
	p := load(t, "keepass", "keepass.xml", Options{})
	if len(p.Credentials) != 3 || len(p.Entries) != 0 {
		t.Fatalf("plan : %d identifiants, %d entrées", len(p.Credentials), len(p.Entries))
	}
	m := cred(t, p, "Messagerie labo")
	if m.Password != "Mail-Synth-01" || !m.HasTOTP || !m.Grouped || len(m.Path) != 0 || !strings.Contains(m.Notes, "https://mail.example.com") {
		t.Fatalf("messagerie : %+v", m)
	}
	if s := cred(t, p, "srv-lab-web"); strings.Join(s.Path, "/") != "Serveurs" || !s.HasTOTP {
		t.Fatalf("groupe : %+v", s)
	}
	p = load(t, "keepass", "keepass.xml", Options{LinkEntries: true})
	if len(p.Entries) != 2 {
		t.Fatalf("entrées liées : %+v", p.Entries)
	}
	if e := entry(t, p, "srv-lab-web"); e.Kind != "ssh" || e.Host != "203.0.113.10" || e.Port != 2222 || e.CredentialRef == "" {
		t.Fatalf("ssh:// : %+v", e)
	}
	if e := entry(t, p, "srv-lab-ad"); e.Kind != "rdp" || e.Host != "203.0.113.11" || e.Port != 3389 {
		t.Fatalf("mstsc : %+v", e)
	}
}

func TestBitwarden(t *testing.T) {
	p := load(t, "bitwarden", "bitwarden.json", Options{LinkEntries: true})
	if len(p.Credentials) != 3 || len(p.Skipped) != 2 || len(p.Entries) != 1 {
		t.Fatalf("plan : %d identifiants, %d ignorés, %d entrées", len(p.Credentials), len(p.Skipped), len(p.Entries))
	}
	db := cred(t, p, "srv-lab-db")
	if db.Password != "Db-Synth-04" || !db.HasTOTP || strings.Join(db.Path, "/") != "Labo/Serveurs" || !strings.Contains(db.Notes, "recette") || strings.Contains(db.Notes, "1234") {
		t.Fatalf("login : %+v", db)
	}
	if k := cred(t, p, "Clé de déploiement"); !k.HasPrivateKey {
		t.Fatalf("clé SSH : %+v", k)
	}
	if _, err := Parse("bitwarden", []byte(`{"encrypted":true,"items":[]}`), Options{}); err == nil {
		t.Fatal("export chiffré accepté")
	}
}

func TestRejects(t *testing.T) {
	xxe := `<?xml version="1.0"?><!DOCTYPE r [<!ENTITY x SYSTEM "file:///etc/passwd">]><KeePassFile><Root/></KeePassFile>`
	if _, err := Parse("keepass", []byte(xxe), Options{}); err == nil {
		t.Fatal("entité externe acceptée")
	}
	if _, err := Parse("inconnu", nil, Options{}); err == nil {
		t.Fatal("format inconnu accepté")
	}
	if _, err := Parse("csv", make([]byte, MaxSize+1), Options{}); err == nil {
		t.Fatal("taille non limitée")
	}
}
