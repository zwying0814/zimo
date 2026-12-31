package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"zimo/internal/core"
)

const (
	Version             = "v1"
	maxJSONBodyBytes    = 16 << 20
	defaultErrorMessage = "engine execution failed"
)

var (
	errUnsupportedMediaType = errors.New("Content-Type must be application/json")
	errJSONBodyTooLarge     = errors.New("JSON request body is too large")
)

type Server struct {
	engine *core.Engine
	logger *slog.Logger
}

type apiEnvelope struct {
	OK    bool      `json:"ok"`
	Data  any       `json:"data,omitempty"`
	Error *apiError `json:"error,omitempty"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type recognitionRequest struct {
	Language string        `json:"language"`
	Strokes  []core.Stroke `json:"strokes"`
	UseLM    bool          `json:"use_lm"`
	NBest    int           `json:"nbest"`
}

type segmentationRequest struct {
	Language string           `json:"language"`
	Strokes  []core.Stroke    `json:"strokes"`
	UseLM    bool             `json:"use_lm"`
	NBest    int              `json:"nbest"`
	Target   *string          `json:"target,omitempty"`
	Weights  *weightOverrides `json:"weights,omitempty"`
}

type weightOverrides struct {
	GapWeight          *float64 `json:"gap_weight"`
	OverlapPenalty     *float64 `json:"overlap_penalty"`
	AnchorPenalty      *float64 `json:"anchor_penalty"`
	InternalGapPenalty *float64 `json:"internal_gap_penalty"`
}

type recognitionData struct {
	Language string `json:"language"`
	core.RecognitionResult
	ElapsedMS float64 `json:"elapsed_ms"`
}

type segmentationView struct {
	FrameSources     []core.CurveSource `json:"frame_sources"`
	FrameTokens      []core.FrameToken  `json:"frame_tokens"`
	Alignments       []core.Alignment   `json:"alignments"`
	AlignmentWarning string             `json:"alignment_warning,omitempty"`
	GroupsHybrid     []core.Group       `json:"groups_hybrid"`
	GroupsMidpoint   []core.Group       `json:"groups_midpoint"`
	GroupingWarning  string             `json:"grouping_warning,omitempty"`
}

type segmentationData struct {
	Language     string                 `json:"language"`
	Recognition  core.RecognitionResult `json:"recognition"`
	Segmentation segmentationView       `json:"segmentation"`
	ElapsedMS    float64                `json:"elapsed_ms"`
}

func NewHandler(engine *core.Engine, logger *slog.Logger, webRoot ...string) *gin.Engine {
	if logger == nil {
		logger = slog.Default()
	}
	server := &Server{engine: engine, logger: logger}
	router := gin.New()
	router.HandleMethodNotAllowed = true
	router.Use(gin.Logger(), gin.Recovery(), server.withHeaders())
	router.GET("/api/v1", gin.WrapF(server.handleRoot))
	router.GET("/api/v1/health", gin.WrapF(server.handleHealth))
	router.GET("/api/v1/languages", gin.WrapF(server.handleLanguages))
	router.Handle(http.MethodPost, "/api/v1/recognitions", gin.WrapF(server.handleRecognition))
	router.Handle(http.MethodPost, "/api/v1/segmentations", gin.WrapF(server.handleSegmentation))
	if len(webRoot) > 0 && webRoot[0] != "" {
		root := webRoot[0]
		router.GET("/", func(ctx *gin.Context) {
			serveWebFile(ctx, root, "index.html")
		})
		router.GET("/docs", func(ctx *gin.Context) {
			ctx.Redirect(http.StatusMovedPermanently, "/docs/")
		})
		router.GET("/docs/*path", func(ctx *gin.Context) {
			serveWebFile(ctx, root, "docs/"+strings.TrimPrefix(ctx.Param("path"), "/"))
		})
		router.GET("/static/*path", func(ctx *gin.Context) {
			serveWebFile(ctx, root, "static/"+strings.TrimPrefix(ctx.Param("path"), "/"))
		})
		router.GET("/favicon.ico", func(ctx *gin.Context) {
			serveWebFile(ctx, root, "favicon.ico")
		})
	}
	router.NoMethod(gin.WrapH(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		path := request.URL.Path
		expected := http.MethodGet
		if path == "/api/v1/recognitions" || path == "/api/v1/segmentations" {
			expected = http.MethodPost
		}
		writer.Header().Set("Allow", expected)
		writeError(writer, http.StatusMethodNotAllowed, "method_not_allowed",
			fmt.Sprintf("method %s is not allowed; use %s", request.Method, expected))
	})))
	router.NoRoute(gin.WrapF(server.handleNotFound))
	return router
}

func serveWebFile(ctx *gin.Context, root, relativePath string) {
	cleanPath := filepath.Clean(filepath.FromSlash(relativePath))
	if cleanPath == "." || filepath.IsAbs(cleanPath) || cleanPath == ".." ||
		strings.HasPrefix(cleanPath, ".."+string(filepath.Separator)) {
		ctx.Status(http.StatusNotFound)
		return
	}
	filePath := filepath.Join(root, cleanPath)
	if info, err := os.Stat(filePath); err != nil || info.IsDir() {
		ctx.Status(http.StatusNotFound)
		return
	}
	ctx.File(filePath)
}

func (s *Server) withHeaders() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		headers := ctx.Writer.Header()
		headers.Set("X-Zimo-API-Version", Version)
		headers.Set("Access-Control-Allow-Origin", "*")
		headers.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		headers.Set("Access-Control-Allow-Headers", "Content-Type, Accept")
		headers.Set("Access-Control-Expose-Headers", "X-Zimo-API-Version")
		headers.Set("Access-Control-Max-Age", "600")
		if ctx.Request.Method == http.MethodOptions {
			ctx.Status(http.StatusNoContent)
			ctx.Abort()
			return
		}
		ctx.Next()
	}
}

func method(expected string, handler http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != expected {
			writer.Header().Set("Allow", expected)
			writeError(writer, http.StatusMethodNotAllowed, "method_not_allowed",
				fmt.Sprintf("method %s is not allowed; use %s", request.Method, expected))
			return
		}
		handler(writer, request)
	}
}

func (s *Server) handleRoot(writer http.ResponseWriter, request *http.Request) {
	writeSuccess(writer, map[string]any{
		"service":     "zimo",
		"description": "手写识别与字符分割引擎",
		"api_version": Version,
		"endpoints": []map[string]string{
			{"method": http.MethodGet, "path": "/api/v1/health", "description": "服务健康检查"},
			{"method": http.MethodGet, "path": "/api/v1/languages", "description": "获取支持的语言"},
			{"method": http.MethodPost, "path": "/api/v1/recognitions", "description": "只做手写识别"},
			{"method": http.MethodPost, "path": "/api/v1/segmentations", "description": "识别并分割字符"},
		},
	})
}

func (s *Server) handleHealth(writer http.ResponseWriter, request *http.Request) {
	writeSuccess(writer, map[string]any{
		"status":      "ok",
		"api_version": Version,
	})
}

func (s *Server) handleLanguages(writer http.ResponseWriter, request *http.Request) {
	languages, err := s.engine.Languages(request.Context())
	if err != nil {
		writeEngineError(writer, s.logger, err)
		return
	}
	writeSuccess(writer, map[string]any{"languages": languages})
}

func (s *Server) handleRecognition(writer http.ResponseWriter, request *http.Request) {
	var payload recognitionRequest
	if err := decodeJSONBody(request, &payload); err != nil {
		writeDecodeError(writer, err)
		return
	}
	started := time.Now()
	result, err := s.engine.Recognize(request.Context(), core.RecognitionRequest{
		Language:         payload.Language,
		Strokes:          payload.Strokes,
		UseLanguageModel: payload.UseLM,
		NBest:            payload.NBest,
	})
	if err != nil {
		writeEngineError(writer, s.logger, err)
		return
	}
	writeSuccess(writer, recognitionData{
		Language:          result.Language,
		RecognitionResult: result,
		ElapsedMS:         elapsedMilliseconds(started),
	})
}

func (s *Server) handleSegmentation(writer http.ResponseWriter, request *http.Request) {
	var payload segmentationRequest
	if err := decodeJSONBody(request, &payload); err != nil {
		writeDecodeError(writer, err)
		return
	}
	weights := core.DefaultGroupWeights()
	if payload.Weights != nil {
		override(&weights.GapWeight, payload.Weights.GapWeight)
		override(&weights.OverlapPenalty, payload.Weights.OverlapPenalty)
		override(&weights.AnchorPenalty, payload.Weights.AnchorPenalty)
		override(&weights.InternalGapPenalty, payload.Weights.InternalGapPenalty)
	}
	started := time.Now()
	result, err := s.engine.Segment(request.Context(), core.SegmentationRequest{
		Recognition: core.RecognitionRequest{
			Language:         payload.Language,
			Strokes:          payload.Strokes,
			UseLanguageModel: payload.UseLM,
			NBest:            payload.NBest,
		},
		Target:  payload.Target,
		Weights: &weights,
	})
	if err != nil {
		writeEngineError(writer, s.logger, err)
		return
	}
	writeSuccess(writer, segmentationData{
		Language:    result.Recognition.Language,
		Recognition: result.Recognition,
		Segmentation: segmentationView{
			FrameSources:     result.FrameSources,
			FrameTokens:      result.FrameTokens,
			Alignments:       result.Alignments,
			AlignmentWarning: result.AlignmentWarning,
			GroupsHybrid:     result.GroupsHybrid,
			GroupsMidpoint:   result.GroupsMidpoint,
			GroupingWarning:  result.GroupingWarning,
		},
		ElapsedMS: elapsedMilliseconds(started),
	})
}

func (s *Server) handleNotFound(writer http.ResponseWriter, request *http.Request) {
	writeError(writer, http.StatusNotFound, "not_found", "resource not found")
}

func decodeJSONBody(request *http.Request, target any) error {
	defer request.Body.Close()
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, maxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxJSONBodyBytes {
		return errJSONBodyTooLarge
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("request body must contain one JSON object")
		}
		return err
	}
	return nil
}

func writeSuccess(writer http.ResponseWriter, data any) {
	writeJSON(writer, http.StatusOK, apiEnvelope{OK: true, Data: data})
}

func writeError(writer http.ResponseWriter, status int, code, message string) {
	writeJSON(writer, status, apiEnvelope{
		OK:    false,
		Error: &apiError{Code: code, Message: message},
	})
}

func writeDecodeError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errUnsupportedMediaType):
		writeError(writer, http.StatusUnsupportedMediaType, "unsupported_media_type", err.Error())
	case errors.Is(err, errJSONBodyTooLarge):
		writeError(writer, http.StatusRequestEntityTooLarge, "body_too_large", err.Error())
	default:
		writeError(writer, http.StatusBadRequest, "invalid_json", "invalid JSON body: "+err.Error())
	}
}

func writeEngineError(writer http.ResponseWriter, logger *slog.Logger, err error) {
	switch {
	case errors.Is(err, core.ErrInvalidInput):
		writeError(writer, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, core.ErrUnsupportedLanguage):
		writeError(writer, http.StatusNotFound, "language_not_supported", err.Error())
	case errors.Is(err, core.ErrModelUnavailable):
		logger.Error("model unavailable", "error", err)
		writeError(writer, http.StatusServiceUnavailable, "model_unavailable", err.Error())
	case errors.Is(err, context.Canceled):
		writeError(writer, http.StatusRequestTimeout, "request_canceled", "request was canceled")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(writer, http.StatusGatewayTimeout, "request_timeout", "request timed out")
	default:
		logger.Error("engine request failed", "error", err)
		writeError(writer, http.StatusInternalServerError, "engine_error", defaultErrorMessage)
	}
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	encoder := json.NewEncoder(writer)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}

func override(target *float64, value *float64) {
	if value != nil {
		*target = *value
	}
}

func elapsedMilliseconds(started time.Time) float64 {
	return float64(time.Since(started).Microseconds()) / 1000
}
