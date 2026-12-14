package storetest

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// Two copies are independent databases, each already migrated: both take
// a project without a Migrate call, and a write to one never shows in the
// other.
func TestOpenGivesIndependentMigratedCopies(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	a := Open(t, filepath.Join(dir, "a.db"))
	b := Open(t, filepath.Join(dir, "b.db"))
	create := func(st store.Store, name string) {
		t.Helper()
		if _, err := st.CreateProject(ctx, store.RegistryProject{
			Name: name, AllowedOrigins: "[]"},
			store.AuditEntry{Actor: "test", Action: "project.create"}); err != nil {
			t.Fatal(err)
		}
	}
	create(a, "blog")
	create(a, "docs")
	create(b, "shop")
	for name, want := range map[string]struct {
		st store.Store
		n  int
	}{"a": {a, 2}, "b": {b, 1}} {
		projects, _, err := want.st.LoadRegistry(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(projects) != want.n {
			t.Errorf("%s holds %d projects, want %d", name, len(projects), want.n)
		}
	}
}

// AddNotification returns the id of the notification it added, the newest,
// and fails its test on a project the store does not have.
func TestAddNotification(t *testing.T) {
	st := Open(t, filepath.Join(t.TempDir(), "a.db"))
	id, err := st.CreateProject(context.Background(), store.RegistryProject{Name: "blog", AllowedOrigins: "[]"},
		store.AuditEntry{Actor: "test", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	first := AddNotification(t, st, store.NewNotification{Type: store.NotifyUptimeDown, ProjectID: id, Subject: "https://a.com"})
	second := AddNotification(t, st, store.NewNotification{Type: store.NotifyUptimeDown, ProjectID: id, Subject: "https://b.com"})
	ns, err := st.ListNotifications(context.Background(), store.NotificationFilter{})
	if err != nil || len(ns) != 2 || ns[0].ID != second || ns[1].ID != first || ns[0].Subject != "https://b.com" {
		t.Fatalf("notifications = %+v, %v; want ids %d then %d", ns, err, second, first)
	}
	if msg := fatalOf(t, func(tb testing.TB) {
		AddNotification(tb, st, store.NewNotification{Type: store.NotifyUptimeDown, ProjectID: id + 1, Subject: "x"})
	}); msg == "" {
		t.Error("a notification for an unknown project did not fail the test")
	}
}

// fatalTB records a Fatal and stops the calling goroutine, as testing.T
// does, so a test can watch a helper fail without failing itself.
type fatalTB struct {
	testing.TB
	msg string
}

func (f *fatalTB) Fatal(args ...any) {
	f.msg = fmt.Sprint(args...)
	runtime.Goexit()
}

func fatalOf(t *testing.T, fn func(testing.TB)) string {
	t.Helper()
	f := &fatalTB{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(f)
	}()
	<-done
	return f.msg
}

func TestCopyFailsTheTestOnAnUnwritablePath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing", "x.db")
	if msg := fatalOf(t, func(tb testing.TB) { Copy(tb, missing) }); msg == "" {
		t.Error("Copy into a missing directory did not fail the test")
	}
}

// A template that failed to migrate fails every test that asks for a
// copy, not only the first.
func TestCopyFailsEveryTestWhenMigrationFailed(t *testing.T) {
	Copy(t, filepath.Join(t.TempDir(), "ok.db"))
	saved := imageErr
	imageErr = errors.New("migration failed")
	t.Cleanup(func() { imageErr = saved })
	if msg := fatalOf(t, func(tb testing.TB) { Copy(tb, filepath.Join(t.TempDir(), "x.db")) }); msg != "migration failed" {
		t.Errorf("Copy failed with %q, want the migration's error", msg)
	}
}

func TestMigratedReportsAnUnopenablePath(t *testing.T) {
	if _, err := migrated(filepath.Join(t.TempDir(), "missing", "x.db")); err == nil {
		t.Error("migrated in a missing directory returned no error")
	}
}
