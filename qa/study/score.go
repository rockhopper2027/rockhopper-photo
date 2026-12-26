package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type Vote struct {
	ID         string   `json:"id"`
	Preference string   `json:"preference"`
	Wrong      []int    `json:"wrong"`
	Relevant   []string `json:"relevant"`
	Reason     string   `json:"reason"`
}
type Judgement struct {
	Sample
	Outcome string
	Vote
}
type Counts struct {
	Total, Better, Tied, Worse, Manual, Incorrect, Tags int
}

func read(path string, v any) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if e = d.Decode(v); e != nil {
		return e
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing text")
	}
	return nil
}

func decodePairs(key map[string]Pair, votes []Vote) (map[int64]Judgement, error) {
	if len(key) != len(votes) || len(key) == 0 {
		return nil, errors.New("each pair needs exactly one vote")
	}
	result := make(map[int64]Judgement)
	for _, v := range votes {
		p, ok := key[v.ID]
		if !ok || p.ID <= 0 || !slices.Contains([]string{"A", "B"}, p.Candidate) {
			return nil, errors.New("unknown pair")
		}
		if _, ok := result[p.ID]; ok {
			return nil, errors.New("duplicate vote")
		}
		if !slices.Contains([]string{"A", "B", "tie"}, v.Preference) || strings.TrimSpace(v.Reason) == "" || v.Wrong == nil || v.Relevant == nil {
			return nil, fmt.Errorf("%s: incomplete vote", v.ID)
		}
		for i, n := range v.Wrong {
			if n < 1 || n > len(p.Tags) || slices.Contains(v.Wrong[:i], n) {
				return nil, fmt.Errorf("%s: invalid correction", v.ID)
			}
		}
		for i, q := range v.Relevant {
			if !slices.Contains(design.Queries, q) || slices.Contains(v.Relevant[:i], q) {
				return nil, errors.New("invalid query judgement")
			}
		}
		outcome := "基准"
		if v.Preference == p.Candidate {
			outcome = "候选"
		} else if v.Preference == "tie" {
			outcome = "持平"
		}
		result[p.ID] = Judgement{Sample: p.Sample, Vote: v, Outcome: outcome}
	}
	return result, nil
}

func score(root string, out io.Writer) error {
	var first map[int64]Judgement
	for _, judge := range []string{"judge-a", "judge-b"} {
		var key map[string]Pair
		var votes []Vote
		if e := read(filepath.Join(root, judge+"-key.json"), &key); e != nil {
			return e
		}
		if e := read(filepath.Join(root, judge, "votes.json"), &votes); e != nil {
			return e
		}
		all, e := decodePairs(key, votes)
		if e != nil {
			return e
		}
		fmt.Fprintln(out, judge)
		for _, scene := range append(slices.Clone(design.Scenes), "all") {
			var c Counts
			for _, r := range all {
				if scene != "all" && r.Scene != scene {
					continue
				}
				c.Total++
				if r.Manual {
					c.Manual++
				}
				c.Incorrect += len(r.Wrong)
				c.Tags += len(r.Tags)
				switch r.Outcome {
				case "候选":
					c.Better++
				case "基准":
					c.Worse++
				case "持平":
					c.Tied++
				}
			}
			fmt.Fprintf(out, "%s N=%d candidate=%d baseline=%d tie=%d manual=%d corrections=%d/%d\n", scene, c.Total, c.Better, c.Worse, c.Tied, c.Manual, c.Incorrect, c.Tags)
		}
		for _, q := range design.Queries {
			correct, total, relevant := 0, 0, 0
			for _, r := range all {
				hit := slices.Contains(r.Relevant, q)
				if hit {
					relevant++
				}
				if slices.Contains(r.Matches, q) {
					total++
					if hit {
						correct++
					}
				}
			}
			fmt.Fprintf(out, "%s top10=%d/%d relevant=%d\n", q, correct, total, relevant)
		}
		if first == nil {
			first = all
			continue
		}
		var ids []int64
		for id := range all {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		agree := 0
		for _, id := range ids {
			a, ok := first[id]
			b := all[id]
			if !ok || a.Scene != b.Scene || !slices.Equal(a.Tags, b.Tags) || !slices.Equal(a.Matches, b.Matches) || a.Manual != b.Manual {
				return errors.New("review sets differ")
			}
			if a.Outcome == b.Outcome {
				agree++
			}
			fmt.Fprintf(out, "%02d %s %s %s %v %v %v\n", id, a.Scene, a.Outcome, b.Outcome, a.Manual, a.Wrong, b.Wrong)
		}
		fmt.Fprintf(out, "agreement=%d/%d\n", agree, len(all))
	}
	return nil
}
