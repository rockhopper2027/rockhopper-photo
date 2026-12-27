package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cat "autophoto/internal/adapters/catalog"
	api "autophoto/internal/adapters/modelapi"
	rt "autophoto/internal/adapters/rawtherapee"
	"autophoto/internal/adapters/sqlite"
	"autophoto/internal/domain"
)

type localModel func(*http.Request) (*http.Response, error)

func (f localModel) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type editFixture struct {
	service *Service
	photos  []cat.Photo
	refs    []domain.Ref
	calls   []string
	version int64
	reply   func(string) string
}

func setupEditFixture(t *testing.T) *editFixture {
	t.Helper()
	root := t.TempDir()
	db, err := sqlite.Open(filepath.Join(root, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	library, err := cat.New(db.DB)
	if err != nil {
		t.Fatal(err)
	}
	pixels, err := os.ReadFile("../../adapters/rawtherapee/testdata/candidate.jpg")
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(root, "originals")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.jpg", "second.jpeg"} {
		if err := os.WriteFile(filepath.Join(input, name), pixels, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := library.Import(t.Context(), input, nil); err != nil {
		t.Fatal(err)
	}
	photos, err := library.List(t.Context(), cat.Query{Limit: 10})
	if err != nil || len(photos) != 2 {
		t.Fatalf("JPEG import: %v (%d)", err, len(photos))
	}
	enginePath := filepath.Join(root, "renderer")
	if err := os.WriteFile(enginePath, []byte("#!/bin/sh\nexec /bin/cp \"$9\" \"$3\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	digest, err := rt.Hash(enginePath)
	if err != nil {
		t.Fatal(err)
	}
	f := &editFixture{photos: photos, version: 1}
	for _, photo := range photos {
		f.refs = append(f.refs, domain.Ref{ID: photo.ID, Revision: photo.Revision, Protect: true})
	}
	client := api.NewClient()
	client.HTTP = &http.Client{Transport: localModel(func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		input := string(body)
		f.calls = append(f.calls, input)
		answer := `{"intent":"自然","exposure":0.15}`
		if strings.Contains(input, "核对用户要求") {
			answer = `{"verdict":"pass","reason":"质感保留"}`
		}
		if f.reply != nil {
			if replacement := f.reply(input); replacement != "" {
				answer = replacement
			}
		}
		response, err := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"content": answer}}},
		})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(response)))}, nil
	})}
	f.service = &Service{
		Journal: db,
		Library: library,
		Root:    root,
		Client:  client,
		Engine: func(context.Context) (rt.Engine, error) {
			return rt.Engine{Path: enginePath, Version: "5.13", BinarySHA256: digest}, nil
		},
		Resolve: func(_ context.Context, role string) (api.Connection, string, error) {
			return api.Connection{ID: role, BaseURL: "https://models.invalid", Protocol: api.Chat, Model: "local-fixture", Version: f.version, Capabilities: api.Capabilities{Vision: true}}, "", nil
		},
	}
	return f
}

func readEdit(t *testing.T, service *Service, id int64) Job {
	t.Helper()
	j, err := service.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func createEdit(t *testing.T, service *Service, refs []domain.Ref, options EditOptions) Job {
	t.Helper()
	j, err := service.CreateEdit(t.Context(), "自然且保留构图", refs, options)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func runEdit(t *testing.T, service *Service, job Job, action, target string, index int) Job {
	t.Helper()
	if err := service.RunShown(t.Context(), job, action, target, index); err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	return readEdit(t, service, job.ID)
}

func TestFiniteRevisionAuthorizationScopeAndBaseline(t *testing.T) {
	f := setupEditFixture(t)
	s := f.service
	origin := createEdit(t, s, f.refs[:1], EditOptions{})
	if err := s.AuthorizeShown(t.Context(), origin, RevisionAuthorization{Rounds: 1, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	origin = readEdit(t, s, origin.ID)
	selected := origin.version(origin.Items[0]).Ref
	if origin.State != Ready || origin.RevisionAuthorization.Remaining != 1 || len(f.calls) != 2 {
		t.Fatalf("origin state %s, grant %+v, calls %d", origin.State, origin.RevisionAuthorization, len(f.calls))
	}
	first := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &selected})
	second := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &selected})
	widened := createEdit(t, s, f.refs, EditOptions{Parent: origin.ID})
	manual := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &selected, ReviewMode: ReviewManual})
	f.version++
	otherRecipient := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &selected})
	f.version--
	if first.State != Queued || second.State != Queued || manual.State != Consent || widened.State != Consent || otherRecipient.State != Consent || len(f.calls) != 2 {
		t.Fatalf("proposal states %s %s %s %s %s", first.State, second.State, manual.State, widened.State, otherRecipient.State)
	}
	first = runEdit(t, s, first, "继续", "", 0)
	item := first.Items[0]
	if first.WorkID != origin.WorkID || item.FromVersion == nil || *item.FromVersion != selected ||
		!item.BaselineReused || item.Baseline.Path != origin.Items[0].Baseline.Path ||
		!strings.Contains(f.calls[2], "第二张为本次修订所选版本") || strings.Count(f.calls[2], "data:image/jpeg") != 2 {
		t.Fatalf("revision failed to use selected version and verified baseline: %+v", item)
	}
	if err := s.RunShown(t.Context(), second, "继续", "", 0); !errors.Is(err, errRevisionAuthorization) {
		t.Fatalf("second sibling used the exhausted authorization: %v", err)
	}
	if second = readEdit(t, s, second.ID); second.State != Consent || len(f.calls) != 4 {
		t.Fatalf("exhausted authorization: %s, calls %d", second.State, len(f.calls))
	}
	list, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range list {
		if j.ID == origin.ID && (j.RevisionAuthorization == nil || j.RevisionAuthorization.Remaining != 0) {
			t.Fatal("remaining rounds missing from List")
		}
	}
}

func TestRevocationAndExpiryPreventSubsequentSends(t *testing.T) {
	for _, way := range []string{"撤销", "过期"} {
		t.Run(way, func(t *testing.T) {
			f := setupEditFixture(t)
			s := f.service
			origin := createEdit(t, s, f.refs[:1], EditOptions{})
			if err := s.AuthorizeShown(t.Context(), origin, RevisionAuthorization{Rounds: 2, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			origin = readEdit(t, s, origin.ID)
			ref := origin.version(origin.Items[0]).Ref
			next := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &ref})
			wantedCalls := 2
			if way == "撤销" {
				if err := s.RevokeRevisionAuthorization(origin); err != nil {
					t.Fatal(err)
				}
			} else {
				wantedCalls = 3
				f.reply = func(string) string {
					var record revisionAuthorizationRecord
					if err := s.Journal.Get(revisionAuthorizationBucket, origin.RevisionAuthorizationID, &record); err != nil {
						t.Fatal(err)
					}
					record.ExpiresAt = time.Now().Add(-time.Second)
					if err := s.Journal.Put(revisionAuthorizationBucket, origin.RevisionAuthorizationID, record); err != nil {
						t.Fatal(err)
					}
					return ""
				}
			}
			if err := s.RunShown(t.Context(), next, "继续", "", 0); !errors.Is(err, errRevisionAuthorization) {
				t.Fatalf("reuse should stop: %v", err)
			}
			if next = readEdit(t, s, next.ID); next.State != Consent || len(f.calls) != wantedCalls {
				t.Fatalf("consent %s, calls %d, want %d", next.State, len(f.calls), wantedCalls)
			}
		})
	}
}

func TestRevisionRendersFreshBaselineAfterCorruption(t *testing.T) {
	f := setupEditFixture(t)
	s := f.service
	origin := createEdit(t, s, f.refs[:1], EditOptions{})
	origin = runEdit(t, s, origin, "授权", "", 0)
	item := origin.Items[0]
	if err := os.WriteFile(item.Baseline.Path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	ref := origin.version(item).Ref
	next := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &ref})
	next = runEdit(t, s, next, "授权", "", 0)
	if next.State != Ready || next.Items[0].BaselineReused || next.Items[0].Baseline.Path == item.Baseline.Path {
		t.Fatalf("bad baseline was not replaced in the new version: %+v", next.Items[0])
	}
	if value, err := os.ReadFile(item.Baseline.Path); err != nil || string(value) != "damaged" {
		t.Fatal("previous version was modified", err)
	}
}

func TestSelectedVersionDisambiguatesIdenticalRenders(t *testing.T) {
	f := setupEditFixture(t)
	s := f.service
	reviews := 0
	f.reply = func(body string) string {
		if strings.Contains(body, "核对用户要求") {
			reviews++
			if reviews == 1 {
				return `{"verdict":"retry","reason":"试另一个色调"}`
			}
			return ""
		}
		if reviews == 0 {
			return `{"intent":"first-look","exposure":0.2}`
		}
		return `{"intent":"second-look","exposure":0.3}`
	}
	job := createEdit(t, s, f.refs[:1], EditOptions{})
	job = runEdit(t, s, job, "授权", "", 0)
	versions, err := s.Versions(t.Context(), f.refs[0].ID, f.refs[0].Revision)
	if err != nil || len(versions) != 2 {
		t.Fatalf("versions %d: %v", len(versions), err)
	}
	latest, earlier := versions[0], versions[1]
	if latest.Ref.SHA256 != earlier.Ref.SHA256 || latest.Ref.Attempt <= earlier.Ref.Attempt || earlier.Plan.Intent != "first-look" {
		t.Fatal("initial and revised plans were not retained with distinct versions")
	}
	f.reply = nil
	next := createEdit(t, s, f.refs[:1], EditOptions{FromVersion: &earlier.Ref})
	_ = runEdit(t, s, next, "授权", "", 0)
	if body := f.calls[len(f.calls)-2]; !strings.Contains(body, "first-look") || strings.Contains(body, "second-look") {
		t.Fatal("planning used the latest plan instead of the selected historical plan")
	}
}

func TestManualTrialNeverAsksToCompareWithItself(t *testing.T) {
	f := setupEditFixture(t)
	s := f.service
	job := createEdit(t, s, f.refs, EditOptions{Trials: 1, ReviewMode: ReviewManual})
	job = runEdit(t, s, job, "授权", "", 0)
	job = runEdit(t, s, job, "采用", "", 0)
	if job.State != Manual || job.Items[0].Consistency != "" || job.Items[1].Consistency == "" {
		t.Fatalf("inappropriate review instructions: %s, %q, %q", job.State, job.Items[0].Consistency, job.Items[1].Consistency)
	}
}

func TestManualVersionAndMixedDelivery(t *testing.T) {
	f := setupEditFixture(t)
	s := f.service
	manual := createEdit(t, s, f.refs[:1], EditOptions{ReviewMode: ReviewManual, Style: "清透"})
	manual = runEdit(t, s, manual, "授权", "", 0)
	ref := manual.version(manual.Items[0]).Ref
	if manual.State != Manual || len(manual.Grants) != 1 || len(f.calls) != 1 {
		t.Fatalf("manual state %s, grants %d, calls %d", manual.State, len(manual.Grants), len(f.calls))
	}
	if err := s.RunShown(t.Context(), manual, "采用版本", "", 0); err == nil {
		t.Fatal("adopted before reviewing")
	}
	if _, err := s.Assemble(t.Context(), []VersionRef{ref}, rt.DeliveryOptions{}); err == nil {
		t.Fatal("assembled unchecked version")
	}
	manual = runEdit(t, s, manual, "接受复核", "", 0)
	if manual.CanPublish(manual.Items[0]) {
		t.Fatal("accepting review implicitly adopted")
	}
	manual = runEdit(t, s, manual, "采用版本", "", 0)
	if !manual.CanPublish(manual.Items[0]) || manual.Items[0].ConfirmedSHA256 != ref.SHA256 {
		t.Fatal("decision did not bind to the exact candidate")
	}

	f.reply = func(body string) string {
		if strings.Contains(body, "组照一致性依据") {
			return `{"verdict":"pass","reason":"细节保留","consistency":"pass","consistency_reason":"色调一致"}`
		}
		return ""
	}
	group := createEdit(t, s, f.refs[1:], EditOptions{Trials: 1, Representative: &ref})
	group = runEdit(t, s, group, "授权", "", 0)
	group = runEdit(t, s, group, "采用", "", 0)
	if !group.CanPublish(group.Items[0]) || group.Items[0].Consistency != "色调一致" || strings.Count(f.calls[2], "data:image/jpeg") != 3 {
		t.Fatalf("group review %+v", group.Items[0])
	}
	second := group.version(group.Items[0]).Ref
	if _, err := s.Assemble(t.Context(), []VersionRef{ref, ref}, rt.DeliveryOptions{}); err == nil {
		t.Fatal("assembled the same photo twice")
	}
	assembly, err := s.Assemble(t.Context(), []VersionRef{ref, second}, rt.DeliveryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	existingPath := filepath.Join(dest, assembly.Filename(assembly.Items[0], f.photos[0]))
	if err := os.WriteFile(existingPath, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	assembly = runEdit(t, s, assembly, "导出", dest, 0)
	if assembly.State != Done || assembly.Items[0].Receipt.Path == existingPath || assembly.Items[0].Receipt.SHA256 != ref.SHA256 ||
		assembly.Items[1].Receipt.SHA256 != second.SHA256 {
		t.Fatalf("delivery did not preserve both accepted JPEGs: %+v", assembly.Items)
	}
	if got, err := os.ReadFile(existingPath); err != nil || string(got) != "keep" {
		t.Fatalf("existing target modified: %q %v", got, err)
	}
	for _, photo := range f.photos {
		if digest, err := rt.Hash(photo.Path); err != nil || digest != photo.Revision {
			t.Fatalf("source changed: %s %v", photo.Name, err)
		}
	}
	if err := os.WriteFile(manual.Items[0].Output.Path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Assemble(t.Context(), []VersionRef{ref}, rt.DeliveryOptions{}); err == nil {
		t.Fatal("assembled a damaged product")
	}
}

func TestRealDNGEdit(t *testing.T) {
	source := os.Getenv("AUTOPHOTO_TEST_DNG")
	if source == "" {
		t.Skip("set AUTOPHOTO_TEST_DNG to a permitted local DNG")
	}
	engine, err := rt.Detect(t.Context(), os.Getenv("AUTOPHOTO_TEST_ENGINE"), "")
	if err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(t.TempDir(), filepath.Base(source))
	raw, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, raw, 0600); err != nil {
		t.Fatal(err)
	}
	f := setupEditFixture(t)
	s := f.service
	s.Engine = func(context.Context) (rt.Engine, error) { return engine, nil }
	library := s.Library.(*cat.Catalog)
	if _, err := library.Import(t.Context(), filepath.Dir(input), nil); err != nil {
		t.Fatal(err)
	}
	photos, err := library.List(t.Context(), cat.Query{Format: "DNG", Limit: 1})
	if err != nil || len(photos) != 1 {
		t.Fatalf("DNG import: %d %v", len(photos), err)
	}
	photo := photos[0]
	job := createEdit(t, s, []domain.Ref{{ID: photo.ID, Revision: photo.Revision, Protect: true}}, EditOptions{})
	job = runEdit(t, s, job, "授权", "", 0)
	job = runEdit(t, s, job, "采用版本", "", 0)
	job = runEdit(t, s, job, "导出", t.TempDir(), 0)
	if job.State != Done || job.Items[0].Receipt.SHA256 == "" || len(f.calls) != 2 {
		t.Fatalf("DNG delivery %s, calls %d", job.State, len(f.calls))
	}
	if digest, err := rt.Hash(input); err != nil || digest != photo.Revision {
		t.Fatal("editing changed the DNG source", err)
	}
}
