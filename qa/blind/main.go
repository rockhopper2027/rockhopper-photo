// Command blind prepares a local randomized A/B evaluation. It never contacts
// a model or derives reviewer votes from image statistics.
package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

func read(path string) ([][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, errors.New("没有样本")
	}
	return rows, err
}
func save(path string, rows [][]string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = csv.NewWriter(f).WriteAll(rows)
	return errors.Join(err, f.Close())
}
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
func prepare(path, root string) error {
	rows, err := read(path)
	if err != nil {
		return err
	}
	if len(rows[0]) != 5 {
		return errors.New("期望列 model,scene,baseline,candidate,manual_review")
	}
	if err = os.Mkdir(root, 0700); err != nil {
		return err
	}
	dir := filepath.Join(root, "review")
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	key := [][]string{{"id", "model", "scene", "candidate", "manual_review"}}
	sheet := [][]string{{"id", "preference", "hits", "results", "corrections", "tags"}}
	rows = rows[1:]
	rand.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
	for k, r := range rows {
		id := fmt.Sprintf("%04d", k+1)
		pos := rand.IntN(2)
		for i, x := range []string{"A", "B"} {
			if err := copyFile(r[3-(i^pos)], filepath.Join(dir, id+"-"+x+".jpg")); err != nil {
				return err
			}
		}
		if r[4] != "0" && r[4] != "1" {
			return errors.New("manual_review 必须为 0 或 1")
		}
		key = append(key, []string{id, r[0], r[1], []string{"A", "B"}[pos], r[4]})
		sheet = append(sheet, []string{id, "", "", "", "", ""})
	}
	if err := save(filepath.Join(root, "key.csv"), key); err != nil {
		return err
	}
	return save(filepath.Join(dir, "votes.csv"), sheet)
}

type tally struct{ N, Wins, Ties, Hits, Results, Corrections, Tags, Manual int }

func score(root string, out io.Writer) error {
	keys, e := read(filepath.Join(root, "key.csv"))
	if e != nil {
		return e
	}
	votes, e := read(filepath.Join(root, "review", "votes.csv"))
	if e != nil {
		return e
	}
	if len(keys) != len(votes) || len(keys[0]) != 5 || len(votes[0]) != 6 {
		return errors.New("样本或表头不匹配")
	}
	lookup := map[string][]string{}
	for _, r := range keys[1:] {
		lookup[r[0]] = r
	}
	stats := map[string]tally{}
	for _, row := range votes[1:] {
		k, ok := lookup[row[0]]
		if !ok || !slices.Contains([]string{"A", "B", "tie"}, row[1]) {
			return errors.New("盲评未完成、编号重复或无效")
		}
		delete(lookup, row[0])
		group := k[1] + " / " + k[2]
		s := stats[group]
		s.N++
		if row[1] == k[3] {
			s.Wins++
		}
		if row[1] == "tie" {
			s.Ties++
		}
		if k[4] == "1" {
			s.Manual++
		}
		for i, target := range []*int{&s.Hits, &s.Corrections} {
			if row[i*2+2] == "" && row[i*2+3] == "" {
				continue
			}
			n, e1 := strconv.Atoi(row[i*2+2])
			total, e2 := strconv.Atoi(row[i*2+3])
			if e1 != nil || e2 != nil || n < 0 || n > total || total < 1 || i == 0 && total > 10 {
				return errors.New("命中或纠错计数无效")
			}
			*target += n
			if i == 0 {
				s.Results += total
			} else {
				s.Tags += total
			}
		}
		stats[group] = s
	}
	ratio := func(n, d int) string {
		if d == 0 {
			return "未测"
		}
		return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(d))
	}
	for group, s := range stats {
		fmt.Fprintf(out, "%s   N=%d   前十命中 %s   纠错 %s   候选偏好 %s   平局 %d   待复核 %s\n", group, s.N, ratio(s.Hits, s.Results), ratio(s.Corrections, s.Tags), ratio(s.Wins, s.N), s.Ties, ratio(s.Manual, s.N))
	}
	return nil
}
func main() {
	var err error
	switch {
	case len(os.Args) == 4 && os.Args[1] == "prepare":
		err = prepare(os.Args[2], os.Args[3])
	case len(os.Args) == 3 && os.Args[1] == "score":
		err = score(os.Args[2], os.Stdout)
	default:
		err = errors.New("blind prepare manifest.csv new-directory | blind score directory")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
