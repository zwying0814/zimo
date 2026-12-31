package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zimo/internal/core"
	"zimo/internal/core/store"
)

type testEnvelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestRESTOnlySurface(t *testing.T) {
	server := newTestServer(t)
	defer server.Close()

	for _, path := range []string{"/", "/api/segment", "/api/samples"} {
		response := request(t, http.MethodGet, server.URL+path, "", nil)
		envelope := decodeEnvelope(t, response)
		if response.StatusCode != http.StatusNotFound || envelope.OK ||
			envelope.Error == nil || envelope.Error.Code != "not_found" {
			t.Fatalf("GET %s status=%d envelope=%+v", path, response.StatusCode, envelope)
		}
	}

	response := request(t, http.MethodGet, server.URL+"/api/v1", "", nil)
	var root struct {
		Service string `json:"service"`
	}
	decodeData(t, response, &root)
	if response.StatusCode != http.StatusOK || root.Service != "zimo" {
		t.Fatalf("root status=%d data=%+v", response.StatusCode, root)
	}
	if response.Header.Get("X-Zimo-API-Version") != Version {
		t.Fatalf("API version header = %q", response.Header.Get("X-Zimo-API-Version"))
	}

	response = request(t, http.MethodGet, server.URL+"/api/v1/recognitions", "", nil)
	envelope := decodeEnvelope(t, response)
	if response.StatusCode != http.StatusMethodNotAllowed || response.Header.Get("Allow") != http.MethodPost ||
		envelope.Error == nil || envelope.Error.Code != "method_not_allowed" {
		t.Fatalf("method status=%d allow=%q envelope=%+v",
			response.StatusCode, response.Header.Get("Allow"), envelope)
	}
}

func TestWebFilesAreServedFromConfiguredRoot(t *testing.T) {
	webRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(webRoot, "static", "js"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webRoot, "index.html"), []byte("web home"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webRoot, "static", "js", "app.js"), []byte("web asset"), 0o600); err != nil {
		t.Fatal(err)
	}
	engine, err := core.New(core.Config{ModelsDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewHandler(engine, discardLogger(), webRoot))
	defer server.Close()

	for path, want := range map[string]string{
		"/":                 "web home",
		"/static/js/app.js": "web asset",
	} {
		response := request(t, http.MethodGet, server.URL+path, "", nil)
		body, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if response.StatusCode != http.StatusOK || string(body) != want {
			t.Errorf("GET %s status=%d body=%q, want %q", path, response.StatusCode, body, want)
		}
	}
}

func TestJSONValidationAndCORS(t *testing.T) {
	server := newTestServer(t)
	defer server.Close()

	response := request(t, http.MethodOptions, server.URL+"/api/v1/segmentations", "", nil)
	if response.StatusCode != http.StatusNoContent ||
		response.Header.Get("Access-Control-Allow-Origin") != "*" ||
		!strings.Contains(response.Header.Get("Access-Control-Allow-Methods"), http.MethodPost) {
		t.Fatalf("preflight status=%d headers=%v", response.StatusCode, response.Header)
	}

	response = request(t, http.MethodPost, server.URL+"/api/v1/recognitions",
		"text/plain", strings.NewReader("{}"))
	envelope := decodeEnvelope(t, response)
	if response.StatusCode != http.StatusUnsupportedMediaType ||
		envelope.Error == nil || envelope.Error.Code != "unsupported_media_type" {
		t.Fatalf("media type status=%d envelope=%+v", response.StatusCode, envelope)
	}

	response = request(t, http.MethodPost, server.URL+"/api/v1/recognitions",
		"application/json", strings.NewReader(`{"strokes":[],"unknown":true}`))
	envelope = decodeEnvelope(t, response)
	if response.StatusCode != http.StatusBadRequest ||
		envelope.Error == nil || envelope.Error.Code != "invalid_json" {
		t.Fatalf("unknown field status=%d envelope=%+v", response.StatusCode, envelope)
	}

	response = request(t, http.MethodPost, server.URL+"/api/v1/recognitions",
		"application/json", strings.NewReader(`{"strokes":[]}`))
	envelope = decodeEnvelope(t, response)
	if response.StatusCode != http.StatusBadRequest ||
		envelope.Error == nil || envelope.Error.Code != "invalid_request" {
		t.Fatalf("invalid request status=%d envelope=%+v", response.StatusCode, envelope)
	}
}

func TestMissingModelIndexReturnsServiceUnavailable(t *testing.T) {
	server := newTestServer(t)
	defer server.Close()

	response := request(t, http.MethodGet, server.URL+"/api/v1/languages", "", nil)
	envelope := decodeEnvelope(t, response)
	if response.StatusCode != http.StatusServiceUnavailable ||
		envelope.Error == nil || envelope.Error.Code != "model_unavailable" {
		t.Fatalf("languages status=%d envelope=%+v", response.StatusCode, envelope)
	}

	response = postJSON(t, server.URL+"/api/v1/recognitions", map[string]any{
		"strokes": []map[string]any{{
			"x": []float64{1},
			"y": []float64{1},
		}},
	})
	envelope = decodeEnvelope(t, response)
	if response.StatusCode != http.StatusServiceUnavailable ||
		envelope.Error == nil || envelope.Error.Code != "model_unavailable" {
		t.Fatalf("recognition status=%d envelope=%+v", response.StatusCode, envelope)
	}
}

func TestRecognitionAndSegmentation(t *testing.T) {
	modelsDir := filepath.Join("..", "..", "models")
	cache, err := store.Open(modelsDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cache.ReadArtifact("en-US", store.ArtifactTFLite); errors.Is(err, store.ErrNotCached) ||
		errors.Is(err, os.ErrNotExist) {
		t.Skip("en-US model is not present in models directory")
	} else if err != nil {
		t.Fatal(err)
	}
	strokes := loadReferenceHi(t)
	engine, err := core.New(core.Config{ModelsDir: modelsDir})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(NewHandler(engine, discardLogger()))
	defer server.Close()

	body := map[string]any{
		"language": "en-us",
		"strokes":  strokes,
		"use_lm":   false,
		"nbest":    1,
	}
	response := postJSON(t, server.URL+"/api/v1/recognitions", body)
	var recognition map[string]json.RawMessage
	decodeData(t, response, &recognition)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("recognition status=%d body=%v", response.StatusCode, recognition)
	}
	var text string
	var language string
	if err := json.Unmarshal(recognition["text"], &text); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(recognition["language"], &language); err != nil {
		t.Fatal(err)
	}
	if text != "hi" || language != "en-US" {
		t.Fatalf("recognition text=%q language=%q", text, language)
	}
	if _, exists := recognition["segmentation"]; exists {
		t.Fatal("recognition response unexpectedly contains segmentation")
	}

	response = postJSON(t, server.URL+"/api/v1/segmentations", body)
	var segmentation struct {
		Language     string                 `json:"language"`
		Recognition  core.RecognitionResult `json:"recognition"`
		Segmentation struct {
			Alignments   []json.RawMessage `json:"alignments"`
			FrameSources []json.RawMessage `json:"frame_sources"`
			FrameTokens  []json.RawMessage `json:"frame_tokens"`
			GroupsHybrid []core.Group      `json:"groups_hybrid"`
		} `json:"segmentation"`
	}
	decodeData(t, response, &segmentation)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("segmentation status=%d body=%+v", response.StatusCode, segmentation)
	}
	if segmentation.Language != "en-US" || segmentation.Recognition.Text != "hi" ||
		len(segmentation.Segmentation.Alignments) != 2 ||
		len(segmentation.Segmentation.FrameSources) != 8 ||
		len(segmentation.Segmentation.FrameTokens) != 8 ||
		len(segmentation.Segmentation.GroupsHybrid) != 2 ||
		segmentation.Segmentation.GroupsHybrid[0].Char != "h" ||
		segmentation.Segmentation.GroupsHybrid[1].Char != "i" {
		t.Fatalf("segmentation data = %+v", segmentation)
	}
}

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	engine, err := core.New(core.Config{
		ModelsDir: t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(NewHandler(engine, discardLogger()))
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func request(
	t *testing.T,
	method string,
	url string,
	contentType string,
	body io.Reader,
) *http.Response {
	t.Helper()
	httpRequest, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		httpRequest.Header.Set("Content-Type", contentType)
	}
	response, err := http.DefaultClient.Do(httpRequest)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func postJSON(t *testing.T, url string, value any) *http.Response {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return request(t, http.MethodPost, url, "application/json", bytes.NewReader(data))
}

func decodeEnvelope(t *testing.T, response *http.Response) testEnvelope {
	t.Helper()
	defer response.Body.Close()
	if !strings.HasPrefix(response.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("content type = %q", response.Header.Get("Content-Type"))
	}
	var envelope testEnvelope
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	return envelope
}

func decodeData(t *testing.T, response *http.Response, target any) {
	t.Helper()
	envelope := decodeEnvelope(t, response)
	if !envelope.OK {
		t.Fatalf("status=%d error=%+v", response.StatusCode, envelope.Error)
	}
	if err := json.Unmarshal(envelope.Data, target); err != nil {
		t.Fatal(err)
	}
}

func loadReferenceHi(t *testing.T) []core.Stroke {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "corpus", "trials", "reference-hi", "ink.json")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skip("testdata is not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Strokes []core.Stroke `json:"strokes"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	return document.Strokes
}
