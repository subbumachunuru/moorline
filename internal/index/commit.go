package index

import (
	"sync"

	"github.com/subbumachunuru/moorline/internal/gitx"
	"github.com/subbumachunuru/moorline/internal/lang"
)

// ParseCache keeps parsed files between commits, which share most of them.
type ParseCache struct {
	mu    sync.Mutex
	files map[string]*lang.File
}

// NewParseCache returns an empty cache. It is safe to share.
func NewParseCache() *ParseCache { return &ParseCache{files: map[string]*lang.File{}} }

// At builds the index of a commit straight from git objects, without
// touching the working tree. History is read from that commit too, so
// nothing that happened later is in it.
func At(r *gitx.Repo, commit string, pc *ParseCache) (*Index, error) {
	tree, err := r.Tree(commit)
	if err != nil {
		return nil, err
	}
	var files []*lang.File
	var need []gitx.Entry
	var ids []string
	pc.mu.Lock()
	for _, e := range tree {
		if lang.Detect(e.Path) == "" || !lang.Plain(e.Path) {
			continue
		}
		if f, ok := pc.files[e.Blob+e.Path]; ok {
			if f != nil {
				files = append(files, f)
			}
			continue
		}
		need, ids = append(need, e), append(ids, e.Blob)
	}
	pc.mu.Unlock()
	blobs, err := r.Blobs(ids)
	if err != nil {
		return nil, err
	}
	for _, e := range need {
		var f *lang.File
		if b, ok := blobs[e.Blob]; ok && len(b) <= 512<<10 && gitx.IsText(b) {
			f = lang.Parse(e.Path, b)
			files = append(files, f)
		}
		pc.mu.Lock()
		pc.files[e.Blob+e.Path] = f
		pc.mu.Unlock()
	}
	log, err := r.Log(commit, HistoryDepth)
	if err != nil {
		return nil, err
	}
	return Build(files, NewHistory(log), ModuleMap(files, func(p string) ([]byte, error) {
		m, err := r.Blobs([]string{commit + ":" + p})
		return m[commit+":"+p], err
	})), nil
}
