package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Extraits de commandes : colonnes ajoutées aux commandes enregistrées. Les
// variables ({host}, {?Libellé}…) sont remplacées par les clients (web et
// Relay Desktop) ; le serveur stocke le texte tel quel.

const (
	maxSnippetName        = 200
	maxSnippetCategory    = 100
	maxSnippetDescription = 2000
	maxSnippetText        = 64 << 10
)

const savedCols = `id, name, command, sudo, description, category, enter, shortcut, created_at, updated_at`

// shortcutRe est la forme enregistrée d'un raccourci : « ctrl+shift+k », « alt+f5 ».
var shortcutRe = regexp.MustCompile(`^((ctrl|alt)\+shift\+[a-z]|((ctrl|alt)\+)?(shift\+)?f([1-9]|1[0-2]))$`)

func (c *SavedCommand) normalize() error {
	c.Name, c.Category, c.Description = clean(c.Name), clean(c.Category), clean(c.Description)
	c.Shortcut = strings.ToLower(clean(c.Shortcut))
	switch {
	case c.Name == "" || clean(c.Command) == "":
		return ErrInvalid{"le nom et la commande sont obligatoires"}
	case utf8.RuneCountInString(c.Name) > maxSnippetName:
		return ErrInvalid{"nom trop long (200 caractères au plus)"}
	case utf8.RuneCountInString(c.Category) > maxSnippetCategory:
		return ErrInvalid{"catégorie trop longue (100 caractères au plus)"}
	case utf8.RuneCountInString(c.Description) > maxSnippetDescription:
		return ErrInvalid{"description trop longue (2000 caractères au plus)"}
	case len(c.Command) > maxSnippetText:
		return ErrInvalid{"commande trop longue (64 Kio au plus)"}
	case c.Shortcut != "" && (!shortcutRe.MatchString(c.Shortcut) || !strings.Contains(c.Shortcut, "+")):
		return ErrInvalid{"raccourci invalide (ctrl+shift+k, alt+f5…)"}
	}
	return nil
}

func scanSaved(sc interface{ Scan(...any) error }) (SavedCommand, error) {
	var c SavedCommand
	var sudo, enter int
	var cr, up int64
	err := sc.Scan(&c.ID, &c.Name, &c.Command, &sudo, &c.Description, &c.Category, &enter, &c.Shortcut, &cr, &up)
	c.Sudo, c.Enter, c.CreatedAt, c.UpdatedAt = sudo != 0, enter != 0, ts(cr), ts(up)
	return c, err
}

// GetSavedCommand renvoie une commande enregistrée.
func (s *Store) GetSavedCommand(ctx context.Context, id string) (SavedCommand, error) {
	c, err := scanSaved(s.db.QueryRowContext(ctx, `SELECT `+savedCols+` FROM saved_commands WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// migrateSnippets ajoute les colonnes des extraits aux bases antérieures.
func migrateSnippets(db *sql.DB) error {
	for _, col := range [][2]string{
		{"description", "TEXT NOT NULL DEFAULT ''"},
		{"category", "TEXT NOT NULL DEFAULT ''"},
		{"enter", "INTEGER NOT NULL DEFAULT 0"},
		{"shortcut", "TEXT NOT NULL DEFAULT ''"},
	} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info('saved_commands') WHERE name = ?`, col[0]).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if _, err := db.Exec("ALTER TABLE saved_commands ADD COLUMN " + col[0] + " " + col[1]); err != nil {
			return err
		}
	}
	return nil
}
