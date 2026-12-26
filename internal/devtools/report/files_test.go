package report_test

import (
	"os"
	"testing"

	"go.catchadmin.com/catchadmin/internal/devtools/report"
)

func TestStagedUpdatePreservesEdits(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "go.mod"
	write := func(text string) {
		t.Helper()
		if err := root.WriteFile(name, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		if data, err := root.ReadFile(name); err != nil || string(data) != want {
			t.Fatalf("read %q, want %q, err %v", data, want, err)
		}
	}
	var r report.Report
	r.Update(name, []byte("original"), []byte("installed"))
	file := &r.Files[0]
	file.PlanWrite()
	write("edited before installation")
	if err := file.WriteIfUnchanged(root); err == nil {
		t.Fatal("overwrote an edit made after staging")
	}
	check("edited before installation")

	write("original")
	if err := file.WriteIfUnchanged(root); err != nil {
		t.Fatal(err)
	}
	check("installed")
	write("edited after installation")
	if err := file.Restore(root); err == nil {
		t.Fatal("rolled back an edit made after installation")
	}
	check("edited after installation")
}

func TestRestoreDistinguishesEmptyAndNewFiles(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile("go.sum", nil, 0644); err != nil {
		t.Fatal(err)
	}
	var r report.Report
	r.Update("go.sum", []byte{}, []byte("checksums"))
	r.Update("plugins.lock", nil, []byte("lock"))
	for i := range r.Files {
		file := &r.Files[i]
		file.PlanWrite()
		if err := file.WriteIfUnchanged(root); err != nil {
			t.Fatal(err)
		}
		if err := file.Restore(root); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := root.ReadFile("go.sum"); err != nil || len(data) != 0 {
		t.Fatalf("expected the original empty file, got %q, %v", data, err)
	}
	if _, err := root.Stat("plugins.lock"); !os.IsNotExist(err) {
		t.Fatalf("expected the new file to be removed, got %v", err)
	}
}
