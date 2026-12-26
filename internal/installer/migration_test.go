package installer

import (
	"io"
	"slices"
	"strings"
	"testing"

	"go.laravel.com/console"
)

func TestMigrationOutput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "No pending migrations found.\n", "数据库迁移完成，共执行 0 个迁移\n"},
		{"single", "Migrating `first`...\n1 migration ran.\n", "数据库迁移完成，共执行 1 个迁移\n"},
		{"multiple", "Loading schema dump `schema.sql`...\nMigrating `first`...\r\nMigrating `second`...\n2 migrations ran.\n", "数据库迁移完成，共执行 2 个迁移\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, size := range []int{1, len(tc.input)} {
				var log strings.Builder
				m := migrationOutput{ctx: promptContext(t), console: console.New(nil, io.Discard, &log)}
				for part := range slices.Chunk([]byte(tc.input), size) {
					m.Write(part)
				}
				if log.Len() != 0 {
					t.Fatalf("printed before child exited: %q", log.String())
				}
				m.finish(nil)
				if log.String() != tc.want {
					t.Fatalf("unexpected output %q", log.String())
				}
			}
		})
	}
}

func TestMigrationConfirmationIsVisibleBeforeInput(t *testing.T) {
	for _, suffix := range []string{"[y/N] ", "[Y/n] "} {
		var log strings.Builder
		m := migrationOutput{ctx: promptContext(t), console: console.New(nil, io.Discard, &log)}
		io.WriteString(&m, "Warning\nContinue? ")
		io.WriteString(&m, suffix)
		if log.String() != "Warning\nContinue? "+suffix {
			t.Fatalf("hidden prompt: %q", log.String())
		}
		io.WriteString(&m, "Command cancelled.\n")
		m.finish(console.Exit(1))
		if !strings.HasSuffix(log.String(), "Command cancelled.\n") {
			t.Fatalf("unexpected cancellation output %q", log.String())
		}
	}
}

func TestMigrationFailureKeepsDetails(t *testing.T) {
	var log strings.Builder
	m := migrationOutput{ctx: promptContext(t), console: console.New(nil, io.Discard, &log)}
	io.WriteString(&m, "Migrating `first`...\n")
	first := m.spinner
	io.WriteString(&m, "Migrating `second`...\n")
	if first == nil || m.spinner != first {
		t.Fatal("expected one spinner for both migrations")
	}
	io.WriteString(&m, "migration `second` failed:\npermission denied")
	m.finish(console.Exit(1))
	if want := "数据库迁移失败\nmigration `second` failed:\npermission denied"; log.String() != want {
		t.Fatalf("unexpected failure output %q", log.String())
	}
}

func TestMigrationLabelPreservesNameOnNarrowTerminals(t *testing.T) {
	const name = "2026_12_10_000000_create_admin_table"
	if got := migrationLabel(promptContext(t), 80, name); got != "正在迁移 "+name {
		t.Fatalf("unexpected label %q", got)
	}
	if got := migrationLabel(promptContext(t), 33, name); got != "正在迁移 ...create_admin_table" {
		t.Fatalf("unexpected narrow label %q", got)
	}
}
