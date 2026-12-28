package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

var snapshotTables = []string{
	"credentials", "folders", "sources", "entries", "folder_credentials",
	"entry_attachments", "sync_exclusions", "saved_commands", "command_runs", "ssh_known_hosts", "workspaces", "audit",
	"app_settings", "trash_items", "trash_folders", "trash_folder_credentials", "trash_entries", "trash_attachments", "trash_credentials", "trash_credential_links", "item_versions",
	"credential_versions",
}

// snapshotOptional : tables absentes des sauvegardes antérieures, restaurées vides.
var snapshotOptional = map[string]bool{
	"app_settings": true, "trash_items": true, "trash_folders": true, "trash_folder_credentials": true, "trash_entries": true,
	"trash_attachments": true, "trash_credentials": true, "trash_credential_links": true, "item_versions": true,
	"credential_versions": true,
}

type SnapshotCell struct {
	Text   *string `json:"text,omitempty"`
	Number *int64  `json:"number,omitempty"`
	Blob   []byte  `json:"blob,omitempty"`
}
type SnapshotTable struct {
	Name    string           `json:"name"`
	Columns []string         `json:"columns"`
	Rows    [][]SnapshotCell `json:"rows"`
}
type Snapshot struct {
	Version int             `json:"version"`
	Tables  []SnapshotTable `json:"tables"`
}

// addedColumns liste les colonnes ajoutées après coup à une table : une
// sauvegarde antérieure ne les a pas, la restauration garde leur valeur par défaut.
var addedColumns = map[string][]string{
	"folders":        {"settings"},
	"saved_commands": {"description", "category", "enter", "shortcut"},
}

func compatibleColumns(table string, current, saved []string) bool {
	a := append([]string{}, current...)
	b := append([]string{}, saved...)
	for _, c := range addedColumns[table] {
		if !slices.Contains(b, c) {
			a = slices.DeleteFunc(a, func(x string) bool { return x == c })
		}
	}
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func quoted(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func (s *Store) Snapshot(ctx context.Context, localAdminProof ...[]byte) (Snapshot, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Snapshot{}, err
	}
	defer tx.Rollback()
	if len(localAdminProof) > 0 {
		if _, err = authorizeLocalTx(ctx, tx, localAdminProof[0], true); err != nil {
			return Snapshot{}, err
		}
	}
	snapshot := Snapshot{Version: 1}
	for _, name := range snapshotTables {
		rows, err := tx.QueryContext(ctx, "SELECT * FROM "+quoted(name))
		if err != nil {
			return Snapshot{}, err
		}
		cols, err := rows.Columns()
		if err != nil {
			rows.Close()
			return Snapshot{}, err
		}
		table := SnapshotTable{Name: name, Columns: cols, Rows: [][]SnapshotCell{}}
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return Snapshot{}, err
			}
			row := make([]SnapshotCell, len(cols))
			for i, value := range values {
				switch v := value.(type) {
				case nil:
				case string:
					row[i].Text = &v
				case int64:
					row[i].Number = &v
				case []byte:
					row[i].Blob = append([]byte{}, v...)
				default:
					rows.Close()
					return Snapshot{}, fmt.Errorf("type de sauvegarde inattendu dans %s", name)
				}
			}
			table.Rows = append(table.Rows, row)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return Snapshot{}, err
		}
		snapshot.Tables = append(snapshot.Tables, table)
	}
	return snapshot, tx.Commit()
}

// RestoreSnapshot replaces all backed-up data in a transaction. prepare installs
// staged recording files just before commit, after validating the foreign keys.
func (s *Store) RestoreSnapshot(ctx context.Context, snapshot Snapshot, prepare func() error, localAdminProof ...[]byte) error {
	if snapshot.Version != 1 {
		return ErrInvalid{"version de sauvegarde incompatible"}
	}
	tables := map[string]SnapshotTable{}
	for _, table := range snapshot.Tables {
		// Old archives included device tokens. Never replace installation access
		// policy or revive a revoked device when restoring application content.
		if table.Name == "device_tokens" {
			continue
		}
		if _, ok := tables[table.Name]; ok {
			return ErrInvalid{"table répétée dans la sauvegarde"}
		}
		if !slices.Contains(snapshotTables, table.Name) {
			return ErrInvalid{"version de sauvegarde incompatible"}
		}
		tables[table.Name] = table
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if len(localAdminProof) > 0 {
		if _, err = authorizeLocalTx(ctx, tx, localAdminProof[0], true); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		return err
	}
	for _, name := range snapshotTables {
		table, ok := tables[name]
		if !ok && !snapshotOptional[name] {
			return ErrInvalid{"table manquante dans la sauvegarde"}
		}
		if !ok {
			// Les réglages du serveur sont gardés ; la corbeille et l'historique
			// décrivaient les données remplacées.
			if name != "app_settings" {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+quoted(name)); err != nil {
					return err
				}
			}
			continue
		}
		rows, err := tx.QueryContext(ctx, "SELECT * FROM "+quoted(name)+" LIMIT 0")
		if err != nil {
			return err
		}
		cols, err := rows.Columns()
		rows.Close()
		if err != nil {
			return err
		}
		if !compatibleColumns(name, cols, table.Columns) {
			return ErrInvalid{"colonnes de sauvegarde incompatibles"}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+quoted(name)); err != nil {
			return err
		}
	}
	for _, name := range snapshotTables {
		table := tables[name]
		columns := make([]string, len(table.Columns))
		for i, c := range table.Columns {
			columns[i] = quoted(c)
		}
		query := "INSERT INTO " + quoted(name) + " (" + strings.Join(columns, ",") + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?,", len(columns)), ",") + ")"
		for _, row := range table.Rows {
			if len(row) != len(columns) {
				return ErrInvalid{"ligne de sauvegarde invalide"}
			}
			values := make([]any, len(row))
			for i, cell := range row {
				switch {
				case cell.Text != nil:
					values[i] = *cell.Text
				case cell.Number != nil:
					values[i] = *cell.Number
				case cell.Blob != nil:
					values[i] = cell.Blob
				}
			}
			if _, err := tx.ExecContext(ctx, query, values...); err != nil {
				return ErrInvalid{"contenu de sauvegarde invalide : " + err.Error()}
			}
		}
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	invalid := rows.Next()
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if invalid {
		return ErrInvalid{"références de sauvegarde invalides"}
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}
	return tx.Commit()
}
