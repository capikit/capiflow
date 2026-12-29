package store

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Two servers never migrate one database at the same time: the second waits,
// and says so in the end. The lock ends with whoever has it.
func TestMigrationLock(t *testing.T) { checkMigrationLock(t, newStore(t)) }

func TestMigrationLockElsewhere(t *testing.T) { checkMigrationLock(t, elsewhere(t)) }

func checkMigrationLock(t *testing.T, st *Store) {
	ctx := context.Background()
	unlock, err := st.lockMigrations(ctx)
	must(t, err)
	old := migrationWait
	defer func() { migrationWait = old }()
	migrationWait = 300 * time.Millisecond
	if _, err := st.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "another server is migrating") {
		t.Errorf("two at once: %v", err)
	}
	cut, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := st.lockMigrations(cut); err == nil {
		t.Error("a cancelled wait got the lock")
	}
	migrationWait = old
	go func() { time.Sleep(300 * time.Millisecond); unlock() }()
	if applied, err := st.Migrate(ctx); err != nil || len(applied) != 0 {
		t.Errorf("after the other one: applied %v, %v", applied, err)
	}
}

// Going back a version works on the database the newer one left, and the
// older one can tell.
func TestNewerMigrations(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	if newer, err := st.NewerMigrations(ctx); err != nil || len(newer) != 0 {
		t.Fatalf("a database of this version: %v %v", newer, err)
	}
	if _, err := st.db.ExecContext(ctx, "INSERT INTO bun_migrations (name, group_id, migrated_at) VALUES ('29990101000001', 9, CURRENT_TIMESTAMP)"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if newer, err := st.NewerMigrations(ctx); err != nil || len(newer) != 1 || newer[0] != "29990101000001" {
		t.Errorf("got %v %v", newer, err)
	}
	st.Close()
	if _, err := st.NewerMigrations(ctx); err == nil {
		t.Error("a closed database answered")
	}
}

// Times come back as exact as they were written, from any time zone.
func TestExactTimes(t *testing.T) { checkExactTimes(t, newStore(t)) }

func TestExactTimesElsewhere(t *testing.T) { checkExactTimes(t, elsewhere(t)) }

func checkExactTimes(t *testing.T, st *Store) {
	ctx := context.Background()
	at := time.Date(2030, 1, 2, 3, 4, 5, 678901000, time.FixedZone("", -3*60*60))
	id := "exact-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	if _, err := st.db.NewInsert().Model(&agentTurnRow{ID: id, WorkspaceID: "w", ConversationID: "c", UserID: "u", Status: "done", StartedAt: at}).Exec(ctx); err != nil {
		t.Fatal(err)
	}
	var got agentTurnRow
	if err := st.db.NewSelect().Model(&got).Where("id = ?", id).Scan(ctx); err != nil || !got.StartedAt.Equal(at) {
		t.Errorf("%v came back as %v (%v)", at, got.StartedAt, err)
	}
}
