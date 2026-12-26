package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnblind(t *testing.T) {
	tmp := t.TempDir()
	a, b := filepath.Join(tmp, "a"), filepath.Join(tmp, "b")
	if os.WriteFile(a, []byte("original"), 0600) != nil || os.WriteFile(b, []byte("candidate"), 0600) != nil {
		t.Fatal("fixture")
	}
	list := filepath.Join(tmp, "set.csv")
	root := filepath.Join(tmp, "study")
	if e := save(list, [][]string{{"model", "scene", "baseline", "candidate", "manual_review"}, {"test", "test", a, b, "1"}}); e != nil {
		t.Fatal(e)
	}
	if e := prepare(list, root); e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	if score(root, &out) == nil {
		t.Fatal("accepted blank votes")
	}
	key, e := read(filepath.Join(root, "key.csv"))
	if e != nil {
		t.Fatal(e)
	}
	winner := key[1][3]
	contents, e := os.ReadFile(filepath.Join(root, "review", "0001-"+winner+".jpg"))
	if e != nil || string(contents) != "candidate" {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "review", "votes.csv"), []byte("id,preference,hits,results,corrections,tags\n0001,"+winner+",7,10,1,4\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = score(root, &out); e != nil || !strings.Contains(out.String(), "70.0%") || !strings.Contains(out.String(), "25.0%") {
		t.Fatal(e, out.String())
	}
}
