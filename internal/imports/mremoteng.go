package imports

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/overnite22/relay-public/internal/rdmimport"
	"github.com/overnite22/relay-public/internal/store"
)

// Clé par défaut de mRemoteNG, utilisée quand le fichier n'a pas de mot de
// passe maître.
const mrngDefaultKey = "mR3m"

// Budget de dérivation PBKDF2 (itérations × secrets) : chaque secret
// mRemoteNG a son propre sel, un fichier piégé ne doit pas bloquer le serveur.
const mrngKDFBudget = 60_000_000

// mrngCrypto déchiffre les secrets mRemoteNG (format AeadCryptographyProvider
// : base64(sel[16] | nonce[16] | chiffré | tag[16]), clé AES-256 dérivée par
// PBKDF2-HMAC-SHA1 du mot de passe et du sel, sel en données associées).
type mrngCrypto struct {
	iter   int
	budget int
}

func (c *mrngCrypto) decrypt(b64, password string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) < 16+16+16 {
		return "", errors.New("secret mRemoteNG illisible")
	}
	if c.budget -= c.iter; c.budget < 0 {
		return "", errors.New("fichier mRemoteNG trop coûteux à déchiffrer (trop de secrets ou d'itérations)")
	}
	salt, nonce, ct := raw[:16], raw[16:32], raw[32:]
	key, err := pbkdf2.Key(sha1.New, password, salt, c.iter, 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, 16)
	if err != nil {
		return "", err
	}
	pt, err := gcm.Open(nil, nonce, ct, salt)
	if err != nil {
		return "", errors.New("déchiffrement impossible")
	}
	return string(pt), nil
}

func parseMRemoteNG(data []byte, password string) (rdmimport.Plan, error) {
	var p rdmimport.Plan
	root, err := parseX([]byte(text(data)))
	if err != nil {
		return p, err
	}
	if !strings.EqualFold(root.Name, "Connections") {
		return p, errors.New("ce fichier n'est pas un confCons.xml mRemoteNG (racine <Connections> attendue)")
	}
	ver, _ := strconv.ParseFloat(root.Attr["ConfVersion"], 64)
	if ver < 2.6 {
		return p, errors.New("fichier mRemoteNG trop ancien (ConfVersion < 2.6) : ouvrez-le puis réenregistrez-le avec mRemoteNG 1.76 ou plus récent")
	}
	if e, m := root.Attr["EncryptionEngine"], root.Attr["BlockCipherMode"]; (e != "" && !strings.EqualFold(e, "AES")) || (m != "" && !strings.EqualFold(m, "GCM")) {
		return p, fmt.Errorf("chiffrement %s/%s non pris en charge : choisissez AES/GCM dans les options de mRemoteNG", e, m)
	}
	cr := &mrngCrypto{iter: 1000, budget: mrngKDFBudget}
	if s := root.Attr["KdfIterations"]; s != "" {
		if cr.iter, err = strconv.Atoi(s); err != nil || cr.iter < 1 || cr.iter > 1_000_000 {
			return p, errors.New("KdfIterations invalide")
		}
	}
	// Protected : « ThisIsNotProtected » chiffré avec la clé par défaut, sinon
	// une valeur chiffrée avec le mot de passe maître.
	key := mrngDefaultKey
	if prot := root.Attr["Protected"]; prot != "" {
		if v, err := cr.decrypt(prot, mrngDefaultKey); err != nil || v != "ThisIsNotProtected" {
			if password == "" {
				return p, ErrNeedPassword
			}
			if _, err := cr.decrypt(prot, password); err != nil {
				return p, errors.New("mot de passe maître mRemoteNG incorrect")
			}
			key = password
		}
	}
	nodes := root.Children
	if strings.EqualFold(root.Attr["FullFileEncryption"], "true") {
		inner, err := cr.decrypt(root.Text, key)
		if err != nil {
			return p, errors.New("contenu chiffré du fichier mRemoteNG illisible")
		}
		wrap, err := parseX([]byte("<r>" + inner + "</r>"))
		if err != nil {
			return p, err
		}
		nodes = wrap.Children
	}
	cs := newCreds(&p)
	fs := &folders{p: &p}
	failed := 0
	type inherited struct{ user, domain, password string }
	var walk func(list []*xnode, path []string, parent inherited)
	walk = func(list []*xnode, path []string, parent inherited) {
		for _, n := range list {
			if !strings.EqualFold(n.Name, "Node") {
				continue
			}
			a := n.Attr
			pick := func(field, own string) string {
				if strings.EqualFold(a["Inherit"+field], "true") {
					switch field {
					case "Username":
						return parent.user
					case "Domain":
						return parent.domain
					case "Password":
						return parent.password
					}
				}
				return own
			}
			pw := ""
			if enc := a["Password"]; enc != "" && !strings.EqualFold(a["InheritPassword"], "true") {
				if v, err := cr.decrypt(enc, key); err == nil {
					pw = v
				} else {
					failed++
				}
			}
			cur := inherited{user: pick("Username", a["Username"]), domain: pick("Domain", a["Domain"]), password: pick("Password", pw)}
			name := firstNonEmpty(a["Name"], a["Hostname"], "Sans nom")
			if strings.EqualFold(a["Type"], "Container") {
				sub := append(append([]string(nil), path...), name)
				fs.add(sub)
				walk(n.Children, sub, cur)
				continue
			}
			proto := a["Protocol"]
			kind := kindFor(proto)
			if kind == "" {
				p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: name, Type: proto, Reason: "protocole non pris en charge"})
				continue
			}
			host, port := strings.TrimSpace(a["Hostname"]), 0
			if v, err := strconv.Atoi(a["Port"]); err == nil {
				port = v
			}
			if host == "" {
				p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: name, Type: proto, Reason: "hôte absent"})
				continue
			}
			e := rdmimport.Entry{Name: name, Kind: kind, Host: host, Path: path, Notes: strings.TrimSpace(a["Descr"]), RDMType: proto}
			if kind == store.KindWeb {
				scheme := strings.ToLower(proto)
				if scheme != "https" {
					scheme = "http"
				}
				e.Host = ""
				e.URL = scheme + "://" + host
				if port > 0 && !(scheme == "http" && port == 80) && !(scheme == "https" && port == 443) {
					e.URL += ":" + strconv.Itoa(port)
				}
			} else {
				e.Port = defaultPort(kind, port)
			}
			if ref := cs.add(cur.user, cur.domain, cur.password); ref != "" {
				e.CredentialRef = ref
				for _, c := range p.Credentials {
					if c.SourceID == ref {
						e.Credential = c.Name
					}
				}
			} else {
				e.Username = cur.user
				if cur.domain != "" && cur.user != "" && kind == store.KindRDP {
					e.Username = cur.domain + `\` + cur.user
				}
			}
			p.Entries = append(p.Entries, e)
			if len(n.Children) > 0 {
				walk(n.Children, path, cur)
			}
		}
	}
	walk(nodes, nil, inherited{})
	if failed > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d mot(s) de passe n'ont pas pu être déchiffrés : à ressaisir dans le coffre.", failed))
	}
	return p, nil
}
