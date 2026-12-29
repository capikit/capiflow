package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"github.com/capikit/capiflow/internal/domain"
)

type appRow struct {
	bun.BaseModel `bun:"table:apps"`
	ID            string     `bun:",pk,type:varchar(64)"`
	WorkspaceID   string     `bun:",notnull,type:varchar(64)"`
	ProjectID     string     `bun:",notnull,type:varchar(64),default:''"`
	Slug          string     `bun:",notnull,type:varchar(64)"`
	Name          string     `bun:",notnull,type:varchar(200)"`
	Access        string     `bun:",notnull,type:varchar(16)"`
	Domain        string     `bun:",nullzero,type:varchar(253)"` // NULL without one, so that it can be unique
	Spec          domain.App `bun:",type:json"`
	CreatedBy     string     `bun:",notnull,type:varchar(64),default:''"`
	CreatedAt     time.Time  `bun:",notnull"`
	UpdatedAt     time.Time  `bun:",notnull"`
}

func (r *appRow) toDomain() domain.App {
	a := r.Spec
	a.ID, a.WorkspaceID, a.ProjectID, a.Slug, a.Name, a.Access, a.Domain = r.ID, r.WorkspaceID, r.ProjectID, r.Slug, r.Name, r.Access, r.Domain
	a.CreatedBy, a.CreatedAt, a.UpdatedAt = r.CreatedBy, r.CreatedAt, r.UpdatedAt
	return a
}

// ListApps returns the apps of a workspace, newest change first.
func (s *Store) ListApps(ctx context.Context, ws string) ([]domain.App, error) {
	var rows []appRow
	if err := s.rd.NewSelect().Model(&rows).Where("workspace_id = ?", ws).Order("updated_at DESC").Scan(ctx); err != nil {
		return nil, err
	}
	out := make([]domain.App, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].toDomain())
	}
	return out, nil
}

// App loads an app of a workspace by id or slug.
func (s *Store) App(ctx context.Context, ws, idOrSlug string) (domain.App, error) {
	var r appRow
	err := s.rd.NewSelect().Model(&r).Where("workspace_id = ? AND (id = ? OR slug = ?)", ws, idOrSlug, idOrSlug).Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.App{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.App{}, err
	}
	return r.toDomain(), nil
}

// AppByID loads an app of any workspace by its id: apps are served at
// /apps/<id>, an address that says nothing about the app or its workspace.
func (s *Store) AppByID(ctx context.Context, id string) (domain.App, error) {
	var r appRow
	err := s.rd.NewSelect().Model(&r).Where("id = ?", id).Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.App{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.App{}, err
	}
	return r.toDomain(), nil
}

// callByID gives the forms and buttons that name a workflow its id, which
// stays the same when the workflow gets another name.
func callByID(ctx context.Context, db bun.IDB, a domain.App) error {
	var names *domain.Names
	for _, p := range a.Pages {
		for _, b := range p.AllBlocks() {
			ref, _ := b.Props["workflow"].(string)
			if strings.TrimSpace(ref) == "" {
				continue
			}
			if names == nil {
				n, err := workflowNames(ctx, db, a.WorkspaceID)
				if err != nil {
					return err
				}
				names = &n
			}
			b.Props["workflow"] = names.OrSame(ref)
		}
	}
	return nil
}

// SaveApp creates an app (empty ID) or replaces one, and keeps the version
// this makes (app_versions.go). A slug already used by another app of the
// workspace is a conflict. Its address stays as it is (SetAppDomain).
func (s *Store) SaveApp(ctx context.Context, a domain.App) (domain.App, error) {
	if err := a.Normalize(); err != nil {
		return domain.App{}, err
	}
	t := now()
	var out domain.App
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var other appRow
		err := tx.NewSelect().Model(&other).Where("workspace_id = ? AND slug = ?", a.WorkspaceID, a.Slug).Limit(1).Scan(ctx)
		if err == nil && other.ID != a.ID {
			return domain.Invalid("slug", "another app of this workspace is already called "+a.Slug)
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := callByID(ctx, tx, a); err != nil {
			return err
		}
		isNew := a.ID == ""
		var was *domain.App
		if !isNew {
			var cur appRow
			if err := tx.NewSelect().Model(&cur).Where("id = ? AND workspace_id = ?", a.ID, a.WorkspaceID).Scan(ctx); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return domain.ErrNotFound
				}
				return err
			}
			before := cur.toDomain()
			was = &before
			a.CreatedAt, a.CreatedBy = cur.CreatedAt, cur.CreatedBy
			if a.ProjectID == "" {
				a.ProjectID = cur.ProjectID
			}
		} else {
			a.ID, a.CreatedAt = domain.NewID(), t
		}
		a.UpdatedAt, a.Domain = t, ""
		if was != nil {
			a.Domain = was.Domain
		}
		row := appRow{Domain: a.Domain, ID: a.ID, WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, Slug: a.Slug, Name: a.Name, Access: a.Access,
			Spec: a, CreatedBy: a.CreatedBy, CreatedAt: a.CreatedAt, UpdatedAt: t}
		if isNew {
			_, err = tx.NewInsert().Model(&row).Exec(ctx)
		} else {
			_, err = tx.NewUpdate().Model(&row).WherePK().Exec(ctx)
		}
		if isUnique(err) {
			return domain.Invalid("slug", "another app of this workspace is already called "+a.Slug)
		}
		if err != nil {
			return err
		}
		out = row.toDomain()
		return recordAppVersion(ctx, tx, was, out, t)
	})
	return out, err
}

// SetAppDomain gives an app the address of its own, or takes it away (empty).
func (s *Store) SetAppDomain(ctx context.Context, ws, id, host string) error {
	row := appRow{ID: id, Domain: host, UpdatedAt: now()}
	res, err := s.db.NewUpdate().Model(&row).Column("domain", "updated_at").Where("workspace_id = ? AND id = ?", ws, id).Exec(ctx)
	if isUnique(err) {
		return domain.ErrDomainTaken(host)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// AppAt is the app that has an address, of any workspace.
func (s *Store) AppAt(ctx context.Context, host string) (domain.App, error) {
	var r appRow
	err := s.rd.NewSelect().Model(&r).Where("domain = ?", host).Limit(1).Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.App{}, domain.ErrNotFound
	}
	return r.toDomain(), err
}

// AppDomains are the addresses that apps have of their own, each with the id
// of its app.
func (s *Store) AppDomains(ctx context.Context) (map[string]string, error) {
	var rows []appRow
	if err := s.rd.NewSelect().Model(&rows).Column("id", "domain").Where("domain IS NOT NULL").Scan(ctx); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.Domain] = r.ID
	}
	return out, nil
}

// DeleteApp removes an app.
func (s *Store) DeleteApp(ctx context.Context, ws, id string) error {
	res, err := s.db.NewDelete().Model((*appRow)(nil)).Where("workspace_id = ? AND id = ?", ws, id).Exec(ctx)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	// Its personal links open nothing any more, and its versions go with it.
	for _, of := range []any{(*appLinkRow)(nil), (*appVersionRow)(nil)} {
		if _, err := s.db.NewDelete().Model(of).Where("workspace_id = ? AND app_id = ?", ws, id).Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// CountApps counts the apps of a project.
func (s *Store) CountApps(ctx context.Context, ws, projectID string) (int, error) {
	n, err := s.rd.NewSelect().Model((*appRow)(nil)).Where("workspace_id = ? AND project_id = ?", ws, projectID).Count(ctx)
	return int(n), err
}
