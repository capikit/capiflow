package cli

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/auth"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/store"
)

// The accounts can be looked after on the server itself, straight on its
// database: the way back in when nobody can sign in.
func TestAccountsOnTheServer(t *testing.T) {
	ctx := context.Background()
	dsn := "file:" + filepath.Join(t.TempDir(), "shop.db")
	t.Setenv("CAPIFLOW_DATA_DIR", t.TempDir())
	t.Setenv("CAPIFLOW_DB_DSN", dsn)
	says := func(want string, args ...string) string {
		t.Helper()
		out := runCLI(t, append([]string{"local"}, args...)...)
		if !regexp.MustCompile(want).MatchString(out) {
			t.Fatalf("local %s says %q, want %q", strings.Join(args, " "), out, want)
		}
		return out
	}
	refused := func(want string, args ...string) {
		t.Helper()
		if err := capiflow(ctx, append([]string{"local"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("local %s: %v, want %q", strings.Join(args, " "), err, want)
		}
	}

	says(`(?s)^applied: \[\]\npending: \[\w.*\]\n$`, "migrate", "status")
	says(``, "migrate")
	says(`(?s)^applied: \[\w.*\]\npending: \[\]\n$`, "migrate", "status")

	const ana, bruno, password = "ana@example.com", "bruno@example.com", "a long enough password"
	t.Setenv("CAPIFLOW_NEW_PASSWORD", "short")
	refused("8 characters", "user", "create", "--email", ana, "--name", "Ana")
	t.Setenv("CAPIFLOW_NEW_PASSWORD", password)
	refused("choose en, pt-BR or es", "user", "create", "--email", ana, "--name", "Ana", "--language", "xx")
	says(`ana@example.com created \(admin: true\)`, "user", "create", "--email", ana, "--name", "Ana")
	says(`bruno@example.com created \(admin: false\)`, "user", "create", "--email", bruno, "--name", "Bruno")
	refused("another account has this e-mail", "user", "create", "--email", bruno, "--name", "Bruno")

	st, err := store.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// signedIn gives an account a session, and says whether one still works.
	signedIn := func(email string) func() bool {
		t.Helper()
		u, err := st.UserByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		_, hash, _ := auth.NewToken("ses_")
		if err := st.CreateSession(ctx, hash, u.ID, "test", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return func() bool { _, err := st.SessionUser(ctx, hash); return err == nil }
	}

	refused("--email", "user", "disable")
	refused("no user with the e-mail nobody@example.com", "user", "disable", "--email", "nobody@example.com")
	works := signedIn(bruno)
	says(`bruno@example.com is disabled`, "user", "disable", "--email", bruno)
	if works() {
		t.Error("the session of a disabled account still works")
	}
	says(`bruno@example.com\s+Bruno\s+no\s+disabled\s+-`, "user", "list")
	says(`bruno@example.com can sign in again`, "user", "enable", "--email", bruno)
	says(`bruno@example.com is an administrator`, "user", "admin", "--email", bruno)
	says(`bruno@example.com\s+Bruno\s+yes\s+active\s+-`, "user", "list")
	says(`bruno@example.com is no longer an administrator`, "user", "admin", "--email", bruno, "--revoke")

	refused("--email", "user", "password")
	refused("no user with the e-mail nobody@example.com", "user", "password", "--email", "nobody@example.com")
	works = signedIn(ana)
	t.Setenv("CAPIFLOW_NEW_PASSWORD", "another long password")
	says(`password of ana@example.com changed; its sessions were ended`, "user", "password", "--email", ana)
	if works() {
		t.Error("a session from before the new password still works")
	}
	if u, err := st.UserByEmail(ctx, ana); err != nil || !auth.CheckPassword(u.PasswordHash, "another long password") {
		t.Errorf("the new password does not work: %v", err)
	}
	t.Setenv("CAPIFLOW_NEW_PASSWORD", "")
	refused("CAPIFLOW_NEW_PASSWORD", "user", "password", "--email", ana) // no terminal to ask on

	refused("--for", "user", "invite")
	refused("--days goes from 1 to 30", "user", "invite", "--for", "Carla", "--days", "31")
	out := says(`Invite for Carla, valid until `, "user", "invite", "--for", "Carla", "--days", "2")
	_, token, _ := strings.Cut(strings.TrimSpace(out), "/invite/")
	inv, err := st.InviteByToken(ctx, auth.HashToken(token))
	if left := time.Until(inv.ExpiresAt); err != nil || inv.Label != "Carla" || left < 47*time.Hour || left > 48*time.Hour {
		t.Errorf("the link does not open the invite: %+v %v", inv, err)
	}

	events, err := st.ListAudit(ctx, domain.AuditQuery{})
	if err != nil {
		t.Fatal(err)
	}
	var done []string
	for _, e := range slices.Backward(events) {
		if e.Via == "cli" {
			done = append(done, e.Action)
		}
	}
	if want := []string{"user.disable", "user.enable", "user.admin.grant", "user.admin.revoke", "auth.password"}; !slices.Equal(done, want) {
		t.Errorf("the activity log has %v, want %v", done, want)
	}
}
