package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Historique des versions des entrées et des dossiers. À chaque modification,
// l'état précédent est conservé sans aucun secret : les identifiants n'y
// figurent que par référence, et les valeurs masquées (champs personnalisés
// masqués, mots de passe dans une URL ou un réglage) sont remplacées par un
// marqueur. Même logique que Relay Desktop (core/src/history.rs).

// MaxVersions est le nombre de versions conservées par élément.
const MaxVersions = 20

const historySchema = `
CREATE TABLE IF NOT EXISTS item_versions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	kind TEXT NOT NULL,
	item_id TEXT NOT NULL,
	at INTEGER NOT NULL,
	user TEXT NOT NULL DEFAULT '',
	by_sync INTEGER NOT NULL DEFAULT 0,
	changed TEXT NOT NULL DEFAULT '[]',
	data TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS item_versions_item ON item_versions(kind, item_id, id);
`

// Version est un état antérieur d'une entrée ou d'un dossier.
type Version struct {
	ID int64 `json:"id"`
	// At, User : date et auteur de la modification qui a remplacé cette version.
	At     time.Time `json:"at"`
	User   string    `json:"user"`
	BySync bool      `json:"bySync"`
	// Changed : libellés des champs changés par cette modification.
	Changed []string `json:"changed"`
	// Fields : comparaison champ par champ avec la version actuelle.
	Fields []VersionField `json:"fields"`
}

// VersionField compare un champ d'une version à la version actuelle.
type VersionField struct {
	Label   string `json:"label"`
	Old     string `json:"old"`
	Current string `json:"current"`
	Changed bool   `json:"changed"`
}

// itemState est l'état versionné d'un élément (Folder : dossier contenant).
type itemState struct {
	Name        string             `json:"name"`
	Folder      *string            `json:"folder"`
	Settings    json.RawMessage    `json:"settings"`
	Credentials map[string]*string `json:"credentials,omitempty"` // dossiers
	Kind        string             `json:"kind,omitempty"`        // entrées, comme les suivants
	Host        string             `json:"host,omitempty"`
	Port        int                `json:"port,omitempty"`
	URL         string             `json:"url,omitempty"`
	Username    string             `json:"username,omitempty"`
	Credential  *string            `json:"credential,omitempty"`
	Notes       string             `json:"notes,omitempty"`
	Favorite    bool               `json:"favorite,omitempty"`
}

func loadState(ctx context.Context, tx *sql.Tx, kind, id string) (itemState, error) {
	var st itemState
	var folder, cred sql.NullString
	var settings string
	var err error
	if kind == ItemEntry {
		err = tx.QueryRowContext(ctx, `SELECT name, folder_id, settings, kind, host, port, url, username, credential_id, notes, favorite FROM entries WHERE id = ?`, id).
			Scan(&st.Name, &folder, &settings, &st.Kind, &st.Host, &st.Port, &st.URL, &st.Username, &cred, &st.Notes, &st.Favorite)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT name, parent_id, settings FROM folders WHERE id = ?`, id).Scan(&st.Name, &folder, &settings)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil {
		return st, err
	}
	st.Folder, st.Credential, st.Settings = strPtr(folder), strPtr(cred), json.RawMessage(settings)
	if kind != ItemFolder {
		return st, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT kind, credential_id FROM folder_credentials WHERE folder_id = ?`, id)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	st.Credentials = map[string]*string{}
	for rows.Next() {
		var proto string
		if err := rows.Scan(&proto, &cred); err != nil {
			return st, err
		}
		st.Credentials[proto] = strPtr(cred)
	}
	return st, rows.Err()
}

// ---------- Valeurs masquées ----------

// secretKey reconnaît un réglage susceptible de contenir un secret.
var secretKey = regexp.MustCompile(`(?i)pass(word|wd|phrase)|motdepasse|secret|token|(private|api)_?key`)

func isSecretKey(k string) bool {
	// Sélecteur CSS du champ, pas un mot de passe.
	return k != "webPasswordSelector" && secretKey.MatchString(k)
}

const maskedKey = "$masked"

func isMasked(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	return json.Unmarshal(raw, &m) == nil && len(m) == 1 && string(m[maskedKey]) == "true"
}

// redactURL retire le mot de passe d'une URL (https://utilisateur:secret@hôte).
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, has := u.User.Password(); !has {
		return raw
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

func settingsMap(raw json.RawMessage) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &m)
	return m
}

type versionedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Hidden bool   `json:"hidden"`
	Masked bool   `json:"masked,omitempty"`
}

func customFields(m map[string]json.RawMessage) []versionedField {
	var f []versionedField
	_ = json.Unmarshal(m[settingsFields], &f)
	return f
}

func hiddenFields(st itemState) map[string]bool {
	out := map[string]bool{}
	for _, f := range customFields(settingsMap(st.Settings)) {
		if f.Hidden {
			out[f.Name] = true
		}
	}
	return out
}

// redact retire les secrets d'un état. hidden : noms des champs masqués, y
// compris ceux qui ne le sont devenus que par la suite.
func (st itemState) redact(hidden map[string]bool) itemState {
	st.URL = redactURL(st.URL)
	m := settingsMap(st.Settings)
	for k, v := range m {
		if isSecretKey(k) && string(v) != `""` && string(v) != "null" {
			m[k] = json.RawMessage(`{"` + maskedKey + `":true}`)
		}
	}
	if fields := customFields(m); len(fields) > 0 {
		for i, f := range fields {
			if f.Hidden || hidden[f.Name] {
				fields[i].Value, fields[i].Hidden, fields[i].Masked = "", true, true
			}
		}
		m[settingsFields], _ = json.Marshal(fields)
	}
	st.Settings, _ = json.Marshal(m)
	return st
}

// unredact complète une version avec les valeurs masquées de l'état actuel : un
// secret ne revient jamais de l'historique.
func (st itemState) unredact(cur itemState) itemState {
	if st.URL == redactURL(cur.URL) {
		st.URL = cur.URL
	}
	m, now := settingsMap(st.Settings), settingsMap(cur.Settings)
	for k, v := range m {
		if !isMasked(v) {
			continue
		}
		if keep, ok := now[k]; ok {
			m[k] = keep
		} else {
			delete(m, k)
		}
	}
	if fields := customFields(m); len(fields) > 0 {
		values := map[string]string{}
		for _, f := range customFields(now) {
			values[f.Name] = f.Value
		}
		for i, f := range fields {
			if f.Masked {
				fields[i].Value, fields[i].Masked = values[f.Name], false
			}
		}
		m[settingsFields], _ = json.Marshal(fields)
	}
	st.Settings, _ = json.Marshal(m)
	return st
}

// ---------- Champs comparés ----------

type stateField struct {
	label string
	raw   string // valeur comparée
	text  string // valeur affichée
	mask  bool   // valeur secrète : jamais affichée ni comparable à une version
}

// names traduit les références (dossiers, identifiants) en texte.
type names struct{ folders, credentials map[string]string }

func (n names) folder(id *string) string {
	if id == nil {
		return "(racine)"
	}
	if p, ok := n.folders[*id]; ok {
		return p
	}
	return "(dossier supprimé)"
}

func (n names) credential(id *string) string {
	if id == nil {
		return ""
	}
	if c, ok := n.credentials[*id]; ok {
		return c
	}
	return "(identifiant supprimé)"
}

// Libellés des réglages connus (mêmes textes dans Relay Desktop).
var settingLabels = map[string]string{
	"icon": "Icône", "color": "Couleur", settingsTags: "Étiquettes", "promptCredentials": "Identifiants demandés à l'ouverture",
	"credentialMode": "Mode d'identifiant", "security": "Sécurité RDP", "ignoreCert": "Ignorer le certificat", "keyboardLayout": "Clavier",
	"console": "Session d'administration", "disableAudio": "Son désactivé", "wallpaper": "Fond d'écran", "disableCopy": "Copie désactivée",
	"disablePaste": "Collage désactivé", "drive": "Lecteur partagé", "resolution": "Résolution", "width": "Largeur", "height": "Hauteur",
	"audioMode": "Son", "redirectPrinters": "Imprimantes", "gatewayUsage": "Passerelle RD", "gatewayHost": "Hôte de la passerelle",
	"gatewaySameCreds": "Passerelle : mêmes identifiants", "fontName": "Police", "fontSize": "Taille de police", "colorScheme": "Couleurs du terminal",
	"scrollback": "Lignes d'historique", "sftp": "Fichiers (SFTP)", "sftpRoot": "Dossier SFTP", "sendLocale": "Envoi de la langue",
	"charset": "Jeu de caractères", "colorDepth": "Profondeur de couleur", "readOnly": "Lecture seule", "cursor": "Curseur",
	"sourceId": "Source Proxmox", "node": "Nœud Proxmox", "vmid": "VMID", "type": "Type d'invité",
	"tunnels":             "Tunnels SSH",
	"mac":                 "Adresse MAC",
	"wolBroadcast":        "Diffusion du réveil",
	"relayRoute":          "Passage par le serveur Relay",
	"wakeBeforeOpen":      "Réveil avant l'ouverture",
	"webOpen":             "Ouverture de la page",
	"webAutoFill":         "Remplissage automatique",
	"webUserSelector":     "Sélecteur du champ utilisateur",
	"webPasswordSelector": "Sélecteur du champ mot de passe",
	"webPrivate":          "Session privée",
	"certSha256":          "Empreinte du certificat",
}

func settingText(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case bool:
		return yesNo(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		parts := make([]string, 0, len(v))
		for _, x := range v {
			s, ok := x.(string)
			if !ok {
				return string(raw)
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, ", ")
	}
	return string(raw)
}

// tunnelsText résume les tunnels SSH, un par ligne (même texte que Relay Desktop).
func tunnelsText(raw json.RawMessage) string {
	var list []struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		ListenHost string `json:"listenHost"`
		ListenPort int    `json:"listenPort"`
		DestHost   string `json:"destHost"`
		DestPort   int    `json:"destPort"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return string(raw)
	}
	lines := make([]string, 0, len(list))
	for _, t := range list {
		host := strings.Trim(strings.TrimSpace(t.ListenHost), "[]")
		switch host {
		case "", "localhost":
			host = "127.0.0.1"
		case "*":
			host = "0.0.0.0"
		}
		text := host + " (port automatique)"
		if t.ListenPort > 0 {
			text = net.JoinHostPort(host, strconv.Itoa(t.ListenPort))
		}
		dest := net.JoinHostPort(strings.Trim(strings.TrimSpace(t.DestHost), "[]"), strconv.Itoa(t.DestPort))
		switch t.Type {
		case "dynamic":
			text = "SOCKS5 " + text
		case "remote":
			text = "serveur " + text + " → " + dest
		default:
			text += " → " + dest
		}
		if t.Name != "" {
			text = t.Name + " : " + text
		}
		lines = append(lines, text)
	}
	return strings.Join(lines, "\n")
}

func yesNo(b bool) string {
	if b {
		return "Oui"
	}
	return "Non"
}

// canonical normalise un JSON (ordre des clés, espaces) avant comparaison.
func canonical(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

const maskedText = "•••••• (masqué)"

// fields énumère les champs d'un état, dans l'ordre d'affichage.
func (st itemState) fields(kind string, n names) []stateField {
	ref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	add := func(out []stateField, label, value string) []stateField {
		return append(out, stateField{label: label, raw: value, text: value})
	}
	out := add(nil, "Nom", st.Name)
	if kind == ItemFolder {
		out = append(out, stateField{label: "Dossier parent", raw: ref(st.Folder), text: n.folder(st.Folder)})
		for _, p := range []string{KindRDP, KindSSH, KindVNC, KindWeb} {
			id, ok := st.Credentials[p]
			f := stateField{label: "Identifiant " + strings.ToUpper(p) + " par défaut", raw: "=" + ref(id), text: n.credential(id)}
			if !ok {
				f.raw = ""
			} else if id == nil {
				f.text = "(aucun)"
			}
			out = append(out, f)
		}
	} else {
		port := ""
		if st.Port > 0 {
			port = strconv.Itoa(st.Port)
		}
		out = append(out, stateField{label: "Dossier", raw: ref(st.Folder), text: n.folder(st.Folder)})
		out = add(out, "Type", strings.ToUpper(st.Kind))
		out = add(out, "Hôte", st.Host)
		out = add(out, "Port", port)
		out = append(out, stateField{label: "URL", raw: st.URL, text: redactURL(st.URL)})
		out = add(out, "Utilisateur", st.Username)
		out = append(out, stateField{label: "Identifiant", raw: ref(st.Credential), text: n.credential(st.Credential)})
		out = add(out, "Favori", yesNo(st.Favorite))
		out = add(out, "Notes", st.Notes)
	}
	m := settingsMap(st.Settings)
	for _, f := range customFields(m) {
		sf := stateField{label: "Champ « " + f.Name + " »", raw: strconv.FormatBool(f.Hidden) + f.Value, text: f.Value}
		if f.Hidden {
			sf.text, sf.mask = maskedText, true
		}
		out = append(out, sf)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if k != settingsFields {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		label := settingLabels[k]
		if label == "" {
			label = "Réglage « " + k + " »"
		}
		sf := stateField{label: label, raw: canonical(m[k]), text: settingText(m[k])}
		if k == "tunnels" {
			sf.text = tunnelsText(m[k])
		}
		if isSecretKey(k) {
			sf.text, sf.mask = maskedText, true
		}
		out = append(out, sf)
	}
	return out
}

// compare rapproche deux états champ par champ. stored : a sort de l'historique,
// ses valeurs masquées ne sont pas comparables.
func compare(kind string, a, b itemState, n names, stored bool) []VersionField {
	left, right := a.fields(kind, n), b.fields(kind, n)
	byLabel := map[string]stateField{}
	for _, f := range right {
		byLabel[f.label] = f
	}
	if stored {
		// Un mot de passe retiré de l'URL n'est pas un changement.
		b.URL = redactURL(b.URL)
		for _, f := range b.fields(kind, n) {
			if f.label == "URL" {
				byLabel[f.label] = f
			}
		}
	}
	seen := map[string]bool{}
	out := []VersionField{}
	for _, l := range left {
		if seen[l.label] {
			continue
		}
		seen[l.label] = true
		r, ok := byLabel[l.label]
		f := VersionField{Label: l.label, Old: l.text, Current: r.text, Changed: !ok || l.raw != r.raw}
		if ok && stored && (l.mask || r.mask) {
			f.Old, f.Current, f.Changed = maskedText, maskedText, false
		}
		out = append(out, f)
	}
	for _, r := range right {
		if !seen[r.label] {
			seen[r.label] = true
			out = append(out, VersionField{Label: r.label, Current: r.text, Changed: true})
		}
	}
	return out
}

func changedLabels(fields []VersionField) []string {
	out := []string{}
	for _, f := range fields {
		if f.Changed {
			out = append(out, f.Label)
		}
	}
	return out
}

// ---------- Enregistrement ----------

// tracked exécute une mise à jour en gardant l'état précédent de l'élément.
func (s *Store) tracked(ctx context.Context, kind, id string, update func(tx *sql.Tx) error) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		old, err := loadState(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		if err := update(tx); err != nil {
			return err
		}
		cur, err := loadState(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		return recordVersion(ctx, tx, kind, id, old, cur)
	})
}

func recordVersion(ctx context.Context, tx *sql.Tx, kind, id string, old, cur itemState) error {
	labels := changedLabels(compare(kind, old, cur, names{}, false))
	if len(labels) == 0 {
		return nil
	}
	who := actorOf(ctx)
	hidden := hiddenFields(cur)
	if who.sync {
		// Passages successifs de la synchronisation : une seule version, celle
		// d'avant le premier, pour ne pas chasser les modifications manuelles.
		var last int64
		var bySync bool
		var data string
		err := tx.QueryRowContext(ctx, `SELECT id, by_sync, data FROM item_versions WHERE kind = ? AND item_id = ? ORDER BY id DESC LIMIT 1`, kind, id).Scan(&last, &bySync, &data)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var first itemState
		if err == nil && bySync && json.Unmarshal([]byte(data), &first) == nil {
			labels = changedLabels(compare(kind, first, cur, names{}, true))
			if len(labels) == 0 {
				_, err = tx.ExecContext(ctx, `DELETE FROM item_versions WHERE id = ?`, last)
				return err
			}
			summary, _ := json.Marshal(labels)
			_, err = tx.ExecContext(ctx, `UPDATE item_versions SET at = ?, user = ?, changed = ? WHERE id = ?`, now(), who.name, string(summary), last)
			return err
		}
	}
	summary, _ := json.Marshal(labels)
	data, err := json.Marshal(old.redact(hidden))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO item_versions (kind, item_id, at, user, by_sync, changed, data) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		kind, id, now(), who.name, b2i(who.sync), string(summary), string(data)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_versions WHERE kind = ? AND item_id = ? AND id NOT IN (SELECT id FROM item_versions WHERE kind = ? AND item_id = ? ORDER BY id DESC LIMIT ?)`,
		kind, id, kind, id, MaxVersions); err != nil {
		return err
	}
	before := hiddenFields(old)
	for name := range hidden {
		if !before[name] {
			return maskOlderVersions(ctx, tx, kind, id, hidden)
		}
	}
	return nil
}

// maskOlderVersions masque, dans les versions existantes, un champ que
// l'utilisateur vient de déclarer masqué.
func maskOlderVersions(ctx context.Context, tx *sql.Tx, kind, id string, hidden map[string]bool) error {
	states, err := readVersions(ctx, tx, kind, id)
	if err != nil {
		return err
	}
	for _, v := range states {
		data, err := json.Marshal(v.state.redact(hidden))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE item_versions SET data = ? WHERE id = ?`, string(data), v.ID); err != nil {
			return err
		}
	}
	return nil
}

// dropOrphanVersions supprime l'historique des éléments qui ne sont plus ni
// vivants, ni en corbeille.
func dropOrphanVersions(ctx context.Context, tx *sql.Tx) error {
	return execAll(ctx, tx, nil,
		`DELETE FROM item_versions WHERE kind = 'entry' AND item_id NOT IN (SELECT id FROM entries UNION SELECT id FROM trash_entries)`,
		`DELETE FROM item_versions WHERE kind = 'folder' AND item_id NOT IN (SELECT id FROM folders UNION SELECT id FROM trash_folders)`)
}

// ---------- Consultation et restauration ----------

type storedVersion struct {
	Version
	state itemState
}

func readVersions(ctx context.Context, tx *sql.Tx, kind, id string) ([]storedVersion, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, at, user, by_sync, changed, data FROM item_versions WHERE kind = ? AND item_id = ? ORDER BY id DESC`, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []storedVersion
	for rows.Next() {
		var v storedVersion
		var at int64
		var changed, data string
		if err := rows.Scan(&v.ID, &at, &v.User, &v.BySync, &changed, &data); err != nil {
			return nil, err
		}
		v.At = ts(at)
		if json.Unmarshal([]byte(changed), &v.Changed) != nil || v.Changed == nil {
			v.Changed = []string{}
		}
		if err := json.Unmarshal([]byte(data), &v.state); err != nil {
			return nil, fmt.Errorf("version illisible : %w", err)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func loadNames(ctx context.Context, tx *sql.Tx) (names, error) {
	n := names{folders: map[string]string{}, credentials: map[string]string{}}
	type node struct {
		name   string
		parent sql.NullString
	}
	nodes := map[string]node{}
	rows, err := tx.QueryContext(ctx, `SELECT id, name, parent_id FROM folders`)
	if err != nil {
		return n, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var x node
		if err := rows.Scan(&id, &x.name, &x.parent); err != nil {
			return n, err
		}
		nodes[id] = x
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	rows.Close()
	for id := range nodes {
		var parts []string
		cur := sql.NullString{String: id, Valid: true}
		for depth := 0; cur.Valid && depth < 256; depth++ {
			x := nodes[cur.String]
			parts = append([]string{x.name}, parts...)
			cur = x.parent
		}
		n.folders[id] = strings.Join(parts, " / ")
	}
	if err := scanNames(ctx, tx, n.folders, `SELECT id, name || ' (en corbeille)' FROM trash_folders`); err != nil {
		return n, err
	}
	return n, scanNames(ctx, tx, n.credentials, `SELECT id, name FROM credentials UNION ALL SELECT id, name || ' (en corbeille)' FROM trash_credentials`)
}

func scanNames(ctx context.Context, tx *sql.Tx, into map[string]string, query string) error {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		into[id] = name
	}
	return rows.Err()
}

// ListVersions renvoie les versions antérieures d'une entrée ou d'un dossier, de
// la plus récente à la plus ancienne, comparées à la version actuelle.
func (s *Store) ListVersions(ctx context.Context, kind, id string) ([]Version, error) {
	out := []Version{}
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := loadState(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		stored, err := readVersions(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		n, err := loadNames(ctx, tx)
		if err != nil {
			return err
		}
		for _, v := range stored {
			v.Fields = compare(kind, v.state, cur, n, true)
			out = append(out, v.Version)
		}
		return nil
	})
	return out, err
}

// versionState relit une version, complétée des valeurs masquées actuelles.
func (s *Store) versionState(ctx context.Context, kind, id string, version int64) (st itemState, at time.Time, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		cur, err := loadState(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		stored, err := readVersions(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		for _, v := range stored {
			if v.ID != version {
				continue
			}
			st, at = v.state.unredact(cur), v.At
			// Références disparues depuis : dossier actuel, aucun identifiant.
			if st.Folder != nil && !exists(ctx, tx, "folders", *st.Folder) {
				st.Folder = cur.Folder
			}
			if st.Credential != nil && !exists(ctx, tx, "credentials", *st.Credential) {
				st.Credential = nil
			}
			for proto, c := range st.Credentials {
				if c != nil && !exists(ctx, tx, "credentials", *c) {
					delete(st.Credentials, proto)
				}
			}
			return nil
		}
		return ErrNotFound
	})
	return st, at, err
}

func exists(ctx context.Context, tx *sql.Tx, table, id string) bool {
	var one int
	return tx.QueryRowContext(ctx, `SELECT 1 FROM `+quoted(table)+` WHERE id = ?`, id).Scan(&one) == nil
}

// RestoreEntryVersion remet une entrée dans un état antérieur ; l'état actuel
// devient lui-même une version.
func (s *Store) RestoreEntryVersion(ctx context.Context, id string, version int64) (Entry, time.Time, error) {
	st, at, err := s.versionState(ctx, ItemEntry, id, version)
	if err != nil {
		return Entry{}, at, err
	}
	e, err := s.SaveEntry(ctx, Entry{ID: id, FolderID: st.Folder, Name: st.Name, Kind: st.Kind, Host: st.Host, Port: st.Port, URL: st.URL,
		Username: st.Username, CredentialID: st.Credential, Settings: st.Settings, Notes: st.Notes, Favorite: st.Favorite})
	return e, at, err
}

// RestoreFolderVersion : même chose pour un dossier (nom, emplacement, icône,
// couleur et identifiants par défaut).
func (s *Store) RestoreFolderVersion(ctx context.Context, id string, version int64) (Folder, time.Time, error) {
	st, at, err := s.versionState(ctx, ItemFolder, id, version)
	if err != nil {
		return Folder{}, at, err
	}
	if s.checkParent(ctx, id, st.Folder) != nil {
		// L'ancien parent est devenu un sous-dossier : on ne déplace pas.
		f, err := s.getFolder(ctx, id)
		if err != nil {
			return f, at, err
		}
		st.Folder = f.ParentID
	}
	err = s.tracked(ctx, ItemFolder, id, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE folders SET parent_id = ?, name = ?, settings = ?, updated_at = ? WHERE id = ?`,
			nullable(st.Folder), st.Name, string(st.Settings), now(), id); err != nil {
			return err
		}
		return replaceFolderCredentials(ctx, tx, id, st.Credentials)
	})
	if err != nil {
		return Folder{}, at, err
	}
	f, err := s.getFolder(ctx, id)
	if err == nil {
		f.Credentials, err = s.folderCredentials(ctx, id)
	}
	return f, at, err
}

func replaceFolderCredentials(ctx context.Context, tx *sql.Tx, id string, values map[string]*string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM folder_credentials WHERE folder_id = ?`, id); err != nil {
		return err
	}
	for kind, credential := range values {
		if _, err := tx.ExecContext(ctx, `INSERT INTO folder_credentials (folder_id, kind, credential_id) VALUES (?, ?, ?)`, id, kind, nullable(credential)); err != nil {
			return err
		}
	}
	return nil
}
