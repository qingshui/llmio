package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"llmio/models"
)

func setupHandlerProviderDB(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&models.Provider{}); err != nil {
		t.Fatal(err)
	}
	old := models.DB
	models.DB = db
	t.Cleanup(func() {
		sqlDB.Close()
		models.DB = old
	})

	r := gin.New()
	r.GET("/providers", GetProviders)
	r.POST("/providers", CreateProvider)
	r.PUT("/providers/:id", UpdateProvider)
	return r
}

func TestProviderMultiTypeAPI(t *testing.T) {
	r := setupHandlerProviderDB(t)

	// Reject gemini combined with another type on create.
	req := httptest.NewRequest(http.MethodPost, "/providers", bytes.NewBufferString(`{"name":"bad","type":"gemini,openai","config":"{}"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var errResp struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != http.StatusBadRequest {
		t.Fatalf("expected code 400 for gemini+openai, got http=%d body=%s", w.Code, w.Body.String())
	}

	// Allow multi-type non-gemini provider and normalize spaces/duplicates.
	req = httptest.NewRequest(http.MethodPost, "/providers", bytes.NewBufferString(`{"name":"multi","type":" openai , anthropic, openai ","config":"{}"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for multi create, got %d body=%s", w.Code, w.Body.String())
	}
	var createResp struct {
		Data models.Provider `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createResp); err != nil {
		t.Fatal(err)
	}
	if createResp.Data.Type != "openai,anthropic" {
		t.Fatalf("normalized type = %q, want %q", createResp.Data.Type, "openai,anthropic")
	}

	// Query by openai matches multi, query by openai-res does not.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers?type=openai", nil))
	var listResp struct {
		Data []models.Provider `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Data) != 1 || listResp.Data[0].Name != "multi" {
		t.Fatalf("expected multi provider for ?type=openai, got %+v", listResp.Data)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers?type=openai-res", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Data) != 0 {
		t.Fatalf("expected 0 providers for ?type=openai-res, got %+v", listResp.Data)
	}

	// Reject gemini combined with another type on update.
	idStr := strconv.FormatUint(uint64(createResp.Data.ID), 10)
	req = httptest.NewRequest(http.MethodPut, "/providers/"+idStr, bytes.NewBufferString(`{"name":"multi","type":"openai,gemini","config":"{}"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil || errResp.Code != http.StatusBadRequest {
		t.Fatalf("expected code 400 for update with openai,gemini, got http=%d body=%s", w.Code, w.Body.String())
	}

	// Allow update to multi-type including openai-res.
	req = httptest.NewRequest(http.MethodPut, "/providers/"+idStr, bytes.NewBufferString(`{"name":"multi","type":"openai,openai-res,anthropic","config":"{}"}`))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for update, got %d body=%s", w.Code, w.Body.String())
	}

	// Query by openai-res now matches.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/providers?type=openai-res", nil))
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Data) != 1 || listResp.Data[0].Type != "openai,openai-res,anthropic" {
		t.Fatalf("expected updated provider for ?type=openai-res, got %+v", listResp.Data)
	}
}
