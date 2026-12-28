package imports

import (
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/overnite22/relay-public/internal/rdmimport"
)

// pmItem est un élément de gestionnaire de mots de passe.
type pmItem struct {
	name, user, password, notes, totp, privateKey string
	urls                                          []string
	path                                          []string
}

// addItem ajoute l'identifiant et, si demandé, l'entrée de connexion liée.
func addItem(p *rdmimport.Plan, it pmItem, link bool, badTOTP *int) {
	name := firstNonEmpty(it.name, it.user, "Sans nom")
	ref := fmt.Sprintf("pm-%d", len(p.Credentials)+1)
	notes := it.notes
	if len(it.urls) > 0 {
		notes = strings.TrimSpace(notes + "\n\nURL : " + strings.Join(it.urls, "\nURL : "))
	}
	t := cleanTOTP(it.totp)
	if it.totp != "" && t == "" {
		*badTOTP++
	}
	p.Credentials = append(p.Credentials, rdmimport.Credential{SourceID: ref, Name: name, Username: it.user, Password: it.password,
		HasClear: it.password != "", PrivateKey: it.privateKey, HasPrivateKey: it.privateKey != "", Notes: notes,
		TOTP: t, HasTOTP: t != "", Path: it.path, Grouped: true})
	if !link {
		return
	}
	for _, u := range it.urls {
		kind, host, port, user, ok := target(u)
		if !ok {
			continue
		}
		p.Entries = append(p.Entries, rdmimport.Entry{Name: name, Kind: kind, Host: host, Port: defaultPort(kind, port),
			Path: it.path, CredentialRef: ref, Credential: name, Username: user, RDMType: "Lien"})
		return
	}
}

// ---------- KeePass 2 (export XML non chiffré) ----------

func parseKeePass(data []byte, link bool) (rdmimport.Plan, error) {
	var p rdmimport.Plan
	root, err := parseX([]byte(text(data)))
	if err != nil {
		return p, err
	}
	if !strings.EqualFold(root.Name, "KeePassFile") || root.child("Root") == nil {
		return p, errors.New("ce fichier n'est pas un export XML KeePass 2 (racine <KeePassFile> attendue)")
	}
	bin := ""
	if m := root.child("Meta"); m != nil {
		bin = m.text("RecycleBinUUID")
	}
	protected, badTOTP := 0, 0
	var walk func(g *xnode, path []string)
	walk = func(g *xnode, path []string) {
		for _, c := range g.Children {
			switch {
			case strings.EqualFold(c.Name, "Group"):
				if u := c.text("UUID"); u != "" && u == bin {
					continue
				}
				walk(c, append(append([]string(nil), path...), firstNonEmpty(c.text("Name"), "Groupe")))
			case strings.EqualFold(c.Name, "Entry"):
				s := map[string]string{}
				for _, f := range c.Children {
					if !strings.EqualFold(f.Name, "String") {
						continue
					}
					v := f.child("Value")
					if v == nil {
						continue
					}
					if strings.EqualFold(v.Attr["Protected"], "True") {
						protected++
						continue
					}
					s[f.text("Key")] = strings.TrimSpace(v.Text)
				}
				it := pmItem{name: s["Title"], user: s["UserName"], password: s["Password"], notes: s["Notes"], path: path}
				if u := s["URL"]; u != "" {
					it.urls = []string{u}
				}
				it.totp = keepassTOTP(s)
				addItem(&p, it, link, &badTOTP)
			}
		}
	}
	for _, g := range root.child("Root").Children {
		if strings.EqualFold(g.Name, "Group") {
			walk(g, nil) // le groupe racine porte le nom de la base : ignoré
		}
	}
	if protected > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d valeur(s) protégées illisibles : exportez depuis KeePass (Fichier → Exporter → KeePass XML 2.x), pas le XML interne.", protected))
	}
	if badTOTP > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d secret(s) TOTP non reconnus ignorés.", badTOTP))
	}
	return p, nil
}

// keepassTOTP reconnaît les champs TOTP de KeePass 2.47+, KeePassXC et
// du greffon TrayTOTP.
func keepassTOTP(s map[string]string) string {
	if v := firstNonEmpty(s["otp"], s["TOTP Seed"]); v != "" {
		return v
	}
	secret := s["TimeOtp-Secret-Base32"]
	if secret == "" {
		var raw []byte
		if v := s["TimeOtp-Secret-Hex"]; v != "" {
			raw, _ = hex.DecodeString(strings.ReplaceAll(v, " ", ""))
		} else if v := s["TimeOtp-Secret-Base64"]; v != "" {
			raw, _ = base64.StdEncoding.DecodeString(v)
		} else if v := s["TimeOtp-Secret"]; v != "" {
			raw = []byte(v)
		}
		if len(raw) == 0 {
			return ""
		}
		secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	}
	q := url.Values{"secret": {strings.ReplaceAll(secret, " ", "")}}
	if v := s["TimeOtp-Length"]; v != "" {
		q.Set("digits", v)
	}
	if v := s["TimeOtp-Period"]; v != "" {
		q.Set("period", v)
	}
	if v := s["TimeOtp-Algorithm"]; v != "" {
		q.Set("algorithm", strings.TrimPrefix(strings.ToUpper(strings.ReplaceAll(v, "-", "")), "HMAC"))
	}
	return "otpauth://totp/KeePass?" + q.Encode()
}

// ---------- Bitwarden / Vaultwarden (export JSON non chiffré) ----------

type bwExport struct {
	Encrypted   bool `json:"encrypted"`
	Folders     []struct{ ID, Name string }
	Collections []struct{ ID, Name string }
	Items       []struct {
		FolderID      string   `json:"folderId"`
		CollectionIDs []string `json:"collectionIds"`
		Type          int      `json:"type"`
		Name          string   `json:"name"`
		Notes         string   `json:"notes"`
		Login         *struct {
			Username string `json:"username"`
			Password string `json:"password"`
			TOTP     string `json:"totp"`
			URIs     []struct {
				URI string `json:"uri"`
			} `json:"uris"`
		} `json:"login"`
		SSHKey *struct {
			PrivateKey string `json:"privateKey"`
		} `json:"sshKey"`
		Fields []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
			Type  int    `json:"type"`
		} `json:"fields"`
	} `json:"items"`
}

var bwTypes = map[int]string{2: "note sécurisée", 3: "carte bancaire", 4: "identité"}

func parseBitwarden(data []byte, link bool) (rdmimport.Plan, error) {
	var p rdmimport.Plan
	var x bwExport
	if err := json.Unmarshal([]byte(text(data)), &x); err != nil {
		return p, fmt.Errorf("JSON invalide : %w", err)
	}
	if x.Encrypted {
		return p, errors.New("export Bitwarden chiffré : exportez au format « .json » non chiffré")
	}
	if x.Items == nil {
		return p, errors.New("ce fichier n'est pas un export JSON Bitwarden (champ « items » attendu)")
	}
	names := map[string]string{}
	for _, f := range x.Folders {
		names[f.ID] = f.Name
	}
	for _, c := range x.Collections {
		names[c.ID] = c.Name
	}
	badTOTP, hidden := 0, 0
	for _, it := range x.Items {
		folder := names[it.FolderID]
		if folder == "" && len(it.CollectionIDs) > 0 {
			folder = names[it.CollectionIDs[0]]
		}
		item := pmItem{name: it.Name, notes: it.Notes, path: splitFolder(folder)}
		switch {
		case it.Type == 1 && it.Login != nil:
			item.user, item.password, item.totp = it.Login.Username, it.Login.Password, it.Login.TOTP
			for _, u := range it.Login.URIs {
				if u.URI != "" {
					item.urls = append(item.urls, u.URI)
				}
			}
		case it.Type == 5 && it.SSHKey != nil:
			item.privateKey = it.SSHKey.PrivateKey
		default:
			p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: it.Name, Type: firstNonEmpty(bwTypes[it.Type], "élément"), Reason: "type non importé"})
			continue
		}
		var extra []string
		for _, f := range it.Fields {
			if f.Type == 1 { // champ masqué : jamais recopié en clair dans les notes
				hidden++
				continue
			}
			extra = append(extra, f.Name+" : "+f.Value)
		}
		if len(extra) > 0 {
			item.notes = strings.TrimSpace(item.notes + "\n\n" + strings.Join(extra, "\n"))
		}
		addItem(&p, item, link, &badTOTP)
	}
	if hidden > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d champ(s) personnalisé(s) masqué(s) non importé(s).", hidden))
	}
	if badTOTP > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d secret(s) TOTP non reconnus ignorés.", badTOTP))
	}
	return p, nil
}
