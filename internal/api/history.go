package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/overnite22/relay-public/internal/auth"
	"github.com/overnite22/relay-public/internal/store"
)

// features annonce, dans /api/me, les fonctions que les clients plus récents que
// le serveur doivent détecter (Relay Desktop les masque si elles manquent).
func (s *Server) features() []string {
	f := []string{"trash", "history", "relay"}
	if !s.opt.NoQuickRelay {
		f = append(f, "relay-quick")
	}
	return f
}

func (s *Server) trashRoutes(r chi.Router) {
	r.Get("/trash", s.listTrash)
	r.Delete("/trash", s.emptyTrash)
	r.Put("/trash/settings", s.saveTrashSettings)
	r.Post("/trash/{id}/restore", s.restoreTrash)
	r.Delete("/trash/{id}", s.deleteTrash)
	for path, kind := range map[string]string{"/entries": store.ItemEntry, "/folders": store.ItemFolder} {
		r.Get(path+"/{id}/history", s.listVersions(kind))
		r.Post(path+"/{id}/history/{version}/restore", s.restoreVersion(kind))
	}
}

// withActor transmet au magasin l'auteur des modifications.
func withActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(store.WithActor(r.Context(), auth.User(r.Context()))))
	})
}

// auditTrashed journalise la mise en corbeille de l'élément {id}.
func (s *Server) auditTrashed(r *http.Request, action string) {
	id := chi.URLParam(r, "id")
	name, detail := id, ""
	if t, err := s.opt.Store.Trashed(r.Context(), id); err == nil {
		name = t.Name
		if t.Kind == store.ItemFolder {
			detail = " : " + t.Detail
		}
	}
	s.audit(r, action, name, "mis en corbeille"+detail)
}

func (s *Server) listTrash(w http.ResponseWriter, r *http.Request) {
	items, err := s.opt.Store.ListTrash(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	days, err := s.opt.Store.TrashDays(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"retentionDays": days, "items": items})
}

func (s *Server) restoreTrash(w http.ResponseWriter, r *http.Request) {
	out, err := s.opt.Store.RestoreTrash(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	detail := map[string]string{store.ItemEntry: "entrée", store.ItemFolder: "dossier", store.ItemCredential: "identifiant"}[out.Kind]
	if out.AtRoot {
		detail += " · à la racine (dossier d'origine disparu)"
	}
	s.audit(r, "trash.restore", out.Name, detail)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) deleteTrash(w http.ResponseWriter, r *http.Request) {
	name, err := s.opt.Store.DeleteTrash(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, "trash.delete", name, "suppression définitive")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) emptyTrash(w http.ResponseWriter, r *http.Request) {
	n, err := s.opt.Store.EmptyTrash(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.audit(r, "trash.empty", "Corbeille", fmt.Sprintf("%d élément(s) supprimé(s) définitivement", n))
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (s *Server) saveTrashSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RetentionDays *int `json:"retentionDays"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	if in.RetentionDays == nil {
		s.fail(w, r, store.ErrInvalid{Msg: "durée de conservation manquante"})
		return
	}
	if err := s.opt.Store.SetTrashDays(r.Context(), *in.RetentionDays); err != nil {
		s.fail(w, r, err)
		return
	}
	detail := "purge automatique désactivée"
	if *in.RetentionDays > 0 {
		detail = fmt.Sprintf("purge automatique après %d jour(s)", *in.RetentionDays)
	}
	s.audit(r, "trash.settings", "Corbeille", detail)
	s.purgeTrashOnce(r.Context())
	s.listTrash(w, r)
}

const trashPurgeInterval = time.Hour

// purgeTrash vide régulièrement la corbeille des éléments expirés.
func (s *Server) purgeTrash(ctx context.Context) {
	t := time.NewTicker(trashPurgeInterval)
	defer t.Stop()
	for {
		s.dataGuard.RLock()
		s.purgeTrashOnce(ctx)
		s.dataGuard.RUnlock()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Server) purgeTrashOnce(ctx context.Context) {
	n, err := s.opt.Store.PurgeTrash(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("purge de la corbeille", "err", err)
		}
		return
	}
	if n > 0 {
		_ = s.opt.Store.Audit(ctx, "purge automatique", "trash.purge", "Corbeille", fmt.Sprintf("%d élément(s) expiré(s) supprimé(s) définitivement", n))
	}
}

// ---------- Historique des versions ----------

func (s *Server) listVersions(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		versions, err := s.opt.Store.ListVersions(r.Context(), kind, chi.URLParam(r, "id"))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, versions)
	}
}

func (s *Server) restoreVersion(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		version, err := strconv.ParseInt(chi.URLParam(r, "version"), 10, 64)
		if err != nil {
			s.fail(w, r, store.ErrNotFound)
			return
		}
		var out any
		var name string
		var at time.Time
		if kind == store.ItemFolder {
			var f store.Folder
			f, at, err = s.opt.Store.RestoreFolderVersion(r.Context(), chi.URLParam(r, "id"), version)
			out, name = f, f.Name
		} else {
			var e store.Entry
			e, at, err = s.opt.Store.RestoreEntryVersion(r.Context(), chi.URLParam(r, "id"), version)
			out, name = e, e.Name
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		s.audit(r, kind+".restore-version", name, "état antérieur à la modification du "+at.Format("2006-01-02 15:04 UTC"))
		writeJSON(w, http.StatusOK, out)
	}
}
