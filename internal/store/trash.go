package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Corbeille : un élément supprimé quitte les tables vivantes (entries, folders,
// credentials…) pour des tables trash_* de même forme. Il n'apparaît donc nulle
// part ailleurs par construction : aucune requête existante ou future n'a de
// filtre à ajouter. La restauration refait le chemin inverse, avec les mêmes ID.

// Types d'éléments suivis par la corbeille et l'historique.
const (
	ItemEntry      = "entry"
	ItemFolder     = "folder"
	ItemCredential = "credential"
)

// DefaultTrashDays est la durée de conservation par défaut (0 = jamais purgé).
const DefaultTrashDays = 30

const (
	maxTrashDays     = 3650
	settingTrashDays = "trash_retention_days"
)

const trashSchema = `
CREATE TABLE IF NOT EXISTS app_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS trash_items (
	id TEXT PRIMARY KEY,
	kind TEXT NOT NULL,
	item_id TEXT NOT NULL,
	name TEXT NOT NULL,
	parent_id TEXT,
	origin TEXT NOT NULL DEFAULT '',
	deleted_at INTEGER NOT NULL,
	deleted_by TEXT NOT NULL DEFAULT '',
	by_sync INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS trash_items_at ON trash_items(deleted_at);
CREATE TABLE IF NOT EXISTS trash_folders (
	id TEXT PRIMARY KEY,
	trash_id TEXT NOT NULL REFERENCES trash_items(id) ON DELETE CASCADE,
	parent_id TEXT,
	name TEXT NOT NULL,
	settings TEXT NOT NULL DEFAULT '{}',
	source_ids TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS trash_folder_credentials (
	folder_id TEXT NOT NULL REFERENCES trash_folders(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	credential_id TEXT,
	PRIMARY KEY (folder_id, kind)
);
CREATE TABLE IF NOT EXISTS trash_entries (
	id TEXT PRIMARY KEY,
	trash_id TEXT NOT NULL REFERENCES trash_items(id) ON DELETE CASCADE,
	folder_id TEXT,
	name TEXT NOT NULL,
	kind TEXT NOT NULL,
	host TEXT NOT NULL DEFAULT '',
	port INTEGER NOT NULL DEFAULT 0,
	url TEXT NOT NULL DEFAULT '',
	username TEXT NOT NULL DEFAULT '',
	credential_id TEXT,
	settings TEXT NOT NULL DEFAULT '{}',
	notes TEXT NOT NULL DEFAULT '',
	favorite INTEGER NOT NULL DEFAULT 0,
	source_id TEXT,
	external_id TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS trash_entries_trash ON trash_entries(trash_id);
CREATE INDEX IF NOT EXISTS trash_entries_source ON trash_entries(source_id, external_id);
CREATE TABLE IF NOT EXISTS trash_attachments (
	id TEXT PRIMARY KEY,
	entry_id TEXT NOT NULL REFERENCES trash_entries(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	size INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	data BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS trash_attachments_entry ON trash_attachments(entry_id);
CREATE TABLE IF NOT EXISTS trash_credentials (
	id TEXT PRIMARY KEY,
	trash_id TEXT NOT NULL REFERENCES trash_items(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	username TEXT NOT NULL DEFAULT '',
	domain TEXT NOT NULL DEFAULT '',
	password_enc TEXT NOT NULL DEFAULT '',
	private_key_enc TEXT NOT NULL DEFAULT '',
	passphrase_enc TEXT NOT NULL DEFAULT '',
	totp_enc TEXT NOT NULL DEFAULT '',
	notes TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS trash_credential_links (
	credential_id TEXT NOT NULL REFERENCES trash_credentials(id) ON DELETE CASCADE,
	kind TEXT NOT NULL,
	target_id TEXT NOT NULL,
	protocol TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (credential_id, kind, target_id, protocol)
);
`

// ---------- Auteur des modifications ----------

type actorKey struct{}

type actor struct {
	name string
	sync bool
}

// WithActor associe à ctx l'utilisateur auteur des modifications.
func WithActor(ctx context.Context, user string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor{name: user})
}

// WithSyncActor marque les modifications faites par une synchronisation.
func WithSyncActor(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor{name: name, sync: true})
}

func actorOf(ctx context.Context) actor {
	a, _ := ctx.Value(actorKey{}).(actor)
	return a
}

// inTx exécute fn dans une transaction. La base n'a qu'une connexion : fn ne
// doit utiliser que tx.
func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func execAll(ctx context.Context, tx *sql.Tx, args []any, stmts ...string) error {
	for _, q := range stmts {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return nil
}

// ---------- Consultation ----------

// TrashItem est un élément de la corbeille (un dossier compte pour un seul
// élément, avec tout son contenu).
type TrashItem struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // entry, folder, credential
	ItemID string `json:"itemId"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	// Protocol : type de l'entrée (ssh, rdp…), vide pour un dossier ou un identifiant.
	Protocol string `json:"protocol"`
	// Origin est le chemin d'origine (« A / B ») ; vide = racine.
	Origin string `json:"origin"`
	// OriginExists est faux si la restauration se fera à la racine.
	OriginExists bool       `json:"originExists"`
	DeletedAt    time.Time  `json:"deletedAt"`
	DeletedBy    string     `json:"deletedBy"`
	ExpiresAt    *time.Time `json:"expiresAt"`
	// BySync : retirée par la synchronisation (disparue de la source).
	BySync      bool `json:"bySync"`
	Entries     int  `json:"entries"`
	Folders     int  `json:"folders"`
	Attachments int  `json:"attachments"`
}

// TrashDays renvoie la durée de conservation en jours (0 = jamais purgé).
func (s *Store) TrashDays(ctx context.Context) (int, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM app_settings WHERE key = ?`, settingTrashDays).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultTrashDays, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return DefaultTrashDays, nil
	}
	return n, nil
}

// SetTrashDays règle la durée de conservation (0 = jamais purgé).
func (s *Store) SetTrashDays(ctx context.Context, days int) error {
	if days < 0 || days > maxTrashDays {
		return ErrInvalid{"durée de conservation invalide (0 à 3650 jours, 0 = jamais)"}
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO app_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		settingTrashDays, strconv.Itoa(days))
	return err
}

// ListTrash renvoie la corbeille, du plus récent au plus ancien.
func (s *Store) ListTrash(ctx context.Context) ([]TrashItem, error) {
	return s.listTrash(ctx, "")
}

// Trashed renvoie, dans la corbeille, l'élément d'identifiant itemID.
func (s *Store) Trashed(ctx context.Context, itemID string) (TrashItem, error) {
	items, err := s.listTrash(ctx, "WHERE t.item_id = ?", itemID)
	if err == nil && len(items) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return TrashItem{}, err
	}
	return items[0], nil
}

func (s *Store) listTrash(ctx context.Context, where string, args ...any) ([]TrashItem, error) {
	days, err := s.TrashDays(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.kind, t.item_id, t.name, t.origin,
			t.parent_id IS NULL OR EXISTS (SELECT 1 FROM folders f WHERE f.id = t.parent_id),
			t.deleted_at, t.deleted_by, t.by_sync,
			(SELECT COUNT(*) FROM trash_entries e WHERE e.trash_id = t.id),
			(SELECT COUNT(*) FROM trash_folders f WHERE f.trash_id = t.id),
			(SELECT COUNT(*) FROM trash_attachments a JOIN trash_entries e ON e.id = a.entry_id WHERE e.trash_id = t.id),
			COALESCE(e.kind, ''), COALESCE(e.host, ''), COALESCE(e.port, 0), COALESCE(e.url, ''),
			COALESCE(c.username, ''), COALESCE(c.domain, '')
		FROM trash_items t
		LEFT JOIN trash_entries e ON t.kind = 'entry' AND e.id = t.item_id
		LEFT JOIN trash_credentials c ON t.kind = 'credential' AND c.id = t.item_id
		`+where+` ORDER BY t.deleted_at DESC, t.name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TrashItem{}
	for rows.Next() {
		var t TrashItem
		var at int64
		var port int
		var host, url, user, domain string
		if err := rows.Scan(&t.ID, &t.Kind, &t.ItemID, &t.Name, &t.Origin, &t.OriginExists, &at, &t.DeletedBy, &t.BySync,
			&t.Entries, &t.Folders, &t.Attachments, &t.Protocol, &host, &port, &url, &user, &domain); err != nil {
			return nil, err
		}
		t.DeletedAt = ts(at)
		if days > 0 {
			exp := t.DeletedAt.AddDate(0, 0, days)
			t.ExpiresAt = &exp
		}
		switch t.Kind {
		case ItemEntry:
			switch {
			case t.Protocol == KindWeb:
				t.Detail = "WEB · " + redactURL(url)
			case host == "":
				t.Detail = strings.ToUpper(t.Protocol)
			default:
				t.Detail = fmt.Sprintf("%s · %s:%d", strings.ToUpper(t.Protocol), host, port)
			}
		case ItemFolder:
			t.Folders-- // sous-dossiers seulement
			t.Detail = fmt.Sprintf("%d entrée(s), %d sous-dossier(s)", t.Entries, t.Folders)
		case ItemCredential:
			t.Detail = user
			if domain != "" {
				t.Detail = domain + `\` + user
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---------- Mise en corbeille ----------

// originPath renvoie le chemin lisible d'un dossier (« A / B »).
func originPath(ctx context.Context, tx *sql.Tx, id sql.NullString) (string, error) {
	var parts []string
	for depth := 0; id.Valid && depth < 256; depth++ {
		var name string
		var parent sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT name, parent_id FROM folders WHERE id = ?`, id.String).Scan(&name, &parent)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return "", err
		}
		parts = append([]string{name}, parts...)
		id = parent
	}
	return strings.Join(parts, " / "), nil
}

func newTrashItem(ctx context.Context, tx *sql.Tx, kind, itemID, name string, parent sql.NullString) (string, error) {
	origin, err := originPath(ctx, tx, parent)
	if err != nil {
		return "", err
	}
	id, who := NewID(), actorOf(ctx)
	_, err = tx.ExecContext(ctx, `INSERT INTO trash_items (id, kind, item_id, name, parent_id, origin, deleted_at, deleted_by, by_sync) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, kind, itemID, name, parent, origin, now(), who.name, b2i(who.sync))
	return id, err
}

// excludeTrashed empêche la synchronisation de recréer les entrées d'un élément
// de la corbeille. Sans objet quand c'est elle qui les a retirées.
func excludeTrashed(ctx context.Context, tx *sql.Tx, trashID string) error {
	if actorOf(ctx).sync {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sync_exclusions (source_id, external_id, created_at)
		SELECT source_id, external_id, ? FROM trash_entries WHERE trash_id = ? AND external_id <> '' AND source_id IN (SELECT id FROM sources)`, now(), trashID)
	return err
}

func trashEntryTx(ctx context.Context, tx *sql.Tx, id string) (string, error) {
	var name string
	var folder sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT name, folder_id FROM entries WHERE id = ?`, id).Scan(&name, &folder)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	trashID, err := newTrashItem(ctx, tx, ItemEntry, id, name, folder)
	if err != nil {
		return "", err
	}
	return trashID, execAll(ctx, tx, []any{sql.Named("trash", trashID), sql.Named("id", id)},
		`INSERT INTO trash_entries (trash_id, `+entryCols+`) SELECT @trash, `+entryCols+` FROM entries WHERE id = @id`,
		`INSERT INTO trash_attachments (id, entry_id, name, size, created_at, data) SELECT id, entry_id, name, size, created_at, data FROM entry_attachments WHERE entry_id = @id`,
		`DELETE FROM entries WHERE id = @id`)
}

// trashEntry met une entrée en corbeille.
func (s *Store) trashEntry(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		trashID, err := trashEntryTx(ctx, tx, id)
		if err != nil {
			return err
		}
		return excludeTrashed(ctx, tx, trashID)
	})
}

const subFolders = `WITH RECURSIVE sub(id) AS (SELECT @id UNION SELECT f.id FROM folders f JOIN sub ON f.parent_id = sub.id) `

// trashFolder met en corbeille, d'un bloc, un dossier et tout son contenu.
func (s *Store) trashFolder(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var name string
		var parent sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT name, parent_id FROM folders WHERE id = ?`, id).Scan(&name, &parent)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		trashID, err := newTrashItem(ctx, tx, ItemFolder, id, name, parent)
		if err != nil {
			return err
		}
		err = execAll(ctx, tx, []any{sql.Named("trash", trashID), sql.Named("id", id)},
			subFolders+`INSERT INTO trash_folders (trash_id, id, parent_id, name, settings, source_ids, created_at, updated_at)
				SELECT @trash, f.id, f.parent_id, f.name, f.settings, COALESCE((SELECT group_concat(s.id) FROM sources s WHERE s.folder_id = f.id), ''), f.created_at, f.updated_at
				FROM folders f WHERE f.id IN (SELECT id FROM sub)`,
			`INSERT INTO trash_folder_credentials (folder_id, kind, credential_id)
				SELECT folder_id, kind, credential_id FROM folder_credentials WHERE folder_id IN (SELECT id FROM trash_folders WHERE trash_id = @trash)`,
			`INSERT INTO trash_entries (trash_id, `+entryCols+`)
				SELECT @trash, `+entryCols+` FROM entries WHERE folder_id IN (SELECT id FROM trash_folders WHERE trash_id = @trash)`,
			`INSERT INTO trash_attachments (id, entry_id, name, size, created_at, data)
				SELECT id, entry_id, name, size, created_at, data FROM entry_attachments WHERE entry_id IN (SELECT id FROM trash_entries WHERE trash_id = @trash)`,
			`DELETE FROM folders WHERE id = @id`) // sous-dossiers et entrées : ON DELETE CASCADE
		if err != nil {
			return err
		}
		return excludeTrashed(ctx, tx, trashID)
	})
}

// trashCredential met un identifiant en corbeille : les entrées et dossiers qui
// l'utilisent en sont détachés, et rattachés à la restauration.
func (s *Store) trashCredential(ctx context.Context, id string) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, `SELECT name FROM credentials WHERE id = ?`, id).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		trashID, err := newTrashItem(ctx, tx, ItemCredential, id, name, sql.NullString{})
		if err != nil {
			return err
		}
		return execAll(ctx, tx, []any{sql.Named("trash", trashID), sql.Named("id", id)},
			`INSERT INTO trash_credentials (trash_id, `+credCols+`) SELECT @trash, `+credCols+` FROM credentials WHERE id = @id`,
			`INSERT INTO trash_credential_links (credential_id, kind, target_id) SELECT @id, 'entry', id FROM entries WHERE credential_id = @id`,
			`INSERT INTO trash_credential_links (credential_id, kind, target_id, protocol) SELECT @id, 'folder', folder_id, kind FROM folder_credentials WHERE credential_id = @id`,
			`DELETE FROM credentials WHERE id = @id`)
	})
}

// ---------- Restauration ----------

// TrashRestored décrit un élément restauré.
type TrashRestored struct {
	Kind   string `json:"kind"`
	ItemID string `json:"itemId"`
	Name   string `json:"name"`
	// AtRoot : le dossier d'origine a disparu, l'élément est à la racine.
	AtRoot bool `json:"atRoot"`
	// Detached : entrées dont la synchronisation n'a pas pu être reprise.
	Detached int `json:"detached"`
}

// RestoreTrash remet un élément de la corbeille à son emplacement d'origine, ou
// à la racine si le dossier a disparu.
func (s *Store) RestoreTrash(ctx context.Context, trashID string) (TrashRestored, error) {
	var out TrashRestored
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = restoreTrashTx(ctx, tx, trashID)
		return err
	})
	return out, err
}

func restoreTrashTx(ctx context.Context, tx *sql.Tx, trashID string) (TrashRestored, error) {
	var out TrashRestored
	var parent sql.NullString
	var bySync, parentLive bool
	err := tx.QueryRowContext(ctx, `SELECT kind, item_id, name, parent_id, by_sync, EXISTS (SELECT 1 FROM folders f WHERE f.id = t.parent_id) FROM trash_items t WHERE id = ?`, trashID).
		Scan(&out.Kind, &out.ItemID, &out.Name, &parent, &bySync, &parentLive)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if parent.Valid && !parentLive {
		parent, out.AtRoot = sql.NullString{}, true
	}
	args := []any{sql.Named("trash", trashID), sql.Named("id", out.ItemID), sql.Named("parent", parent), sql.Named("now", now())}
	if out.Kind == ItemCredential {
		return out, execAll(ctx, tx, args,
			`INSERT INTO credentials (`+credCols+`) SELECT `+credCols+` FROM trash_credentials WHERE trash_id = @trash`,
			`UPDATE entries SET credential_id = @id WHERE credential_id IS NULL AND id IN (SELECT target_id FROM trash_credential_links WHERE credential_id = @id AND kind = 'entry')`,
			`UPDATE trash_entries SET credential_id = @id WHERE credential_id IS NULL AND id IN (SELECT target_id FROM trash_credential_links WHERE credential_id = @id AND kind = 'entry')`,
			`UPDATE folder_credentials SET credential_id = @id WHERE credential_id IS NULL AND (folder_id, kind) IN (SELECT target_id, protocol FROM trash_credential_links WHERE credential_id = @id AND kind = 'folder')`,
			`UPDATE trash_folder_credentials SET credential_id = @id WHERE credential_id IS NULL AND (folder_id, kind) IN (SELECT target_id, protocol FROM trash_credential_links WHERE credential_id = @id AND kind = 'folder')`,
			`DELETE FROM trash_items WHERE id = @trash`)
	}
	// La synchronisation ne peut pas reprendre une entrée dont la source a
	// disparu, déjà recréée, ou que la source ne connaît plus (retirée par elle).
	sync := actorOf(ctx).sync
	if bySync && !sync {
		_, err = tx.ExecContext(ctx, `UPDATE trash_entries SET source_id = NULL, external_id = '' WHERE trash_id = ?`, trashID)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM trash_entries t WHERE trash_id = ? AND source_id IS NOT NULL AND (source_id NOT IN (SELECT id FROM sources)
			OR EXISTS (SELECT 1 FROM entries e WHERE e.source_id = t.source_id AND e.external_id = t.external_id))`, trashID).Scan(&out.Detached)
		if err == nil && out.Detached > 0 {
			_, err = tx.ExecContext(ctx, `UPDATE trash_entries AS t SET source_id = NULL, external_id = '' WHERE trash_id = ? AND source_id IS NOT NULL AND (source_id NOT IN (SELECT id FROM sources)
				OR EXISTS (SELECT 1 FROM entries e WHERE e.source_id = t.source_id AND e.external_id = t.external_id))`, trashID)
		}
	}
	if err != nil {
		return out, err
	}
	var stmts []string
	if out.Kind == ItemFolder {
		stmts = append(stmts,
			`PRAGMA defer_foreign_keys = ON`, // sous-dossiers insérés dans un ordre quelconque
			`INSERT INTO folders (id, parent_id, name, settings, created_at, updated_at)
				SELECT id, CASE WHEN id = @id THEN @parent ELSE parent_id END, name, settings, created_at, updated_at FROM trash_folders WHERE trash_id = @trash`,
			`INSERT INTO folder_credentials (folder_id, kind, credential_id)
				SELECT folder_id, kind, (SELECT id FROM credentials c WHERE c.id = t.credential_id) FROM trash_folder_credentials t
				WHERE folder_id IN (SELECT id FROM trash_folders WHERE trash_id = @trash)`,
			`INSERT OR IGNORE INTO trash_credential_links (credential_id, kind, target_id, protocol)
				SELECT credential_id, 'folder', folder_id, kind FROM trash_folder_credentials
				WHERE folder_id IN (SELECT id FROM trash_folders WHERE trash_id = @trash) AND credential_id IN (SELECT id FROM trash_credentials)`,
			`UPDATE sources SET folder_id = (SELECT f.id FROM trash_folders f WHERE f.trash_id = @trash AND instr(',' || f.source_ids || ',', ',' || sources.id || ','))
				WHERE folder_id IS NULL AND EXISTS (SELECT 1 FROM trash_folders f WHERE f.trash_id = @trash AND instr(',' || f.source_ids || ',', ',' || sources.id || ','))`)
	} else {
		stmts = append(stmts, `UPDATE trash_entries SET folder_id = @parent WHERE trash_id = @trash`)
	}
	stmts = append(stmts,
		`INSERT INTO entries (`+entryCols+`)
			SELECT id, folder_id, name, kind, host, port, url, username, (SELECT id FROM credentials c WHERE c.id = t.credential_id), settings, notes, favorite, source_id, external_id, created_at, updated_at
			FROM trash_entries t WHERE trash_id = @trash`,
		`INSERT OR IGNORE INTO trash_credential_links (credential_id, kind, target_id)
			SELECT credential_id, 'entry', id FROM trash_entries WHERE trash_id = @trash AND credential_id IN (SELECT id FROM trash_credentials)`,
		`INSERT INTO entry_attachments (id, entry_id, name, size, created_at, data)
			SELECT id, entry_id, name, size, created_at, data FROM trash_attachments WHERE entry_id IN (SELECT id FROM trash_entries WHERE trash_id = @trash)`,
		`DELETE FROM sync_exclusions WHERE (source_id, external_id) IN (SELECT source_id, external_id FROM trash_entries WHERE trash_id = @trash AND source_id IS NOT NULL)`,
		`DELETE FROM trash_items WHERE id = @trash`)
	return out, execAll(ctx, tx, args, stmts...)
}

// RestoreSynced remet en place une entrée que la synchronisation avait retirée
// et qui réapparaît dans la source, avec ses notes, réglages et pièces jointes.
func (s *Store) RestoreSynced(ctx context.Context, sourceID, externalID string) (e Entry, atRoot, ok bool, err error) {
	var trashID string
	err = s.db.QueryRowContext(ctx, `SELECT t.id FROM trash_items t JOIN trash_entries e ON e.trash_id = t.id
		WHERE t.kind = 'entry' AND t.by_sync = 1 AND e.source_id = ? AND e.external_id = ? ORDER BY t.deleted_at DESC LIMIT 1`, sourceID, externalID).Scan(&trashID)
	if errors.Is(err, sql.ErrNoRows) {
		return e, false, false, nil
	}
	if err != nil {
		return e, false, false, err
	}
	out, err := s.RestoreTrash(ctx, trashID)
	if err != nil {
		return e, false, false, err
	}
	e, err = s.GetEntry(ctx, out.ItemID)
	return e, out.AtRoot, err == nil, err
}

// ---------- Suppression définitive ----------

// DeleteTrash supprime définitivement un élément de la corbeille.
func (s *Store) DeleteTrash(ctx context.Context, trashID string) (string, error) {
	var name string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `DELETE FROM trash_items WHERE id = ? RETURNING name`, trashID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return dropOrphanVersions(ctx, tx)
	})
	return name, err
}

// EmptyTrash vide la corbeille et renvoie le nombre d'éléments supprimés.
func (s *Store) EmptyTrash(ctx context.Context) (int64, error) {
	return s.dropTrash(ctx, `DELETE FROM trash_items`)
}

// PurgeTrash supprime définitivement les éléments dont la durée de conservation
// est dépassée (aucun si elle vaut 0).
func (s *Store) PurgeTrash(ctx context.Context) (int64, error) {
	days, err := s.TrashDays(ctx)
	if err != nil || days == 0 {
		return 0, err
	}
	return s.dropTrash(ctx, `DELETE FROM trash_items WHERE deleted_at < ?`, time.Now().AddDate(0, 0, -days).UnixMilli())
}

func (s *Store) dropTrash(ctx context.Context, query string, args ...any) (int64, error) {
	var n int64
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		if n, _ = res.RowsAffected(); n == 0 {
			return nil
		}
		return dropOrphanVersions(ctx, tx)
	})
	return n, err
}
