package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/overnite22/relay-public/internal/store"
)

// isAdmin : export des secrets réservé aux personnes qui gèrent les sauvegardes
// (administrateur local ou RELAY_ADMIN_USERS), jamais à un jeton d'appareil.
func (s *Server) isAdmin(r *http.Request) bool { return s.canManageBackups(r) }

// Inventaire exporté (JSON). Les secrets n'y figurent que sur demande
// explicite d'un administrateur.
type invFolder struct {
	ID          string             `json:"id"`
	ParentID    *string            `json:"parentId"`
	Name        string             `json:"name"`
	Path        []string           `json:"path"`
	Credentials map[string]*string `json:"credentials,omitempty"`
}

type invEntry struct {
	ID           string          `json:"id"`
	FolderID     *string         `json:"folderId"`
	Path         []string        `json:"path"`
	Name         string          `json:"name"`
	Kind         string          `json:"kind"`
	Host         string          `json:"host"`
	Port         int             `json:"port"`
	URL          string          `json:"url"`
	Username     string          `json:"username"`
	CredentialID *string         `json:"credentialId"`
	Credential   string          `json:"credential"`
	Settings     json.RawMessage `json:"settings,omitempty"`
	Notes        string          `json:"notes"`
	Favorite     bool            `json:"favorite"`
}

type invCredential struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Username      string `json:"username"`
	Domain        string `json:"domain"`
	Notes         string `json:"notes"`
	HasPassword   bool   `json:"hasPassword"`
	HasPrivateKey bool   `json:"hasPrivateKey"`
	HasPassphrase bool   `json:"hasPassphrase"`
	HasTOTP       bool   `json:"hasTotp"`
	Password      string `json:"password,omitempty"`
	PrivateKey    string `json:"privateKey,omitempty"`
	Passphrase    string `json:"passphrase,omitempty"`
	TOTP          string `json:"totp,omitempty"`
}

type inventory struct {
	Format          string          `json:"format"`
	Version         int             `json:"version"`
	ExportedAt      time.Time       `json:"exportedAt"`
	IncludesSecrets bool            `json:"includesSecrets"`
	Folders         []invFolder     `json:"folders"`
	Entries         []invEntry      `json:"entries"`
	Credentials     []invCredential `json:"credentials"`
}

// noFormula neutralise les formules de tableur (=, +, -, @) ; l'import CSV
// retire cette apostrophe.
func noFormula(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (s *Server) exportInventory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Format         string `json:"format"`
		IncludeSecrets bool   `json:"includeSecrets"`
		ConfirmSecrets string `json:"confirmSecrets"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.Format != "csv" && in.Format != "json" {
		s.fail(w, r, store.ErrInvalid{Msg: "format d'export inconnu (csv ou json)"})
		return
	}
	if in.IncludeSecrets && !s.isAdmin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "export des mots de passe réservé aux administrateurs (RELAY_ADMIN_USERS ou administrateur local)"})
		return
	}
	if in.IncludeSecrets && in.ConfirmSecrets != "EXPORTER" {
		s.fail(w, r, store.ErrInvalid{Msg: "confirmation requise pour exporter les mots de passe en clair"})
		return
	}
	inv, err := s.buildInventory(r, in.IncludeSecrets)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var body []byte
	ctype := "application/json"
	if in.Format == "json" {
		body, err = json.MarshalIndent(inv, "", "  ")
	} else {
		ctype = "text/csv; charset=utf-8"
		body, err = inventoryCSV(inv)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	mode := "sans mots de passe"
	if in.IncludeSecrets {
		mode = "AVEC mots de passe"
	}
	s.audit(r, "export."+in.Format, "Relay", fmt.Sprintf("export %s : %d entrée(s), %d identifiant(s), %s", in.Format, len(inv.Entries), len(inv.Credentials), mode))
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="relay-inventaire-%s.%s"`, time.Now().Format("20060102-1504"), in.Format))
	_, _ = w.Write(body)
}

func (s *Server) buildInventory(r *http.Request, secrets bool) (inventory, error) {
	ctx := r.Context()
	inv := inventory{Format: "relay-inventory", Version: 1, ExportedAt: time.Now().UTC(), IncludesSecrets: secrets,
		Folders: []invFolder{}, Entries: []invEntry{}, Credentials: []invCredential{}}
	folders, err := s.opt.Store.ListFolders(ctx)
	if err != nil {
		return inv, err
	}
	byID := map[string]store.Folder{}
	for _, f := range folders {
		byID[f.ID] = f
	}
	pathOf := func(id *string) []string {
		var out []string
		for seen := 0; id != nil && seen < 256; seen++ {
			f, ok := byID[*id]
			if !ok {
				break
			}
			out = append([]string{f.Name}, out...)
			id = f.ParentID
		}
		if out == nil {
			out = []string{}
		}
		return out
	}
	for _, f := range folders {
		inv.Folders = append(inv.Folders, invFolder{ID: f.ID, ParentID: f.ParentID, Name: f.Name, Path: pathOf(&f.ID), Credentials: f.Credentials})
	}
	creds, err := s.opt.Store.ListCredentials(ctx)
	if err != nil {
		return inv, err
	}
	names := map[string]string{}
	for _, c := range creds {
		names[c.ID] = c.Name
		ic := invCredential{ID: c.ID, Name: c.Name, Username: c.Username, Domain: c.Domain, Notes: c.Notes,
			HasPassword: c.PasswordEnc != "", HasPrivateKey: c.PrivateKeyEnc != "", HasPassphrase: c.PassphraseEnc != "", HasTOTP: c.TOTPEnc != ""}
		if secrets {
			for _, f := range []struct {
				enc   string
				dst   *string
				field string
			}{{c.PasswordEnc, &ic.Password, "password"}, {c.PrivateKeyEnc, &ic.PrivateKey, "privateKey"},
				{c.PassphraseEnc, &ic.Passphrase, "passphrase"}, {c.TOTPEnc, &ic.TOTP, "totp"}} {
				if f.enc == "" {
					continue
				}
				if *f.dst, err = s.opt.Vault.Open(f.enc, aad(c.ID, f.field)); err != nil {
					return inv, fmt.Errorf("identifiant %s : %w", c.Name, err)
				}
			}
		}
		inv.Credentials = append(inv.Credentials, ic)
	}
	entries, err := s.opt.Store.ListEntries(ctx)
	if err != nil {
		return inv, err
	}
	for _, e := range entries {
		ie := invEntry{ID: e.ID, FolderID: e.FolderID, Path: pathOf(e.FolderID), Name: e.Name, Kind: e.Kind, Host: e.Host, Port: e.Port,
			URL: e.URL, Username: e.Username, CredentialID: e.CredentialID, Settings: e.Settings, Notes: e.Notes, Favorite: e.Favorite}
		if e.CredentialID != nil {
			ie.Credential = names[*e.CredentialID]
		}
		inv.Entries = append(inv.Entries, ie)
	}
	return inv, nil
}

// inventoryCSV : une ligne par entrée, colonnes relues par l'import CSV.
func inventoryCSV(inv inventory) ([]byte, error) {
	creds := map[string]invCredential{}
	for _, c := range inv.Credentials {
		creds[c.ID] = c
	}
	var b bytes.Buffer
	b.WriteString("\uFEFF") // BOM : accents corrects dans Excel
	cw := csv.NewWriter(&b)
	cw.Comma = ';'
	head := []string{"Nom", "Protocole", "Hôte", "Port", "Utilisateur", "Domaine", "Dossier", "URL", "Identifiant", "Notes", "Réglages"}
	if inv.IncludesSecrets {
		head = append(head, "Mot de passe")
	}
	if err := cw.Write(head); err != nil {
		return nil, err
	}
	for _, e := range inv.Entries {
		var c invCredential
		if e.CredentialID != nil {
			c = creds[*e.CredentialID]
		}
		port := ""
		if e.Port > 0 {
			port = strconv.Itoa(e.Port)
		}
		settings := string(e.Settings)
		if settings == "null" || settings == "{}" {
			settings = ""
		}
		row := []string{e.Name, e.Kind, e.Host, port, firstNonEmptyStr(e.Username, c.Username), c.Domain, strings.Join(e.Path, "/"),
			e.URL, e.Credential, e.Notes, settings}
		if inv.IncludesSecrets {
			row = append(row, c.Password)
		}
		for i := range row {
			row[i] = noFormula(row[i])
		}
		if err := cw.Write(row); err != nil {
			return nil, err
		}
	}
	cw.Flush()
	return b.Bytes(), cw.Error()
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
