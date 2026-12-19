package store

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestFiles verifies traversal rejection and never deleting unrelated files.
func TestFiles(t *testing.T) {
	f := Files{Root: t.TempDir()}
	for _, v := range [][2]string{{"../", Week}, {"sh600519", "../../settings.json"}, {"", Week}, {"sz000001", Settings}, {"sh000001", Log}, {"sh600519.exe", Report}} {
		if _, err := f.Path(v[0], v[1]); err == nil {
			t.Error(v)
		}
	}
	const sym = "sh600519"
	if err := f.Write(sym, Week, map[string]int{"v": 1}); err != nil {
		t.Fatal(err)
	}
	path, _ := f.Path(sym, Week)
	unrelated := filepath.Join(filepath.Dir(path), "notes.txt")
	if err := os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(sym, Week, make(chan int)); err == nil {
		t.Fatal("accepted unencodable data")
	}
	var doc map[string]int
	if f.Read(sym, Week, &doc) != nil || doc["v"] != 1 {
		t.Fatal("failed write destroyed good file")
	}
	if err := f.Purge(sym); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(unrelated); err != nil || string(data) != "keep" {
		t.Fatal("deleted unrelated file")
	}
}

// TestAtomicSnapshots checks that a reader cannot observe partial JSON.
func TestAtomicSnapshots(t *testing.T) {
	f := Files{Root: t.TempDir()}
	if err := f.Write("", Settings, []int{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 60 {
				var v []int
				if err := f.Read("", Settings, &v); err != nil || len(v) != 3 {
					t.Errorf("partial read: %v %v", v, err)
					return
				}
			}
		}()
	}
	for i := range 10 {
		if err := f.Write("", Settings, []int{i, i + 1, i + 2}); err != nil {
			t.Fatal(err)
		}
	}
	group.Wait()
}
