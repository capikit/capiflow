package store

import (
	"context"
	"fmt"

	"github.com/uptrace/bun/migrate"

	"github.com/capikit/capiflow/internal/store/migrations"
)

// Migrate applies pending migrations and returns the names applied.
func (s *Store) Migrate(ctx context.Context) ([]string, error) {
	m := migrate.NewMigrator(s.db, migrations.Migrations, migrate.WithMarkAppliedOnSuccess(true))
	if err := m.Init(ctx); err != nil {
		return nil, fmt.Errorf("init migrations: %w", err)
	}
	unlock, err := s.lockMigrations(ctx)
	if err != nil {
		return nil, fmt.Errorf("lock migrations: %w", err)
	}
	defer unlock()
	group, err := m.Migrate(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.exactTimes(ctx); err != nil {
		return nil, fmt.Errorf("exact times: %w", err)
	}
	var names []string
	for _, mg := range group.Migrations {
		names = append(names, mg.String())
	}
	return names, nil
}

// NewerMigrations are the migrations in the database that this version does
// not know: a newer release made them, and this one was put back after it.
func (s *Store) NewerMigrations(ctx context.Context) ([]string, error) {
	m := migrate.NewMigrator(s.db, migrations.Migrations)
	applied, err := m.AppliedMigrations(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, mg := range migrations.Migrations.Sorted() {
		known[mg.Name] = true
	}
	var newer []string
	for _, mg := range applied {
		if !known[mg.Name] {
			newer = append(newer, mg.Name)
		}
	}
	return newer, nil
}

// MigrationStatus lists applied and pending migrations.
func (s *Store) MigrationStatus(ctx context.Context) (applied, pending []string, err error) {
	m := migrate.NewMigrator(s.db, migrations.Migrations)
	if err := m.Init(ctx); err != nil {
		return nil, nil, err
	}
	ms, err := m.MigrationsWithStatus(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, mg := range ms {
		if mg.IsApplied() {
			applied = append(applied, mg.String())
		} else {
			pending = append(pending, mg.String())
		}
	}
	return applied, pending, nil
}
