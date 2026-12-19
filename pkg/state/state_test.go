package state

import (
	"fmt"
	"os"
	"sync"
	"testing"
	"time"
)

func TestStoreLifecycleAndLogs(t *testing.T) {
	st := New(t.TempDir())
	empty, err := st.List()
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty list, got %v (err=%v)", empty, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	rec1 := Record{Name: "box-a", Hostname: "host-a", Command: []string{"/bin/echo", "hi"}, Status: "exited", ExitCode: 0, PID: 101, CreatedAt: now}
	rec2 := Record{Name: "box-b", Hostname: "host-b", Command: []string{"/bin/false"}, Status: "exited", ExitCode: 1, PID: 102, CreatedAt: now.Add(2 * time.Second)}
	if err := st.Save(rec1); err != nil {
		t.Fatalf("Save rec1: %v", err)
	}
	if err := st.Save(rec2); err != nil {
		t.Fatalf("Save rec2: %v", err)
	}

	loaded, err := st.Load("box-a")
	if err != nil || loaded.Hostname != "host-a" || loaded.PID != 101 {
		t.Fatalf("Load mismatch: %+v (err=%v)", loaded, err)
	}
	list, err := st.List()
	if err != nil || len(list) != 2 || list[0].Name != "box-b" || list[1].Name != "box-a" {
		t.Fatalf("unexpected list ordering: %+v (err=%v)", list, err)
	}

	logPath, err := st.LogPath("box-a")
	if err != nil {
		t.Fatalf("LogPath: %v", err)
	}
	if err := os.WriteFile(logPath, []byte("hello from container\n"), 0o644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	gotLogs, err := st.ReadLogs("box-a")
	if err != nil || gotLogs != "hello from container\n" {
		t.Fatalf("ReadLogs mismatch: %q (err=%v)", gotLogs, err)
	}
	if err := st.Remove("box-a"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := st.Load("box-a"); err == nil {
		t.Fatal("expected error loading removed container")
	}
}

func TestValidateNameRejectsBadNames(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../escape", "a/b", "a\\b", "bad name", "semi;colon"} {
		if err := ValidateName(name); err == nil {
			t.Fatalf("expected ValidateName(%q) to fail", name)
		}
	}
}

func TestStoreConcurrentWrites(t *testing.T) {
	st := New(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			rec := Record{Name: fmt.Sprintf("worker-%d", id), Hostname: "h", Command: []string{"/bin/true"}, Status: "exited", CreatedAt: time.Now().UTC()}
			for j := 0; j < 5; j++ {
				if err := st.Save(rec); err != nil {
					t.Errorf("Save failed: %v", err)
				}
				if _, err := st.List(); err != nil {
					t.Errorf("List failed: %v", err)
				}
			}
		}(i)
	}
	wg.Wait()
}
