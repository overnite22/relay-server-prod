package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/overnite22/relay-public/internal/auth"
	"github.com/overnite22/relay-public/internal/store"
)

// Historique des identifiants : à chaque changement d'un secret, l'ancienne
// version est rechiffrée pour l'historique et gardée (10 au plus). Les secrets
// ne sortent que par la route de révélation, journalisée comme celle du coffre.

func (s *Server) credentialHistoryRoutes(r chi.Router) {
	r.Get("/credentials/{id}/history", s.listCredentialHistory)
	r.Delete("/credentials/{id}/history", s.purgeCredentialHistory)
	r.Post("/credentials/{id}/history/{version}/reveal", s.revealCredentialVersion)
	r.Post("/credentials/{id}/history/{version}/restore", s.restoreCredentialVersion)
}

// historyAAD lie un secret à une version précise : il ne se déchiffre ni dans
// une autre version, ni à la place du secret courant.
func historyAAD(credentialID, versionID, field string) string {
	return "credential-history:" + credentialID + ":" + versionID + ":" + field
}

type sealedField struct {
	name    string
	current *string // champ de l'identifiant
	version *string // même champ dans l'historique
}

func sealedFields(c *store.Credential, v *store.CredentialVersion) []sealedField {
	return []sealedField{
		{"password", &c.PasswordEnc, &v.PasswordEnc},
		{"privateKey", &c.PrivateKeyEnc, &v.PrivateKeyEnc},
		{"passphrase", &c.PassphraseEnc, &v.PassphraseEnc},
		{"totp", &c.TOTPEnc, &v.TOTPEnc},
	}
}

// previousVersion prépare l'ancienne version de old pour l'historique, ou nil
// si aucun secret enregistré n'est remplacé ou effacé par next.
func (s *Server) previousVersion(old, next store.Credential, author string) (*store.CredentialVersion, error) {
	v := &store.CredentialVersion{ID: store.NewID(), CredentialID: old.ID, Username: old.Username, Domain: old.Domain, Author: author}
	var unused store.CredentialVersion
	after := sealedFields(&next, &unused)
	lost := false
	for i, f := range sealedFields(&old, v) {
		before, err := s.opt.Vault.Open(*f.current, aad(old.ID, f.name))
		if err != nil {
			// Illisible (clé maître remplacée) : rien à garder, le secret doit
			// pouvoir être ressaisi.
			continue
		}
		if *f.current != *after[i].current {
			now, err := s.opt.Vault.Open(*after[i].current, aad(next.ID, f.name))
			if err != nil {
				return nil, fmt.Errorf("déchiffrement de %s : %w", f.name, err)
			}
			if before != now {
				v.Changed = append(v.Changed, f.name)
				lost = lost || before != ""
			}
		}
		if *f.version, err = s.opt.Vault.Seal(before, historyAAD(old.ID, v.ID, f.name)); err != nil {
			return nil, err
		}
	}
	if !lost {
		return nil, nil
	}
	return v, nil
}

func (s *Server) listCredentialHistory(w http.ResponseWriter, r *http.Request) {
	list, err := s.opt.Store.ListCredentialVersions(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// credentialVersion lit l'identifiant et la version de la requête ; en cas
// d'échec, la réponse est écrite.
func (s *Server) credentialVersion(w http.ResponseWriter, r *http.Request) (c store.Credential, v store.CredentialVersion, ok bool) {
	c, err := s.opt.Store.GetCredential(r.Context(), chi.URLParam(r, "id"))
	if err == nil {
		v, err = s.opt.Store.GetCredentialVersion(r.Context(), c.ID, chi.URLParam(r, "version"))
	}
	if err != nil {
		s.fail(w, r, err)
		return c, v, false
	}
	return c, v, true
}

func versionLabel(v store.CredentialVersion) string {
	return "version remplacée le " + v.CreatedAt.Format(time.RFC3339)
}

func (s *Server) revealCredentialVersion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Field string `json:"field"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	c, v, ok := s.credentialVersion(w, r)
	if !ok {
		return
	}
	for _, f := range sealedFields(&c, &v) {
		if f.name != in.Field {
			continue
		}
		value, err := s.opt.Vault.Open(*f.version, historyAAD(c.ID, v.ID, f.name))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.audit(r, "credential.history.reveal", c.Name, f.name+" · "+versionLabel(v))
		writeJSON(w, http.StatusOK, map[string]string{"value": value})
		return
	}
	s.fail(w, r, store.ErrInvalid{Msg: "champ inconnu"})
}

// restoreCredentialVersion remet le compte et les secrets d'une version ; la
// version courante la remplace dans l'historique. Nom et notes sont gardés.
func (s *Server) restoreCredentialVersion(w http.ResponseWriter, r *http.Request) {
	s.credentialMu.Lock()
	defer s.credentialMu.Unlock()
	old, v, ok := s.credentialVersion(w, r)
	if !ok {
		return
	}
	next := old
	next.Username, next.Domain = v.Username, v.Domain
	for _, f := range sealedFields(&next, &v) {
		plain, err := s.opt.Vault.Open(*f.version, historyAAD(old.ID, v.ID, f.name))
		if err == nil {
			*f.current, err = s.opt.Vault.Seal(plain, aad(old.ID, f.name))
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
	}
	previous, err := s.previousVersion(old, next, auth.User(r.Context()))
	if err == nil {
		next, err = s.opt.Store.UpdateCredential(r.Context(), next, previous, v.ID)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, "credential.history.restore", next.Name, versionLabel(v))
	writeJSON(w, http.StatusOK, next)
}

func (s *Server) purgeCredentialHistory(w http.ResponseWriter, r *http.Request) {
	c, err := s.opt.Store.GetCredential(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	n, err := s.opt.Store.PurgeCredentialVersions(r.Context(), c.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, "credential.history.purge", c.Name, fmt.Sprintf("%d version(s)", n))
	w.WriteHeader(http.StatusNoContent)
}
