package store

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Organisation des entrées et des dossiers (façon Remote Desktop Manager) :
// étiquettes, champs personnalisés, icône, couleur et saisie des identifiants
// à l'ouverture. Ces réglages vivent dans settings, partagé avec Relay Desktop ;
// seules ces clés sont vérifiées, les autres sont conservées telles quelles.

// EntryIcons liste les icônes Lucide proposées (mêmes noms que Relay Desktop).
var EntryIcons = map[string]bool{
	"server": true, "monitor": true, "laptop": true, "database": true, "hard-drive": true,
	"cloud": true, "globe": true, "router": true, "network": true, "shield": true,
	"lock": true, "printer": true, "terminal": true, "box": true, "cpu": true,
	"wifi": true, "building": true, "house": true, "star": true, "zap": true,
}

// CustomField est un champ personnalisé d'une entrée. Hidden masque la valeur à
// l'affichage : ce n'est pas un secret chiffré (le coffre sert à cela).
type CustomField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Hidden bool   `json:"hidden"`
}

const (
	maxTags        = 32
	maxTagLen      = 40
	maxFields      = 50
	maxFieldName   = 64
	maxFieldValue  = 2000
	settingsTags   = "tags"
	settingsFields = "customFields"
)

var colorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// NormalizeTags nettoie une liste d'étiquettes : espaces retirés, vides et
// doublons (sans tenir compte de la casse) supprimés, ordre conservé.
func NormalizeTags(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.Join(strings.Fields(t), " ")
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		if utf8.RuneCountInString(t) > maxTagLen {
			return nil, ErrInvalid{"étiquette trop longue (40 caractères au plus)"}
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	if len(out) > maxTags {
		return nil, ErrInvalid{"32 étiquettes au plus par entrée"}
	}
	return out, nil
}

// normalizeOrganization vérifie et normalise les clés d'organisation d'un objet
// settings. Sans aucune de ces clés, raw est renvoyé inchangé.
func normalizeOrganization(raw json.RawMessage, folder bool) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return raw, ErrInvalid{"paramètres avancés invalides (objet JSON attendu)"}
	}
	keys := []string{"icon", "color"}
	if !folder {
		keys = append(keys, settingsTags, settingsFields, "promptCredentials")
	}
	touched := false
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		touched = true
		if string(v) == "null" {
			delete(m, k)
			continue
		}
		var err error
		switch k {
		case "icon":
			var s string
			if json.Unmarshal(v, &s) != nil || (s != "" && !EntryIcons[s]) {
				return raw, ErrInvalid{"icône inconnue"}
			}
			err = setOrDelete(m, k, s, s == "")
		case "color":
			var s string
			if json.Unmarshal(v, &s) != nil {
				return raw, ErrInvalid{"couleur invalide (#rrggbb attendu)"}
			}
			s = strings.ToLower(strings.TrimSpace(s))
			if s != "" && !colorRe.MatchString(s) {
				return raw, ErrInvalid{"couleur invalide (#rrggbb attendu)"}
			}
			err = setOrDelete(m, k, s, s == "")
		case "promptCredentials":
			var b bool
			if json.Unmarshal(v, &b) != nil {
				return raw, ErrInvalid{"promptCredentials doit être un booléen"}
			}
			err = setOrDelete(m, k, b, !b)
		case settingsTags:
			var tags []string
			if json.Unmarshal(v, &tags) != nil {
				return raw, ErrInvalid{"étiquettes invalides (liste de textes attendue)"}
			}
			if tags, err = NormalizeTags(tags); err != nil {
				return raw, err
			}
			err = setOrDelete(m, k, tags, len(tags) == 0)
		case settingsFields:
			var fields []CustomField
			if json.Unmarshal(v, &fields) != nil {
				return raw, ErrInvalid{"champs personnalisés invalides"}
			}
			if fields, err = normalizeFields(fields); err != nil {
				return raw, err
			}
			err = setOrDelete(m, k, fields, len(fields) == 0)
		}
		if err != nil {
			return raw, err
		}
	}
	if !touched {
		return raw, nil
	}
	out, err := json.Marshal(m)
	return out, err
}

func normalizeFields(in []CustomField) ([]CustomField, error) {
	if len(in) > maxFields {
		return nil, ErrInvalid{"50 champs personnalisés au plus"}
	}
	out := make([]CustomField, 0, len(in))
	for _, f := range in {
		f.Name = strings.TrimSpace(f.Name)
		if f.Name == "" && f.Value == "" {
			continue
		}
		if f.Name == "" {
			return nil, ErrInvalid{"un champ personnalisé doit avoir un nom"}
		}
		if utf8.RuneCountInString(f.Name) > maxFieldName || utf8.RuneCountInString(f.Value) > maxFieldValue {
			return nil, ErrInvalid{"champ personnalisé trop long"}
		}
		out = append(out, f)
	}
	return out, nil
}

func setOrDelete(m map[string]json.RawMessage, k string, v any, del bool) error {
	if del {
		delete(m, k)
		return nil
	}
	b, err := json.Marshal(v)
	if err == nil {
		m[k] = b
	}
	return err
}

// migrateFolderSettings ajoute la colonne settings aux dossiers (bases antérieures).
func migrateFolderSettings(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(folders)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		found = found || name == "settings"
	}
	rows.Close()
	if found {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE folders ADD COLUMN settings TEXT NOT NULL DEFAULT '{}'`)
	return err
}
