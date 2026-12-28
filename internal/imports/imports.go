// Package imports lit les formats d'import autres que Remote Desktop Manager
// (mRemoteNG, sessions PuTTY, CSV générique, KeePass 2, Bitwarden) et les
// traduit dans le plan commun de rdmimport : même aperçu, même application.
//
// Les fichiers sont analysés en mémoire et jamais conservés ; les secrets
// qu'ils contiennent ne sortent du plan que vers le coffre (champs json:"-").
package imports

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/overnite22/relay-public/internal/rdmimport"
	"github.com/overnite22/relay-public/internal/store"
	"github.com/overnite22/relay-public/internal/totp"
)

// MaxSize est la taille maximale d'un fichier importé.
const MaxSize = 32 << 20

// Formats associe chaque format à son libellé (dossier racine par défaut).
var Formats = map[string]string{
	"rdm":       "Remote Desktop Manager",
	"mremoteng": "mRemoteNG",
	"putty":     "PuTTY",
	"csv":       "CSV",
	"keepass":   "KeePass",
	"bitwarden": "Bitwarden",
}

// Options règle l'analyse selon le format.
type Options struct {
	Password    string   // mRemoteNG : mot de passe maître du fichier
	Separator   string   // CSV : séparateur ("" = détection)
	Header      string   // CSV : "yes", "no" ou "" (détection)
	Mapping     []string // CSV : champ Relay par colonne (nil = détection)
	LinkEntries bool     // KeePass/Bitwarden : créer les entrées de connexion liées
}

// ErrNeedPassword signale un fichier protégé par un mot de passe maître.
var ErrNeedPassword = errors.New("fichier protégé par un mot de passe maître : saisissez-le")

// Parse analyse data selon format.
func Parse(format string, data []byte, opt Options) (rdmimport.Plan, error) {
	if len(data) > MaxSize {
		return rdmimport.Plan{}, errors.New("fichier trop volumineux (32 Mo maximum)")
	}
	var p rdmimport.Plan
	var err error
	switch format {
	case "", "rdm":
		format = "rdm"
		p, err = rdmimport.Parse(bytes.NewReader(data))
	case "mremoteng":
		p, err = parseMRemoteNG(data, opt.Password)
	case "putty":
		p, err = parsePuTTY(data)
	case "csv":
		p, err = parseCSV(data, opt)
	case "keepass":
		p, err = parseKeePass(data, opt.LinkEntries)
	case "bitwarden":
		p, err = parseBitwarden(data, opt.LinkEntries)
	default:
		return p, fmt.Errorf("format d'import inconnu : %s", format)
	}
	p.Format = format
	// Listes toujours présentes dans le JSON (jamais null).
	if p.Folders == nil {
		p.Folders = []rdmimport.Folder{}
	}
	if p.Entries == nil {
		p.Entries = []rdmimport.Entry{}
	}
	if p.Credentials == nil {
		p.Credentials = []rdmimport.Credential{}
	}
	if p.Skipped == nil {
		p.Skipped = []rdmimport.Skipped{}
	}
	if p.Warnings == nil {
		p.Warnings = []string{}
	}
	if p.Table != nil && p.Table.Sample == nil {
		p.Table.Sample = [][]string{}
	}
	return p, err
}

// ---------- Outils communs ----------

// text décode un fichier texte : UTF-16 (BOM), UTF-8 (BOM facultatif) ou,
// à défaut, Windows-1252/Latin-1.
func text(b []byte) string {
	switch {
	case len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE, len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF:
		be := b[0] == 0xFE
		b = b[2:]
		u := make([]uint16, len(b)/2)
		for i := range u {
			if be {
				u[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
			} else {
				u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
			}
		}
		return string(utf16.Decode(u))
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:])
	case utf8.Valid(b):
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// xnode est un élément XML générique (avec attributs).
type xnode struct {
	Name     string
	Attr     map[string]string
	Text     string
	Children []*xnode
}

func (n *xnode) child(name string) *xnode {
	for _, c := range n.Children {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

func (n *xnode) text(name string) string {
	if c := n.child(name); c != nil {
		return strings.TrimSpace(c.Text)
	}
	return ""
}

// parseX lit un document XML. encoding/xml ne résout aucune entité externe
// ni DTD : un fichier piégé (XXE, « billion laughs ») échoue ou reste inerte.
func parseX(data []byte) (*xnode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	var stack []*xnode
	var root *xnode
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("XML invalide : %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xnode{Name: t.Name.Local, Attr: map[string]string{}}
			for _, a := range t.Attr {
				n.Attr[a.Name.Local] = a.Value
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, errors.New("XML invalide : plusieurs racines")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, n)
			}
			stack = append(stack, n)
			if len(stack) > 128 {
				return nil, errors.New("XML trop profond")
			}
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(t)
			}
		case xml.Directive:
			if bytes.Contains(bytes.ToUpper(t), []byte("ENTITY")) {
				return nil, errors.New("XML refusé : déclaration d'entités interdite")
			}
		}
	}
	if root == nil {
		return nil, errors.New("fichier vide")
	}
	return root, nil
}

// creds déduplique les identifiants créés à partir de couples
// utilisateur/domaine/mot de passe portés par les entrées.
type creds struct {
	p     *rdmimport.Plan
	byKey map[string]string
	names map[string]int
}

func newCreds(p *rdmimport.Plan) *creds {
	return &creds{p: p, byKey: map[string]string{}, names: map[string]int{}}
}

// add renvoie la référence de l'identifiant (créé au besoin) ; "" si aucun
// mot de passe.
func (c *creds) add(user, domain, password string) string {
	if password == "" {
		return ""
	}
	key := strings.ToLower(user) + "\x00" + strings.ToLower(domain) + "\x00" + password
	if ref, ok := c.byKey[key]; ok {
		return ref
	}
	name := user
	if domain != "" {
		name = domain + `\` + user
	}
	if name == "" {
		name = "Mot de passe importé"
	}
	if n := c.names[strings.ToLower(name)]; n > 0 {
		c.names[strings.ToLower(name)] = n + 1
		name = fmt.Sprintf("%s (%d)", name, n+1)
	} else {
		c.names[strings.ToLower(name)] = 1
	}
	ref := fmt.Sprintf("cred-%d", len(c.p.Credentials)+1)
	c.p.Credentials = append(c.p.Credentials, rdmimport.Credential{SourceID: ref, Name: name, Username: user, Domain: domain,
		Password: password, HasClear: true})
	c.byKey[key] = ref
	return ref
}

// folders enregistre chaque chemin (et ses parents) une seule fois.
type folders struct {
	p    *rdmimport.Plan
	seen map[string]bool
}

func (f *folders) add(path []string) {
	if f.seen == nil {
		f.seen = map[string]bool{}
	}
	for i := 1; i <= len(path); i++ {
		k := strings.Join(path[:i], "\x00")
		if !f.seen[k] {
			f.seen[k] = true
			f.p.Folders = append(f.p.Folders, rdmimport.Folder{Path: append([]string(nil), path[:i]...)})
		}
	}
}

// splitFolder découpe « A/B/C » ou « A\B\C ».
func splitFolder(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// splitHostPort sépare « hôte:port » (IPv6 entre crochets acceptée).
func splitHostPort(s string) (string, int) {
	s = strings.TrimSpace(s)
	if h, p, err := net.SplitHostPort(s); err == nil {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
			return h, n
		}
	}
	return strings.Trim(s, "[]"), 0
}

// kindFor traduit un nom de protocole ; "" si non pris en charge.
func kindFor(proto string) string {
	switch strings.ToLower(strings.TrimSpace(proto)) {
	case "rdp", "mstsc", "rdpconfigured", "remote desktop":
		return store.KindRDP
	case "ssh", "ssh1", "ssh2", "sftp", "putty":
		return store.KindSSH
	case "vnc", "rfb":
		return store.KindVNC
	case "web", "http", "https", "url", "lien", "link":
		return store.KindWeb
	}
	return ""
}

// kindByPort déduit un protocole d'un port connu.
func kindByPort(port int) string {
	switch {
	case port == 22:
		return store.KindSSH
	case port == 3389:
		return store.KindRDP
	case port >= 5900 && port <= 5999:
		return store.KindVNC
	case port == 80 || port == 443 || port == 8080 || port == 8443:
		return store.KindWeb
	}
	return ""
}

// target reconnaît une cible de connexion dans une URL de gestionnaire de
// mots de passe : ssh://, rdp://, vnc://, cmd://mstsc /v:hôte, ou un
// « hôte:port » nu sur un port connu. Les sites web ne créent pas d'entrée.
func target(raw string) (kind, host string, port int, user string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	low := strings.ToLower(raw)
	if strings.HasPrefix(low, "cmd://") && strings.Contains(low, "mstsc") {
		for _, f := range strings.Fields(raw) {
			if lf := strings.ToLower(f); strings.HasPrefix(lf, "/v:") {
				host, port = splitHostPort(strings.Trim(f[3:], `"`))
				return store.KindRDP, host, port, "", host != ""
			}
		}
		return
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" && u.Host != "" {
		k := map[string]string{"ssh": store.KindSSH, "sftp": store.KindSSH, "rdp": store.KindRDP, "vnc": store.KindVNC}[strings.ToLower(u.Scheme)]
		if k == "" {
			return
		}
		port, _ = strconv.Atoi(u.Port())
		if u.User != nil {
			user = u.User.Username()
		}
		return k, u.Hostname(), port, user, u.Hostname() != ""
	}
	if strings.ContainsAny(raw, "/ @") {
		return
	}
	if h, p := splitHostPort(raw); p > 0 && h != "" {
		if k := kindByPort(p); k != "" && k != store.KindWeb {
			return k, h, p, "", true
		}
	}
	return
}

// cleanTOTP valide un secret TOTP (base32 ou otpauth://) ; "" si invalide.
func cleanTOTP(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if _, err := totp.Parse(s); err != nil {
		return ""
	}
	return s
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

func defaultPort(kind string, port int) int {
	if port > 0 && port < 65536 {
		return port
	}
	return store.DefaultPort(kind)
}
