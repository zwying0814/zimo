package store

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultDirUsesWorkingDirectoryModels(t *testing.T) {
	t.Setenv("ZIMO_MODELS_DIR", "")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := DefaultDir(), filepath.Join(cwd, "models"); got != want {
		t.Fatalf("DefaultDir() = %q, want %q", got, want)
	}
	t.Setenv("ZIMO_MODELS_DIR", "/custom/models")
	if got := DefaultDir(); got != "/custom/models" {
		t.Fatalf("DefaultDir() with environment override = %q", got)
	}
}

func TestReadArtifactAndChecksum(t *testing.T) {
	dir := t.TempDir()
	content := []byte("recospec-bytes")
	sum := sha1.Sum(content)
	hash := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(dir, hash), content, 0o600); err != nil {
		t.Fatal(err)
	}
	index := Index{
		Version: 1,
		Files:   map[string]FileInfo{hash: {Name: "test.recospec.local", Size: int64(len(content))}},
		Languages: map[string]Artifacts{
			"en-US": {RecoSpec: hash},
		},
	}
	data, err := json.Marshal(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	languages, err := store.Languages()
	if err != nil {
		t.Fatal(err)
	}
	if len(languages) != 1 || languages[0] != "en-US" {
		t.Fatalf("languages = %v", languages)
	}
	got, err := store.RecoSpec("en-us")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("artifact = %q", got)
	}
	if _, err := store.ReadArtifact("en-US", ArtifactFST); !errors.Is(err, ErrNotCached) {
		t.Fatalf("missing FST error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, hash), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecoSpec("en-US"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt error = %v", err)
	}
}
