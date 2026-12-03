package main

import (
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "github.com/db-branch/db-branch/pkg/ext/proto/runtime/v1"
)

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestEnsureAdminSecret_32バイト以上の乱数を0600で作り再呼び出しでは変えない(t *testing.T) {
	dir := t.TempDir()
	pw, err := ensureAdminSecret(dir)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(pw)
	if err != nil || len(raw) < 32 {
		t.Fatalf("secret must be at least 32 random bytes in hex, got %q (%v)", pw, err)
	}
	if got := mode(t, filepath.Join(dir, adminSecretFile)); got != 0o600 {
		t.Fatalf("secret mode = %04o, want 0600", got)
	}
	again, err := ensureAdminSecret(dir)
	if err != nil || again != pw {
		t.Fatalf("ensure must keep the secret: %q vs %q (%v)", again, pw, err)
	}
	other, _ := ensureAdminSecret(t.TempDir())
	if other == pw {
		t.Fatal("two instances must not share a secret")
	}
}

func TestRotateAdminSecret_作り直して0600に締める(t *testing.T) {
	dir := t.TempDir()
	old, _ := ensureAdminSecret(dir)
	// a file left loose by something else is tightened too
	if err := os.Chmod(filepath.Join(dir, adminSecretFile), 0o644); err != nil {
		t.Fatal(err)
	}
	pw, err := rotateAdminSecret(dir)
	if err != nil || pw == old {
		t.Fatalf("rotate: %q (old %q) %v", pw, old, err)
	}
	if got := mode(t, filepath.Join(dir, adminSecretFile)); got != 0o600 {
		t.Fatalf("mode = %04o, want 0600", got)
	}
	if read, _ := readAdminSecret(dir); read != pw {
		t.Fatalf("read %q, want %q", read, pw)
	}
}

func TestReadAdminSecret_無ければ空で壊れていればエラー(t *testing.T) {
	dir := t.TempDir()
	if pw, err := readAdminSecret(dir); err != nil || pw != "" {
		t.Fatalf("missing: %q %v", pw, err)
	}
	if err := os.WriteFile(filepath.Join(dir, adminSecretFile), []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readAdminSecret(dir); err == nil {
		t.Fatal("a secret that is too short must be refused")
	}
	if _, err := ensureAdminSecret(filepath.Join(dir, "no", "such")); err == nil {
		t.Fatal("an unwritable state dir must be an error")
	}
}

func TestPrepareStart_管理者のパスワードを作りusersに写すのはダイジェストだけ(t *testing.T) {
	m := newModule()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	i := instanceFor(t, srv)
	// an instance made before this fix: loose files, no secret
	_ = os.WriteFile(filepath.Join(i.StateDir, "logins.json"), []byte(`{"app":"`+hashPassword("x")+`"}`), 0o640)
	if _, err := m.PrepareStart(context.Background(), &pb.InstanceRequest{Instance: i}); err != nil {
		t.Fatal(err)
	}
	pw, err := readAdminSecret(i.StateDir)
	if err != nil || pw == "" {
		t.Fatalf("PrepareStart must make the secret: %q %v", pw, err)
	}
	ux, _ := os.ReadFile(filepath.Join(i.StateDir, "users.xml"))
	admin := string(ux)[strings.Index(string(ux), "<admin>"):strings.Index(string(ux), "</admin>")]
	if !strings.Contains(admin, hashPassword(pw)) || strings.Contains(string(ux), pw) || strings.Contains(admin, "<password>") {
		t.Fatalf("users.xml admin:\n%s", ux)
	}
	for _, f := range []string{"users.xml", "logins.json", adminSecretFile} {
		if got := mode(t, filepath.Join(i.StateDir, f)); got != 0o600 {
			t.Errorf("%s mode = %04o, want 0600", f, got)
		}
	}
	// a second start keeps the password the running tools know
	if _, err := m.PrepareStart(context.Background(), &pb.InstanceRequest{Instance: i}); err != nil {
		t.Fatal(err)
	}
	if again, _ := readAdminSecret(i.StateDir); again != pw {
		t.Fatal("PrepareStart must not change an existing secret")
	}
}

func TestPrepareClone_クローン元の秘密を引き継がず作り直す(t *testing.T) {
	m := newModule()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	i := instanceFor(t, srv)
	src := withAdminSecret(t, i) // what the copy of the source's state directory carries
	if _, err := m.PrepareClone(context.Background(), &pb.InstanceRequest{Instance: i}); err != nil {
		t.Fatal(err)
	}
	pw, _ := readAdminSecret(i.StateDir)
	if pw == "" || pw == src {
		t.Fatalf("the clone must have its own secret: %q (source %q)", pw, src)
	}
	if got := mode(t, filepath.Join(i.StateDir, adminSecretFile)); got != 0o600 {
		t.Fatalf("mode = %04o", got)
	}
	// the clone's server gets the new digest, not the source's
	if _, err := m.PrepareStart(context.Background(), &pb.InstanceRequest{Instance: i}); err != nil {
		t.Fatal(err)
	}
	ux, _ := os.ReadFile(filepath.Join(i.StateDir, "users.xml"))
	if !strings.Contains(string(ux), hashPassword(pw)) || strings.Contains(string(ux), hashPassword(src)) {
		t.Fatalf("users.xml:\n%s", ux)
	}
}

func TestAdminAccess_clickhouse_clientの環境変数にパスワードを入れる(t *testing.T) {
	m := newModule()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	i := instanceFor(t, srv)
	pw := withAdminSecret(t, i)
	a, err := m.AdminAccess(context.Background(), &pb.InstanceRequest{Instance: i})
	if err != nil {
		t.Fatal(err)
	}
	if a.Env["CLICKHOUSE_USER"] != "admin" || a.Env["CLICKHOUSE_PASSWORD"] != pw {
		t.Fatalf("env = %v", a.Env)
	}
	// a broken secret is an error, not a silent empty password
	_ = os.WriteFile(filepath.Join(i.StateDir, adminSecretFile), []byte("x"), 0o600)
	if _, err := m.AdminAccess(context.Background(), &pb.InstanceRequest{Instance: i}); err == nil {
		t.Fatal("expected error")
	}
}

func TestCreateUser_秘密が無い既存インスタンスでも管理者のダイジェストを書く(t *testing.T) {
	m := newModule()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	i := instanceFor(t, srv)
	if _, err := m.CreateUser(context.Background(), &pb.CreateUserRequest{Instance: i, User: "app", Password: "p"}); err != nil {
		t.Fatal(err)
	}
	pw, _ := readAdminSecret(i.StateDir)
	ux, _ := os.ReadFile(filepath.Join(i.StateDir, "users.xml"))
	if pw == "" || !strings.Contains(string(ux), hashPassword(pw)) || strings.Contains(string(ux), "<password></password>") {
		t.Fatalf("users.xml:\n%s", ux)
	}
	for _, f := range []string{"users.xml", "logins.json"} {
		if got := mode(t, filepath.Join(i.StateDir, f)); got != 0o600 {
			t.Errorf("%s mode = %04o, want 0600", f, got)
		}
	}
}

func TestRemoveInstance_管理者の秘密も消す(t *testing.T) {
	m := newModule()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	i := instanceFor(t, srv)
	withAdminSecret(t, i)
	if _, err := m.RemoveInstance(context.Background(), &pb.InstanceRequest{Instance: i}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(i.StateDir, adminSecretFile)); err == nil {
		t.Fatal("the admin secret must be removed")
	}
}

func TestPostFreeze_インスタンスが無くてもトークンのStateDirから管理者のパスワードを読む(t *testing.T) {
	m := newModule()
	var gotPW string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, gotPW, _ = r.BasicAuth()
		_, _ = io.ReadAll(r.Body)
	}))
	defer srv.Close()
	i := instanceFor(t, srv)
	pw := withAdminSecret(t, i)
	tok := &pb.FreezeToken{Data: encodeFreezeToken(freezeState{Host: "127.0.0.1", Port: i.Ports["http"], StateDir: i.StateDir, StoppedMerges: true, StoppedMoves: true})}
	if _, err := m.PostFreeze(context.Background(), &pb.PostFreezeRequest{Token: tok}); err != nil {
		t.Fatal(err)
	}
	if gotPW != pw {
		t.Fatalf("PostFreeze from a token must authenticate with the instance secret, got %q", gotPW)
	}
}

func TestPreFreeze_トークンにStateDirを入れる(t *testing.T) {
	m := newModule()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) == "SELECT count() FROM system.merges" {
			io.WriteString(w, `{"meta":[{"name":"c"}],"data":[["0"]],"rows":1}`)
		}
	}))
	defer srv.Close()
	i := instanceFor(t, srv)
	withAdminSecret(t, i)
	tok, err := m.PreFreeze(context.Background(), &pb.InstanceRequest{Instance: i})
	if err != nil {
		t.Fatal(err)
	}
	if st, ok := decodeFreezeToken(tok.Data); !ok || st.StateDir != i.StateDir {
		t.Fatalf("token = %+v", st)
	}
}
