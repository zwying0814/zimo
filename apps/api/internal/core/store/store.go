package store

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

var (
	ErrNotCached = fmt.Errorf("store: artifact is not cached")
	ErrCorrupt   = fmt.Errorf("store: artifact checksum mismatch")
)

type ArtifactKind string

const (
	ArtifactRecoSpec ArtifactKind = "recospec"
	ArtifactTFLite   ArtifactKind = "tflite"
	ArtifactFST      ArtifactKind = "fst"
)

type FileInfo struct {
	GzipSize int64  `json:"gzip_size"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
}

type Artifacts struct {
	FST      string `json:"fst"`
	RecoSpec string `json:"recospec"`
	TFLite   string `json:"tflite"`
}

type Index struct {
	Files     map[string]FileInfo  `json:"files"`
	Generated string               `json:"generated"`
	Languages map[string]Artifacts `json:"languages"`
	Version   int                  `json:"version"`
}

type Store struct {
	Dir string
}

func Open(dir string) (*Store, error) {
	if dir == "" {
		dir = DefaultDir()
	}
	if dir == "" {
		return nil, fmt.Errorf("store: cannot determine cache directory")
	}
	return &Store{Dir: dir}, nil
}

func DefaultDir() string {
	if dir := os.Getenv("ZIMO_MODELS_DIR"); dir != "" {
		return dir
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Join(cwd, "models")
	}
	if executable, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(executable), "models")
	}
	return ""
}

func (s *Store) Index() (*Index, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, "index.json"))
	if err != nil {
		return nil, fmt.Errorf("store: read index: %w", err)
	}
	var index Index
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, fmt.Errorf("store: parse index: %w", err)
	}
	if index.Languages == nil || index.Files == nil {
		return nil, fmt.Errorf("store: index is missing languages or files")
	}
	return &index, nil
}

func (s *Store) Languages() ([]string, error) {
	index, err := s.Index()
	if err != nil {
		return nil, err
	}
	languages := make([]string, 0, len(index.Languages))
	for tag := range index.Languages {
		languages = append(languages, tag)
	}
	sort.Strings(languages)
	return languages, nil
}

func (s *Store) FilteredLanguages(allowed []string) ([]string, error) {
	languages, err := s.Languages()
	if err != nil {
		return nil, err
	}
	if len(allowed) == 0 {
		return languages, nil
	}
	index, err := s.Index()
	if err != nil {
		return nil, err
	}
	enabled := make(map[string]struct{}, len(allowed))
	for _, tag := range allowed {
		if canonical, ok := ResolveLanguage(index, tag); ok {
			enabled[canonical] = struct{}{}
		}
	}
	filtered := make([]string, 0, len(enabled))
	for _, tag := range languages {
		if _, ok := enabled[tag]; ok {
			filtered = append(filtered, tag)
		}
	}
	return filtered, nil
}

func findTag(index *Index, tag string) (string, bool) {
	return ResolveLanguage(index, tag)
}

func (s *Store) Artifacts(tag string) (Artifacts, error) {
	index, err := s.Index()
	if err != nil {
		return Artifacts{}, err
	}
	canonical, ok := findTag(index, tag)
	if !ok {
		return Artifacts{}, fmt.Errorf("%w: language %s", ErrNotCached, tag)
	}
	return index.Languages[canonical], nil
}

func artifactHash(artifacts Artifacts, kind ArtifactKind) (string, error) {
	switch kind {
	case ArtifactRecoSpec:
		return artifacts.RecoSpec, nil
	case ArtifactTFLite:
		return artifacts.TFLite, nil
	case ArtifactFST:
		return artifacts.FST, nil
	default:
		return "", fmt.Errorf("store: unknown artifact kind %q", kind)
	}
}

func (s *Store) ReadArtifact(tag string, kind ArtifactKind) ([]byte, error) {
	index, err := s.Index()
	if err != nil {
		return nil, err
	}
	canonical, ok := findTag(index, tag)
	if !ok {
		return nil, fmt.Errorf("%w: language %s", ErrNotCached, tag)
	}
	hash, err := artifactHash(index.Languages[canonical], kind)
	if err != nil {
		return nil, err
	}
	if hash == "" {
		return nil, fmt.Errorf("%w: %s %s", ErrNotCached, canonical, kind)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, hash))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s %s", ErrNotCached, canonical, kind)
		}
		return nil, fmt.Errorf("store: read %s %s: %w", canonical, kind, err)
	}
	sum := sha1.Sum(data)
	if hex.EncodeToString(sum[:]) != hash {
		return nil, fmt.Errorf("%w: %s %s", ErrCorrupt, canonical, kind)
	}
	return data, nil
}

func (s *Store) RecoSpec(tag string) ([]byte, error) {
	return s.ReadArtifact(tag, ArtifactRecoSpec)
}
