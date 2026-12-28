package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// MaxCredentialVersions est le nombre d'anciennes versions gardées par identifiant.
const MaxCredentialVersions = 10

// CredentialVersion est un identifiant tel qu'il était avant le changement d'un
// secret. Les champs *Enc sont chiffrés par la couche API, liés à cette version
// (voir api.historyAAD), et ne sortent jamais de l'API.
type CredentialVersion struct {
	ID            string `json:"id"`
	CredentialID  string `json:"credentialId"`
	Username      string `json:"username"`
	Domain        string `json:"domain"`
	HasPassword   bool   `json:"hasPassword"`
	HasPrivateKey bool   `json:"hasPrivateKey"`
	HasPassphrase bool   `json:"hasPassphrase"`
	HasTOTP       bool   `json:"hasTotp"`
	// Changed : secrets remplacés à cette date (password, privateKey, passphrase, totp).
	Changed   []string  `json:"changed"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"createdAt"`

	PasswordEnc   string `json:"-"`
	PrivateKeyEnc string `json:"-"`
	PassphraseEnc string `json:"-"`
	TOTPEnc       string `json:"-"`
}

// credentialHistorySchema : l'historique suit l'identifiant dans la corbeille et
// disparaît avec lui à la suppression définitive, d'où des déclencheurs plutôt
// qu'une clé étrangère. À créer après la corbeille.
const credentialHistorySchema = `
CREATE TABLE IF NOT EXISTS credential_versions (
	seq INTEGER PRIMARY KEY AUTOINCREMENT,
	id TEXT NOT NULL UNIQUE,
	credential_id TEXT NOT NULL,
	username TEXT NOT NULL DEFAULT '',
	domain TEXT NOT NULL DEFAULT '',
	password_enc TEXT NOT NULL DEFAULT '',
	private_key_enc TEXT NOT NULL DEFAULT '',
	passphrase_enc TEXT NOT NULL DEFAULT '',
	totp_enc TEXT NOT NULL DEFAULT '',
	changed TEXT NOT NULL DEFAULT '',
	author TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS credential_versions_credential ON credential_versions(credential_id, seq);
CREATE TRIGGER IF NOT EXISTS credential_versions_gone AFTER DELETE ON credentials
WHEN NOT EXISTS (SELECT 1 FROM trash_credentials WHERE id = OLD.id)
BEGIN DELETE FROM credential_versions WHERE credential_id = OLD.id; END;
CREATE TRIGGER IF NOT EXISTS credential_versions_trash_gone AFTER DELETE ON trash_credentials
WHEN NOT EXISTS (SELECT 1 FROM credentials WHERE id = OLD.id)
BEGIN DELETE FROM credential_versions WHERE credential_id = OLD.id; END;
`

const versionCols = `id, credential_id, username, domain, password_enc, private_key_enc, passphrase_enc, totp_enc, changed, author, created_at`

func scanVersion(sc interface{ Scan(...any) error }) (CredentialVersion, error) {
	var v CredentialVersion
	var changed string
	var at int64
	err := sc.Scan(&v.ID, &v.CredentialID, &v.Username, &v.Domain, &v.PasswordEnc, &v.PrivateKeyEnc, &v.PassphraseEnc, &v.TOTPEnc, &changed, &v.Author, &at)
	if err != nil {
		return v, err
	}
	v.HasPassword, v.HasPrivateKey = v.PasswordEnc != "", v.PrivateKeyEnc != ""
	v.HasPassphrase, v.HasTOTP = v.PassphraseEnc != "", v.TOTPEnc != ""
	v.Changed, v.CreatedAt = strings.FieldsFunc(changed, func(r rune) bool { return r == ',' }), ts(at)
	return v, nil
}

// UpdateCredential enregistre un identifiant existant et, dans la même
// transaction, garde previous (nil : aucun secret perdu) et retire la version
// restored (vide : aucune), dont le contenu redevient l'identifiant courant.
func (s *Store) UpdateCredential(ctx context.Context, c Credential, previous *CredentialVersion, restored string) (Credential, error) {
	c.Name, c.Username, c.Domain = clean(c.Name), clean(c.Username), clean(c.Domain)
	if c.Name == "" {
		return c, ErrInvalid{"le nom de l'identifiant est obligatoire"}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return c, err
	}
	defer tx.Rollback()
	t := now()
	res, err := tx.ExecContext(ctx, `UPDATE credentials SET name = ?, username = ?, domain = ?, password_enc = ?, private_key_enc = ?, passphrase_enc = ?, totp_enc = ?, notes = ?, updated_at = ? WHERE id = ?`,
		c.Name, c.Username, c.Domain, c.PasswordEnc, c.PrivateKeyEnc, c.PassphraseEnc, c.TOTPEnc, c.Notes, t, c.ID)
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return c, ErrNotFound
	}
	if restored != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM credential_versions WHERE id = ? AND credential_id = ?`, restored, c.ID); err != nil {
			return c, err
		}
	}
	if previous != nil {
		if _, err := tx.ExecContext(ctx, `INSERT INTO credential_versions (`+versionCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			previous.ID, c.ID, previous.Username, previous.Domain, previous.PasswordEnc, previous.PrivateKeyEnc, previous.PassphraseEnc, previous.TOTPEnc,
			strings.Join(previous.Changed, ","), previous.Author, t); err != nil {
			return c, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM credential_versions WHERE credential_id = ? AND seq NOT IN
			(SELECT seq FROM credential_versions WHERE credential_id = ? ORDER BY seq DESC LIMIT ?)`, c.ID, c.ID, MaxCredentialVersions); err != nil {
			return c, err
		}
	}
	if err := tx.Commit(); err != nil {
		return c, err
	}
	return s.GetCredential(ctx, c.ID)
}

// ListCredentialVersions renvoie les anciennes versions, de la plus récente à la plus ancienne.
func (s *Store) ListCredentialVersions(ctx context.Context, credentialID string) ([]CredentialVersion, error) {
	if _, err := s.GetCredential(ctx, credentialID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+versionCols+` FROM credential_versions WHERE credential_id = ? ORDER BY seq DESC`, credentialID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CredentialVersion{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetCredentialVersion renvoie une ancienne version d'un identifiant.
func (s *Store) GetCredentialVersion(ctx context.Context, credentialID, id string) (CredentialVersion, error) {
	v, err := scanVersion(s.db.QueryRowContext(ctx, `SELECT `+versionCols+` FROM credential_versions WHERE id = ? AND credential_id = ?`, id, credentialID))
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

// PurgeCredentialVersions efface l'historique d'un identifiant.
func (s *Store) PurgeCredentialVersions(ctx context.Context, credentialID string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM credential_versions WHERE credential_id = ?`, credentialID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
