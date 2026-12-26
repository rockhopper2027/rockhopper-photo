package main

import "testing"

func TestBlindKey(t *testing.T) {
	key := map[string]Pair{"R01": {Sample: Sample{ID: 7, Tags: []string{"人"}}, Candidate: "B"}}
	v := Vote{ID: "R01", Preference: "B", Wrong: []int{1}, Relevant: []string{}, Reason: "有层次"}
	r, e := decodePairs(key, []Vote{v})
	if e != nil || r[7].Outcome != "候选" {
		t.Fatal(r, e)
	}
	v.Wrong = []int{2}
	if _, e = decodePairs(key, []Vote{v}); e == nil {
		t.Fatal("bad index")
	}
	if _, e = decodePairs(key, nil); e == nil {
		t.Fatal("empty votes")
	}
}
