package db

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestActivitySurvivesReopen(t *testing.T) {
	for _, suppliedID := range []bool{false, true} {
		name := "generated client ID"
		if suppliedID {
			name = "supplied client ID"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "persistent.db")
			database, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := database.Close(); err != nil {
					t.Error(err)
				}
			})
			started := time.Date(2026, time.December, 30, 9, 0, 0, 0, time.UTC)
			want := Activity{
				Project: "project-雪", GitRemote: "ssh://git@example.com/team/project.git",
				StartedAt: started, EndedAt: started.Add(95 * time.Second),
				Filename: "src/hello world.go", Filetype: "go", LinesAdded: 23, LinesRemoved: 7,
				GitBranch: "feature/persistence", ActionsPerMinute: 42.5, WordsPerMinute: 63.25,
				Editor: "vscode", Machine: "workstation",
			}
			if suppliedID {
				want.ClientID = uuid.NewString()
			}
			originalID := want.ClientID
			if err := database.InsertActivity(&want); err != nil {
				t.Fatal(err)
			}
			if suppliedID && want.ClientID != originalID {
				t.Fatalf("client ID replaced: %q != %q", want.ClientID, originalID)
			}
			if _, err := uuid.Parse(want.ClientID); err != nil {
				t.Fatalf("invalid client ID: %v", err)
			}
			if want.ID == 0 {
				t.Fatal("missing database ID")
			}
			if err := database.Close(); err != nil {
				t.Fatal(err)
			}
			database, err = Open(path)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := database.GetUnsyncedActivities(10)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 {
				t.Fatalf("got %d rows, want 1", len(rows))
			}
			got := *rows[0]
			if got.CreatedAt.IsZero() {
				t.Error("missing creation timestamp")
			}
			if !got.StartedAt.Equal(want.StartedAt) || !got.EndedAt.Equal(want.EndedAt) {
				t.Error("activity timestamps changed")
			}
			got.StartedAt, got.EndedAt, got.CreatedAt = want.StartedAt, want.EndedAt, time.Time{}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("persisted activity = %+v, want %+v", got, want)
			}
		})
	}
}

func TestMarkSyncedRollsBackFailedBatch(t *testing.T) {
	database := setupTestDB(t)
	started := time.Date(2026, time.December, 30, 9, 0, 0, 0, time.UTC)
	var ids []int64
	for index := range 3 {
		activity := &Activity{StartedAt: started.Add(time.Duration(index) * time.Minute), EndedAt: started.Add(time.Duration(index+1) * time.Minute)}
		if err := database.InsertActivity(activity); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, activity.ID)
	}
	// Fail the second update, after the first has succeeded within the transaction.
	if _, err := database.conn.Exec(fmt.Sprintf(`CREATE TRIGGER reject_sync BEFORE UPDATE OF synced ON activities
 WHEN OLD.id = %d BEGIN SELECT RAISE(ABORT, 'injected sync failure'); END`, ids[1])); err != nil {
		t.Fatal(err)
	}
	if err := database.MarkSynced(ids); err == nil {
		t.Fatal("expected batch failure")
	}
	assertStats := func(wantUnsynced int64) {
		t.Helper()
		stats, err := database.GetStats()
		if err != nil {
			t.Fatal(err)
		}
		if stats.Total != 3 || stats.Unsynced != wantUnsynced {
			t.Fatalf("stats = %+v, want total=3 unsynced=%d", stats, wantUnsynced)
		}
	}
	assertStats(3)
	rows, err := database.GetUnsyncedActivities(10)
	if err != nil {
		t.Fatal(err)
	}
	var gotIDs []int64
	for _, row := range rows {
		gotIDs = append(gotIDs, row.ID)
	}
	if !reflect.DeepEqual(gotIDs, ids) {
		t.Fatalf("queue IDs = %v, want %v", gotIDs, ids)
	}
	if _, err := database.conn.Exec("DROP TRIGGER reject_sync"); err != nil {
		t.Fatal(err)
	}
	if err := database.MarkSynced(ids); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	assertStats(0)
}
