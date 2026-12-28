package imports

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/overnite22/relay-public/internal/rdmimport"
	"github.com/overnite22/relay-public/internal/store"
)

// CSVFields : champs Relay qu'une colonne CSV peut alimenter.
var CSVFields = []string{"name", "kind", "host", "port", "username", "password", "domain", "folder", "notes", "url"}

// Noms de colonnes reconnus (minuscules, sans accents ni espaces).
var csvSynonyms = map[string]string{
	"nom": "name", "name": "name", "title": "name", "titre": "name", "label": "name", "entree": "name", "session": "name",
	"protocole": "kind", "protocol": "kind", "type": "kind", "kind": "kind",
	"hote": "host", "host": "host", "hostname": "host", "serveur": "host", "server": "host", "adresse": "host", "address": "host",
	"ip": "host", "computer": "host", "ordinateur": "host", "machine": "host",
	"port":        "port",
	"utilisateur": "username", "user": "username", "username": "username", "login": "username", "compte": "username", "account": "username",
	"motdepasse": "password", "password": "password", "pass": "password", "pwd": "password", "secret": "password",
	"domaine": "domain", "domain": "domain",
	"dossier": "folder", "folder": "folder", "groupe": "folder", "group": "folder", "chemin": "folder", "path": "folder",
	"notes": "notes", "note": "notes", "description": "notes", "descr": "notes", "commentaire": "notes", "comment": "notes",
	"url": "url", "uri": "url", "lien": "url", "link": "url",
}

const maxCSVRows = 50_000

func normHeader(s string) string {
	r := strings.NewReplacer("é", "e", "è", "e", "ê", "e", "ô", "o", "î", "i", "à", "a", " ", "", "_", "", "-", "", "'", "")
	return r.Replace(strings.ToLower(strings.TrimSpace(s)))
}

// detectSeparator choisit le séparateur le plus fréquent de la première ligne.
func detectSeparator(s string) rune {
	line, _, _ := strings.Cut(s, "\n")
	best, n := ',', -1
	for _, c := range []rune{';', ',', '\t', '|'} {
		if k := strings.Count(line, string(c)); k > n {
			best, n = c, k
		}
	}
	return best
}

// unformula retire l'apostrophe ajoutée par l'export pour neutraliser les
// formules de tableur (=, +, -, @).
func unformula(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@\t\r", rune(s[1])) {
		return s[1:]
	}
	return s
}

func parseCSV(data []byte, opt Options) (rdmimport.Plan, error) {
	var p rdmimport.Plan
	src := text(data)
	sep := detectSeparator(src)
	switch opt.Separator {
	case "":
	case "\\t", "tab":
		sep = '\t'
	default:
		sep = []rune(opt.Separator)[0]
	}
	rd := csv.NewReader(strings.NewReader(src))
	rd.Comma, rd.LazyQuotes, rd.FieldsPerRecord, rd.TrimLeadingSpace = sep, true, -1, true
	var rows [][]string
	for {
		rec, err := rd.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return p, fmt.Errorf("CSV invalide : %w", err)
		}
		if len(rows) >= maxCSVRows {
			return p, fmt.Errorf("CSV trop long (%d lignes maximum)", maxCSVRows)
		}
		empty := true
		for i := range rec {
			rec[i] = unformula(strings.TrimSpace(rec[i]))
			empty = empty && rec[i] == ""
		}
		if !empty {
			rows = append(rows, rec)
		}
	}
	if len(rows) == 0 {
		return p, errors.New("fichier CSV vide")
	}
	ncol := 0
	for _, r := range rows {
		ncol = max(ncol, len(r))
	}
	// En-tête : au moins deux noms de colonnes reconnus (ou un seul sur une
	// colonne unique), sauf choix explicite.
	known := 0
	for _, c := range rows[0] {
		if csvSynonyms[normHeader(c)] != "" {
			known++
		}
	}
	header := known >= 2 || (ncol == 1 && known == 1)
	switch opt.Header {
	case "yes":
		header = true
	case "no":
		header = false
	}
	t := &rdmimport.Table{Separator: string(sep), Header: header, Columns: make([]string, ncol), Mapping: make([]string, ncol)}
	used := map[string]bool{}
	for i := range ncol {
		t.Columns[i] = fmt.Sprintf("Colonne %d", i+1)
		if header && i < len(rows[0]) && rows[0][i] != "" {
			t.Columns[i] = rows[0][i]
			if f := csvSynonyms[normHeader(rows[0][i])]; f != "" && !used[f] {
				t.Mapping[i], used[f] = f, true
			}
		}
	}
	if !header && ncol >= 2 {
		t.Mapping[0], t.Mapping[1] = "name", "host"
	}
	if opt.Mapping != nil {
		for i := range t.Mapping {
			t.Mapping[i] = ""
			if i < len(opt.Mapping) && strings.Contains(","+strings.Join(CSVFields, ",")+",", ","+opt.Mapping[i]+",") {
				t.Mapping[i] = opt.Mapping[i]
			}
		}
	}
	if header {
		rows = rows[1:]
	}
	p.Table = t
	for i, r := range rows {
		if i >= 5 {
			break
		}
		s := make([]string, ncol)
		for j := range ncol {
			if j < len(r) {
				s[j] = r[j]
				if t.Mapping[j] == "password" && s[j] != "" {
					s[j] = "••••••"
				}
			}
		}
		t.Sample = append(t.Sample, s)
	}
	cs := newCreds(&p)
	fs := &folders{p: &p}
	guessed := 0
	for n, r := range rows {
		get := func(f string) string {
			for j, m := range t.Mapping {
				if m == f && j < len(r) {
					return r[j]
				}
			}
			return ""
		}
		host, port := get("host"), 0
		if v, err := strconv.Atoi(get("port")); err == nil {
			port = v
		} else if h, pp := splitHostPort(host); pp > 0 {
			host, port = h, pp
		}
		u := get("url")
		name := firstNonEmpty(get("name"), host, u, fmt.Sprintf("Ligne %d", n+1))
		proto := get("kind")
		kind := kindFor(proto)
		if proto == "" {
			if kind = kindByPort(port); kind == "" {
				kind = store.KindSSH
				if u != "" && host == "" {
					kind = store.KindWeb
				}
			}
			guessed++
		} else if kind == "" {
			p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: name, Type: proto, Reason: "protocole non pris en charge"})
			continue
		}
		e := rdmimport.Entry{Name: name, Kind: kind, Host: host, URL: u, Notes: get("notes"), RDMType: "CSV"}
		if kind == store.KindWeb {
			if e.URL == "" && host != "" {
				e.URL = "https://" + host
			}
			e.Host = ""
			if e.URL == "" {
				p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: name, Type: proto, Reason: "URL absente"})
				continue
			}
		} else {
			if host == "" {
				p.Skipped = append(p.Skipped, rdmimport.Skipped{Name: name, Type: proto, Reason: "hôte absent"})
				continue
			}
			e.Port = defaultPort(kind, port)
		}
		e.Path = splitFolder(get("folder"))
		fs.add(e.Path)
		user, domain := get("username"), get("domain")
		if ref := cs.add(user, domain, get("password")); ref != "" {
			e.CredentialRef = ref
			e.Credential = p.Credentials[len(p.Credentials)-1].Name
			for _, c := range p.Credentials {
				if c.SourceID == ref {
					e.Credential = c.Name
				}
			}
		} else {
			e.Username = user
			if domain != "" && user != "" {
				e.Username = domain + `\` + user
			}
		}
		p.Entries = append(p.Entries, e)
	}
	if guessed > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%d ligne(s) sans protocole : déduit du port (SSH par défaut).", guessed))
	}
	return p, nil
}
