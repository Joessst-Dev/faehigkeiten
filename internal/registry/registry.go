// Package registry knows the well-known skill repositories, merges them with
// user-added ones and builds a searchable index of their skills.
package registry

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

//go:embed registry.yaml
var builtinYAML []byte

// Repo is a skill repository.
type Repo struct {
	Name        string `yaml:"name" json:"name"`
	URL         string `yaml:"url" json:"url"`
	Ref         string `yaml:"ref,omitempty" json:"ref,omitempty"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Stars       int    `yaml:"stars,omitempty" json:"stars,omitempty"`
	// Custom marks repositories added by the user.
	Custom bool `yaml:"-" json:"custom,omitempty"`
}

// Builtin returns the embedded list of well-known repositories, most popular first.
func Builtin() []Repo { return slices.Clone(builtin()) }

// builtin parses the embedded list once. The result must not be modified.
var builtin = sync.OnceValue(func() []Repo {
	var doc struct {
		Repos []Repo `yaml:"repos"`
	}
	if err := yaml.Unmarshal(builtinYAML, &doc); err != nil {
		panic("registry: invalid embedded registry.yaml: " + err.Error())
	}
	sort.SliceStable(doc.Repos, func(i, j int) bool { return doc.Repos[i].Stars > doc.Repos[j].Stars })
	return doc.Repos
})

// Repos returns the user's repositories followed by the builtin ones,
// deduplicated by URL.
func Repos(appConfig *config.Config) []Repo {
	var out []Repo
	seen := map[string]bool{}
	for _, userRepo := range userRepos(appConfig) {
		out = append(out, userRepo)
		seen[userRepo.URL] = true
	}
	for _, repo := range builtin() {
		if !seen[repo.URL] {
			out = append(out, repo)
		}
	}
	return out
}

// userRepos returns the repositories configured in appConfig, named after
// their source when they have no name.
func userRepos(appConfig *config.Config) []Repo {
	if appConfig == nil {
		return nil
	}
	var out []Repo
	for _, configured := range appConfig.RepoList() {
		name := configured.Name
		if name == "" {
			name = source.DisplayName(configured.URL)
		}
		out = append(out, Repo{Name: name, URL: configured.URL, Ref: configured.Ref, Custom: true})
	}
	return out
}

// Entry is a skill in the index.
type Entry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	License     string `json:"license,omitempty"`
	Path        string `json:"path"`
	Repo        Repo   `json:"repo"`
}

// IndexFormat is the version of the index cache. Caches of an older format
// lack fields of their entries, such as licenses, and are rebuilt.
const IndexFormat = 1

// Index is a searchable list of skills across repositories.
type Index struct {
	// Format is the IndexFormat the index was built with; 0 for caches
	// written before formats were recorded.
	Format  int               `json:"format,omitempty"`
	BuiltAt time.Time         `json:"built_at"`
	Entries []Entry           `json:"entries"`
	Errors  map[string]string `json:"errors,omitempty"`
	// Scanned records when each repository was last indexed, successfully
	// or not, so new repositories can be indexed without a full rebuild. It
	// is keyed by Repo.key, so changing a repository's ref re-indexes it.
	Scanned map[string]time.Time `json:"scanned,omitempty"`

	// legacy is set on caches written before Scanned existed until
	// finishLegacy has run.
	legacy bool
}

// key identifies what was indexed for a repository: its URL and ref.
func (r Repo) key() string {
	if r.Ref == "" {
		return r.URL
	}
	return r.URL + "#" + r.Ref
}

// WithScanned returns a copy of idx that records repos as indexed at BuiltAt
// unless they already are. idx is not modified.
func (idx *Index) WithScanned(repos ...Repo) *Index {
	out := idx.Clone()
	for _, repo := range repos {
		out.markScanned(repo)
	}
	return out
}

// markScanned records repo as indexed at BuiltAt unless it already is.
func (idx *Index) markScanned(repo Repo) {
	if _, ok := idx.Scanned[repo.key()]; !ok {
		idx.Scanned[repo.key()] = idx.BuiltAt
	}
}

// finishLegacy completes the conversion of a cache written before Scanned
// existed. LoadIndexAny marked the repositories with entries; failures were
// recorded by URL only, so each configured repository that failed is marked
// under its current ref, to be retried after ErrorRetry like any failure.
// Repositories with neither are left unmarked and indexed once: they may have
// been added after the cache was built. So are repositories whose entries came
// from another ref.
func (idx *Index) finishLegacy(repos []Repo) {
	indexed := map[string]bool{}
	for _, entry := range idx.Entries {
		indexed[entry.Repo.URL] = true
	}
	for _, repo := range repos {
		if _, failed := idx.Errors[repo.URL]; !failed || indexed[repo.URL] {
			continue
		}
		idx.markScanned(repo)
	}
	idx.legacy = false
}

// NewIndex returns an empty index.
func NewIndex() *Index {
	return &Index{Format: IndexFormat, BuiltAt: time.Now().UTC(), Errors: map[string]string{}, Scanned: map[string]time.Time{}}
}

// initMaps replaces nil maps of idx with empty ones.
func (idx *Index) initMaps() {
	if idx.Errors == nil {
		idx.Errors = map[string]string{}
	}
	if idx.Scanned == nil {
		idx.Scanned = map[string]time.Time{}
	}
}

// Fetcher makes a source available on disk.
type Fetcher interface {
	Fetch(ctx context.Context, sourceURL, ref string, refresh bool) (*source.Checkout, error)
}

// Progress is called after each repository was indexed with the entries
// found in it.
type Progress func(done, total int, repo Repo, entries []Entry, err error)

// buildConcurrency limits parallel fetches. Fetching is network-bound.
const buildConcurrency = 8

// Build indexes all repos concurrently. Failing repos are recorded in
// Index.Errors and do not abort the build. Progress calls are serialized.
func Build(ctx context.Context, fetcher Fetcher, repos []Repo, refresh bool, progress Progress) *Index {
	index := NewIndex()
	done := 0
	scanAll(ctx, fetcher, repos, refresh, func(repo Repo, entries []Entry, err error) {
		done++
		index.merge(repo, entries, err)
		if progress != nil {
			progress(done, len(repos), repo, entries, err)
		}
	})
	index.sort()
	return index
}

// scanAll scans repos with limited concurrency and calls handle for each
// result. Calls to handle are serialized.
func scanAll(ctx context.Context, fetcher Fetcher, repos []Repo, refresh bool, handle func(Repo, []Entry, error)) {
	var (
		handleMu  sync.Mutex
		scanners  sync.WaitGroup
		semaphore = make(chan struct{}, buildConcurrency)
	)
	for _, repo := range repos {
		scanners.Go(func() {
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			entries, err := scan(ctx, fetcher, repo, refresh)
			handleMu.Lock()
			defer handleMu.Unlock()
			handle(repo, entries, err)
		})
	}
	scanners.Wait()
}

// scan fetches a single repository and lists its skills.
func scan(ctx context.Context, fetcher Fetcher, repo Repo, refresh bool) ([]Entry, error) {
	checkout, err := fetcher.Fetch(ctx, repo.URL, repo.Ref, refresh)
	if err != nil {
		return nil, err
	}
	discovered, err := skill.Discover(checkout.Dir)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(discovered.Skills))
	for _, found := range discovered.Skills {
		entries = append(entries, Entry{Name: found.Name, Description: found.Description, Version: found.Version, License: found.License.Label(), Path: found.Path, Repo: repo})
	}
	return entries, nil
}

// Merge returns a copy of idx with the result of indexing repo. On success the
// repository's entries are replaced; on failure its previous entries are kept
// and the error is recorded.
func (idx *Index) Merge(repo Repo, entries []Entry, err error) *Index {
	out := idx.Clone()
	out.merge(repo, entries, err)
	out.sort()
	return out
}

func (idx *Index) merge(repo Repo, entries []Entry, err error) {
	idx.Scanned[repo.key()] = time.Now().UTC()
	if err != nil {
		idx.Errors[repo.URL] = err.Error()
		return
	}
	delete(idx.Errors, repo.URL)
	idx.Entries = slices.DeleteFunc(idx.Entries, func(entry Entry) bool { return entry.Repo.URL == repo.URL })
	idx.Entries = append(idx.Entries, entries...)
}

// Clone returns a deep copy of idx.
func (idx *Index) Clone() *Index {
	out := &Index{Format: idx.Format, BuiltAt: idx.BuiltAt, Entries: slices.Clone(idx.Entries), Errors: maps.Clone(idx.Errors), Scanned: maps.Clone(idx.Scanned)}
	out.initMaps()
	return out
}

// Retain returns a copy of idx without entries and errors of repositories
// that are no longer in repos, and with entries labelled with the current
// details of their repository (such as a renamed one), or idx itself when
// nothing changes.
func (idx *Index) Retain(repos []Repo) *Index {
	keep, current := map[string]bool{}, map[string]Repo{}
	for _, repo := range repos {
		keep[repo.URL], current[repo.key()] = true, repo
	}
	if !idx.hasOther(keep, current) {
		return idx // nothing to change: avoid copying
	}
	out := idx.Clone()
	out.Entries = slices.DeleteFunc(out.Entries, func(entry Entry) bool { return !keep[entry.Repo.URL] })
	for i, entry := range out.Entries {
		if repo, ok := current[entry.Repo.key()]; ok {
			out.Entries[i].Repo = repo
		}
	}
	maps.DeleteFunc(out.Errors, func(repoURL, _ string) bool { return !keep[repoURL] })
	maps.DeleteFunc(out.Scanned, func(key string, _ time.Time) bool { _, ok := current[key]; return !ok })
	return out
}

// hasOther reports whether idx holds anything outside keep (by URL) and
// current (by Repo.key), or entries whose repository details differ from
// current.
func (idx *Index) hasOther(keep map[string]bool, current map[string]Repo) bool {
	for _, entry := range idx.Entries {
		if !keep[entry.Repo.URL] {
			return true
		}
		if repo, ok := current[entry.Repo.key()]; ok && repo != entry.Repo {
			return true
		}
	}
	for repoURL := range idx.Errors {
		if !keep[repoURL] {
			return true
		}
	}
	for key := range idx.Scanned {
		if _, ok := current[key]; !ok {
			return true
		}
	}
	return false
}

// ErrorRetry is how long a repository that failed to index is skipped
// before Missing reports it again.
const ErrorRetry = time.Hour

// Missing returns the repos that were never indexed, or that failed longer
// than ErrorRetry ago.
func (idx *Index) Missing(repos []Repo) []Repo {
	var out []Repo
	for _, repo := range repos {
		scannedAt, ok := idx.Scanned[repo.key()]
		_, failed := idx.Errors[repo.URL]
		if !ok || failed && time.Since(scannedAt) > ErrorRetry {
			out = append(out, repo)
		}
	}
	return out
}

func (idx *Index) sort() {
	slices.SortStableFunc(idx.Entries, func(left, right Entry) int {
		if order := strings.Compare(left.Repo.Name, right.Repo.Name); order != 0 {
			return order
		}
		return strings.Compare(left.Path, right.Path)
	})
}

// Search returns entries matching all whitespace-separated terms in name,
// description or repository. Name matches rank first.
func (idx *Index) Search(query string) []Entry {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return slices.Clone(idx.Entries)
	}
	type scored struct {
		entry Entry
		score int
	}
	var hits []scored
	for _, entry := range idx.Entries {
		if score, ok := matchScore(entry, terms); ok {
			hits = append(hits, scored{entry, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]Entry, len(hits))
	for i, hit := range hits {
		out[i] = hit.entry
	}
	return out
}

// matchScore scores entry against the lowercase search terms. ok is false
// unless every term matches.
func matchScore(entry Entry, terms []string) (score int, ok bool) {
	name := strings.ToLower(entry.Name)
	haystack := name + "\n" + strings.ToLower(entry.Description) + "\n" + strings.ToLower(entry.Repo.Name)
	for _, term := range terms {
		switch {
		case name == term:
			score += 100
		case strings.HasPrefix(name, term):
			score += 50
		case strings.Contains(name, term):
			score += 20
		case strings.Contains(haystack, term), licenseMatches(entry.License, term):
			score++
		default:
			return 0, false
		}
	}
	return score, true
}

// licenseMatches reports whether the search term names license: the whole
// label, or its family without the version ("apache" for Apache-2.0, but
// not "gpl" for LGPL-3.0).
func licenseMatches(license, term string) bool {
	lower := strings.ToLower(license)
	return lower != "" && (lower == term || strings.HasPrefix(lower, term+"-"))
}

// DefaultTTL is how long a cached index is considered fresh.
const DefaultTTL = 24 * time.Hour

// IndexPath returns where the index cache is stored.
func IndexPath(cacheDir string) string { return filepath.Join(cacheDir, "index.json") }

// CachedIndex is an index read from the cache, and whether it is fresh.
type CachedIndex struct {
	// Index is the cached index, nil when no usable cache exists.
	Index *Index
	// Fresh is set when the index is younger than the TTL it was loaded with.
	Fresh bool
}

// LoadIndexAny reads a cached index regardless of its age and reports whether
// it is younger than ttl. It returns a nil index when no usable cache exists.
func LoadIndexAny(indexPath string, ttl time.Duration) (CachedIndex, error) {
	data, err := os.ReadFile(indexPath)
	if errors.Is(err, fs.ErrNotExist) {
		return CachedIndex{}, nil
	}
	if err != nil {
		return CachedIndex{}, err
	}
	index := &Index{}
	if err := json.Unmarshal(data, index); err != nil {
		return CachedIndex{}, nil // corrupt cache: rebuild
	}
	// Caches written before Scanned existed: repositories with entries were
	// indexed at build time. Errors are keyed by URL without the ref, so the
	// Indexer marks failed repositories once it knows the configured refs;
	// see finishLegacy.
	index.legacy = index.Scanned == nil
	index.initMaps()
	if index.legacy {
		for _, entry := range index.Entries {
			index.Scanned[entry.Repo.key()] = index.BuiltAt
		}
	}
	if index.Format < IndexFormat {
		// Served as is until the rebuild this triggers replaces it.
		index.Format, index.BuiltAt = IndexFormat, time.Time{}
	}
	return CachedIndex{Index: index, Fresh: ttl <= 0 || time.Since(index.BuiltAt) <= ttl}, nil
}

// Save writes the index cache atomically.
func (idx *Index) Save(indexPath string) error {
	data, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(indexPath), 0o755); err != nil {
		return err
	}
	tempFile, err := os.CreateTemp(filepath.Dir(indexPath), ".index-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tempFile.Name())
	if _, err := tempFile.Write(data); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Chmod(0o644); err != nil {
		tempFile.Close()
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	return os.Rename(tempFile.Name(), indexPath)
}
