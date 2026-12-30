package installer

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
)

func TestSQLiteSetup(t *testing.T) {
	ctx := promptContext(t)
	root := t.TempDir()
	for _, input := range []string{"SQLite\n\n", "SQLite\n数据 file.sqlite\n"} {
		c := console.New(strings.NewReader(input), io.Discard, io.Discard)
		raw, err := askDatabase(ctx, c, "")
		if err != nil {
			t.Fatal(err)
		}
		name := strings.Split(input, "\n")[1]
		if name == "" {
			name = sqliteFile
		}
		if raw != "sqlite:"+name {
			t.Fatalf("unexpected URL %q", raw)
		}
		cfg := db.Config{URL: raw, BasePath: root}
		for range 2 {
			if err := verifyDatabase(ctx, c, cfg); err != nil {
				t.Fatal(err)
			}
		}
		if info, err := os.Stat(filepath.Join(root, name)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			t.Fatalf("unexpected SQLite file: %v, %v", info, err)
		}
	}
}

func TestSQLiteRejectInvalidPaths(t *testing.T) {
	ctx := promptContext(t)
	root := t.TempDir()
	for _, name := range []string{"", ":memory:", "file:db", ".", "../db", "x/../db", "public/db", "storage/app/public/db", "db?mode=memory", "db#fragment", "db\n", "//host/path", "missing/db"} {
		cfg := db.Config{URL: "sqlite:" + name, BasePath: root}
		if err := verifyDatabase(ctx, console.New(nil, io.Discard, io.Discard), cfg); err == nil {
			t.Errorf("accepted unsafe path %q", name)
		}
	}
	dir := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(root, "storage")); err == nil {
		s := webInstaller{root: root}
		if _, problem := s.database(ctx, webInput{Driver: "sqlite"}, true); problem == "" {
			t.Fatal("followed a storage symlink")
		}
	}
}

func TestWebSQLitePreflight(t *testing.T) {
	ctx := promptContext(t)
	root := t.TempDir()
	s := webInstaller{root: root}
	in := webInput{Driver: "sqlite"}
	path := filepath.Join(root, sqliteFile)
	raw, problem := s.database(ctx, in, false)
	if problem != "" || raw != "sqlite:"+sqliteFile {
		t.Fatal(problem)
	}
	if _, err := os.Stat(filepath.Join(root, "storage")); !os.IsNotExist(err) {
		t.Fatal("preflight wrote to project")
	}
	if _, problem := s.database(ctx, in, true); problem != "" {
		t.Fatal(problem)
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != 0 {
		t.Fatal("missing empty SQLite file")
	}
	if _, problem := s.database(ctx, in, false); problem != "" {
		t.Fatal(problem)
	}
	conn, err := db.Open(db.Config{URL: raw, BasePath: root}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE TABLE other_app (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, create := range []bool{false, true} {
		if _, problem := s.database(ctx, in, create); problem != "db_unrelated" {
			t.Fatalf("unexpected result %q", problem)
		}
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("unrelated database changed")
	}
	if files, err := os.ReadDir(filepath.Dir(path)); err != nil || len(files) != 1 {
		t.Fatal("unexpected journal files")
	}
}

func TestSQLiteInvalidFile(t *testing.T) {
	root := t.TempDir()
	name := filepath.Join(root, "private db.sqlite")
	if err := os.WriteFile(name, []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	err := verifyDatabase(promptContext(t), console.New(nil, io.Discard, io.Discard), db.Config{URL: "sqlite:" + name, BasePath: root})
	if !errors.Is(err, errSQLiteFile) || strings.Contains(err.Error(), name) {
		t.Fatalf("unexpected diagnostic %v", err)
	}
	if b, err := os.ReadFile(name); err != nil || string(b) != "not a database" {
		t.Fatal("invalid file changed")
	}
}

func TestSQLiteRestoreAndPendingWrites(t *testing.T) {
	root := t.TempDir()
	ctx := promptContext(t)
	c := console.New(nil, io.Discard, io.Discard)
	cfg := db.Config{URL: "sqlite:" + sqliteFile, BasePath: root}
	if err := verifyDatabase(ctx, c, cfg); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, sqliteFile)
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.WriteFile(path+suffix, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path+"-shm", make([]byte, 32768), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyDatabase(ctx, c, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+"-wal", []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyDatabase(ctx, c, cfg); !errors.Is(err, errSQLiteFile) {
		t.Fatalf("accepted pending writes: %v", err)
	}
}

func TestInstalledSQLiteMissingFile(t *testing.T) {
	ctx := promptContext(t)
	root := t.TempDir()
	if err := markInstalled(root); err != nil {
		t.Fatal(err)
	}
	cfg := db.Config{BasePath: root, URL: "sqlite:" + sqliteFile}
	if err := verifyDatabase(ctx, console.New(nil, io.Discard, io.Discard), cfg); !errors.Is(err, errSQLiteFile) {
		t.Fatalf("recreated missing database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, sqliteFile)); !os.IsNotExist(err) {
		t.Fatal("created a file after data loss")
	}
}
